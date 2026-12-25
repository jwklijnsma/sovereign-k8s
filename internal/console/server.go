// Package console is the sovereign-k8s web console: an OpenShift-style UI
// for a plain Kubernetes cluster. The browser talks only to the console; the
// console forwards every Kubernetes call to the API server with the user's
// own token, so the user sees and can change exactly what Kubernetes RBAC
// allows them — the console adds no permissions of its own, except for the
// project request flow (see projects.go), which it checks with a
// SubjectAccessReview first, like OpenShift does.
package console

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
)

// Server is the console HTTP server.
type Server struct {
	// API is the console's own (service account) client; it is also the
	// base for user clients (same URL and transport, other token).
	API             *kube.Client
	Sealer          *Sealer
	OIDC            *OIDC // nil: no single sign-on, token login only
	AllowTokenLogin bool
	ClusterName     string
	PublicAPI       string // API URL shown for kubectl ("Copy login command")
	Registry        string // cluster registry host:port, shown as the image source
	AppsDomain      string // wildcard domain for routes (apps.<cluster domain>)
	Version         string
	UpdaterURL      string // in-cluster sk8s-updater (bundle uploads); "" = no uploads
	Secure          bool   // cookies only over HTTPS
	Namespace       string // where the project template ConfigMap lives
	Static          fs.FS
	SecurityTxt     *SecurityTxt // nil: no /.well-known/security.txt
	Log             *slog.Logger
	// SessionTTL bounds a session that has no refresh token (token login).
	SessionTTL time.Duration
}

// Handler returns the console's routes.
func (s *Server) Handler() http.Handler {
	if s.Log == nil {
		s.Log = slog.Default()
	}
	if s.SessionTTL <= 0 {
		s.SessionTTL = 12 * time.Hour
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("GET /.well-known/security.txt", s.securityTxt)
	mux.HandleFunc("GET /api/config", s.config)
	mux.HandleFunc("GET /auth/login", s.login)
	mux.HandleFunc("GET /auth/callback", s.callback)
	mux.HandleFunc("POST /auth/token", s.csrf(s.tokenLogin))
	mux.HandleFunc("POST /auth/logout", s.csrf(s.logout))
	mux.HandleFunc("GET /api/me", s.authed(s.me))
	mux.HandleFunc("GET /api/token", s.authed(s.copyToken))
	mux.HandleFunc("GET /api/projects", s.authed(s.listProjects))
	mux.HandleFunc("POST /api/projects", s.csrf(s.authed(s.createProject)))
	mux.HandleFunc("DELETE /api/projects/{name}", s.csrf(s.authed(s.deleteProject)))
	mux.HandleFunc("/api/kubernetes/", s.csrf(s.authed(s.proxy)))
	mux.HandleFunc("PUT /api/bundle", s.csrf(s.authed(s.uploadBundle)))
	static := http.FileServerFS(s.Static)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			httpError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		static.ServeHTTP(w, r)
	})
	return s.headers(mux)
}

func (s *Server) headers(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("X-Frame-Options", "DENY")
		hd.Set("Referrer-Policy", "same-origin")
		hd.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		h.ServeHTTP(w, r)
	})
}

// csrf: state-changing calls must carry a header a cross-site form or image
// can't set. Together with SameSite cookies this stops CSRF.
func (s *Server) csrf(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-Sk8s-Console") != "1" {
			httpError(w, http.StatusForbidden, "missing X-Sk8s-Console header")
			return
		}
		next(w, r)
	}
}

type ctxKey struct{}

// authed loads (and if needed refreshes) the session.
func (s *Server) authed(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var sess Session
		if err := s.Sealer.readSealed(r, sessionCookie, &sess); err != nil || sess.Token == "" {
			httpError(w, http.StatusUnauthorized, "not logged in")
			return
		}
		if time.Until(sess.Expiry) < time.Minute {
			if sess.Method != "oidc" || s.OIDC == nil {
				clearSealed(w, sessionCookie, s.Secure)
				httpError(w, http.StatusUnauthorized, "session expired")
				return
			}
			ns, err := s.OIDC.Refresh(r.Context(), &sess)
			if err != nil {
				s.Log.Info("refresh failed", "err", err)
				clearSealed(w, sessionCookie, s.Secure)
				httpError(w, http.StatusUnauthorized, "session expired")
				return
			}
			sess = *ns
			if err := s.Sealer.setSealed(w, sessionCookie, sess, 30*24*time.Hour, s.Secure); err != nil {
				httpError(w, http.StatusInternalServerError, err.Error())
				return
			}
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, &sess)))
	}
}

func session(r *http.Request) *Session { return r.Context().Value(ctxKey{}).(*Session) }

func (s *Server) user(r *http.Request) *kube.Client { return s.API.WithToken(session(r).Token) }

func httpError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"kind": "Status", "code": code, "message": msg})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func kubeError(w http.ResponseWriter, err error) {
	var se *kube.StatusError
	if errors.As(err, &se) {
		httpError(w, se.Code, se.Message)
		return
	}
	httpError(w, http.StatusBadGateway, err.Error())
}

func (s *Server) config(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{
		"clusterName": s.ClusterName, "version": s.Version, "apiURL": s.PublicAPI,
		"registry": s.Registry, "appsDomain": s.AppsDomain,
		"sso": s.OIDC != nil, "tokenLogin": s.AllowTokenLogin || s.OIDC == nil,
	})
}

// ---- login ----

func safeReturn(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.Contains(p, "\\") {
		return "/"
	}
	return p
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if s.OIDC == nil {
		http.Redirect(w, r, "/#/login", http.StatusFound)
		return
	}
	st := loginState{State: randToken(24), Nonce: randToken(24), Verifier: randToken(48), Return: safeReturn(r.URL.Query().Get("then"))}
	u, err := s.OIDC.AuthURL(r.Context(), st)
	if err != nil {
		s.Log.Error("OIDC", "err", err)
		httpError(w, http.StatusBadGateway, "identity provider unreachable: "+err.Error())
		return
	}
	if err := s.Sealer.setSealed(w, "sk8s_login", st, 10*time.Minute, s.Secure); err != nil {
		httpError(w, http.StatusInternalServerError, err.Error())
		return
	}
	http.Redirect(w, r, u, http.StatusFound)
}

func (s *Server) callback(w http.ResponseWriter, r *http.Request) {
	if s.OIDC == nil {
		httpError(w, http.StatusNotFound, "single sign-on is not configured")
		return
	}
	var st loginState
	if err := s.Sealer.readSealed(r, "sk8s_login", &st); err != nil {
		httpError(w, http.StatusBadRequest, "login expired, start again")
		return
	}
	clearSealed(w, "sk8s_login", s.Secure)
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		httpError(w, http.StatusUnauthorized, e+": "+q.Get("error_description"))
		return
	}
	if q.Get("state") != st.State {
		httpError(w, http.StatusBadRequest, "state mismatch")
		return
	}
	sess, err := s.OIDC.Exchange(r.Context(), q.Get("code"), st)
	if err != nil {
		s.Log.Warn("OIDC exchange", "err", err)
		httpError(w, http.StatusUnauthorized, err.Error())
		return
	}
	if err := s.Sealer.setSealed(w, sessionCookie, sess, 30*24*time.Hour, s.Secure); err != nil {
		httpError(w, http.StatusInternalServerError, err.Error())
		return
	}
	http.Redirect(w, r, st.Return, http.StatusFound)
}

// tokenLogin accepts a bearer token (service account token, or an ID token
// from `kubectl oidc-login`), checks it against the API server, and starts a
// session with it.
func (s *Server) tokenLogin(w http.ResponseWriter, r *http.Request) {
	if !s.AllowTokenLogin && s.OIDC != nil {
		httpError(w, http.StatusForbidden, "token login is disabled")
		return
	}
	var in struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil || strings.TrimSpace(in.Token) == "" {
		httpError(w, http.StatusBadRequest, "token required")
		return
	}
	tok := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(in.Token), "Bearer "))
	if _, err := whoami(r.Context(), s.API.WithToken(tok)); err != nil {
		httpError(w, http.StatusUnauthorized, "the API server did not accept this token")
		return
	}
	exp := time.Now().Add(s.SessionTTL)
	if c, err := jwtClaims(tok); err == nil && c.Exp > 0 && time.Unix(c.Exp, 0).Before(exp) {
		exp = time.Unix(c.Exp, 0)
	}
	if err := s.Sealer.setSealed(w, sessionCookie, Session{Token: tok, Expiry: exp, Method: "token"}, time.Until(exp), s.Secure); err != nil {
		httpError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]string{"status": "ok"})
}

func (s *Server) logout(w http.ResponseWriter, _ *http.Request) {
	clearSealed(w, sessionCookie, s.Secure)
	writeJSON(w, map[string]string{"status": "ok"})
}

// ---- who am I ----

// UserInfo is the authenticated identity as the API server sees it.
type UserInfo struct {
	Username       string   `json:"username"`
	Groups         []string `json:"groups"`
	IsClusterAdmin bool     `json:"isClusterAdmin"`
}

func whoami(ctx context.Context, c *kube.Client) (*UserInfo, error) {
	var out struct {
		Status struct {
			UserInfo struct {
				Username string   `json:"username"`
				Groups   []string `json:"groups"`
			} `json:"userInfo"`
		} `json:"status"`
	}
	err := c.Create(ctx, "/apis/authentication.k8s.io/v1/selfsubjectreviews",
		map[string]any{"apiVersion": "authentication.k8s.io/v1", "kind": "SelfSubjectReview"}, &out)
	if err != nil {
		return nil, err
	}
	return &UserInfo{Username: out.Status.UserInfo.Username, Groups: out.Status.UserInfo.Groups}, nil
}

// ResourceAttributes of an access review.
type ResourceAttributes struct {
	Namespace string `json:"namespace,omitempty"`
	Verb      string `json:"verb"`
	Group     string `json:"group,omitempty"`
	Resource  string `json:"resource"`
	Name      string `json:"name,omitempty"`
}

func selfCan(ctx context.Context, c *kube.Client, ra ResourceAttributes) bool {
	var out struct {
		Status struct {
			Allowed bool `json:"allowed"`
		} `json:"status"`
	}
	err := c.Create(ctx, "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews", map[string]any{
		"apiVersion": "authorization.k8s.io/v1", "kind": "SelfSubjectAccessReview",
		"spec": map[string]any{"resourceAttributes": ra},
	}, &out)
	return err == nil && out.Status.Allowed
}

// can asks, as the console, whether user may do ra (SubjectAccessReview).
func (s *Server) can(ctx context.Context, u *UserInfo, ra ResourceAttributes) (bool, error) {
	var out struct {
		Status struct {
			Allowed bool `json:"allowed"`
		} `json:"status"`
	}
	err := s.API.Create(ctx, "/apis/authorization.k8s.io/v1/subjectaccessreviews", map[string]any{
		"apiVersion": "authorization.k8s.io/v1", "kind": "SubjectAccessReview",
		"spec": map[string]any{"user": u.Username, "groups": u.Groups, "resourceAttributes": ra},
	}, &out)
	return out.Status.Allowed, err
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	u, err := whoami(r.Context(), s.user(r))
	if err != nil {
		var se *kube.StatusError
		if errors.As(err, &se) && se.Code == http.StatusUnauthorized {
			clearSealed(w, sessionCookie, s.Secure)
		}
		kubeError(w, err)
		return
	}
	u.IsClusterAdmin = selfCan(r.Context(), s.user(r), ResourceAttributes{Verb: "*", Group: "*", Resource: "*"})
	writeJSON(w, u)
}

// copyToken shows the user's own token, for `kubectl --token` (the console's
// version of OpenShift's "Copy login command").
func (s *Server) copyToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, map[string]any{"token": session(r).Token, "expiry": session(r).Expiry, "server": s.PublicAPI})
}

// ---- Kubernetes API proxy ----

// uploadBundle streams a bundle to sk8s-updater with the user's own token;
// the updater checks the token (TokenReview + SubjectAccessReview) and the
// bundle's signature, so the console adds no rights here either.
func (s *Server) uploadBundle(w http.ResponseWriter, r *http.Request) {
	if s.UpdaterURL == "" {
		httpError(w, http.StatusNotFound, "bundle uploads are not set up (no sk8s-updater)")
		return
	}
	target, err := url.Parse(s.UpdaterURL)
	if err != nil {
		httpError(w, http.StatusInternalServerError, err.Error())
		return
	}
	token := session(r).Token
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.URL.Path, pr.Out.URL.RawPath = "/api/bundle", ""
			pr.Out.Host = target.Host
			h := pr.Out.Header
			h.Del("Cookie")
			h.Del("X-Sk8s-Console")
			h.Set("Authorization", "Bearer "+token)
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			httpError(w, http.StatusBadGateway, "sk8s-updater: "+err.Error())
		},
	}
	rp.ServeHTTP(w, r)
}

func (s *Server) proxy(w http.ResponseWriter, r *http.Request) {
	target, err := url.Parse(s.API.Base)
	if err != nil {
		httpError(w, http.StatusInternalServerError, err.Error())
		return
	}
	token := session(r).Token
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.URL.Path = strings.TrimPrefix(r.URL.Path, "/api/kubernetes")
			pr.Out.URL.RawPath = ""
			pr.Out.Host = target.Host
			h := pr.Out.Header
			h.Del("Cookie")
			h.Del("X-Sk8s-Console")
			h.Del("Impersonate-User")
			h.Del("Impersonate-Group")
			h.Del("Impersonate-Uid")
			for k := range h {
				if strings.HasPrefix(strings.ToLower(k), "impersonate-extra-") {
					h.Del(k)
				}
			}
			h.Set("Authorization", "Bearer "+token)
		},
		Transport:     s.API.HTTP.Transport,
		FlushInterval: -1, // stream watch and log responses
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			httpError(w, http.StatusBadGateway, "API server: "+err.Error())
		},
	}
	rp.ServeHTTP(w, r)
}

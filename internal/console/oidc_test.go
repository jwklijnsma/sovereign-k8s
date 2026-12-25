package console

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
)

// fakeIDP is an identity provider that speaks just enough OpenID Connect for
// the authorization-code flow with PKCE.
type fakeIDP struct {
	mu        sync.Mutex
	srv       *httptest.Server
	challenge string // code_challenge seen by the last authorization request
	nonce     string // nonce to put in the next ID token
	refreshes int
	failToken bool
	discovery func(w http.ResponseWriter) // nil: a valid document
	t         *testing.T
}

func newFakeIDP(t *testing.T) *fakeIDP {
	t.Helper()
	f := &fakeIDP{t: t}
	f.srv = httptest.NewServer(f)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeIDP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		if f.discovery != nil {
			f.discovery(w)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{
			"authorization_endpoint": f.srv.URL + "/authorize",
			"token_endpoint":         f.srv.URL + "/token",
		})
	case "/token":
		_ = r.ParseForm()
		if id, secret, ok := r.BasicAuth(); !ok || id != "console" || secret != "s3cret" {
			f.t.Errorf("token endpoint: client auth %q %q %v", id, secret, ok)
		}
		if f.failToken {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "error_description": "refresh token revoked"})
			return
		}
		switch r.PostForm.Get("grant_type") {
		case "authorization_code":
			sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
			if got := base64.RawURLEncoding.EncodeToString(sum[:]); got != f.challenge {
				f.t.Errorf("code_verifier does not match the challenge of the authorization request")
			}
			if r.PostForm.Get("code") != "the-code" {
				f.t.Errorf("code = %q", r.PostForm.Get("code"))
			}
		case "refresh_token":
			f.refreshes++
			if r.PostForm.Get("refresh_token") != "refresh-1" {
				f.t.Errorf("refresh_token = %q", r.PostForm.Get("refresh_token"))
			}
		default:
			f.t.Errorf("grant_type = %q", r.PostForm.Get("grant_type"))
		}
		exp := time.Now().Add(time.Hour).Unix()
		payload, _ := json.Marshal(map[string]any{"exp": exp, "nonce": f.nonce, "sub": "alice"})
		_ = json.NewEncoder(w).Encode(map[string]any{"id_token": jwt(string(payload)), "refresh_token": "refresh-1", "expires_in": 300})
	default:
		http.NotFound(w, r)
	}
}

// newOIDCServer is a console with single sign-on against idp. The returned
// client keeps cookies and does not follow redirects.
func newOIDCServer(t *testing.T, idp *fakeIDP) (*httptest.Server, *Server, *http.Client) {
	t.Helper()
	apiSrv := httptest.NewServer(&fakeAPI{})
	t.Cleanup(apiSrv.Close)
	sealer, err := NewSealer(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{
		API: &kube.Client{Base: apiSrv.URL, Token: "sa-token", HTTP: apiSrv.Client()}, Sealer: sealer,
		ClusterName: "lab", Namespace: "sk8s-console", PublicAPI: "https://api.lab.example.eu:6443", Version: "v1.2.3",
		Static: fstest.MapFS{"index.html": {Data: []byte("<html>console</html>")}},
	}
	if idp != nil {
		s.OIDC = &OIDC{Issuer: idp.srv.URL + "/", ClientID: "console", ClientSecret: "s3cret", RedirectURL: "https://console.example.eu/auth/callback", HTTP: idp.srv.Client()}
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	return srv, s, &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// startLogin calls /auth/login and returns the query of the redirect to the
// identity provider, after telling the provider what it would have seen.
func startLogin(t *testing.T, srv *httptest.Server, c *http.Client, idp *fakeIDP, then string) url.Values {
	t.Helper()
	resp, err := c.Get(srv.URL + "/auth/login?then=" + url.QueryEscape(then))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("login: %d", resp.StatusCode)
	}
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || !strings.HasPrefix(loc.String(), idp.srv.URL+"/authorize?") {
		t.Fatalf("login redirects to %q", resp.Header.Get("Location"))
	}
	q := loc.Query()
	idp.mu.Lock()
	idp.challenge, idp.nonce = q.Get("code_challenge"), q.Get("nonce")
	idp.mu.Unlock()
	return q
}

func get(t *testing.T, c *http.Client, u string) (*http.Response, string) {
	t.Helper()
	resp, err := c.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func TestSingleSignOnFlow(t *testing.T) {
	idp := newFakeIDP(t)
	srv, _, c := newOIDCServer(t, idp)

	q := startLogin(t, srv, c, idp, "/k8s/cluster/nodes")
	for k, want := range map[string]string{
		"response_type": "code", "client_id": "console", "code_challenge_method": "S256",
		"redirect_uri": "https://console.example.eu/auth/callback",
		"scope":        "openid email profile groups offline_access",
	} {
		if q.Get(k) != want {
			t.Errorf("authorization request %s = %q, want %q", k, q.Get(k), want)
		}
	}
	if len(q.Get("state")) < 20 || len(q.Get("nonce")) < 20 || q.Get("state") == q.Get("nonce") {
		t.Errorf("state and nonce must be long and different: %q %q", q.Get("state"), q.Get("nonce"))
	}

	resp, _ := get(t, c, srv.URL+"/auth/callback?code=the-code&state="+q.Get("state"))
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/k8s/cluster/nodes" {
		t.Fatalf("callback: %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}

	// The session holds the ID token; "Copy login command" shows it.
	resp, body := get(t, c, srv.URL+"/api/token")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("/api/token: %d cache %q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
	var tok struct{ Token, Server string }
	if err := json.Unmarshal([]byte(body), &tok); err != nil || tok.Server != "https://api.lab.example.eu:6443" {
		t.Fatalf("/api/token body %q", body)
	}
	if cl, err := jwtClaims(tok.Token); err != nil || cl.Nonce != q.Get("nonce") {
		t.Errorf("session token is not the ID token of this login: %v", err)
	}

	// The login cookie is single use.
	resp, _ = get(t, c, srv.URL+"/auth/callback?code=the-code&state="+q.Get("state"))
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("replayed callback: %d, want 400", resp.StatusCode)
	}

	if code, _ := call(t, c, "POST", srv.URL+"/auth/logout", "", true); code != http.StatusOK {
		t.Errorf("logout: %d", code)
	}
	if resp, _ := get(t, c, srv.URL+"/api/token"); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("after logout /api/token: %d, want 401", resp.StatusCode)
	}
}

func TestCallbackRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		query func(q url.Values) string
		prep  func(idp *fakeIDP)
		want  int
	}{
		"other state":       {query: func(url.Values) string { return "code=the-code&state=forged" }, want: http.StatusBadRequest},
		"no state":          {query: func(url.Values) string { return "code=the-code" }, want: http.StatusBadRequest},
		"provider error":    {query: func(q url.Values) string { return "error=access_denied&error_description=no&state=" + q.Get("state") }, want: http.StatusUnauthorized},
		"other nonce":       {query: func(q url.Values) string { return "code=the-code&state=" + q.Get("state") }, prep: func(i *fakeIDP) { i.nonce = "someone-else" }, want: http.StatusUnauthorized},
		"token endpoint no": {query: func(q url.Values) string { return "code=the-code&state=" + q.Get("state") }, prep: func(i *fakeIDP) { i.failToken = true }, want: http.StatusUnauthorized},
	} {
		t.Run(name, func(t *testing.T) {
			idp := newFakeIDP(t)
			srv, _, c := newOIDCServer(t, idp)
			q := startLogin(t, srv, c, idp, "/")
			if tc.prep != nil {
				idp.mu.Lock()
				tc.prep(idp)
				idp.mu.Unlock()
			}
			resp, body := get(t, c, srv.URL+"/auth/callback?"+tc.query(q))
			if resp.StatusCode != tc.want {
				t.Fatalf("callback: %d %s, want %d", resp.StatusCode, body, tc.want)
			}
			if resp, _ := get(t, c, srv.URL+"/api/token"); resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("a refused login must not leave a session: /api/token %d", resp.StatusCode)
			}
		})
	}

	t.Run("no login started", func(t *testing.T) {
		srv, _, c := newOIDCServer(t, newFakeIDP(t))
		if resp, _ := get(t, c, srv.URL+"/auth/callback?code=the-code&state=x"); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("callback without login cookie: %d, want 400", resp.StatusCode)
		}
	})
}

func TestLoginNeverRedirectsOffSite(t *testing.T) {
	idp := newFakeIDP(t)
	for _, then := range []string{"//evil.example", "https://evil.example/", `/\evil.example`, ""} {
		srv, _, c := newOIDCServer(t, idp)
		q := startLogin(t, srv, c, idp, then)
		resp, _ := get(t, c, srv.URL+"/auth/callback?code=the-code&state="+q.Get("state"))
		if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/" {
			t.Errorf("then=%q: callback %d to %q, want a redirect to /", then, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
}

func TestDiscoveryFailures(t *testing.T) {
	for name, d := range map[string]func(w http.ResponseWriter){
		"server error": func(w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) },
		"not JSON":     func(w http.ResponseWriter) { _, _ = w.Write([]byte("<html>")) },
		"endpoints missing": func(w http.ResponseWriter) {
			_, _ = w.Write([]byte(`{"authorization_endpoint":"https://idp.example.eu/a"}`))
		},
	} {
		t.Run(name, func(t *testing.T) {
			idp := newFakeIDP(t)
			idp.discovery = d
			srv, _, c := newOIDCServer(t, idp)
			resp, _ := get(t, c, srv.URL+"/auth/login")
			if resp.StatusCode != http.StatusBadGateway {
				t.Errorf("login: %d, want 502", resp.StatusCode)
			}
			if len(resp.Cookies()) != 0 {
				t.Errorf("a failed login must not set cookies: %v", resp.Cookies())
			}
		})
	}

	t.Run("provider down", func(t *testing.T) {
		idp := newFakeIDP(t)
		srv, _, c := newOIDCServer(t, idp)
		idp.srv.Close()
		if resp, _ := get(t, c, srv.URL+"/auth/login"); resp.StatusCode != http.StatusBadGateway {
			t.Errorf("login: %d, want 502", resp.StatusCode)
		}
	})
}

func TestDiscoveryIsCachedAndKeepsAQueryInTheEndpoint(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"authorization_endpoint":"https://idp.example.eu/auth?tenant=a","token_endpoint":"https://idp.example.eu/token"}`))
	}))
	defer srv.Close()
	o := &OIDC{Issuer: srv.URL, ClientID: "console", HTTP: srv.Client(), Scopes: []string{"openid"}}
	for range 3 {
		u, err := o.AuthURL(context.Background(), loginState{State: "s", Nonce: "n", Verifier: "v"})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(u, "https://idp.example.eu/auth?tenant=a&") || !strings.Contains(u, "scope=openid&") {
			t.Fatalf("AuthURL = %q", u)
		}
	}
	if hits != 1 {
		t.Errorf("discovery fetched %d times, want 1", hits)
	}
}

// setSession puts a sealed session cookie in the client's jar.
func setSession(t *testing.T, srv *httptest.Server, s *Server, c *http.Client, sess Session) {
	t.Helper()
	rec := httptest.NewRecorder()
	if err := s.Sealer.setSealed(rec, sessionCookie, sess, time.Hour, false); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(srv.URL)
	c.Jar.SetCookies(u, rec.Result().Cookies())
}

func TestExpiredSessions(t *testing.T) {
	t.Run("single sign-on session is renewed", func(t *testing.T) {
		idp := newFakeIDP(t)
		srv, s, c := newOIDCServer(t, idp)
		setSession(t, srv, s, c, Session{Token: "old", Refresh: "refresh-1", Expiry: time.Now().Add(-time.Minute), Method: "oidc"})
		resp, body := get(t, c, srv.URL+"/api/token")
		if resp.StatusCode != http.StatusOK || strings.Contains(body, `"token":"old"`) {
			t.Fatalf("/api/token: %d %s", resp.StatusCode, body)
		}
		// The renewed session is stored: the next call does not refresh again.
		get(t, c, srv.URL+"/api/token")
		if idp.refreshes != 1 {
			t.Errorf("refreshes = %d, want 1", idp.refreshes)
		}
	})

	for name, tc := range map[string]struct {
		sess Session
		fail bool
	}{
		"refresh refused":          {sess: Session{Token: "old", Refresh: "refresh-1", Expiry: time.Now().Add(-time.Minute), Method: "oidc"}, fail: true},
		"no refresh token":         {sess: Session{Token: "old", Expiry: time.Now().Add(-time.Minute), Method: "oidc"}},
		"token login has no renew": {sess: Session{Token: "admin-token", Refresh: "refresh-1", Expiry: time.Now().Add(30 * time.Second), Method: "token"}},
	} {
		t.Run(name, func(t *testing.T) {
			idp := newFakeIDP(t)
			idp.failToken = tc.fail
			srv, s, c := newOIDCServer(t, idp)
			setSession(t, srv, s, c, tc.sess)
			resp, _ := get(t, c, srv.URL+"/api/token")
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("/api/token: %d, want 401", resp.StatusCode)
			}
			cleared := false
			for _, ck := range resp.Cookies() {
				cleared = cleared || (ck.Name == sessionCookie && ck.MaxAge < 0)
			}
			if !cleared {
				t.Error("the expired session cookie is not cleared")
			}
		})
	}

	t.Run("cookie sealed with another key", func(t *testing.T) {
		srv, _, c := newOIDCServer(t, newFakeIDP(t))
		other, _ := NewSealer([]byte(strings.Repeat("k", 32)))
		setSession(t, srv, &Server{Sealer: other}, c, Session{Token: "admin-token", Expiry: time.Now().Add(time.Hour), Method: "token"})
		if resp, _ := get(t, c, srv.URL+"/api/token"); resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("/api/token: %d, want 401", resp.StatusCode)
		}
	})
}

func TestWithoutSingleSignOn(t *testing.T) {
	srv, _, c := newOIDCServer(t, nil)
	resp, _ := get(t, c, srv.URL+"/auth/login")
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/#/login" {
		t.Errorf("login: %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp, _ := get(t, c, srv.URL+"/auth/callback?code=x&state=y"); resp.StatusCode != http.StatusNotFound {
		t.Errorf("callback: %d, want 404", resp.StatusCode)
	}
	_, body := get(t, c, srv.URL+"/api/config")
	var cfg map[string]any
	if err := json.Unmarshal([]byte(body), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg["sso"] != false || cfg["tokenLogin"] != true || cfg["clusterName"] != "lab" || cfg["version"] != "v1.2.3" {
		t.Errorf("/api/config = %v", cfg)
	}
}

func TestConfigWithSingleSignOnHidesTokenLogin(t *testing.T) {
	srv, s, c := newOIDCServer(t, newFakeIDP(t))
	_, body := get(t, c, srv.URL+"/api/config")
	if !strings.Contains(body, `"sso":true`) || !strings.Contains(body, `"tokenLogin":false`) {
		t.Errorf("/api/config = %s", body)
	}
	if code, _ := call(t, c, "POST", srv.URL+"/auth/token", `{"token":"admin-token"}`, true); code != http.StatusForbidden {
		t.Errorf("token login with single sign-on only: %d, want 403", code)
	}
	s.AllowTokenLogin = true
	if code, _ := call(t, c, "POST", srv.URL+"/auth/token", `{"token":"Bearer admin-token"}`, true); code != http.StatusOK {
		t.Errorf("token login when allowed next to single sign-on: %d, want 200", code)
	}
}

func TestSecurityHeadersAndMethods(t *testing.T) {
	srv, _, c := newOIDCServer(t, nil)
	resp, body := get(t, c, srv.URL+"/")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "console") {
		t.Fatalf("/: %d %q", resp.StatusCode, body)
	}
	for h, want := range map[string]string{
		"X-Content-Type-Options": "nosniff", "X-Frame-Options": "DENY", "Referrer-Policy": "same-origin", "Cache-Control": "no-cache",
	} {
		if resp.Header.Get(h) != want {
			t.Errorf("%s = %q, want %q", h, resp.Header.Get(h), want)
		}
	}
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("Content-Security-Policy = %q", csp)
	}
	if code, _ := call(t, c, "POST", srv.URL+"/", "", true); code != http.StatusMethodNotAllowed {
		t.Errorf("POST /: %d, want 405", code)
	}
	if code, _ := call(t, c, "POST", srv.URL+"/auth/logout", "", false); code != http.StatusForbidden {
		t.Errorf("logout without the CSRF header: %d, want 403", code)
	}
	if resp, body := get(t, c, srv.URL+"/healthz"); resp.StatusCode != http.StatusOK || body != "ok" {
		t.Errorf("/healthz: %d %q", resp.StatusCode, body)
	}
}

func TestProvisionChecksTheNameItself(t *testing.T) {
	api := &fakeAPI{}
	apiSrv := httptest.NewServer(api)
	defer apiSrv.Close()
	s := &Server{API: &kube.Client{Base: apiSrv.URL, Token: "sa-token", HTTP: apiSrv.Client()}, Namespace: "sk8s-console"}
	s.Handler() // sets the logger
	for _, name := range []string{"", "../kube-system", "a/b", "team?x=1", "Team", "a b", "team-a/../../nodes"} {
		if err := s.provision(context.Background(), ProjectRequest{Name: name}, "alice"); err == nil {
			t.Errorf("provision(%q) accepted", name)
		}
	}
	if len(api.created) != 0 {
		t.Errorf("a refused name reached the API server: %v", api.created)
	}
}

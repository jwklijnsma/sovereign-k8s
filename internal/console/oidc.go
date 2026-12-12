package console

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// OIDC is an OpenID Connect client for the authorization-code flow with
// PKCE. The console never trusts the ID token itself: it is handed to the
// API server, which checks signature, issuer, audience and expiry on every
// request (kube-apiserver --authentication-config).
type OIDC struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	RedirectURL  string
	Scopes       []string
	HTTP         *http.Client

	mu   sync.Mutex
	disc *discovery
}

type discovery struct {
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	EndSessionEndpoint    string `json:"end_session_endpoint"`
	fetched               time.Time
}

func (o *OIDC) discover(ctx context.Context) (*discovery, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.disc != nil && time.Since(o.disc.fetched) < time.Hour {
		return o.disc, nil
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(o.Issuer, "/")+"/.well-known/openid-configuration", nil)
	resp, err := o.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("OIDC discovery: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("OIDC discovery: %s", resp.Status)
	}
	var d discovery
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&d); err != nil {
		return nil, err
	}
	if d.AuthorizationEndpoint == "" || d.TokenEndpoint == "" {
		return nil, errors.New("OIDC discovery: endpoints missing")
	}
	d.fetched = time.Now()
	o.disc = &d
	return &d, nil
}

// loginState travels in a short-lived sealed cookie between /auth/login and
// /auth/callback.
type loginState struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Return   string `json:"r"`
}

func randToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// AuthURL builds the redirect to the identity provider.
func (o *OIDC) AuthURL(ctx context.Context, st loginState) (string, error) {
	d, err := o.discover(ctx)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(st.Verifier))
	scopes := o.Scopes
	if len(scopes) == 0 {
		scopes = []string{"openid", "email", "profile", "groups", "offline_access"}
	}
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {o.ClientID},
		"redirect_uri":          {o.RedirectURL},
		"scope":                 {strings.Join(scopes, " ")},
		"state":                 {st.State},
		"nonce":                 {st.Nonce},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
	}
	sep := "?"
	if strings.Contains(d.AuthorizationEndpoint, "?") {
		sep = "&"
	}
	return d.AuthorizationEndpoint + sep + q.Encode(), nil
}

type tokenResponse struct {
	IDToken      string `json:"id_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Error        string `json:"error"`
	ErrorDesc    string `json:"error_description"`
}

func (o *OIDC) token(ctx context.Context, form url.Values) (*Session, error) {
	d, err := o.discover(ctx)
	if err != nil {
		return nil, err
	}
	form.Set("client_id", o.ClientID)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, d.TokenEndpoint, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(url.QueryEscape(o.ClientID), url.QueryEscape(o.ClientSecret))
	resp, err := o.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var tr tokenResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tr); err != nil {
		return nil, fmt.Errorf("token endpoint: %s", resp.Status)
	}
	if tr.Error != "" || tr.IDToken == "" {
		return nil, fmt.Errorf("token endpoint: %s %s", tr.Error, tr.ErrorDesc)
	}
	exp := time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second)
	if claims, err := jwtClaims(tr.IDToken); err == nil && claims.Exp > 0 {
		exp = time.Unix(claims.Exp, 0)
	}
	return &Session{Token: tr.IDToken, Refresh: tr.RefreshToken, Expiry: exp, Method: "oidc"}, nil
}

// Exchange trades the authorization code for tokens and checks the nonce.
func (o *OIDC) Exchange(ctx context.Context, code string, st loginState) (*Session, error) {
	s, err := o.token(ctx, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {o.RedirectURL},
		"code_verifier": {st.Verifier},
	})
	if err != nil {
		return nil, err
	}
	c, err := jwtClaims(s.Token)
	if err != nil {
		return nil, err
	}
	if c.Nonce != st.Nonce {
		return nil, errors.New("ID token nonce does not match")
	}
	return s, nil
}

// Refresh renews an expired session with its refresh token.
func (o *OIDC) Refresh(ctx context.Context, s *Session) (*Session, error) {
	if s.Refresh == "" {
		return nil, errors.New("no refresh token")
	}
	ns, err := o.token(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {s.Refresh}})
	if err != nil {
		return nil, err
	}
	if ns.Refresh == "" {
		ns.Refresh = s.Refresh
	}
	return ns, nil
}

type claims struct {
	Exp   int64  `json:"exp"`
	Nonce string `json:"nonce"`
}

// jwtClaims decodes (does not verify) a JWT payload.
func jwtClaims(tok string) (claims, error) {
	var c claims
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return c, errors.New("not a JWT")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(raw, &c)
}

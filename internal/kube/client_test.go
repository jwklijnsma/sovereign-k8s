package kube

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// recorder is a fake API server that remembers the last request.
type recorder struct {
	method, path, auth, accept, ctype, body string
	status                                  int
	reply                                   string
}

func (r *recorder) server(t *testing.T) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.method, r.path, r.body = req.Method, req.URL.RequestURI(), string(b)
		r.auth, r.accept, r.ctype = req.Header.Get("Authorization"), req.Header.Get("Accept"), req.Header.Get("Content-Type")
		if r.status != 0 {
			w.WriteHeader(r.status)
		}
		_, _ = io.WriteString(w, r.reply)
	}))
	t.Cleanup(srv.Close)
	return &Client{Base: srv.URL, Token: "tok", HTTP: srv.Client()}
}

func TestGetDecodesAndSendsToken(t *testing.T) {
	rec := &recorder{reply: `{"items":[{"metadata":{"name":"w1"}}]}`}
	c := rec.server(t)
	var nl NodeList
	if err := c.Get(context.Background(), "/api/v1/nodes?limit=5", &nl); err != nil {
		t.Fatal(err)
	}
	if len(nl.Items) != 1 || nl.Items[0].Metadata.Name != "w1" {
		t.Fatalf("decoded %+v", nl)
	}
	if rec.method != http.MethodGet || rec.path != "/api/v1/nodes?limit=5" {
		t.Errorf("request %s %s", rec.method, rec.path)
	}
	if rec.auth != "Bearer tok" || rec.accept != "application/json" {
		t.Errorf("headers: auth=%q accept=%q", rec.auth, rec.accept)
	}
	if rec.ctype != "" {
		t.Errorf("GET without body sent Content-Type %q", rec.ctype)
	}
}

func TestNoTokenNoAuthorizationHeader(t *testing.T) {
	rec := &recorder{reply: `{}`}
	c := rec.server(t)
	c.Token = ""
	if err := c.Get(context.Background(), "/version", nil); err != nil {
		t.Fatal(err)
	}
	if rec.auth != "" {
		t.Errorf("Authorization %q sent without a token", rec.auth)
	}
}

func TestCreateEncodesJSON(t *testing.T) {
	rec := &recorder{status: http.StatusCreated, reply: `{"metadata":{"name":"p","uid":"u1"}}`}
	c := rec.server(t)
	var out Pod
	in := map[string]any{"metadata": map[string]any{"name": "p"}}
	if err := c.Create(context.Background(), "/api/v1/namespaces/d/pods", in, &out); err != nil {
		t.Fatal(err)
	}
	if rec.method != http.MethodPost || rec.ctype != "application/json" {
		t.Errorf("%s with Content-Type %q", rec.method, rec.ctype)
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(rec.body), &sent); err != nil || sent["metadata"].(map[string]any)["name"] != "p" {
		t.Errorf("body %q (%v)", rec.body, err)
	}
	if out.Metadata.UID != "u1" {
		t.Errorf("out not decoded: %+v", out.Metadata)
	}
}

func TestMergePatchContentType(t *testing.T) {
	rec := &recorder{reply: `{}`}
	c := rec.server(t)
	if err := c.MergePatch(context.Background(), "/api/v1/nodes/w1", map[string]any{"spec": map[string]any{"unschedulable": true}}, nil); err != nil {
		t.Fatal(err)
	}
	if rec.method != http.MethodPatch || rec.ctype != "application/merge-patch+json" {
		t.Errorf("%s with Content-Type %q", rec.method, rec.ctype)
	}
}

func TestRawBytesBodyIsSentAsIs(t *testing.T) {
	rec := &recorder{reply: ``}
	c := rec.server(t)
	raw := []byte(`[{"op":"remove","path":"/spec/taints/0"}]`)
	if err := c.Do(context.Background(), http.MethodPatch, "/api/v1/nodes/w1", raw, nil, "application/json-patch+json"); err != nil {
		t.Fatal(err)
	}
	if rec.body != string(raw) || rec.ctype != "application/json-patch+json" {
		t.Errorf("body %q, Content-Type %q", rec.body, rec.ctype)
	}
}

func TestUnencodableBody(t *testing.T) {
	c := &Client{Base: "http://127.0.0.1:1", HTTP: http.DefaultClient}
	if err := c.Create(context.Background(), "/x", map[string]any{"f": func() {}}, nil); err == nil {
		t.Fatal("a body that can't be JSON-encoded did not fail")
	}
}

func TestStatusErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		status      int
		reply       string
		reason, msg string
		notFound    bool
		conflict    bool
	}{
		"kubernetes Status": {http.StatusNotFound, `{"kind":"Status","reason":"NotFound","message":"nodes \"w9\" not found"}`, "NotFound", `nodes "w9" not found`, true, false},
		"conflict":          {http.StatusConflict, `{"reason":"AlreadyExists","message":"exists"}`, "AlreadyExists", "exists", false, true},
		"plain text":        {http.StatusBadGateway, "upstream down\n", "", "upstream down", false, false},
		"JSON, no message":  {http.StatusForbidden, `{"reason":"Forbidden"}`, "", `{"reason":"Forbidden"}`, false, false},
	} {
		rec := &recorder{status: tc.status, reply: tc.reply}
		c := rec.server(t)
		err := c.Get(context.Background(), "/x", nil)
		var se *StatusError
		if !errors.As(err, &se) {
			t.Errorf("%s: error %v is not a *StatusError", name, err)
			continue
		}
		if se.Code != tc.status || se.Reason != tc.reason || se.Message != tc.msg {
			t.Errorf("%s: got %d %q %q", name, se.Code, se.Reason, se.Message)
		}
		if IsNotFound(err) != tc.notFound || IsConflict(err) != tc.conflict {
			t.Errorf("%s: IsNotFound=%v IsConflict=%v", name, IsNotFound(err), IsConflict(err))
		}
		if !strings.Contains(err.Error(), "kubernetes API:") {
			t.Errorf("%s: Error() = %q", name, err.Error())
		}
	}
	if IsNotFound(nil) || IsConflict(errors.New("x")) {
		t.Error("IsNotFound/IsConflict true for a non-API error")
	}
}

func TestDeleteIgnoresNotFound(t *testing.T) {
	rec := &recorder{status: http.StatusNotFound, reply: `{"reason":"NotFound","message":"gone"}`}
	c := rec.server(t)
	if err := c.Delete(context.Background(), "/api/v1/nodes/w9"); err != nil {
		t.Errorf("Delete of a missing object: %v", err)
	}
	if rec.method != http.MethodDelete {
		t.Errorf("method %s", rec.method)
	}
	rec.status, rec.reply = http.StatusForbidden, `{"reason":"Forbidden","message":"no"}`
	if err := c.Delete(context.Background(), "/api/v1/nodes/w9"); err == nil {
		t.Error("Delete hid a 403")
	}
}

func TestBadJSONAnswer(t *testing.T) {
	rec := &recorder{reply: `{not json`}
	c := rec.server(t)
	var out map[string]any
	if err := c.Get(context.Background(), "/x", &out); err == nil {
		t.Error("invalid JSON in a 200 answer was not reported")
	}
}

func TestContextCanceled(t *testing.T) {
	rec := &recorder{reply: `{}`}
	c := rec.server(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.Get(ctx, "/x", nil); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestWithTokenCopies(t *testing.T) {
	c := &Client{Base: "https://api", Token: "sa"}
	u := c.WithToken("user")
	if u.Token != "user" || c.Token != "sa" || u.Base != c.Base {
		t.Errorf("WithToken: orig %q copy %q", c.Token, u.Token)
	}
}

func writeCA(t *testing.T, dir string) string {
	t.Helper()
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	cert := srv.Certificate()
	p := filepath.Join(dir, "ca.crt")
	if err := os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := x509.ParseCertificate(cert.Raw); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTransport(t *testing.T) {
	dir := t.TempDir()

	tr, err := Transport(writeCA(t, dir), false)
	if err != nil {
		t.Fatal(err)
	}
	if tr.TLSClientConfig.RootCAs == nil || tr.TLSClientConfig.InsecureSkipVerify {
		t.Error("CA file not used as the only root")
	}
	if tr.Proxy != nil {
		t.Error("the cluster API must not go through a proxy")
	}

	tr, err = Transport(filepath.Join(dir, "missing.crt"), false)
	if err != nil || tr.TLSClientConfig.RootCAs != nil {
		t.Errorf("missing CA file: err=%v roots=%v (want system roots)", err, tr.TLSClientConfig.RootCAs)
	}

	junk := filepath.Join(dir, "junk.crt")
	if err := os.WriteFile(junk, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Transport(junk, false); err == nil {
		t.Error("a CA file without certificates was accepted")
	}

	tr, err = Transport(junk, true)
	if err != nil || !tr.TLSClientConfig.InsecureSkipVerify {
		t.Errorf("insecure: err=%v skip=%v", err, tr.TLSClientConfig.InsecureSkipVerify)
	}
}

func TestInClusterFromEnv(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KUBE_API_URL", "https://api.example:6443/")
	t.Setenv("KUBE_TOKEN", "laptop-token")
	t.Setenv("KUBE_CA_FILE", writeCA(t, dir))
	t.Setenv("KUBE_INSECURE", "")
	c, err := InCluster()
	if err != nil {
		t.Fatal(err)
	}
	if c.Base != "https://api.example:6443" || c.Token != "laptop-token" {
		t.Errorf("Base %q Token %q", c.Base, c.Token)
	}
}

func TestInClusterServiceHostIPv6(t *testing.T) {
	t.Setenv("KUBE_API_URL", "")
	t.Setenv("KUBE_TOKEN", "t")
	t.Setenv("KUBERNETES_SERVICE_HOST", "fd00::1")
	t.Setenv("KUBERNETES_SERVICE_PORT", "443")
	t.Setenv("KUBE_CA_FILE", filepath.Join(t.TempDir(), "none"))
	c, err := InCluster()
	if err != nil {
		t.Fatal(err)
	}
	if c.Base != "https://[fd00::1]:443" {
		t.Errorf("Base %q", c.Base)
	}
}

func TestNotInCluster(t *testing.T) {
	t.Setenv("KUBE_API_URL", "")
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	if _, err := InCluster(); err == nil || !strings.Contains(err.Error(), "not in a cluster") {
		t.Errorf("err = %v", err)
	}
}

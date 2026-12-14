package console

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
)

// fakeAPI answers like a kube-apiserver for two users: "admin-token" (cluster
// admin) and "alice-token" (member of team-a), plus the console's own "sa-token".
type fakeAPI struct {
	mu      sync.Mutex
	created []string
	objects map[string]map[string]any
	lastHdr http.Header
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	body, _ := io.ReadAll(r.Body)
	var in map[string]any
	_ = json.Unmarshal(body, &in)
	out := func(v any) { w.Header().Set("Content-Type", "application/json"); _ = json.NewEncoder(w).Encode(v) }
	user := map[string]string{"admin-token": "admin", "alice-token": "alice@example.eu", "sa-token": "system:serviceaccount:sk8s-console:console"}[tok]
	if user == "" {
		w.WriteHeader(401)
		out(map[string]any{"message": "Unauthorized"})
		return
	}
	switch {
	case r.URL.Path == "/apis/authentication.k8s.io/v1/selfsubjectreviews":
		out(map[string]any{"status": map[string]any{"userInfo": map[string]any{"username": user, "groups": []string{"team-a", "system:authenticated"}}}})
	case r.URL.Path == "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews":
		out(map[string]any{"status": map[string]any{"allowed": user == "admin"}})
	case r.URL.Path == "/apis/authorization.k8s.io/v1/subjectaccessreviews":
		spec := in["spec"].(map[string]any)
		ra := spec["resourceAttributes"].(map[string]any)
		allowed := spec["user"] == "admin" ||
			(ra["resource"] == "projectrequests") ||
			(ra["namespace"] == "team-a-dev" && (ra["resource"] == "pods" || ra["resource"] == "projects"))
		out(map[string]any{"status": map[string]any{"allowed": allowed}})
	case r.URL.Path == "/api/v1/namespaces" && r.Method == "GET":
		if user == "alice@example.eu" {
			w.WriteHeader(403)
			out(map[string]any{"message": "forbidden"})
			return
		}
		out(map[string]any{"items": []any{
			map[string]any{"metadata": map[string]any{"name": "team-a-dev", "labels": map[string]any{ProjectLabel: "true"}}, "status": map[string]any{"phase": "Active"}},
			map[string]any{"metadata": map[string]any{"name": "team-b", "labels": map[string]any{ProjectLabel: "true"}}, "status": map[string]any{"phase": "Active"}},
		}})
	case r.URL.Path == "/api/v1/namespaces/sk8s-console/configmaps/project-template":
		tpl := `[{"apiVersion":"v1","kind":"ResourceQuota","metadata":{"name":"quota"},"spec":{"hard":{"pods":"20"}}},
		         {"apiVersion":"networking.k8s.io/v1","kind":"NetworkPolicy","metadata":{"name":"allow-same-project","annotations":{"by":"${PROJECT_REQUESTING_USER}"}},"spec":{}}]`
		out(map[string]any{"data": map[string]any{"template.json": tpl}})
	case r.URL.Path == "/api/v1/namespaces/team-a-dev" && r.Method == "GET":
		out(map[string]any{"metadata": map[string]any{"name": "team-a-dev", "labels": map[string]any{ProjectLabel: "true"}}})
	case r.Method == "POST" || r.Method == "DELETE":
		if user != "system:serviceaccount:sk8s-console:console" && !strings.HasPrefix(r.URL.Path, "/api/v1/namespaces/team-a-dev/pods") {
			w.WriteHeader(403)
			out(map[string]any{"message": "users don't create these themselves"})
			return
		}
		f.created = append(f.created, r.Method+" "+r.URL.Path)
		if f.objects == nil {
			f.objects = map[string]map[string]any{}
		}
		f.objects[r.URL.Path] = in
		out(in)
	default:
		f.lastHdr = r.Header.Clone()
		out(map[string]any{"path": r.URL.Path})
	}
}

func newTestServer(t *testing.T) (*httptest.Server, *fakeAPI, *http.Client) {
	t.Helper()
	api := &fakeAPI{}
	apiSrv := httptest.NewServer(api)
	t.Cleanup(apiSrv.Close)
	key := make([]byte, 32)
	sealer, _ := NewSealer(key)
	s := &Server{
		API: &kube.Client{Base: apiSrv.URL, Token: "sa-token", HTTP: apiSrv.Client()}, Sealer: sealer,
		AllowTokenLogin: true, ClusterName: "lab", Namespace: "sk8s-console",
		Static: fstest.MapFS{"index.html": {Data: []byte("<html>console</html>")}},
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	return srv, api, &http.Client{Jar: jar}
}

func call(t *testing.T, c *http.Client, method, url, body string, csrf bool) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if csrf {
		req.Header.Set("X-Sk8s-Console", "1")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestLoginAndProjects(t *testing.T) {
	srv, api, c := newTestServer(t)
	if code, _ := call(t, c, "GET", srv.URL+"/api/me", "", false); code != 401 {
		t.Fatalf("me before login: %d", code)
	}
	if code, _ := call(t, c, "POST", srv.URL+"/auth/token", `{"token":"alice-token"}`, false); code != 403 {
		t.Fatalf("login without CSRF header must fail, got %d", code)
	}
	if code, _ := call(t, c, "POST", srv.URL+"/auth/token", `{"token":"wrong"}`, true); code != 401 {
		t.Fatalf("bad token accepted: %d", code)
	}
	if code, b := call(t, c, "POST", srv.URL+"/auth/token", `{"token":"alice-token"}`, true); code != 200 {
		t.Fatalf("login: %d %s", code, b)
	}
	code, b := call(t, c, "GET", srv.URL+"/api/me", "", false)
	if code != 200 || !strings.Contains(b, `"username":"alice@example.eu"`) || !strings.Contains(b, `"isClusterAdmin":false`) {
		t.Fatalf("me: %d %s", code, b)
	}
	code, b = call(t, c, "GET", srv.URL+"/api/projects", "", false)
	if code != 200 || !strings.Contains(b, "team-a-dev") || strings.Contains(b, "team-b") {
		t.Fatalf("alice should see only team-a-dev: %s", b)
	}

	code, b = call(t, c, "POST", srv.URL+"/api/projects", `{"name":"alice-demo","displayName":"Demo \"x\""}`, true)
	if code != 201 {
		t.Fatalf("create project: %d %s", code, b)
	}
	api.mu.Lock()
	created := strings.Join(api.created, "\n")
	np := api.objects["/apis/networking.k8s.io/v1/namespaces/alice-demo/networkpolicies"]
	rb := api.objects["/apis/rbac.authorization.k8s.io/v1/namespaces/alice-demo/rolebindings"]
	api.mu.Unlock()
	for _, want := range []string{"POST /api/v1/namespaces", "rolebindings", "resourcequotas", "networkpolicies"} {
		if !strings.Contains(created, want) {
			t.Errorf("project creation did not %s:\n%s", want, created)
		}
	}
	if got := np["metadata"].(map[string]any)["annotations"].(map[string]any)["by"]; got != "alice@example.eu" {
		t.Errorf("template parameter not substituted: %v", got)
	}
	if got := rb["subjects"].([]any)[0].(map[string]any)["name"]; got != "alice@example.eu" {
		t.Errorf("admin binding for %v", got)
	}
	if code, _ := call(t, c, "POST", srv.URL+"/api/projects", `{"name":"kube-evil"}`, true); code != 422 {
		t.Errorf("reserved name accepted: %d", code)
	}
	if code, b := call(t, c, "DELETE", srv.URL+"/api/projects/team-a-dev", "", true); code != 200 {
		t.Errorf("project admin delete: %d %s", code, b)
	}
}

func TestProxyUsesUserToken(t *testing.T) {
	srv, api, c := newTestServer(t)
	call(t, c, "POST", srv.URL+"/auth/token", `{"token":"admin-token"}`, true)
	req, _ := http.NewRequest("GET", srv.URL+"/api/kubernetes/api/v1/pods", nil)
	req.Header.Set("Impersonate-User", "system:admin")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(b), `"/api/v1/pods"`) {
		t.Fatalf("proxied path: %s", b)
	}
	api.mu.Lock()
	h := api.lastHdr
	api.mu.Unlock()
	if h.Get("Authorization") != "Bearer admin-token" || h.Get("Cookie") != "" || h.Get("Impersonate-User") != "" {
		t.Fatalf("proxy headers: %v", h)
	}
	if code, _ := call(t, c, "DELETE", srv.URL+"/api/kubernetes/api/v1/namespaces/x", "", false); code != 403 {
		t.Fatalf("proxied write without CSRF header: %d", code)
	}
}

func TestSealerAndReturn(t *testing.T) {
	s, _ := NewSealer(make([]byte, 32))
	v, _ := s.Seal(Session{Token: "t"})
	var out Session
	if err := s.Open(v, &out); err != nil || out.Token != "t" {
		t.Fatal("round trip", err)
	}
	if s.Open(v[:len(v)-2]+"AA", &out) == nil {
		t.Fatal("tampered cookie accepted")
	}
	for in, want := range map[string]string{"/#/r/pods": "/#/r/pods", "//evil.example": "/", "https://evil": "/", "/\\evil": "/"} {
		if got := safeReturn(in); got != want {
			t.Errorf("safeReturn(%q) = %q", in, got)
		}
	}
}

func TestBundleUploadGoesToTheUpdaterWithTheUsersToken(t *testing.T) {
	var gotAuth, gotBody, gotPath, gotCookie string
	upd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotAuth, gotBody, gotPath, gotCookie = r.Header.Get("Authorization"), string(b), r.URL.Path, r.Header.Get("Cookie")
		_, _ = w.Write([]byte(`{"version":"2026.12.14-abc"}`))
	}))
	defer upd.Close()
	api := &fakeAPI{}
	apiSrv := httptest.NewServer(api)
	defer apiSrv.Close()
	sealer, _ := NewSealer(make([]byte, 32))
	s := &Server{API: &kube.Client{Base: apiSrv.URL, Token: "sa-token", HTTP: apiSrv.Client()}, Sealer: sealer,
		AllowTokenLogin: true, Namespace: "sk8s-console", UpdaterURL: upd.URL,
		Static: fstest.MapFS{"index.html": {Data: []byte("x")}}}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	if code, _ := call(t, c, "PUT", srv.URL+"/api/bundle", "tar", true); code != 401 {
		t.Fatalf("upload without login: %d", code)
	}
	call(t, c, "POST", srv.URL+"/auth/token", `{"token":"admin-token"}`, true)
	if code, _ := call(t, c, "PUT", srv.URL+"/api/bundle", "tar", false); code != 403 {
		t.Fatalf("upload without the CSRF header: %d", code)
	}
	code, b := call(t, c, "PUT", srv.URL+"/api/bundle", "tar-bytes", true)
	if code != 200 || !strings.Contains(b, "2026.12.14-abc") {
		t.Fatalf("upload: %d %s", code, b)
	}
	if gotAuth != "Bearer admin-token" || gotBody != "tar-bytes" || gotPath != "/api/bundle" || gotCookie != "" {
		t.Fatalf("forwarded auth=%q body=%q path=%q cookie=%q", gotAuth, gotBody, gotPath, gotCookie)
	}
}

package console

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestSafeReturn(t *testing.T) {
	for in, want := range map[string]string{
		"/":                       "/",
		"/#/r/pods/default":       "/#/r/pods/default",
		"/projects?x=1":           "/projects?x=1",
		"":                        "/",
		"https://evil.example/":   "/",
		"//evil.example/":         "/",
		"/\\evil.example":         "/",
		"javascript:alert(1)":     "/",
		"relative/path":           "/",
		"/ok/but\\with-backslash": "/",
	} {
		if got := safeReturn(in); got != want {
			t.Errorf("safeReturn(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProjectRequestValidate(t *testing.T) {
	ok := []string{"a", "team-a", "web1", strings.Repeat("a", 63), "my-defaults-x"}
	for _, n := range ok {
		if err := (ProjectRequest{Name: n}).Validate(); err != nil {
			t.Errorf("%q rejected: %v", n, err)
		}
	}
	bad := []string{"", strings.Repeat("a", 64), "Team", "-a", "a-", "a_b", "a.b", "kube-system", "sk8s-console", "default", "default-x", "openshift-foo"}
	for _, n := range bad {
		if err := (ProjectRequest{Name: n}).Validate(); err == nil {
			t.Errorf("%q accepted", n)
		}
	}
	if err := (ProjectRequest{Name: "a", DisplayName: strings.Repeat("x", 257)}).Validate(); err == nil {
		t.Error("display name of 257 characters accepted")
	}
	if err := (ProjectRequest{Name: "a", Description: strings.Repeat("x", 2049)}).Validate(); err == nil {
		t.Error("description of 2049 characters accepted")
	}
}

func TestSubstituteOnlyTouchesStrings(t *testing.T) {
	var v any
	src := `{"metadata":{"name":"${PROJECT_NAME}-quota","labels":{"${PROJECT_NAME}":"x"}},
		"spec":{"hard":{"pods":"10"},"list":["${PROJECT_REQUESTING_USER}",3,true,null]}}`
	if err := json.Unmarshal([]byte(src), &v); err != nil {
		t.Fatal(err)
	}
	// A display name that looks like JSON must stay a plain string.
	repl := map[string]string{"${PROJECT_NAME}": "team-a", "${PROJECT_REQUESTING_USER}": `"},"evil":{"`}
	out := substitute(v, repl).(map[string]any)
	md := out["metadata"].(map[string]any)
	if md["name"] != "team-a-quota" {
		t.Errorf("name = %v", md["name"])
	}
	if _, ok := md["labels"].(map[string]any)["${PROJECT_NAME}"]; !ok {
		t.Error("a map key was substituted")
	}
	list := out["spec"].(map[string]any)["list"].([]any)
	if list[0] != `"},"evil":{"` || list[1] != float64(3) || list[2] != true || list[3] != nil {
		t.Errorf("list = %#v", list)
	}
	if _, ok := out["evil"]; ok {
		t.Error("substitution injected structure")
	}
}

func TestCollectionPath(t *testing.T) {
	o := map[string]any{"apiVersion": "v1", "kind": "ResourceQuota", "metadata": map[string]any{"name": "q", "namespace": "elsewhere"}}
	p, err := collectionPath(o, "team-a")
	if err != nil || p != "/api/v1/namespaces/team-a/resourcequotas" {
		t.Fatalf("path %q err %v", p, err)
	}
	if ns := o["metadata"].(map[string]any)["namespace"]; ns != "team-a" {
		t.Errorf("namespace not forced into the project: %v", ns)
	}

	p, err = collectionPath(map[string]any{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding", "metadata": map[string]any{}}, "b")
	if err != nil || p != "/apis/rbac.authorization.k8s.io/v1/namespaces/b/rolebindings" {
		t.Errorf("RoleBinding: %q %v", p, err)
	}

	for name, obj := range map[string]map[string]any{
		"cluster-scoped kind": {"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding", "metadata": map[string]any{}},
		"unknown kind":        {"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{}},
		"no metadata":         {"apiVersion": "v1", "kind": "ConfigMap"},
	} {
		if _, err := collectionPath(obj, "a"); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func jwt(payload string) string {
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"none"}`)) + "." + enc([]byte(payload)) + "." + enc([]byte("sig"))
}

func TestJWTClaims(t *testing.T) {
	c, err := jwtClaims(jwt(`{"exp":1700000000,"nonce":"n1","sub":"x"}`))
	if err != nil || c.Exp != 1700000000 || c.Nonce != "n1" {
		t.Errorf("claims %+v err %v", c, err)
	}
	for name, tok := range map[string]string{
		"two parts":       "a.b",
		"four parts":      "a.b.c.d",
		"bad base64":      "a.!!!.c",
		"payload no JSON": "a." + base64.RawURLEncoding.EncodeToString([]byte("nope")) + ".c",
	} {
		if _, err := jwtClaims(tok); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestSealerRejectsTampering(t *testing.T) {
	if _, err := NewSealer(make([]byte, 16)); err == nil {
		t.Error("16-byte key accepted")
	}
	key := make([]byte, 32)
	s, err := NewSealer(key)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := s.Seal(Session{Token: "t", Method: "token"})
	if err != nil {
		t.Fatal(err)
	}
	var got Session
	if err := s.Open(sealed, &got); err != nil || got.Token != "t" {
		t.Fatalf("round trip: %+v %v", got, err)
	}

	raw, _ := base64.RawURLEncoding.DecodeString(sealed)
	raw[len(raw)-1] ^= 1
	if err := s.Open(base64.RawURLEncoding.EncodeToString(raw), &got); err == nil {
		t.Error("tampered cookie opened")
	}
	if err := s.Open("AAAA", &got); err == nil {
		t.Error("short cookie opened")
	}
	if err := s.Open("***", &got); err == nil {
		t.Error("non-base64 cookie opened")
	}

	other := make([]byte, 32)
	other[0] = 1
	s2, _ := NewSealer(other)
	if err := s2.Open(sealed, &got); err == nil {
		t.Error("cookie opened with another key")
	}

	a, _ := s.Seal("same")
	b, _ := s.Seal("same")
	if a == b {
		t.Error("two seals of the same value are identical (nonce reuse)")
	}
}

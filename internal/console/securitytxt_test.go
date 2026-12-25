package console

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestNewSecurityTxt(t *testing.T) {
	if s, err := NewSecurityTxt(" ", "", "", ""); s != nil || err != nil {
		t.Fatalf("no contacts: got %v, %v", s, err)
	}
	for name, in := range map[string][4]string{
		"no expiry":      {"mailto:sec@example.eu", "", "", ""},
		"bare address":   {"sec@example.eu", "2999-01-01T00:00:00Z", "", ""},
		"http contact":   {"http://example.eu", "2999-01-01T00:00:00Z", "", ""},
		"http policy":    {"mailto:sec@example.eu", "2999-01-01T00:00:00Z", "http://example.eu/p", ""},
		"injected lines": {"mailto:sec@example.eu", "2999-01-01T00:00:00Z", "https://example.eu/p\nContact: x", ""},
	} {
		if _, err := NewSecurityTxt(in[0], in[1], in[2], in[3]); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestSecurityTxtRoute(t *testing.T) {
	get := func(st *SecurityTxt) *httptest.ResponseRecorder {
		s := &Server{SecurityTxt: st, Static: fstest.MapFS{"index.html": {Data: []byte("app")}}}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/.well-known/security.txt", nil))
		return w
	}
	st, err := NewSecurityTxt("mailto:sec@example.eu, https://example.eu/report", "2999-01-01T00:00:00Z",
		"https://example.eu/policy", "https://console.example.eu/.well-known/security.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := "Contact: mailto:sec@example.eu\nContact: https://example.eu/report\nExpires: 2999-01-01T00:00:00Z\n" +
		"Policy: https://example.eu/policy\nCanonical: https://console.example.eu/.well-known/security.txt\n"
	if w := get(st); w.Code != http.StatusOK || w.Body.String() != want {
		t.Fatalf("got %d %q", w.Code, w.Body.String())
	}
	if w := get(nil); w.Code != http.StatusNotFound {
		t.Errorf("not configured: got %d", w.Code)
	}
	old, err := NewSecurityTxt("mailto:sec@example.eu", "2000-01-01T00:00:00Z", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if w := get(old); w.Code != http.StatusNotFound {
		t.Errorf("expired: got %d", w.Code)
	}
}

package console

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
)

// SecurityTxt is where to report a vulnerability in this installation
// (RFC 9116), served at /.well-known/security.txt.
type SecurityTxt struct {
	body    string
	expires time.Time
}

// NewSecurityTxt checks the settings and builds the file. Without contacts
// there is no file (nil, nil). Contacts are separated by spaces or commas.
// An expiry in the past is accepted: the file is then not served, and the
// console still starts.
func NewSecurityTxt(contacts, expires, policy, canonical string) (*SecurityTxt, error) {
	list := strings.FieldsFunc(contacts, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
	if len(list) == 0 {
		return nil, nil
	}
	exp, err := time.Parse(time.RFC3339, expires)
	if err != nil {
		return nil, errors.New("security.txt: Expires is required, like 2027-12-31T00:00:00Z")
	}
	var b strings.Builder
	for _, c := range list {
		if err := uri(c, "mailto", "https", "tel"); err != nil {
			return nil, fmt.Errorf("security.txt: Contact: %w", err)
		}
		fmt.Fprintf(&b, "Contact: %s\n", c)
	}
	fmt.Fprintf(&b, "Expires: %s\n", exp.UTC().Format(time.RFC3339))
	for _, f := range []struct{ name, value string }{{"Policy", policy}, {"Canonical", canonical}} {
		if f.value == "" {
			continue
		}
		if err := uri(f.value, "https"); err != nil {
			return nil, fmt.Errorf("security.txt: %s: %w", f.name, err)
		}
		fmt.Fprintf(&b, "%s: %s\n", f.name, f.value)
	}
	return &SecurityTxt{body: b.String(), expires: exp}, nil
}

// uri accepts an absolute URI of one of the schemes, without whitespace or
// control characters (which would add lines to the file).
func uri(s string, schemes ...string) error {
	if strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return fmt.Errorf("%q contains whitespace or control characters", s)
	}
	u, err := url.Parse(s)
	if err == nil {
		for _, want := range schemes {
			if u.Scheme == want && (u.Opaque != "" || u.Host != "") {
				return nil
			}
		}
	}
	return fmt.Errorf("%q must be a %s URI", s, strings.Join(schemes, ", "))
}

// securityTxt serves the file; 404 when there is none or it has expired.
func (s *Server) securityTxt(w http.ResponseWriter, r *http.Request) {
	if s.SecurityTxt == nil || !time.Now().Before(s.SecurityTxt.expires) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(s.SecurityTxt.body))
}

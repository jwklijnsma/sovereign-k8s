package console

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

// Session is what the console keeps for a logged-in user, sealed in a
// cookie with AES-256-GCM. Nothing is stored server-side, so the console
// can run with several replicas and restart without logging people out.
type Session struct {
	Token   string    `json:"t"`           // bearer token sent to the API server
	Refresh string    `json:"r,omitempty"` // OIDC refresh token
	Expiry  time.Time `json:"e"`
	Method  string    `json:"m"` // "oidc" or "token"
}

const (
	sessionCookie = "sk8s_session"
	maxCookie     = 3800
)

// Sealer encrypts and decrypts cookies.
type Sealer struct{ aead cipher.AEAD }

// NewSealer takes a 32-byte key.
func NewSealer(key []byte) (*Sealer, error) {
	if len(key) != 32 {
		return nil, errors.New("session key must be 32 bytes")
	}
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	return &Sealer{aead: g}, nil
}

// Seal encrypts v.
func (s *Sealer) Seal(v any) (string, error) {
	plain, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(s.aead.Seal(nonce, nonce, plain, nil)), nil
}

// Open decrypts into v.
func (s *Sealer) Open(data string, v any) error {
	raw, err := base64.RawURLEncoding.DecodeString(data)
	if err != nil {
		return err
	}
	n := s.aead.NonceSize()
	if len(raw) < n {
		return errors.New("short cookie")
	}
	plain, err := s.aead.Open(nil, raw[:n], raw[n:], nil)
	if err != nil {
		return err
	}
	return json.Unmarshal(plain, v)
}

// setSealed writes v in one or more cookies (ID tokens with many groups can
// be larger than one 4 KB cookie).
func (s *Sealer) setSealed(w http.ResponseWriter, name string, v any, maxAge time.Duration, secure bool) error {
	val, err := s.Seal(v)
	if err != nil {
		return err
	}
	parts := 0
	for i := 0; len(val) > 0; i++ {
		n := min(len(val), maxCookie)
		http.SetCookie(w, &http.Cookie{
			Name: partName(name, i), Value: val[:n], Path: "/", HttpOnly: true, Secure: secure,
			SameSite: http.SameSiteLaxMode, MaxAge: int(maxAge.Seconds()),
		})
		val = val[n:]
		parts++
	}
	// Clear parts left over from a larger earlier value.
	for i := parts; i < parts+4; i++ {
		http.SetCookie(w, &http.Cookie{Name: partName(name, i), Path: "/", MaxAge: -1, HttpOnly: true, Secure: secure})
	}
	return nil
}

func (s *Sealer) readSealed(r *http.Request, name string, v any) error {
	var b strings.Builder
	for i := 0; i < 16; i++ {
		c, err := r.Cookie(partName(name, i))
		if err != nil {
			break
		}
		b.WriteString(c.Value)
	}
	if b.Len() == 0 {
		return http.ErrNoCookie
	}
	return s.Open(b.String(), v)
}

func clearSealed(w http.ResponseWriter, name string, secure bool) {
	for i := 0; i < 8; i++ {
		http.SetCookie(w, &http.Cookie{Name: partName(name, i), Path: "/", MaxAge: -1, HttpOnly: true, Secure: secure})
	}
}

func partName(name string, i int) string {
	if i == 0 {
		return name
	}
	return name + "_" + string(rune('0'+i))
}

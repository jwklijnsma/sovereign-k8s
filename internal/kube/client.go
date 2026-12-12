// Package kube is a small Kubernetes REST client built on the Go standard
// library only. sovereign-k8s keeps its own binaries free of third-party Go
// modules, so everything it needs from the API (get, list, create, patch,
// delete, evict) is a plain HTTPS call here.
package kube

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	saDir = "/var/run/secrets/kubernetes.io/serviceaccount"
)

// Client talks to one API server with one bearer token.
type Client struct {
	Base  string // https://host:port, no trailing slash
	Token string
	HTTP  *http.Client
}

// StatusError is a non-2xx answer from the API server.
type StatusError struct {
	Code    int
	Reason  string
	Message string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("kubernetes API: %d %s: %s", e.Code, e.Reason, e.Message)
}

// IsNotFound reports whether err is a 404 from the API server.
func IsNotFound(err error) bool {
	var se *StatusError
	return errors.As(err, &se) && se.Code == http.StatusNotFound
}

// IsConflict reports whether err is a 409 (already exists / stale write).
func IsConflict(err error) bool {
	var se *StatusError
	return errors.As(err, &se) && se.Code == http.StatusConflict
}

// InCluster builds a client from the pod's service account. KUBE_API_URL and
// KUBE_TOKEN override it (handy for running a controller from a laptop).
func InCluster() (*Client, error) {
	base := os.Getenv("KUBE_API_URL")
	token := os.Getenv("KUBE_TOKEN")
	if base == "" {
		host, port := os.Getenv("KUBERNETES_SERVICE_HOST"), os.Getenv("KUBERNETES_SERVICE_PORT")
		if host == "" {
			return nil, errors.New("not in a cluster: set KUBE_API_URL and KUBE_TOKEN")
		}
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		base = "https://" + host + ":" + port
	}
	if token == "" {
		b, err := os.ReadFile(saDir + "/token")
		if err != nil {
			return nil, fmt.Errorf("read service account token: %w", err)
		}
		token = strings.TrimSpace(string(b))
	}
	caFile := os.Getenv("KUBE_CA_FILE")
	if caFile == "" {
		caFile = saDir + "/ca.crt"
	}
	tr, err := Transport(caFile, os.Getenv("KUBE_INSECURE") == "true")
	if err != nil {
		return nil, err
	}
	return &Client{Base: strings.TrimRight(base, "/"), Token: token, HTTP: &http.Client{Transport: tr, Timeout: 60 * time.Second}}, nil
}

// Transport returns an HTTP transport that trusts caFile (when it exists).
func Transport(caFile string, insecure bool) (*http.Transport, error) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if insecure {
		cfg.InsecureSkipVerify = true //nolint:gosec // explicit opt-in for labs
	} else if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err == nil {
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(pem) {
				return nil, fmt.Errorf("no certificates in %s", caFile)
			}
			cfg.RootCAs = pool
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = cfg
	t.Proxy = nil // the cluster API is never reached through a proxy
	return t, nil
}

// WithToken returns a copy of c that authenticates with another token, for
// calls made on behalf of a user.
func (c *Client) WithToken(token string) *Client {
	cp := *c
	cp.Token = token
	return &cp
}

// Do sends one request. body (if not nil) is JSON-encoded unless it is a
// []byte; out (if not nil) receives the decoded answer.
func (c *Client) Do(ctx context.Context, method, path string, body, out any, contentType ...string) error {
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	default:
		buf, err := json.Marshal(b)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		ct := "application/json"
		if len(contentType) > 0 {
			ct = contentType[0]
		}
		req.Header.Set("Content-Type", ct)
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		se := &StatusError{Code: resp.StatusCode, Message: strings.TrimSpace(string(data))}
		var st struct {
			Reason  string `json:"reason"`
			Message string `json:"message"`
		}
		if json.Unmarshal(data, &st) == nil && st.Message != "" {
			se.Reason, se.Message = st.Reason, st.Message
		}
		return se
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

// Get fetches path into out.
func (c *Client) Get(ctx context.Context, path string, out any) error {
	return c.Do(ctx, http.MethodGet, path, nil, out)
}

// Create POSTs obj to path.
func (c *Client) Create(ctx context.Context, path string, obj, out any) error {
	return c.Do(ctx, http.MethodPost, path, obj, out)
}

// MergePatch applies a JSON merge patch.
func (c *Client) MergePatch(ctx context.Context, path string, patch, out any) error {
	return c.Do(ctx, http.MethodPatch, path, patch, out, "application/merge-patch+json")
}

// Delete removes the object at path; a 404 is not an error.
func (c *Client) Delete(ctx context.Context, path string) error {
	err := c.Do(ctx, http.MethodDelete, path, nil, nil)
	if IsNotFound(err) {
		return nil
	}
	return err
}

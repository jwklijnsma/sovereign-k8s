package pve

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
)

// Transport returns an HTTP transport for the Proxmox API that verifies the
// server certificate: against the system roots plus caFile (normally the
// Proxmox cluster CA, /etc/pve/pve-root-ca.pem, which signs every node's
// certificate). insecure skips verification and is meant for labs only;
// the installer refuses it unless proxmox.allow_insecure_tls is set.
func Transport(caFile string, insecure bool) (*http.Transport, error) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if insecure {
		cfg.InsecureSkipVerify = true //nolint:gosec // explicit, refused by the installer unless allowed
	} else {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if caFile != "" {
			pem, err := os.ReadFile(caFile)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
			if err == nil && !pool.AppendCertsFromPEM(pem) {
				return nil, fmt.Errorf("no certificates in %s", caFile)
			}
		}
		cfg.RootCAs = pool
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = cfg
	return t, nil
}

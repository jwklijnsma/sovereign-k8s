package pve

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The autoscaler must refuse a Proxmox API whose certificate it cannot
// verify, and accept it once it trusts the CA that signed it.
func TestTransportVerifiesTheProxmoxCertificate(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()
	call := func(tr *http.Transport) error {
		c := &Client{Base: srv.URL, TokenID: "u@pve!t", Secret: "s", HTTP: &http.Client{Transport: tr, Timeout: 5 * time.Second}}
		_, err := c.VMs(context.Background())
		return err
	}

	tr, err := Transport("", false)
	if err != nil {
		t.Fatal(err)
	}
	if call(tr) == nil {
		t.Fatal("an untrusted certificate was accepted")
	}

	ca := filepath.Join(t.TempDir(), "pve-root-ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	tr, err = Transport(ca, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := call(tr); err != nil {
		t.Fatalf("trusted CA refused: %v", err)
	}

	bad := filepath.Join(t.TempDir(), "bad.pem")
	_ = os.WriteFile(bad, []byte("not a certificate"), 0o600)
	if _, err := Transport(bad, false); err == nil {
		t.Fatal("a CA file without certificates was accepted")
	}
}

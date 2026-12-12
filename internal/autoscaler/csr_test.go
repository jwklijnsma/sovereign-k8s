package autoscaler

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"net"
	"testing"

	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
)

func makeCSR(t *testing.T, cn string, dns []string, ips []string) string {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.CertificateRequest{Subject: pkix.Name{CommonName: cn, Organization: []string{"system:nodes"}}, DNSNames: dns}
	for _, ip := range ips {
		tpl.IPAddresses = append(tpl.IPAddresses, net.ParseIP(ip))
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, tpl, key)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
}

func TestServingCSRChecks(t *testing.T) {
	n := kube.Node{Metadata: kube.ObjectMeta{Name: "w1"}}
	n.Status.Addresses = append(n.Status.Addresses, struct {
		Type    string `json:"type"`
		Address string `json:"address"`
	}{"InternalIP", "192.168.1.31"})
	nodes := map[string]*kube.Node{"w1": &n}
	mk := func(user, cn string, dns, ips []string) *csr {
		r := &csr{}
		r.Spec.Username, r.Spec.Groups = user, []string{"system:nodes", "system:authenticated"}
		r.Spec.SignerName = "kubernetes.io/kubelet-serving"
		r.Spec.Usages = []string{"digital signature", "server auth"}
		r.Spec.Request = makeCSR(t, cn, dns, ips)
		return r
	}
	if err := checkServingCSR(mk("system:node:w1", "system:node:w1", []string{"w1"}, []string{"192.168.1.31"}), nodes); err != nil {
		t.Fatalf("valid CSR refused: %v", err)
	}
	bad := map[string]*csr{
		"foreign IP":   mk("system:node:w1", "system:node:w1", []string{"w1"}, []string{"10.9.9.9"}),
		"foreign DNS":  mk("system:node:w1", "system:node:w1", []string{"api.example.eu"}, nil),
		"unknown node": mk("system:node:w2", "system:node:w2", []string{"w2"}, nil),
		"CN mismatch":  mk("system:node:w1", "system:node:w9", []string{"w1"}, nil),
		"not a node":   mk("alice", "alice", nil, nil),
	}
	for name, r := range bad {
		if checkServingCSR(r, nodes) == nil {
			t.Errorf("%s: approved", name)
		}
	}
}

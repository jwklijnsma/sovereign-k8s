package autoscaler

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"strings"

	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
)

// Kubelets ask for serving certificates (serverTLSBootstrap) so that
// metrics-server and `kubectl logs` can verify them against the cluster CA.
// Kubernetes never approves those requests by itself. The controller
// approves one only when it is from system:node:<name>, that node exists,
// and every DNS name and IP in it belongs to that node.

type csr struct {
	Metadata kube.ObjectMeta `json:"metadata"`
	Spec     struct {
		Request    string   `json:"request"`
		SignerName string   `json:"signerName"`
		Username   string   `json:"username"`
		Groups     []string `json:"groups"`
		Usages     []string `json:"usages"`
	} `json:"spec"`
	Status struct {
		Conditions []struct {
			Type string `json:"type"`
		} `json:"conditions"`
	} `json:"status"`
}

// ApproveKubeletServingCSRs approves valid pending kubelet-serving CSRs.
func (c *Controller) ApproveKubeletServingCSRs(ctx context.Context, nodes []kube.Node) error {
	var list struct {
		Items []csr `json:"items"`
	}
	if err := c.Kube.Get(ctx, "/apis/certificates.k8s.io/v1/certificatesigningrequests?fieldSelector=spec.signerName%3Dkubernetes.io%2Fkubelet-serving", &list); err != nil {
		return err
	}
	byName := map[string]*kube.Node{}
	for i := range nodes {
		byName[nodes[i].Metadata.Name] = &nodes[i]
	}
	for _, r := range list.Items {
		if len(r.Status.Conditions) > 0 || r.Spec.SignerName != "kubernetes.io/kubelet-serving" {
			continue
		}
		if err := checkServingCSR(&r, byName); err != nil {
			c.Log.Debug("not approving CSR", "csr", r.Metadata.Name, "reason", err)
			continue
		}
		if c.DryRun {
			c.Log.Info("dry run: would approve kubelet serving CSR", "csr", r.Metadata.Name)
			continue
		}
		r2 := map[string]any{
			"apiVersion": "certificates.k8s.io/v1", "kind": "CertificateSigningRequest",
			"metadata": map[string]any{"name": r.Metadata.Name, "resourceVersion": r.Metadata.ResourceVersion},
			"spec":     r.Spec,
			"status": map[string]any{"conditions": []map[string]string{{
				"type": "Approved", "status": "True", "reason": "SK8SAutoApproved",
				"message": "kubelet serving certificate for a known node, approved by sk8s-autoscaler",
			}}},
		}
		if err := c.Kube.Do(ctx, "PUT", "/apis/certificates.k8s.io/v1/certificatesigningrequests/"+r.Metadata.Name+"/approval", r2, nil); err != nil {
			c.Log.Warn("approve CSR", "csr", r.Metadata.Name, "err", err)
			continue
		}
		c.Log.Info("approved kubelet serving CSR", "csr", r.Metadata.Name, "user", r.Spec.Username)
	}
	return nil
}

func checkServingCSR(r *csr, nodes map[string]*kube.Node) error {
	name, ok := strings.CutPrefix(r.Spec.Username, "system:node:")
	if !ok {
		return fmt.Errorf("requester %q is not a node", r.Spec.Username)
	}
	inGroup := false
	for _, g := range r.Spec.Groups {
		if g == "system:nodes" {
			inGroup = true
		}
	}
	if !inGroup {
		return fmt.Errorf("requester is not in system:nodes")
	}
	n := nodes[name]
	if n == nil {
		return fmt.Errorf("node %s does not exist", name)
	}
	for _, u := range r.Spec.Usages {
		if u != "digital signature" && u != "key encipherment" && u != "server auth" {
			return fmt.Errorf("usage %q not allowed", u)
		}
	}
	raw, err := base64.StdEncoding.DecodeString(r.Spec.Request)
	if err != nil {
		raw = []byte(r.Spec.Request)
	}
	blk, _ := pem.Decode(raw)
	if blk == nil {
		return fmt.Errorf("no PEM request")
	}
	req, err := x509.ParseCertificateRequest(blk.Bytes)
	if err != nil {
		return err
	}
	if err := req.CheckSignature(); err != nil {
		return err
	}
	if req.Subject.CommonName != r.Spec.Username {
		return fmt.Errorf("CN %q differs from requester", req.Subject.CommonName)
	}
	addrs := map[string]bool{}
	for _, a := range n.Status.Addresses {
		addrs[a.Address] = true
	}
	for _, d := range req.DNSNames {
		if d != name && !addrs[d] {
			return fmt.Errorf("DNS name %q is not the node's", d)
		}
	}
	for _, ip := range req.IPAddresses {
		if !addrs[ip.String()] {
			return fmt.Errorf("IP %s is not the node's", ip)
		}
	}
	if len(req.EmailAddresses) > 0 || len(req.URIs) > 0 {
		return fmt.Errorf("email or URI SANs not allowed")
	}
	return nil
}

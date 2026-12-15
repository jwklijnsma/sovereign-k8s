package autoscaler

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
	"github.com/jwklijnsma/sovereign-k8s/internal/pve"
)

// mergePatch applies an RFC 7386 JSON merge patch.
func mergePatch(dst, patch map[string]any) map[string]any {
	if dst == nil {
		dst = map[string]any{}
	}
	for k, v := range patch {
		if v == nil {
			delete(dst, k)
			continue
		}
		if pm, ok := v.(map[string]any); ok {
			dm, _ := dst[k].(map[string]any)
			dst[k] = mergePatch(dm, pm)
			continue
		}
		dst[k] = v
	}
	return dst
}

// fakeAPI is an in-memory Kubernetes API with the endpoints the controller uses.
type fakeAPI struct {
	mu    sync.Mutex
	pools map[string]map[string]any
	reps  map[string]map[string]any
	// noStatus: status patches of NodeReplacements are accepted but lost.
	noStatus bool
	nodes    map[string]map[string]any
	pods     map[string]map[string]any // ns/name
	secrets  map[string]bool
	caPEM    string
}

func newFakeAPI() *fakeAPI {
	return &fakeAPI{reps: map[string]map[string]any{}, pools: map[string]map[string]any{}, nodes: map[string]map[string]any{},
		pods: map[string]map[string]any{}, secrets: map[string]bool{}, caPEM: testCA()}
}

func testCA() string {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "kubernetes"},
		NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func toMap(v any) map[string]any {
	b, _ := json.Marshal(v)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

func (f *fakeAPI) addNode(name string, ready bool, pool string, cpu, mem string) {
	status := "False"
	if ready {
		status = "True"
	}
	n := map[string]any{
		"metadata": map[string]any{"name": name, "labels": map[string]any{}},
		"spec":     map[string]any{},
		"status": map[string]any{
			"allocatable": map[string]any{"cpu": cpu, "memory": mem},
			"conditions":  []any{map[string]any{"type": "Ready", "status": status}},
		},
	}
	if pool != "" {
		n["metadata"].(map[string]any)["labels"].(map[string]any)[PoolLabel] = pool
	}
	f.mu.Lock()
	f.nodes[name] = n
	f.mu.Unlock()
}

func (f *fakeAPI) addPod(ns, name, node, phase, cpu string, unschedulable bool) {
	p := map[string]any{
		"metadata": map[string]any{"name": name, "namespace": ns,
			"ownerReferences": []any{map[string]any{"kind": "ReplicaSet", "name": "rs"}}},
		"spec": map[string]any{"nodeName": node, "containers": []any{
			map[string]any{"name": "c", "image": "x", "resources": map[string]any{"requests": map[string]any{"cpu": cpu, "memory": "128Mi"}}}}},
		"status": map[string]any{"phase": phase},
	}
	if unschedulable {
		p["status"].(map[string]any)["conditions"] = []any{map[string]any{"type": "PodScheduled", "status": "False", "reason": "Unschedulable"}}
	}
	f.mu.Lock()
	f.pods[ns+"/"+name] = p
	f.mu.Unlock()
}

func (f *fakeAPI) pool(name string) NodePool {
	f.mu.Lock()
	defer f.mu.Unlock()
	var p NodePool
	b, _ := json.Marshal(f.pools[name])
	_ = json.Unmarshal(b, &p)
	return p
}

func (f *fakeAPI) node(name string) (kube.Node, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	raw, ok := f.nodes[name]
	var n kube.Node
	b, _ := json.Marshal(raw)
	_ = json.Unmarshal(b, &n)
	return n, ok
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	var patch map[string]any
	_ = json.Unmarshal(body, &patch)
	p := r.URL.Path
	notFound := func() {
		w.WriteHeader(404)
		writeJSON(w, map[string]string{"reason": "NotFound", "message": "not found"})
	}
	switch {
	case p == poolsPath && r.Method == "GET":
		items := []any{}
		for _, v := range f.pools {
			items = append(items, v)
		}
		writeJSON(w, map[string]any{"items": items})
	case strings.HasPrefix(p, poolsPath+"/") && r.Method == "PATCH":
		name := strings.TrimSuffix(strings.TrimPrefix(p, poolsPath+"/"), "/status")
		if f.pools[name] == nil {
			notFound()
			return
		}
		f.pools[name] = mergePatch(f.pools[name], patch)
		writeJSON(w, f.pools[name])
	case strings.HasPrefix(p, poolsPath+"/") && r.Method == "GET":
		name := strings.TrimPrefix(p, poolsPath+"/")
		if f.pools[name] == nil {
			notFound()
			return
		}
		writeJSON(w, f.pools[name])
	case p == replacementsPath && r.Method == "GET":
		if f.reps == nil {
			notFound()
			return
		}
		items := []any{}
		for _, v := range f.reps {
			items = append(items, v)
		}
		writeJSON(w, map[string]any{"items": items})
	case strings.HasPrefix(p, replacementsPath+"/"):
		name := strings.TrimSuffix(strings.TrimPrefix(p, replacementsPath+"/"), "/status")
		if f.reps[name] == nil {
			notFound()
			return
		}
		if r.Method == "PATCH" && !f.noStatus {
			f.reps[name] = mergePatch(f.reps[name], patch)
		}
		writeJSON(w, f.reps[name])
	case p == "/api/v1/nodes" && r.Method == "GET":
		items := []any{}
		for _, v := range f.nodes {
			items = append(items, v)
		}
		writeJSON(w, map[string]any{"items": items})
	case strings.HasPrefix(p, "/api/v1/nodes/"):
		name := strings.TrimPrefix(p, "/api/v1/nodes/")
		n, ok := f.nodes[name]
		if !ok {
			notFound()
			return
		}
		switch r.Method {
		case "GET":
			writeJSON(w, n)
		case "PATCH":
			f.nodes[name] = mergePatch(n, patch)
			writeJSON(w, f.nodes[name])
		case "DELETE":
			delete(f.nodes, name)
			writeJSON(w, map[string]any{})
		}
	case p == "/api/v1/pods" && r.Method == "GET":
		sel, _ := url.QueryUnescape(r.URL.Query().Get("fieldSelector"))
		items := []any{}
		for _, v := range f.pods {
			pod := toPod(v)
			switch {
			case sel == "status.phase=Pending" && pod.Status.Phase != "Pending":
				continue
			case strings.HasPrefix(sel, "spec.nodeName=") && pod.Spec.NodeName != strings.TrimPrefix(sel, "spec.nodeName="):
				continue
			}
			items = append(items, v)
		}
		writeJSON(w, map[string]any{"items": items})
	case strings.HasSuffix(p, "/eviction") && r.Method == "POST":
		parts := strings.Split(p, "/") // /api/v1/namespaces/ns/pods/name/eviction
		delete(f.pods, parts[4]+"/"+parts[6])
		writeJSON(w, map[string]any{})
	case p == "/api/v1/namespaces/kube-system/secrets" && r.Method == "POST":
		md := patch["metadata"].(map[string]any)
		f.secrets[md["name"].(string)] = true
		writeJSON(w, patch)
	case strings.HasPrefix(p, "/api/v1/namespaces/kube-system/secrets/") && r.Method == "DELETE":
		delete(f.secrets, strings.TrimPrefix(p, "/api/v1/namespaces/kube-system/secrets/"))
		writeJSON(w, map[string]any{})
	case p == "/api/v1/namespaces/kube-system/configmaps/kube-root-ca.crt":
		writeJSON(w, map[string]any{"data": map[string]any{"ca.crt": f.caPEM}})
	case p == "/api/v1/namespaces/kube-public/configmaps/cluster-info":
		writeJSON(w, map[string]any{"data": map[string]any{"kubeconfig": "clusters:\n- cluster:\n    server: https://192.168.1.50:6443\n"}})
	default:
		notFound()
	}
}

func toPod(v map[string]any) kube.Pod {
	var p kube.Pod
	b, _ := json.Marshal(v)
	_ = json.Unmarshal(b, &p)
	return p
}

// fakeCloud is an in-memory Proxmox. Exec of the join command "joins" the
// VM by adding a Ready node to the fake API.
type fakeCloud struct {
	mu      sync.Mutex
	next    int
	vms     map[int]*pve.VM
	cfg     map[int]map[string]string
	api     *fakeAPI
	execs   [][]string
	joinErr bool
	// What happened, in order (for the NodeReplacement tests).
	clones    []pve.CloneSpec
	resizes   []string
	destroyed []int
}

func newFakeCloud(api *fakeAPI) *fakeCloud {
	return &fakeCloud{next: 9001, vms: map[int]*pve.VM{}, cfg: map[int]map[string]string{}, api: api}
}

func (c *fakeCloud) VMsWithTag(_ context.Context, tag string) ([]pve.VM, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []pve.VM
	for _, v := range c.vms {
		if v.HasTag(tag) {
			out = append(out, *v)
		}
	}
	return out, nil
}
func (c *fakeCloud) NextID(_ context.Context, first, last int) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if first > 0 {
		for id := first; id <= last; id++ {
			if c.vms[id] == nil {
				return id, nil
			}
		}
		return 0, fmt.Errorf("no free VMID in %d-%d", first, last)
	}
	c.next++
	return c.next, nil
}
func (c *fakeCloud) Clone(_ context.Context, s pve.CloneSpec) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	node := s.TargetNode
	if node == "" {
		node = s.SourceNode
	}
	c.vms[s.NewID] = &pve.VM{VMID: s.NewID, Node: node, Name: s.Name, Status: "stopped"}
	c.clones = append(c.clones, s)
	c.cfg[s.NewID] = map[string]string{}
	return nil
}
func (c *fakeCloud) Config(_ context.Context, _ string, id int) (map[string]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg[id], nil
}
func (c *fakeCloud) SetConfig(_ context.Context, _ string, id int, cfg map[string]string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, v := range cfg {
		c.cfg[id][k] = v
	}
	if t, ok := cfg["tags"]; ok {
		c.vms[id].Tags = t
	}
	return nil
}
func (c *fakeCloud) ResizeDisk(_ context.Context, _ string, id int, disk, size string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.resizes = append(c.resizes, fmt.Sprintf("%d %s %s", id, disk, size))
	return nil
}
func (c *fakeCloud) Start(_ context.Context, _ string, id int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.vms[id].Status = "running"
	return nil
}
func (c *fakeCloud) Destroy(_ context.Context, _ string, id int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.vms, id)
	c.destroyed = append(c.destroyed, id)
	return nil
}
func (c *fakeCloud) AgentReady(context.Context, string, int) bool { return true }
func (c *fakeCloud) Exec(_ context.Context, _ string, id int, argv []string) (pve.ExecResult, error) {
	c.mu.Lock()
	c.execs = append(c.execs, argv)
	name := c.vms[id].Name
	fail := c.joinErr
	c.mu.Unlock()
	if fail {
		return pve.ExecResult{ExitCode: 1, Stderr: "join failed"}, nil
	}
	c.api.addNode(name, true, "", "3800m", "7Gi")
	return pve.ExecResult{}, nil
}
func (c *fakeCloud) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.vms)
}

func setup() (*fakeAPI, *fakeCloud, *Controller, func()) {
	api := newFakeAPI()
	srv := httptest.NewServer(api)
	cloud := newFakeCloud(api)
	ctl := &Controller{
		Kube:  &kube.Client{Base: srv.URL, HTTP: srv.Client()},
		Cloud: cloud, JoinTimeout: 2 * time.Second, BootTimeout: time.Second, DrainTimeout: time.Second,
	}
	return api, cloud, ctl, srv.Close
}

func testPool(name string, replicas int, as *Autoscaling) map[string]any {
	return toMap(NodePool{
		APIVersion: Group + "/" + Version, Kind: "NodePool",
		Metadata: kube.ObjectMeta{Name: name},
		Spec: NodePoolSpec{Replicas: replicas, Autoscaling: as, Template: VMTemplate{
			TemplateVMID: 9000, TemplateNode: "pve1", Cores: 4, MemoryMiB: 8192,
			Network: Network{CIDR: "192.168.1.0/24", Gateway: "192.168.1.1", RangeStart: "192.168.1.100", RangeEnd: "192.168.1.120"},
		}},
	})
}

func waitUntil(cond func() bool) error {
	for i := 0; i < 300; i++ {
		if cond() {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return fmt.Errorf("condition not met")
}

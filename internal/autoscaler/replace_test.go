package autoscaler

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jwklijnsma/sovereign-k8s/internal/pve"
)

// A small cluster: one control-plane node and two fixed workers, as the
// installer makes them (tags, static address, 40G disk).
func replaceSetup(t *testing.T) (*fakeAPI, *fakeCloud, *Controller, *testClock) {
	t.Helper()
	api, cloud, ctl, done := setup()
	t.Cleanup(done)
	clock := newTestClock()
	ctl.now = clock.now
	ctl.drainPoll = 10 * time.Millisecond
	ctl.FixedTemplate = FixedTemplate{Node: "pve1", VMID: 9000, Storage: "local-lvm", Pool: "sk8s-lab"}
	api.addNode("lab-cp-1", true, "", "4", "8Gi")
	api.nodes["lab-cp-1"]["metadata"].(map[string]any)["labels"].(map[string]any)[controlPlaneKey] = ""
	addFixed(cloud, 101, "lab-cp-1", "pve1", "sk8s;sk8s-lab;sk8s-control-plane", "192.168.1.61")
	for i, n := range []string{"lab-worker-1", "lab-worker-2"} {
		api.addNode(n, true, "", "4", "8Gi")
		addFixed(cloud, 201+i, n, "pve2", "sk8s;sk8s-lab;sk8s-worker", "192.168.1.7"+string(rune('1'+i)))
	}
	return api, cloud, ctl, clock
}

func addFixed(c *fakeCloud, id int, name, node, tags, ip string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.vms[id] = &pve.VM{VMID: id, Type: "qemu", Node: node, Name: name, Status: "running", Tags: tags}
	c.cfg[id] = map[string]string{
		"cores": "4", "memory": "8192", "onboot": "1", "tags": tags,
		"ipconfig0": "ip=" + ip + "/24,gw=192.168.1.1", "nameserver": "192.168.1.1", "searchdomain": "example.eu",
		"description": "sovereign-k8s lab worker",
		"scsi0":       "local-lvm:vm-" + name + "-disk-0,iothread=1,size=40G",
		"net0":        "virtio=BC:24:11:00:00:01,bridge=vmbr0",
	}
}

func (f *fakeAPI) addReplacement(name, node string, created time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reps[name] = map[string]any{
		"metadata": map[string]any{"name": name, "creationTimestamp": created.UTC().Format(time.RFC3339)},
		"spec":     map[string]any{"nodeName": node},
	}
}

func (f *fakeAPI) replacement(name string) NodeReplacement {
	f.mu.Lock()
	defer f.mu.Unlock()
	var r NodeReplacement
	b, _ := json.Marshal(f.reps[name])
	_ = json.Unmarshal(b, &r)
	return r
}

func (c *fakeCloud) snapshot() (clones []pve.CloneSpec, destroyed []int, resizes []string, execs [][]string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]pve.CloneSpec{}, c.clones...), append([]int{}, c.destroyed...), append([]string{}, c.resizes...), append([][]string{}, c.execs...)
}

// run reconciles until the replacement reaches phase.
func runUntil(t *testing.T, api *fakeAPI, ctl *Controller, name, phase string) NodeReplacement {
	t.Helper()
	err := waitUntil(func() bool {
		_ = ctl.RunOnce(context.Background())
		return api.replacement(name).Status.Phase == phase
	})
	r := api.replacement(name)
	if err != nil {
		t.Fatalf("%s: phase %q (%s), want %s", name, r.Status.Phase, r.Status.Message, phase)
	}
	return r
}

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func TestReplaceFixedWorker(t *testing.T) {
	api, cloud, ctl, _ := replaceSetup(t)
	api.addPod("shop", "web-1", "lab-worker-1", "Running", "100m", false)
	api.addReplacement("r1", "lab-worker-1", t0)
	r := runUntil(t, api, ctl, "r1", ReplaceDone)

	clones, destroyed, resizes, execs := cloud.snapshot()
	if len(destroyed) != 1 || destroyed[0] != 201 {
		t.Fatalf("destroyed %v, want only VM 201", destroyed)
	}
	if len(clones) != 1 {
		t.Fatalf("%d clones, want 1", len(clones))
	}
	want := pve.CloneSpec{SourceNode: "pve1", TemplateID: 9000, NewID: 201, Name: "lab-worker-1", TargetNode: "pve2", Storage: "local-lvm", Pool: "sk8s-lab", Full: true}
	if clones[0] != want {
		t.Errorf("clone %+v, want %+v", clones[0], want)
	}
	cfg, _ := cloud.Config(context.Background(), "pve2", 201)
	for k, v := range map[string]string{
		"cores": "4", "memory": "8192", "ipconfig0": "ip=192.168.1.71/24,gw=192.168.1.1", "nameserver": "192.168.1.1",
		"searchdomain": "example.eu", "tags": "sk8s;sk8s-lab;sk8s-worker", "agent": "1", "onboot": "1",
	} {
		if cfg[k] != v {
			t.Errorf("new VM %s = %q, want %q", k, cfg[k], v)
		}
	}
	if _, ok := cfg["net0"]; ok {
		t.Error("net0 (the old MAC address) must not be carried over")
	}
	if len(resizes) != 1 || resizes[0] != "201 scsi0 40G" {
		t.Errorf("resizes %v, want the old disk size", resizes)
	}
	if len(execs) != 1 {
		t.Fatalf("%d joins, want 1", len(execs))
	}
	join := strings.Join(execs[0], " ")
	if !strings.Contains(join, "--node-name lab-worker-1") || strings.Contains(join, "--labels") {
		t.Errorf("join command: %s", join)
	}
	n, ok := api.node("lab-worker-1")
	if !ok || !n.Ready() {
		t.Fatal("the new node is not there")
	}
	if _, ok := n.Metadata.Labels["node-role.kubernetes.io/worker"]; !ok {
		t.Error("the new node has no worker role label")
	}
	if n.Spec.Unschedulable {
		t.Error("the new node is cordoned")
	}
	api.mu.Lock()
	_, podLeft := api.pods["shop/web-1"]
	tokens := len(api.secrets)
	api.mu.Unlock()
	if podLeft {
		t.Error("the pod was not moved off the node")
	}
	if tokens != 0 {
		t.Error("the join token was left behind")
	}
	if !r.Status.Destroyed || r.Status.Machine == nil || r.Status.Machine.VMID != 201 || r.Status.FinishedAt == nil {
		t.Errorf("status %+v", r.Status)
	}
	// Done is final: another pass changes nothing.
	_ = ctl.RunOnce(context.Background())
	time.Sleep(30 * time.Millisecond)
	if c, d, _, _ := cloud.snapshot(); len(c) != 1 || len(d) != 1 {
		t.Error("a finished replacement ran again")
	}
}

func TestReplaceRefusals(t *testing.T) {
	cases := []struct {
		name, node, want string
		prep             func(*fakeAPI, *fakeCloud, *Controller)
	}{
		{"unknown", "nope", "no Proxmox VM", nil},
		{"bad name", "Lab_Worker", "not a node name", nil},
		{"registry", "lab-registry", "not a worker", func(_ *fakeAPI, c *fakeCloud, _ *Controller) {
			addFixed(c, 150, "lab-registry", "pve1", "sk8s;sk8s-lab;sk8s-registry", "192.168.1.60")
		}},
		{"no template", "lab-worker-1", "SK8S_TEMPLATE_VMID", func(_ *fakeAPI, _ *fakeCloud, ctl *Controller) { ctl.FixedTemplate = FixedTemplate{} }},
		{"dhcp", "lab-worker-1", "static address", func(_ *fakeAPI, c *fakeCloud, _ *Controller) { c.cfg[201]["ipconfig0"] = "ip=dhcp" }},
		{"same name twice", "lab-worker-1", "more than one", func(_ *fakeAPI, c *fakeCloud, _ *Controller) {
			addFixed(c, 777, "lab-worker-1", "pve1", "sk8s;sk8s-other;sk8s-worker", "192.168.1.99")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api, cloud, ctl, _ := replaceSetup(t)
			if tc.prep != nil {
				tc.prep(api, cloud, ctl)
			}
			before := cloud.count()
			api.addReplacement("r1", tc.node, t0)
			r := runUntil(t, api, ctl, "r1", ReplaceRefused)
			if !strings.Contains(r.Status.Message, tc.want) {
				t.Errorf("message %q, want it to mention %q", r.Status.Message, tc.want)
			}
			if _, d, _, _ := cloud.snapshot(); len(d) != 0 || cloud.count() != before {
				t.Errorf("a refused replacement destroyed something: %v", d)
			}
			for _, n := range []string{"lab-cp-1", "lab-worker-1", "lab-worker-2"} {
				if node, ok := api.node(n); !ok || node.Spec.Unschedulable {
					t.Errorf("%s was touched", n)
				}
			}
		})
	}
}

// Control-plane and LXC nodes go to the agent on the installer host. The
// autoscaler touches nothing, and nothing behind them in the queue starts
// until the installer host is done.
func TestReplaceHandsControlPlaneToTheInstaller(t *testing.T) {
	for _, tc := range []struct{ name, node string }{{"control plane", "lab-cp-1"}, {"lxc", "lab-worker-1"}} {
		t.Run(tc.name, func(t *testing.T) {
			api, cloud, ctl, clock := replaceSetup(t)
			if tc.name == "lxc" {
				cloud.vms[201].Type = "lxc"
			}
			api.addReplacement("r1", tc.node, t0)
			api.addReplacement("r2", "lab-worker-2", t0.Add(time.Minute))
			var r NodeReplacement
			if err := waitUntil(func() bool {
				_ = ctl.RunOnce(context.Background())
				r = api.replacement("r1")
				return r.Status.Executor == ExecutorInstaller
			}); err != nil {
				t.Fatalf("not handed over: %+v", r.Status)
			}
			if r.Status.Phase != ReplacePending || !strings.Contains(r.Status.Message, "installer host") {
				t.Errorf("status %+v", r.Status)
			}
			clock.add(time.Hour)
			for i := 0; i < 5; i++ {
				_ = ctl.RunOnce(context.Background())
				time.Sleep(20 * time.Millisecond)
			}
			if _, d, _, _ := cloud.snapshot(); len(d) != 0 {
				t.Fatalf("the autoscaler destroyed %v", d)
			}
			if n, ok := api.node(tc.node); !ok || n.Spec.Unschedulable {
				t.Error("the autoscaler touched the node")
			}
			if r2 := api.replacement("r2"); r2.Status.Phase != "" {
				t.Fatalf("the next replacement started (%s) before the installer host was done", r2.Status.Phase)
			}
			// The installer host fails: still its turn, also after the retry time.
			api.mu.Lock()
			api.reps["r1"]["status"] = toMap(ReplacementStatus{Phase: ReplaceFailed, Executor: ExecutorInstaller, Message: "x"})
			api.mu.Unlock()
			clock.add(time.Hour)
			for i := 0; i < 5; i++ {
				_ = ctl.RunOnce(context.Background())
				time.Sleep(20 * time.Millisecond)
			}
			if r := api.replacement("r1"); r.Status.Phase != ReplaceFailed || api.replacement("r2").Status.Phase != "" {
				t.Fatalf("a replacement that failed on the installer host was touched: %+v", r.Status)
			}
			// The installer host is done: the queue moves on.
			api.mu.Lock()
			api.reps["r1"]["status"] = toMap(ReplacementStatus{Phase: ReplaceDone, Executor: ExecutorInstaller})
			api.mu.Unlock()
			if tc.name == "lxc" {
				return // the next one needs a VM template for lab-worker-2; covered above
			}
			runUntil(t, api, ctl, "r2", ReplaceDone)
		})
	}
}

func TestReplaceWaitsForAnotherWorker(t *testing.T) {
	api, cloud, ctl, _ := replaceSetup(t)
	api.addNode("lab-worker-2", false, "", "4", "8Gi") // the only other worker is down
	api.addReplacement("r1", "lab-worker-1", t0)
	r := runUntil(t, api, ctl, "r1", ReplacePending)
	if !strings.Contains(r.Status.Message, "no other worker") {
		t.Errorf("message %q", r.Status.Message)
	}
	if _, d, _, _ := cloud.snapshot(); len(d) != 0 {
		t.Fatal("destroyed the last working worker")
	}
	api.addNode("lab-worker-2", true, "", "4", "8Gi") // back: the replacement goes ahead
	runUntil(t, api, ctl, "r1", ReplaceDone)
}

// When the plan cannot be put on record, nothing may be taken away: after
// the VM is gone the status is the only place that says how to make it again.
func TestReplaceNothingDestroyedWithoutSavedPlan(t *testing.T) {
	api, cloud, ctl, _ := replaceSetup(t)
	api.noStatus = true
	api.addReplacement("r1", "lab-worker-1", t0)
	for i := 0; i < 5; i++ {
		_ = ctl.RunOnce(context.Background())
		time.Sleep(20 * time.Millisecond)
	}
	if _, d, _, _ := cloud.snapshot(); len(d) != 0 {
		t.Fatalf("destroyed %v without a saved plan", d)
	}
	if n, ok := api.node("lab-worker-1"); !ok || n.Spec.Unschedulable {
		t.Error("the node was cordoned or deleted without a saved plan")
	}
}

func TestReplaceRetriesAfterFailedJoin(t *testing.T) {
	api, cloud, ctl, clock := replaceSetup(t)
	ctl.ReplaceRetry = 5 * time.Minute
	cloud.mu.Lock()
	cloud.joinErr = true
	cloud.mu.Unlock()
	api.addReplacement("r1", "lab-worker-1", t0)
	api.addReplacement("r2", "lab-worker-2", t0.Add(time.Minute))
	r := runUntil(t, api, ctl, "r1", ReplaceFailed)
	if !strings.Contains(r.Status.Message, "kubeadm join") || !r.Status.Destroyed {
		t.Fatalf("status %+v", r.Status)
	}
	// Not again before the retry time, and the next node does not start.
	for i := 0; i < 5; i++ {
		_ = ctl.RunOnce(context.Background())
		time.Sleep(20 * time.Millisecond)
	}
	if c, _, _, _ := cloud.snapshot(); len(c) != 1 {
		t.Fatalf("%d clones before the retry time, want 1", len(c))
	}
	if r2 := api.replacement("r2"); r2.Status.Phase != "" {
		t.Fatalf("the second replacement started (%s) while the first one failed", r2.Status.Phase)
	}
	if n, ok := api.node("lab-worker-2"); !ok || n.Spec.Unschedulable {
		t.Fatal("the second worker was touched while the first one is away")
	}

	cloud.mu.Lock()
	cloud.joinErr = false
	cloud.mu.Unlock()
	clock.add(6 * time.Minute)
	runUntil(t, api, ctl, "r1", ReplaceDone)
	clones, destroyed, _, _ := cloud.snapshot()
	// old VM, then the VM of the failed try; cloned twice, always as 201.
	// The second replacement may already have started by now, so only the
	// first two entries are about this one.
	if len(clones) < 2 || len(destroyed) < 2 || destroyed[0] != 201 || destroyed[1] != 201 || clones[0].NewID != 201 || clones[1].NewID != 201 {
		t.Fatalf("clones %+v destroyed %v", clones, destroyed)
	}
	if cfg, _ := cloud.Config(context.Background(), "pve2", 201); cfg["ipconfig0"] != "ip=192.168.1.71/24,gw=192.168.1.1" {
		t.Errorf("the retry lost the address: %q", cfg["ipconfig0"])
	}
	// Now the second one runs.
	runUntil(t, api, ctl, "r2", ReplaceDone)
	if _, d, _, _ := cloud.snapshot(); len(d) != 3 || d[2] != 202 {
		t.Errorf("destroyed %v", d)
	}
}

func TestReplaceVMIDTakenBySomethingElse(t *testing.T) {
	api, cloud, ctl, _ := replaceSetup(t)
	api.addReplacement("r1", "lab-worker-1", t0)
	api.mu.Lock()
	api.reps["r1"]["status"] = toMap(ReplacementStatus{Phase: ReplaceFailed, Destroyed: true,
		Machine: &SavedMachine{VMID: 202, PVENode: "pve2", Config: map[string]string{"ipconfig0": "ip=192.168.1.71/24,gw=192.168.1.1"}}})
	api.mu.Unlock()
	r := runUntil(t, api, ctl, "r1", ReplaceRefused) // 202 is lab-worker-2
	if !strings.Contains(r.Status.Message, "lab-worker-2") {
		t.Errorf("message %q", r.Status.Message)
	}
	if _, d, _, _ := cloud.snapshot(); len(d) != 0 {
		t.Fatalf("destroyed another machine: %v", d)
	}
}

func TestReplaceWorkerThatIsDown(t *testing.T) {
	api, _, ctl, _ := replaceSetup(t)
	api.addNode("lab-worker-1", false, "", "4", "8Gi")
	api.addPod("shop", "stuck", "lab-worker-1", "Running", "100m", false)
	api.addReplacement("r1", "lab-worker-1", t0)
	runUntil(t, api, ctl, "r1", ReplaceDone)
	if n, ok := api.node("lab-worker-1"); !ok || !n.Ready() {
		t.Error("the worker is not back")
	}
}

func TestReplacePoolWorker(t *testing.T) {
	api, cloud, ctl, _ := replaceSetup(t)
	api.pools["w"] = testPool("w", 1, nil)
	if err := waitUntil(func() bool {
		_ = ctl.RunOnce(context.Background())
		n, ok := api.node("w-9002")
		return ok && n.Metadata.Labels[PoolLabel] == "w"
	}); err != nil {
		t.Fatal("pool worker expected")
	}
	api.addReplacement("r1", "w-9002", t0)
	r := runUntil(t, api, ctl, "r1", ReplaceDone)
	if r.Status.Pool != "w" || r.Status.Machine != nil {
		t.Errorf("status %+v", r.Status)
	}
	if _, ok := api.node("w-9002"); ok {
		t.Error("the old pool worker is still a node")
	}
	_, destroyed, _, _ := cloud.snapshot()
	if len(destroyed) != 1 || destroyed[0] != 9002 {
		t.Errorf("destroyed %v, want only 9002", destroyed)
	}
	ready := 0
	api.mu.Lock()
	for name := range api.nodes {
		if strings.HasPrefix(name, "w-") {
			ready++
		}
	}
	api.mu.Unlock()
	if ready != 1 {
		t.Errorf("%d pool workers, want 1 new one", ready)
	}
}

func TestNextReplacement(t *testing.T) {
	at := func(m int) *time.Time { x := t0.Add(time.Duration(m) * time.Minute); return &x }
	mk := func(name, phase string, created, last *time.Time) NodeReplacement {
		r := NodeReplacement{}
		r.Metadata.Name, r.Metadata.CreationTimestamp = name, created
		r.Status.Phase, r.Status.LastAttempt = phase, last
		return r
	}
	now := t0.Add(time.Hour)
	pick := func(items ...NodeReplacement) string {
		if r := nextReplacement(items, now, 5*time.Minute); r != nil {
			return r.Metadata.Name
		}
		return ""
	}
	if got := pick(mk("b", "", at(2), nil), mk("a", "", at(3), nil), mk("c", "", at(1), nil)); got != "c" {
		t.Errorf("oldest first: got %q", got)
	}
	if got := pick(mk("b", "", at(1), nil), mk("a", "", at(1), nil)); got != "a" {
		t.Errorf("same time, by name: got %q", got)
	}
	if got := pick(mk("a", ReplaceDone, at(1), nil), mk("b", ReplaceRefused, at(2), nil), mk("c", ReplaceJoining, at(3), nil)); got != "c" {
		t.Errorf("finished ones are skipped, an interrupted one is picked up: got %q", got)
	}
	recent, old := now.Add(-time.Minute), now.Add(-10*time.Minute)
	if got := pick(mk("a", ReplaceFailed, at(1), &recent), mk("b", "", at(2), nil)); got != "" {
		t.Errorf("a failed one blocks the queue until its retry: got %q", got)
	}
	if got := pick(mk("a", ReplaceFailed, at(1), &old), mk("b", "", at(2), nil)); got != "a" {
		t.Errorf("a failed one is retried: got %q", got)
	}
	if got := pick(); got != "" {
		t.Errorf("nothing to do: got %q", got)
	}
}

func TestReplaceWithoutCRD(t *testing.T) {
	// A cluster from before the CRD answers 404 on the list: not an error.
	api, _, ctl, done := setup()
	defer done()
	api.mu.Lock()
	api.reps = nil
	api.mu.Unlock()
	if err := ctl.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// staleLists holds back a list of replacements that was read while one was
// running until that one has finished, the way a slow network can: by the
// time the caller has the list, it is out of date.
type staleLists struct {
	next http.RoundTripper
	api  *fakeAPI
	held *atomic.Int32
}

func (s staleLists) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := s.next.RoundTrip(r)
	if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/nodereplacements") {
		return resp, err
	}
	if st := s.api.replacement("r1").Status; st.Machine != nil && !terminal(st.Phase) {
		s.held.Add(1)
		for i := 0; i < 400 && !terminal(s.api.replacement("r1").Status.Phase); i++ {
			time.Sleep(5 * time.Millisecond)
		}
		time.Sleep(30 * time.Millisecond) // let the running replacement let go
	}
	return resp, err
}

// slowDestroy makes a replacement last long enough for another pass to read
// the list while it runs.
type slowDestroy struct{ Cloud }

func (s slowDestroy) Destroy(ctx context.Context, node string, vmid int) error {
	time.Sleep(60 * time.Millisecond)
	return s.Cloud.Destroy(ctx, node, vmid)
}

// A pass that read the list while a replacement was still running must not
// start that replacement again once it has finished.
func TestReplacementNeverRunsTwice(t *testing.T) {
	api, cloud, ctl, _ := replaceSetup(t)
	hc := *ctl.Kube.HTTP
	next := hc.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	var held atomic.Int32
	hc.Transport = staleLists{next: next, api: api, held: &held}
	ctl.Kube.HTTP = &hc
	ctl.Cloud = slowDestroy{ctl.Cloud}
	api.addReplacement("r1", "lab-worker-1", t0)
	runUntil(t, api, ctl, "r1", ReplaceDone)
	// runUntil makes a pass every 10 ms and the destroy takes 60 ms, so
	// several passes ran while the replacement did.
	for i := 0; i < 5; i++ {
		_ = ctl.RunOnce(context.Background())
	}
	time.Sleep(50 * time.Millisecond)
	if c, d, _, _ := cloud.snapshot(); len(c) != 1 || len(d) != 1 {
		t.Fatalf("%d clones and %d destroys for one replacement, want 1 and 1 (%d stale lists)", len(c), len(d), held.Load())
	}
	if r := api.replacement("r1"); r.Status.Phase != ReplaceDone {
		t.Errorf("phase %q after another pass, want %s to be final", r.Status.Phase, ReplaceDone)
	}
}

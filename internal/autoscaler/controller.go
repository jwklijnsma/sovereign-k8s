package autoscaler

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
	"github.com/jwklijnsma/sovereign-k8s/internal/pve"
)

// Cloud is the part of the Proxmox API the controller uses (pve.Client
// implements it; tests use a fake).
type Cloud interface {
	VMsWithTag(ctx context.Context, tag string) ([]pve.VM, error)
	NextID(ctx context.Context, first, last int) (int, error)
	Clone(ctx context.Context, s pve.CloneSpec) error
	Config(ctx context.Context, node string, vmid int) (map[string]string, error)
	SetConfig(ctx context.Context, node string, vmid int, cfg map[string]string) error
	ResizeDisk(ctx context.Context, node string, vmid int, disk, size string) error
	Start(ctx context.Context, node string, vmid int) error
	Destroy(ctx context.Context, node string, vmid int) error
	AgentReady(ctx context.Context, node string, vmid int) bool
	Exec(ctx context.Context, node string, vmid int, argv []string) (pve.ExecResult, error)
}

// Controller reconciles every NodePool in the cluster.
type Controller struct {
	Kube  *kube.Client
	Cloud Cloud
	Log   *slog.Logger

	// APIEndpoint is host:port of the control plane for kubeadm join
	// (empty = read from kube-public/cluster-info).
	APIEndpoint  string
	JoinCommand  string        // in the VM template; default /usr/local/sbin/sk8s-node-join
	Interval     time.Duration // default 20s
	BootTimeout  time.Duration // VM start until guest agent answers; default 10m
	JoinTimeout  time.Duration // created until node Ready; default 20m
	DrainTimeout time.Duration // default 10m
	MaxParallel  int           // creates/deletes in flight per pool; default 3
	DryRun       bool
	// FixedTemplate is where the fixed workers of cluster.yml are cloned
	// from when a NodeReplacement asks for one to be made again.
	FixedTemplate FixedTemplate
	ReplaceRetry  time.Duration // a failed NodeReplacement is tried again after this; default 5m

	Metrics *Metrics

	mu       sync.Mutex
	inflight map[string]string // VM name -> PhaseProvisioning / PhaseDeleting
	reserved map[string]bool   // IPs handed to VMs still being created
	messages map[string]string // pool -> last notable event
	lastUp   map[string]time.Time
	unneeded map[string]*UnneededTracker
	// replacing: a NodeReplacement is being carried out (one at a time).
	replacing bool
	cloneMu   sync.Mutex
	drainPoll time.Duration // between two looks at a draining node; 5s
	now       func() time.Time
}

func (c *Controller) init() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.inflight == nil {
		c.inflight = map[string]string{}
		c.reserved = map[string]bool{}
		c.messages = map[string]string{}
		c.lastUp = map[string]time.Time{}
		c.unneeded = map[string]*UnneededTracker{}
	}
	if c.now == nil {
		c.now = time.Now
	}
	if c.Log == nil {
		c.Log = slog.Default()
	}
	if c.Metrics == nil {
		c.Metrics = NewMetrics()
	}
	if c.JoinCommand == "" {
		c.JoinCommand = "/usr/local/sbin/sk8s-node-join"
	}
	if c.Interval <= 0 {
		c.Interval = 20 * time.Second
	}
	if c.BootTimeout <= 0 {
		c.BootTimeout = 10 * time.Minute
	}
	if c.JoinTimeout <= 0 {
		c.JoinTimeout = 20 * time.Minute
	}
	if c.DrainTimeout <= 0 {
		c.DrainTimeout = 10 * time.Minute
	}
	if c.MaxParallel <= 0 {
		c.MaxParallel = 3
	}
	if c.drainPoll <= 0 {
		c.drainPoll = 5 * time.Second
	}
	if c.ReplaceRetry <= 0 {
		c.ReplaceRetry = 5 * time.Minute
	}
}

// Run reconciles until ctx ends.
func (c *Controller) Run(ctx context.Context) {
	c.init()
	t := time.NewTicker(c.Interval)
	defer t.Stop()
	for {
		if err := c.RunOnce(ctx); err != nil {
			c.Log.Error("reconcile", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

const poolsPath = "/apis/" + Group + "/" + Version + "/" + Plural

// RunOnce does one pass over all pools.
func (c *Controller) RunOnce(ctx context.Context) error {
	c.init()
	var pools NodePoolList
	if err := c.Kube.Get(ctx, poolsPath, &pools); err != nil {
		return fmt.Errorf("list nodepools: %w", err)
	}
	var nodes kube.NodeList
	if err := c.Kube.Get(ctx, "/api/v1/nodes", &nodes); err != nil {
		return fmt.Errorf("list nodes: %w", err)
	}
	if err := c.ApproveKubeletServingCSRs(ctx, nodes.Items); err != nil {
		c.Log.Warn("kubelet serving CSRs", "err", err)
	}
	var pending kube.PodList
	if err := c.Kube.Get(ctx, "/api/v1/pods?fieldSelector=status.phase%3DPending", &pending); err != nil {
		return fmt.Errorf("list pending pods: %w", err)
	}
	var unsched []*kube.Pod
	for i := range pending.Items {
		if p := &pending.Items[i]; p.Unschedulable() && !p.OwnedByDaemonSet() {
			unsched = append(unsched, p)
		}
	}
	sort.SliceStable(pools.Items, func(i, j int) bool {
		a, b := pools.Items[i], pools.Items[j]
		if a.Spec.Priority != b.Spec.Priority {
			return a.Spec.Priority > b.Spec.Priority
		}
		return a.Metadata.Name < b.Metadata.Name
	})
	var errs []error
	if err := c.reconcileReplacements(ctx); err != nil {
		errs = append(errs, err)
	}
	for i := range pools.Items {
		p := &pools.Items[i]
		var err error
		unsched, err = c.reconcilePool(ctx, p, nodes.Items, unsched)
		if err != nil {
			errs = append(errs, fmt.Errorf("pool %s: %w", p.Metadata.Name, err))
			c.setStatusMessage(ctx, p, err.Error())
		}
	}
	return errors.Join(errs...)
}

type machineInfo struct {
	Machine
	created time.Time
	node    *kube.Node
}

func (c *Controller) machines(ctx context.Context, p *NodePool, nodes []kube.Node) ([]*machineInfo, error) {
	vms, err := c.Cloud.VMsWithTag(ctx, PoolTag(p.Metadata.Name))
	if err != nil {
		return nil, fmt.Errorf("list Proxmox VMs: %w", err)
	}
	byName := map[string]*kube.Node{}
	for i := range nodes {
		byName[nodes[i].Metadata.Name] = &nodes[i]
	}
	var out []*machineInfo
	for _, vm := range vms {
		m := &machineInfo{Machine: Machine{Name: vm.Name, VMID: vm.VMID, PVENode: vm.Node}}
		if cfg, err := c.Cloud.Config(ctx, vm.Node, vm.VMID); err == nil {
			m.IP = IPFromConfig(cfg["ipconfig0"])
			m.created = parseCreated(cfg["description"])
		}
		m.node = byName[vm.Name]
		c.mu.Lock()
		phase := c.inflight[vm.Name]
		c.mu.Unlock()
		switch {
		case phase != "":
			m.Phase = phase
		case m.node != nil && m.node.Ready():
			m.Phase = PhaseRunning
		case !m.created.IsZero() && c.now().Sub(m.created) > c.JoinTimeout:
			m.Phase = PhaseFailed
			m.Message = "did not become a Ready node in time"
		case m.node != nil:
			m.Phase = PhaseRunning
			m.Message = "node not Ready"
		default:
			m.Phase = PhaseProvisioning
		}
		out = append(out, m)
	}
	return out, nil
}

func parseCreated(desc string) time.Time {
	for _, f := range strings.Fields(desc) {
		if v, ok := strings.CutPrefix(f, "created="); ok {
			t, _ := time.Parse(time.RFC3339, v)
			return t
		}
	}
	return time.Time{}
}

func (c *Controller) reconcilePool(ctx context.Context, p *NodePool, nodes []kube.Node, unsched []*kube.Pod) ([]*kube.Pod, error) {
	name := p.Metadata.Name
	if err := p.Validate(); err != nil {
		return unsched, err
	}
	ms, err := c.machines(ctx, p, nodes)
	if err != nil {
		return unsched, err
	}
	var sample *kube.Node
	active, provisioning := 0, 0
	for _, m := range ms {
		if m.Phase != PhaseDeleting && m.Phase != PhaseFailed {
			active++
		}
		if m.Phase == PhaseProvisioning {
			provisioning++
		}
		if m.node != nil && m.node.Ready() && sample == nil {
			sample = m.node
		}
	}
	shape := ShapeFor(p, sample)
	desired := p.Spec.Replicas
	as := p.Spec.Autoscaling
	now := c.now()

	// Pods this pool could take; they are claimed so lower-priority pools
	// don't scale up for the same pods.
	var fitting, rest []*kube.Pod
	for _, pod := range unsched {
		if shape.Fits(pod) {
			fitting = append(fitting, pod)
		} else {
			rest = append(rest, pod)
		}
	}

	if as != nil && as.Enabled {
		desired = min(max(desired, as.MinReplicas), as.MaxReplicas)
		need := NodesNeeded(shape, fitting) - provisioning
		c.mu.Lock()
		cooling := now.Sub(c.lastUp[name]) < as.cooldown()
		c.mu.Unlock()
		switch {
		case need > 0 && !cooling && active+need > desired:
			target := min(as.MaxReplicas, active+need)
			if target > desired {
				c.Log.Info("scale up", "pool", name, "from", desired, "to", target, "pendingPods", len(fitting))
				c.note(name, fmt.Sprintf("scale up %d -> %d for %d unschedulable pod(s)", desired, target, len(fitting)))
				desired = target
				c.mu.Lock()
				c.lastUp[name] = now
				c.mu.Unlock()
				c.Metrics.Inc("sk8s_nodepool_scale_ups_total", name)
				t := now
				p.Status.LastScaleUp = &t
			}
		case len(fitting) == 0 && provisioning == 0 && desired > as.MinReplicas:
			if victim := c.scaleDownCandidate(ctx, p, ms, as, now); victim != nil {
				if err := c.Kube.MergePatch(ctx, "/api/v1/nodes/"+victim.Name,
					map[string]any{"metadata": map[string]any{"annotations": map[string]string{AnnotationDeleteMachine: "true"}}}, nil); err != nil {
					return rest, fmt.Errorf("mark %s for deletion: %w", victim.Name, err)
				}
				if victim.node.Metadata.Annotations == nil {
					victim.node.Metadata.Annotations = map[string]string{}
				}
				victim.node.Metadata.Annotations[AnnotationDeleteMachine] = "true"
				c.Log.Info("scale down", "pool", name, "node", victim.Name, "from", desired, "to", desired-1)
				c.note(name, fmt.Sprintf("scale down %d -> %d: %s unneeded", desired, desired-1, victim.Name))
				desired--
				c.Metrics.Inc("sk8s_nodepool_scale_downs_total", name)
				t := now
				p.Status.LastScaleDown = &t
			}
		}
	}

	if desired != p.Spec.Replicas {
		if err := c.Kube.MergePatch(ctx, poolsPath+"/"+name, map[string]any{"spec": map[string]any{"replicas": desired}}, nil); err != nil {
			return rest, fmt.Errorf("set replicas: %w", err)
		}
		p.Spec.Replicas = desired
	}

	// Replace failed machines, then bring the count to spec.replicas.
	for _, m := range ms {
		if m.Phase == PhaseFailed {
			c.startDelete(ctx, p, m, "failed: "+m.Message)
		}
	}
	busy := c.busy(ms)
	switch {
	case active < desired:
		for i := 0; i < desired-active && busy < c.MaxParallel; i++ {
			if err := c.startCreate(ctx, p, ms, nodes); err != nil {
				return rest, err
			}
			busy++
		}
	case active > desired:
		for _, m := range c.victims(ms, active-desired) {
			if busy >= c.MaxParallel {
				break
			}
			c.startDelete(ctx, p, m, "scale down")
			busy++
		}
	}

	c.writeStatus(ctx, p, ms)
	return rest, nil
}

func (c *Controller) busy(ms []*machineInfo) int {
	n := 0
	for _, m := range ms {
		c.mu.Lock()
		if c.inflight[m.Name] != "" {
			n++
		}
		c.mu.Unlock()
	}
	return n
}

// scaleDownCandidate returns the Running worker that has been unneeded the
// longest beyond the pool's threshold, or nil.
func (c *Controller) scaleDownCandidate(ctx context.Context, p *NodePool, ms []*machineInfo, as *Autoscaling, now time.Time) *machineInfo {
	c.mu.Lock()
	tr := c.unneeded[p.Metadata.Name]
	if tr == nil {
		tr = &UnneededTracker{}
		c.unneeded[p.Metadata.Name] = tr
	}
	c.mu.Unlock()
	keep := map[string]bool{}
	var best *machineInfo
	var bestFor time.Duration
	for _, m := range ms {
		if m.Phase != PhaseRunning || m.node == nil || !m.node.Ready() {
			continue
		}
		keep[m.Name] = true
		if m.node.Metadata.Annotations[AnnotationScaleDownDisabled] == "true" {
			tr.Observe(m.Name, false, now)
			continue
		}
		var pods kube.PodList
		if err := c.Kube.Get(ctx, "/api/v1/pods?fieldSelector=spec.nodeName%3D"+m.Name, &pods); err != nil {
			continue
		}
		u := Utilization(m.node, pods.Items)
		ok, _ := Movable(pods.Items)
		d := tr.Observe(m.Name, ok && u < as.threshold(), now)
		if d >= as.unneeded() && d > bestFor {
			best, bestFor = m, d
		}
	}
	tr.Forget(keep)
	return best
}

// victims picks which machines go on a scale-down: marked ones first, then
// not-yet-ready ones, then the newest.
func (c *Controller) victims(ms []*machineInfo, n int) []*machineInfo {
	var cands []*machineInfo
	for _, m := range ms {
		c.mu.Lock()
		busy := c.inflight[m.Name] != ""
		c.mu.Unlock()
		if !busy && m.Phase != PhaseDeleting && m.Phase != PhaseFailed {
			cands = append(cands, m)
		}
	}
	rank := func(m *machineInfo) int {
		switch {
		case m.node != nil && m.node.Metadata.Annotations[AnnotationDeleteMachine] == "true":
			return 0
		case m.node == nil || !m.node.Ready():
			return 1
		}
		return 2
	}
	sort.SliceStable(cands, func(i, j int) bool {
		ri, rj := rank(cands[i]), rank(cands[j])
		if ri != rj {
			return ri < rj
		}
		return cands[i].VMID > cands[j].VMID
	})
	if n > len(cands) {
		n = len(cands)
	}
	return cands[:n]
}

func (c *Controller) note(pool, msg string) {
	c.mu.Lock()
	c.messages[pool] = c.now().UTC().Format(time.RFC3339) + " " + msg
	c.mu.Unlock()
}

func (c *Controller) writeStatus(ctx context.Context, p *NodePool, ms []*machineInfo) {
	st := NodePoolStatus{LastScaleUp: p.Status.LastScaleUp, LastScaleDown: p.Status.LastScaleDown}
	for _, m := range ms {
		c.mu.Lock()
		if ph := c.inflight[m.Name]; ph != "" {
			m.Phase = ph
		}
		c.mu.Unlock()
		st.Machines = append(st.Machines, m.Machine)
		if m.Phase != PhaseDeleting && m.Phase != PhaseFailed {
			st.Replicas++
		}
		if m.Phase == PhaseRunning && m.node != nil && m.node.Ready() {
			st.ReadyReplicas++
		}
	}
	c.mu.Lock()
	st.Message = c.messages[p.Metadata.Name]
	c.mu.Unlock()
	c.Metrics.Set("sk8s_nodepool_replicas", p.Metadata.Name, float64(st.Replicas))
	c.Metrics.Set("sk8s_nodepool_ready_replicas", p.Metadata.Name, float64(st.ReadyReplicas))
	c.Metrics.Set("sk8s_nodepool_desired_replicas", p.Metadata.Name, float64(p.Spec.Replicas))
	// A merge patch keeps fields it does not mention, so send the machine
	// list even when it is empty.
	machines := st.Machines
	if machines == nil {
		machines = []Machine{}
	}
	patch := map[string]any{"status": map[string]any{
		"replicas": st.Replicas, "readyReplicas": st.ReadyReplicas, "machines": machines,
		"message": st.Message, "lastScaleUp": st.LastScaleUp, "lastScaleDown": st.LastScaleDown,
	}}
	if err := c.Kube.MergePatch(ctx, poolsPath+"/"+p.Metadata.Name+"/status", patch, nil); err != nil {
		c.Log.Warn("write status", "pool", p.Metadata.Name, "err", err)
	}
}

func (c *Controller) setStatusMessage(ctx context.Context, p *NodePool, msg string) {
	_ = c.Kube.MergePatch(ctx, poolsPath+"/"+p.Metadata.Name+"/status",
		map[string]any{"status": map[string]any{"message": msg}}, nil)
}

// ---- create ----

func (c *Controller) startCreate(ctx context.Context, p *NodePool, ms []*machineInfo, nodes []kube.Node) error {
	used := map[string]bool{}
	for _, m := range ms {
		if m.IP != "" {
			used[m.IP] = true
		}
	}
	for _, n := range nodes {
		for _, a := range n.Status.Addresses {
			used[a.Address] = true
		}
	}
	c.mu.Lock()
	for ip := range c.reserved {
		used[ip] = true
	}
	ip, err := p.Spec.Template.Network.AllocateIP(used)
	if err == nil {
		c.reserved[ip] = true
	}
	c.mu.Unlock()
	if err != nil {
		return err
	}
	pool := *p
	if c.DryRun {
		c.Log.Info("dry run: would create a worker", "pool", p.Metadata.Name, "ip", ip)
		c.mu.Lock()
		delete(c.reserved, ip)
		c.mu.Unlock()
		return nil
	}
	go func() {
		defer func() {
			c.mu.Lock()
			delete(c.reserved, ip)
			c.mu.Unlock()
		}()
		name, err := c.createMachine(ctx, &pool, ip, len(ms))
		if err != nil {
			c.Log.Error("create worker", "pool", pool.Metadata.Name, "name", name, "err", err)
			c.note(pool.Metadata.Name, fmt.Sprintf("create %s failed: %v", name, err))
			c.Metrics.Inc("sk8s_nodepool_failures_total", pool.Metadata.Name)
			return
		}
		c.Log.Info("worker joined", "pool", pool.Metadata.Name, "name", name, "ip", ip)
	}()
	return nil
}

func (c *Controller) createMachine(ctx context.Context, p *NodePool, ip string, index int) (string, error) {
	t := p.Spec.Template
	target := t.TemplateNode
	if len(t.Placement) > 0 {
		target = t.Placement[index%len(t.Placement)]
	}
	prefix := t.NamePrefix
	if prefix == "" {
		prefix = p.Metadata.Name + "-"
	}

	c.cloneMu.Lock()
	vmid, err := c.Cloud.NextID(ctx, t.VMIDRange.First, t.VMIDRange.Last)
	if err != nil {
		c.cloneMu.Unlock()
		return "", fmt.Errorf("next VMID: %w", err)
	}
	name := prefix + strconv.Itoa(vmid)
	c.mu.Lock()
	c.inflight[name] = PhaseProvisioning
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if c.inflight[name] == PhaseProvisioning {
			delete(c.inflight, name)
		}
		c.mu.Unlock()
	}()
	err = c.Cloud.Clone(ctx, pve.CloneSpec{
		SourceNode: t.TemplateNode, TemplateID: t.TemplateVMID, NewID: vmid, Name: name,
		TargetNode: target, Storage: t.Storage, Pool: t.Pool, Full: !t.LinkedClone,
	})
	c.cloneMu.Unlock()
	if err != nil {
		return name, fmt.Errorf("clone template %d: %w", t.TemplateVMID, err)
	}
	fail := func(step string, err error) (string, error) {
		c.Log.Warn("rolling back worker", "name", name, "step", step, "err", err)
		ctx2, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
		defer cancel()
		_ = c.Kube.Delete(ctx2, "/api/v1/nodes/"+name)
		if derr := c.Cloud.Destroy(ctx2, target, vmid); derr != nil {
			c.Log.Error("rollback: destroy VM", "vmid", vmid, "err", derr)
		}
		return name, fmt.Errorf("%s: %w", step, err)
	}

	cfg := map[string]string{
		"cores":       strconv.Itoa(t.Cores),
		"memory":      strconv.Itoa(t.MemoryMiB),
		"tags":        ManagedTag + ";" + PoolTag(p.Metadata.Name),
		"description": fmt.Sprintf("sk8s-nodepool=%s created=%s", p.Metadata.Name, c.now().UTC().Format(time.RFC3339)),
		"ipconfig0":   t.Network.IPConfig(ip),
		"agent":       "1",
		"onboot":      "1",
	}
	if len(t.Network.Nameservers) > 0 {
		cfg["nameserver"] = strings.Join(t.Network.Nameservers, " ")
	}
	if t.Network.SearchDomain != "" {
		cfg["searchdomain"] = t.Network.SearchDomain
	}
	if err := c.Cloud.SetConfig(ctx, target, vmid, cfg); err != nil {
		return fail("configure VM", err)
	}
	if t.DiskSize != "" {
		if err := c.Cloud.ResizeDisk(ctx, target, vmid, "scsi0", t.DiskSize); err != nil {
			return fail("resize disk", err)
		}
	}
	if err := c.Cloud.Start(ctx, target, vmid); err != nil {
		return fail("start VM", err)
	}
	if err := c.waitFor(ctx, c.BootTimeout, func() bool { return c.Cloud.AgentReady(ctx, target, vmid) }); err != nil {
		return fail("wait for the guest agent", err)
	}

	endpoint, err := c.apiEndpoint(ctx)
	if err != nil {
		return fail("API endpoint", err)
	}
	caHash, err := c.caHash(ctx)
	if err != nil {
		return fail("CA hash", err)
	}
	tokenID, token, err := c.createBootstrapToken(ctx, name)
	if err != nil {
		return fail("bootstrap token", err)
	}
	defer func() {
		_ = c.Kube.Delete(context.WithoutCancel(ctx), "/api/v1/namespaces/kube-system/secrets/bootstrap-token-"+tokenID)
	}()

	argv := []string{c.JoinCommand,
		"--endpoint", endpoint, "--token", token, "--ca-hash", caHash,
		"--node-name", name, "--labels", PoolLabel + "=" + p.Metadata.Name}
	if taints := formatTaints(t.Taints); taints != "" {
		argv = append(argv, "--taints", taints)
	}
	res, err := c.Cloud.Exec(ctx, target, vmid, argv)
	if err != nil {
		return fail("run kubeadm join", err)
	}
	if res.ExitCode != 0 {
		return fail("kubeadm join", fmt.Errorf("exit %d: %s", res.ExitCode, lastLines(res.Stderr+res.Stdout, 8)))
	}

	err = c.waitFor(ctx, c.JoinTimeout, func() bool {
		var n kube.Node
		return c.Kube.Get(ctx, "/api/v1/nodes/"+name, &n) == nil && n.Ready()
	})
	if err != nil {
		return fail("wait for node Ready", err)
	}
	labels := map[string]any{"node-role.kubernetes.io/worker": "", PoolLabel: p.Metadata.Name}
	for k, v := range t.Labels {
		labels[k] = v
	}
	if err := c.Kube.MergePatch(ctx, "/api/v1/nodes/"+name, map[string]any{"metadata": map[string]any{"labels": labels}}, nil); err != nil {
		c.Log.Warn("label node", "name", name, "err", err)
	}
	c.note(p.Metadata.Name, "worker "+name+" ("+ip+") joined")
	return name, nil
}

func formatTaints(ts []kube.Taint) string {
	var parts []string
	for _, t := range ts {
		s := t.Key
		if t.Value != "" {
			s += "=" + t.Value
		}
		parts = append(parts, s+":"+t.Effect)
	}
	return strings.Join(parts, ",")
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

func (c *Controller) waitFor(ctx context.Context, timeout time.Duration, ok func() bool) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	step := min(5*time.Second, max(timeout/20, 10*time.Millisecond))
	for {
		if ok() {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("timed out after %s", timeout)
		case <-time.After(step):
		}
	}
}

func (c *Controller) apiEndpoint(ctx context.Context) (string, error) {
	if c.APIEndpoint != "" {
		return c.APIEndpoint, nil
	}
	var cm struct {
		Data map[string]string `json:"data"`
	}
	if err := c.Kube.Get(ctx, "/api/v1/namespaces/kube-public/configmaps/cluster-info", &cm); err != nil {
		return "", err
	}
	for _, line := range strings.Split(cm.Data["kubeconfig"], "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "server:"); ok {
			v = strings.TrimSpace(v)
			v = strings.TrimPrefix(v, "https://")
			return v, nil
		}
	}
	return "", errors.New("no server in kube-public/cluster-info; set --api-endpoint")
}

// caHash is kubeadm's --discovery-token-ca-cert-hash of the cluster CA.
func (c *Controller) caHash(ctx context.Context) (string, error) {
	var cm struct {
		Data map[string]string `json:"data"`
	}
	if err := c.Kube.Get(ctx, "/api/v1/namespaces/kube-system/configmaps/kube-root-ca.crt", &cm); err != nil {
		return "", err
	}
	return CAHash([]byte(cm.Data["ca.crt"]))
}

// CAHash returns "sha256:<hex>" of the first certificate's public key info.
func CAHash(pemData []byte) (string, error) {
	blk, _ := pem.Decode(pemData)
	if blk == nil {
		return "", errors.New("no PEM certificate")
	}
	cert, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

const tokenChars = "abcdefghijklmnopqrstuvwxyz0123456789"

func randString(n int) (string, error) {
	b := make([]byte, n)
	for i := range b {
		k, err := rand.Int(rand.Reader, big.NewInt(int64(len(tokenChars))))
		if err != nil {
			return "", err
		}
		b[i] = tokenChars[k.Int64()]
	}
	return string(b), nil
}

// createBootstrapToken makes a short-lived kubeadm join token for one node.
func (c *Controller) createBootstrapToken(ctx context.Context, node string) (id, token string, err error) {
	if id, err = randString(6); err != nil {
		return
	}
	var secret string
	if secret, err = randString(16); err != nil {
		return
	}
	obj := map[string]any{
		"apiVersion": "v1", "kind": "Secret", "type": "bootstrap.kubernetes.io/token",
		"metadata": map[string]any{
			"name": "bootstrap-token-" + id, "namespace": "kube-system",
			"labels": map[string]string{"app.kubernetes.io/managed-by": "sk8s-autoscaler"},
		},
		"stringData": map[string]string{
			"description":                    "sk8s-autoscaler join of " + node,
			"token-id":                       id,
			"token-secret":                   secret,
			"expiration":                     c.now().Add(c.JoinTimeout + 10*time.Minute).UTC().Format(time.RFC3339),
			"usage-bootstrap-authentication": "true",
			"usage-bootstrap-signing":        "true",
			"auth-extra-groups":              "system:bootstrappers:kubeadm:default-node-token",
		},
	}
	err = c.Kube.Create(ctx, "/api/v1/namespaces/kube-system/secrets", obj, nil)
	return id, id + "." + secret, err
}

// ---- delete ----

func (c *Controller) startDelete(ctx context.Context, p *NodePool, m *machineInfo, why string) {
	c.mu.Lock()
	if c.inflight[m.Name] != "" {
		c.mu.Unlock()
		return
	}
	if c.DryRun {
		c.mu.Unlock()
		c.Log.Info("dry run: would delete worker", "name", m.Name, "why", why)
		return
	}
	c.inflight[m.Name] = PhaseDeleting
	c.mu.Unlock()
	m.Phase = PhaseDeleting
	pool := p.Metadata.Name
	go func() {
		defer func() {
			c.mu.Lock()
			delete(c.inflight, m.Name)
			c.mu.Unlock()
		}()
		c.Log.Info("deleting worker", "pool", pool, "name", m.Name, "why", why)
		if err := c.deleteMachine(ctx, m); err != nil {
			c.Log.Error("delete worker", "name", m.Name, "err", err)
			c.note(pool, fmt.Sprintf("delete %s failed: %v", m.Name, err))
			c.Metrics.Inc("sk8s_nodepool_failures_total", pool)
			return
		}
		c.note(pool, "worker "+m.Name+" removed ("+why+")")
	}()
}

func (c *Controller) deleteMachine(ctx context.Context, m *machineInfo) error {
	nodePath := "/api/v1/nodes/" + m.Name
	var n kube.Node
	if err := c.Kube.Get(ctx, nodePath, &n); err == nil {
		if err := c.Kube.MergePatch(ctx, nodePath, map[string]any{"spec": map[string]any{"unschedulable": true}}, nil); err != nil {
			return fmt.Errorf("cordon: %w", err)
		}
		if err := c.drain(ctx, m.Name); err != nil {
			c.Log.Warn("drain incomplete, removing the worker anyway", "name", m.Name, "err", err)
		}
		if err := c.Kube.Delete(ctx, nodePath); err != nil {
			return fmt.Errorf("delete node: %w", err)
		}
	} else if !kube.IsNotFound(err) {
		return err
	}
	return c.Cloud.Destroy(ctx, m.PVENode, m.VMID)
}

func (c *Controller) drain(ctx context.Context, node string) error {
	deadline := c.now().Add(c.DrainTimeout)
	for {
		var pods kube.PodList
		if err := c.Kube.Get(ctx, "/api/v1/pods?fieldSelector=spec.nodeName%3D"+node, &pods); err != nil {
			return err
		}
		left := 0
		for i := range pods.Items {
			pod := &pods.Items[i]
			if pod.OwnedByDaemonSet() || pod.Mirror() || pod.Status.Phase == "Succeeded" || pod.Status.Phase == "Failed" {
				continue
			}
			left++
			ev := map[string]any{
				"apiVersion": "policy/v1", "kind": "Eviction",
				"metadata": map[string]string{"name": pod.Metadata.Name, "namespace": pod.Metadata.Namespace},
			}
			path := fmt.Sprintf("/api/v1/namespaces/%s/pods/%s/eviction", pod.Metadata.Namespace, pod.Metadata.Name)
			if err := c.Kube.Create(ctx, path, ev, nil); err != nil && !kube.IsNotFound(err) {
				c.Log.Debug("eviction refused (PodDisruptionBudget?)", "pod", pod.Metadata.Namespace+"/"+pod.Metadata.Name, "err", err)
			}
		}
		if left == 0 {
			return nil
		}
		if c.now().After(deadline) {
			return fmt.Errorf("%d pod(s) still on the node after %s", left, c.DrainTimeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(c.drainPoll):
		}
	}
}

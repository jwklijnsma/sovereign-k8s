package autoscaler

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"time"

	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
	"github.com/jwklijnsma/sovereign-k8s/internal/pve"
)

// A NodeReplacement asks for one worker to be made again from the current VM
// template: drain it, destroy its VM, clone the template, join. That is how a
// worker gets a newer operating system; nodes are never upgraded in place.
//
// The controller carries out one replacement at a time, oldest first, and
// only starts the next when the previous one is Done. Before anything is
// destroyed it writes what it needs to make the machine again into the
// status, so a restart or a failed step picks up from there.
//
// Control-plane nodes (and LXC nodes) are not made here: joining one needs
// the installer's templates and secrets. The controller hands those to the
// agent on the installer host (status.executor: installer, carried out by
// ./sk8s.sh update-agent) and waits until that one is Done: there is one
// queue, and one node away at a time, whoever does the work.

// ReplacementsPlural is the resource name of NodeReplacement.
const ReplacementsPlural = "nodereplacements"

const replacementsPath = "/apis/" + Group + "/" + Version + "/" + ReplacementsPlural

// Replacement phases.
const (
	ReplacePending  = "Pending"
	ReplaceDraining = "Draining"
	ReplaceCreating = "Creating"
	ReplaceJoining  = "Joining"
	ReplaceDone     = "Done"
	ReplaceFailed   = "Failed"
	ReplaceRefused  = "Refused"
)

// Who carries a replacement out.
const (
	ExecutorAutoscaler = "autoscaler"
	ExecutorInstaller  = "installer"
)

// Tags the installer puts on the fixed machines of cluster.yml.
const (
	workerTag       = "sk8s-worker"
	controlPlaneKey = "node-role.kubernetes.io/control-plane"
)

// NodeReplacement is the custom resource.
type NodeReplacement struct {
	APIVersion string            `json:"apiVersion,omitempty"`
	Kind       string            `json:"kind,omitempty"`
	Metadata   kube.ObjectMeta   `json:"metadata"`
	Spec       ReplacementSpec   `json:"spec"`
	Status     ReplacementStatus `json:"status,omitempty"`
}

// NodeReplacementList is a list of NodeReplacements.
type NodeReplacementList struct {
	Items []NodeReplacement `json:"items"`
}

// ReplacementSpec names the node.
type ReplacementSpec struct {
	NodeName string `json:"nodeName"`
}

// ReplacementStatus is written by the controller.
type ReplacementStatus struct {
	Phase   string `json:"phase,omitempty"`
	Message string `json:"message,omitempty"`
	// Executor: autoscaler (workers on VMs) or installer (the agent on the
	// installer host: control-plane and LXC nodes).
	Executor string `json:"executor,omitempty"`
	// Pool is set for a NodePool worker: the pool makes the new machine.
	Pool string `json:"pool,omitempty"`
	// Machine is what a fixed worker is made from again. Saved before the
	// old VM is destroyed.
	Machine *SavedMachine `json:"machine,omitempty"`
	// Destroyed: the old VM is gone; from here on only create and join.
	Destroyed   bool       `json:"destroyed,omitempty"`
	StartedAt   *time.Time `json:"startedAt,omitempty"`
	FinishedAt  *time.Time `json:"finishedAt,omitempty"`
	LastAttempt *time.Time `json:"lastAttempt,omitempty"`
}

// SavedMachine is the Proxmox side of a fixed worker.
type SavedMachine struct {
	VMID     int               `json:"vmid"`
	PVENode  string            `json:"pveNode"`
	DiskSize string            `json:"diskSize,omitempty"`
	Config   map[string]string `json:"config,omitempty"`
}

// FixedTemplate is the VM template the fixed workers of cluster.yml are
// cloned from (pool workers use their NodePool's template).
type FixedTemplate struct {
	Node    string
	VMID    int
	Storage string
	Pool    string
}

// The settings of a fixed worker that are carried over to its new VM.
var carriedConfig = []string{"cores", "memory", "ipconfig0", "nameserver", "searchdomain", "tags", "description", "onboot"}

var (
	nodeNameRe = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	diskSizeRe = regexp.MustCompile(`(?:^|,)size=([0-9]+[KMGT]?)(?:,|$)`)
)

// errRefused ends a replacement for good; errWaiting leaves it Pending.
type errRefused struct{ msg string }

func (e errRefused) Error() string { return e.msg }

type errWaiting struct{ msg string }

func (e errWaiting) Error() string { return e.msg }

// errHandover: the agent on the installer host has to do this one.
type errHandover struct{ msg string }

func (e errHandover) Error() string { return e.msg }

func terminal(phase string) bool { return phase == ReplaceDone || phase == ReplaceRefused }

// nextReplacement picks the replacement to work on: the oldest one that is
// not finished. A failed one is tried again after retryAfter, and nothing
// behind it starts before it is Done.
func nextReplacement(items []NodeReplacement, now time.Time, retryAfter time.Duration) *NodeReplacement {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i].Metadata.CreationTimestamp, items[j].Metadata.CreationTimestamp
		if a != nil && b != nil && !a.Equal(*b) {
			return a.Before(*b)
		}
		return items[i].Metadata.Name < items[j].Metadata.Name
	})
	for i := range items {
		r := &items[i]
		if terminal(r.Status.Phase) {
			continue
		}
		if r.Status.Phase == ReplaceFailed && r.Status.LastAttempt != nil && now.Sub(*r.Status.LastAttempt) < retryAfter {
			return nil
		}
		return r
	}
	return nil
}

// reconcileReplacements starts the next replacement, if none is running.
//
// The slot is claimed before the list is read. Reading first and checking
// afterwards would let a pass act on a list from before the running
// replacement finished, and replace that node a second time.
func (c *Controller) reconcileReplacements(ctx context.Context) error {
	c.mu.Lock()
	if c.replacing {
		c.mu.Unlock()
		return nil
	}
	c.replacing = true
	c.mu.Unlock()
	release := func() {
		c.mu.Lock()
		c.replacing = false
		c.mu.Unlock()
	}
	var list NodeReplacementList
	if err := c.Kube.Get(ctx, replacementsPath, &list); err != nil {
		release()
		if kube.IsNotFound(err) { // a cluster from before this CRD
			return nil
		}
		return fmt.Errorf("list nodereplacements: %w", err)
	}
	r := nextReplacement(list.Items, c.now(), c.ReplaceRetry)
	if r == nil || r.Status.Executor == ExecutorInstaller {
		release()
		return nil // nothing to do, or the installer host's turn: wait for it
	}
	if c.DryRun {
		release()
		c.Log.Info("dry run: would replace a node", "node", r.Spec.NodeName)
		return nil
	}
	rep := *r
	go func() {
		defer release()
		c.runReplacement(ctx, &rep)
	}()
	return nil
}

func (c *Controller) setReplacement(ctx context.Context, r *NodeReplacement, phase, msg string) {
	now := c.now().UTC()
	r.Status.Phase, r.Status.Message = phase, msg
	if r.Status.StartedAt == nil {
		r.Status.StartedAt = &now
	}
	if terminal(phase) {
		r.Status.FinishedAt = &now
	}
	if phase == ReplaceFailed {
		r.Status.LastAttempt = &now
	}
	err := c.Kube.MergePatch(context.WithoutCancel(ctx), replacementsPath+"/"+r.Metadata.Name+"/status", map[string]any{"status": r.Status}, nil)
	if err != nil {
		c.Log.Warn("nodereplacement status", "name", r.Metadata.Name, "err", err)
	}
}

func (c *Controller) runReplacement(ctx context.Context, r *NodeReplacement) {
	node := r.Spec.NodeName
	err := c.replace(ctx, r)
	var refused errRefused
	var waiting errWaiting
	var handover errHandover
	switch {
	case errors.As(err, &handover):
		c.Log.Info("node replacement handed to the installer host", "node", node)
		r.Status.Executor = ExecutorInstaller
		c.setReplacement(ctx, r, ReplacePending, handover.msg)
	case err == nil:
		c.Log.Info("node replaced", "node", node)
		c.setReplacement(ctx, r, ReplaceDone, "made again from the current template")
	case errors.As(err, &refused):
		c.Log.Info("node replacement refused", "node", node, "why", refused.msg)
		c.setReplacement(ctx, r, ReplaceRefused, refused.msg)
	case errors.As(err, &waiting):
		c.setReplacement(ctx, r, ReplacePending, waiting.msg)
	default:
		c.Log.Error("node replacement", "node", node, "err", err)
		c.Metrics.Inc("sk8s_nodepool_failures_total", "node-replacement")
		c.setReplacement(ctx, r, ReplaceFailed, err.Error()+" (tried again in "+c.ReplaceRetry.String()+")")
	}
}

func (c *Controller) replace(ctx context.Context, r *NodeReplacement) error {
	name := r.Spec.NodeName
	if !nodeNameRe.MatchString(name) {
		return errRefused{"not a node name"}
	}
	if r.Status.Machine == nil && r.Status.Pool == "" {
		if err := c.planReplacement(ctx, r); err != nil {
			return err
		}
		// On record before anything is taken away.
		r.Status.Executor = ExecutorAutoscaler
		c.setReplacement(ctx, r, ReplaceDraining, "moving pods off the node")
		var check NodeReplacement
		if err := c.Kube.Get(ctx, replacementsPath+"/"+r.Metadata.Name, &check); err != nil {
			return fmt.Errorf("reading the saved plan back: %w", err)
		}
		if check.Status.Machine == nil && check.Status.Pool == "" {
			return errors.New("the plan was not saved in the status; nothing was changed")
		}
	}
	if r.Status.Pool != "" {
		return c.replacePoolWorker(ctx, r)
	}
	return c.replaceFixedWorker(ctx, r)
}

// planReplacement checks that the node may be replaced and records how.
func (c *Controller) planReplacement(ctx context.Context, r *NodeReplacement) error {
	name := r.Spec.NodeName
	var nodes kube.NodeList
	if err := c.Kube.Get(ctx, "/api/v1/nodes", &nodes); err != nil {
		return err
	}
	otherWorker := false
	for i := range nodes.Items {
		n := &nodes.Items[i]
		_, cp := n.Metadata.Labels[controlPlaneKey]
		if n.Metadata.Name == name {
			if cp {
				return errHandover{"a control-plane node: waits for the agent on the installer host (./sk8s.sh update-agent)"}
			}
			continue
		}
		if !cp && n.Ready() && !n.Spec.Unschedulable {
			otherWorker = true
		}
	}
	vms, err := c.Cloud.VMsWithTag(ctx, ManagedTag)
	if err != nil {
		return fmt.Errorf("list Proxmox VMs: %w", err)
	}
	var vm *pve.VM
	for i := range vms {
		if vms[i].Name == name {
			if vm != nil {
				return errRefused{"more than one Proxmox guest is called " + name}
			}
			vm = &vms[i]
		}
	}
	if vm == nil {
		return errRefused{"no Proxmox VM of this cluster is called " + name}
	}
	if vm.Type != "" && vm.Type != "qemu" {
		return errHandover{"an LXC node: waits for the agent on the installer host (./sk8s.sh update-agent)"}
	}
	if !otherWorker {
		return errWaiting{"waiting: no other worker is Ready to take the pods"}
	}
	var pools NodePoolList
	if err := c.Kube.Get(ctx, poolsPath, &pools); err != nil {
		return err
	}
	for i := range pools.Items {
		if vm.HasTag(PoolTag(pools.Items[i].Metadata.Name)) {
			r.Status.Pool = pools.Items[i].Metadata.Name
			return nil
		}
	}
	if !vm.HasTag(workerTag) {
		return errRefused{name + " is not a worker of this cluster (only workers are replaced from here)"}
	}
	if c.FixedTemplate.VMID == 0 || c.FixedTemplate.Node == "" {
		return errRefused{"the autoscaler does not know the VM template (SK8S_TEMPLATE_VMID, SK8S_TEMPLATE_NODE); run ./sk8s.sh deploy addons"}
	}
	cfg, err := c.Cloud.Config(ctx, vm.Node, vm.VMID)
	if err != nil {
		return fmt.Errorf("read the VM configuration: %w", err)
	}
	if _, err := netip.ParseAddr(IPFromConfig(cfg["ipconfig0"])); err != nil {
		return errRefused{"the VM has no static address (ipconfig0); it cannot be made again from here"}
	}
	m := &SavedMachine{VMID: vm.VMID, PVENode: vm.Node, Config: map[string]string{}}
	for _, k := range carriedConfig {
		if v := cfg[k]; v != "" {
			m.Config[k] = v
		}
	}
	if s := diskSizeRe.FindStringSubmatch(cfg["scsi0"]); s != nil {
		m.DiskSize = s[1]
	}
	r.Status.Machine = m
	return nil
}

// drainStrict cordons the node and moves its pods; unlike a scale-down it
// does not go on when pods are left.
func (c *Controller) drainStrict(ctx context.Context, name string) error {
	path := "/api/v1/nodes/" + name
	var n kube.Node
	if err := c.Kube.Get(ctx, path, &n); err != nil {
		if kube.IsNotFound(err) {
			return nil
		}
		return err
	}
	if err := c.Kube.MergePatch(ctx, path, map[string]any{"spec": map[string]any{"unschedulable": true}}, nil); err != nil {
		return fmt.Errorf("cordon: %w", err)
	}
	if n.Ready() { // a node that is down cannot end its pods
		if err := c.drain(ctx, name); err != nil {
			return fmt.Errorf("drain: %w; the node stays cordoned and nothing was destroyed", err)
		}
	}
	if err := c.Kube.Delete(ctx, path); err != nil {
		return fmt.Errorf("delete node: %w", err)
	}
	return nil
}

func (c *Controller) findVM(ctx context.Context, vmid int) (*pve.VM, error) {
	vms, err := c.Cloud.VMsWithTag(ctx, ManagedTag)
	if err != nil {
		return nil, fmt.Errorf("list Proxmox VMs: %w", err)
	}
	for i := range vms {
		if vms[i].VMID == vmid {
			return &vms[i], nil
		}
	}
	return nil, nil
}

// replacePoolWorker removes the machine; its NodePool makes a new one from
// the current template. Done when the pool is complete again.
func (c *Controller) replacePoolWorker(ctx context.Context, r *NodeReplacement) error {
	name, pool := r.Spec.NodeName, r.Status.Pool
	if !r.Status.Destroyed {
		vms, err := c.Cloud.VMsWithTag(ctx, PoolTag(pool))
		if err != nil {
			return fmt.Errorf("list Proxmox VMs: %w", err)
		}
		c.mu.Lock()
		c.inflight[name] = PhaseDeleting
		c.mu.Unlock()
		defer func() {
			c.mu.Lock()
			delete(c.inflight, name)
			c.mu.Unlock()
		}()
		if err := c.drainStrict(ctx, name); err != nil {
			return err
		}
		for _, vm := range vms {
			if vm.Name == name {
				if err := c.Cloud.Destroy(ctx, vm.Node, vm.VMID); err != nil {
					return fmt.Errorf("destroy VM %d: %w", vm.VMID, err)
				}
			}
		}
		r.Status.Destroyed = true
		c.setReplacement(ctx, r, ReplaceCreating, "NodePool "+pool+" makes a new worker from the current template")
	}
	err := c.waitFor(ctx, c.BootTimeout+c.JoinTimeout, func() bool {
		var p NodePool
		if err := c.Kube.Get(ctx, poolsPath+"/"+pool, &p); err != nil {
			return kube.IsNotFound(err)
		}
		var nodes kube.NodeList
		if err := c.Kube.Get(ctx, "/api/v1/nodes", &nodes); err != nil {
			return false
		}
		ready := 0
		for i := range nodes.Items {
			if n := &nodes.Items[i]; n.Metadata.Labels[PoolLabel] == pool && n.Ready() {
				ready++
			}
		}
		return ready >= p.Spec.Replicas
	})
	if err != nil {
		return fmt.Errorf("NodePool %s is not complete again: %w", pool, err)
	}
	return nil
}

// replaceFixedWorker makes a worker of cluster.yml again: same name, VMID,
// Proxmox node, address and size, from the current template.
func (c *Controller) replaceFixedWorker(ctx context.Context, r *NodeReplacement) error {
	name, m, t := r.Spec.NodeName, r.Status.Machine, c.FixedTemplate
	vm, err := c.findVM(ctx, m.VMID)
	if err != nil {
		return err
	}
	if vm != nil && vm.Name != name {
		return errRefused{fmt.Sprintf("VMID %d now belongs to %s, not to %s", m.VMID, vm.Name, name)}
	}
	if !r.Status.Destroyed {
		if err := c.drainStrict(ctx, name); err != nil {
			return err
		}
		if vm != nil {
			if err := c.Cloud.Destroy(ctx, vm.Node, vm.VMID); err != nil {
				return fmt.Errorf("destroy VM %d: %w", vm.VMID, err)
			}
		}
		r.Status.Destroyed = true
		c.setReplacement(ctx, r, ReplaceCreating, fmt.Sprintf("cloning template %d", t.VMID))
	} else {
		// A new machine from an earlier try that did not join: start clean.
		_ = c.Kube.Delete(ctx, "/api/v1/nodes/"+name)
		if vm != nil {
			if err := c.Cloud.Destroy(ctx, vm.Node, vm.VMID); err != nil {
				return fmt.Errorf("destroy the unfinished VM %d: %w", vm.VMID, err)
			}
		}
		c.setReplacement(ctx, r, ReplaceCreating, fmt.Sprintf("cloning template %d", t.VMID))
	}

	c.cloneMu.Lock()
	err = c.Cloud.Clone(ctx, pve.CloneSpec{
		SourceNode: t.Node, TemplateID: t.VMID, NewID: m.VMID, Name: name,
		TargetNode: m.PVENode, Storage: t.Storage, Pool: t.Pool, Full: true,
	})
	c.cloneMu.Unlock()
	if err != nil {
		return fmt.Errorf("clone template %d: %w", t.VMID, err)
	}
	cfg := map[string]string{"agent": "1", "onboot": "1"}
	for k, v := range m.Config {
		cfg[k] = v
	}
	if err := c.Cloud.SetConfig(ctx, m.PVENode, m.VMID, cfg); err != nil {
		return fmt.Errorf("configure VM: %w", err)
	}
	if m.DiskSize != "" {
		if err := c.Cloud.ResizeDisk(ctx, m.PVENode, m.VMID, "scsi0", m.DiskSize); err != nil {
			return fmt.Errorf("resize disk: %w", err)
		}
	}
	if err := c.Cloud.Start(ctx, m.PVENode, m.VMID); err != nil {
		return fmt.Errorf("start VM: %w", err)
	}
	if err := c.waitFor(ctx, c.BootTimeout, func() bool { return c.Cloud.AgentReady(ctx, m.PVENode, m.VMID) }); err != nil {
		return fmt.Errorf("wait for the guest agent: %w", err)
	}

	c.setReplacement(ctx, r, ReplaceJoining, "joining the cluster")
	endpoint, err := c.apiEndpoint(ctx)
	if err != nil {
		return fmt.Errorf("API endpoint: %w", err)
	}
	caHash, err := c.caHash(ctx)
	if err != nil {
		return fmt.Errorf("CA hash: %w", err)
	}
	tokenID, token, err := c.createBootstrapToken(ctx, name)
	if err != nil {
		return fmt.Errorf("bootstrap token: %w", err)
	}
	defer func() {
		_ = c.Kube.Delete(context.WithoutCancel(ctx), "/api/v1/namespaces/kube-system/secrets/bootstrap-token-"+tokenID)
	}()
	res, err := c.Cloud.Exec(ctx, m.PVENode, m.VMID, []string{c.JoinCommand,
		"--endpoint", endpoint, "--token", token, "--ca-hash", caHash, "--node-name", name})
	if err != nil {
		return fmt.Errorf("run kubeadm join: %w", err)
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("kubeadm join: exit %d: %s", res.ExitCode, lastLines(res.Stderr+res.Stdout, 8))
	}
	err = c.waitFor(ctx, c.JoinTimeout, func() bool {
		var n kube.Node
		return c.Kube.Get(ctx, "/api/v1/nodes/"+name, &n) == nil && n.Ready()
	})
	if err != nil {
		return fmt.Errorf("wait for node Ready: %w", err)
	}
	labels := map[string]any{"metadata": map[string]any{"labels": map[string]any{"node-role.kubernetes.io/worker": ""}}}
	if err := c.Kube.MergePatch(ctx, "/api/v1/nodes/"+name, labels, nil); err != nil {
		c.Log.Warn("label node", "name", name, "err", err)
	}
	return nil
}

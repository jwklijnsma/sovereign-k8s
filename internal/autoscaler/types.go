// Package autoscaler runs NodePools: groups of Kubernetes worker VMs on
// Proxmox VE that are created and deleted on demand. A NodePool works like an
// OpenShift MachineSet: spec.replicas is the number of workers you want (set
// it from the console or with kubectl scale), and the optional autoscaling
// block lets the controller change spec.replicas itself between min and max
// when pods can't be scheduled or workers sit idle.
package autoscaler

import (
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
)

// API coordinates of the NodePool custom resource.
const (
	Group      = "sk8s.io"
	Version    = "v1alpha1"
	Plural     = "nodepools"
	PoolLabel  = "sk8s.io/nodepool"
	ManagedTag = "sk8s"

	// AnnotationDeleteMachine on a Node picks it for the next scale-down.
	AnnotationDeleteMachine = "sk8s.io/delete-machine"
	// AnnotationScaleDownDisabled on a Node keeps the autoscaler from removing it.
	AnnotationScaleDownDisabled = "sk8s.io/scale-down-disabled"
	// AnnotationSafeToEvict on a Pod lets the autoscaler move a pod with local storage.
	AnnotationSafeToEvict = "sk8s.io/safe-to-evict"
)

// PoolTag is the Proxmox tag of every VM in a pool.
func PoolTag(pool string) string { return "sk8s-pool-" + pool }

// NodePool is the custom resource.
type NodePool struct {
	APIVersion string          `json:"apiVersion,omitempty"`
	Kind       string          `json:"kind,omitempty"`
	Metadata   kube.ObjectMeta `json:"metadata"`
	Spec       NodePoolSpec    `json:"spec"`
	Status     NodePoolStatus  `json:"status,omitempty"`
}

// NodePoolList is a list of NodePools.
type NodePoolList struct {
	Items []NodePool `json:"items"`
}

// NodePoolSpec is what the pool should look like.
type NodePoolSpec struct {
	Replicas    int          `json:"replicas"`
	Autoscaling *Autoscaling `json:"autoscaling,omitempty"`
	Template    VMTemplate   `json:"template"`
	// Priority orders pools when several could take a pending pod (higher first).
	Priority int `json:"priority,omitempty"`
}

// Autoscaling lets the controller set spec.replicas.
type Autoscaling struct {
	Enabled     bool `json:"enabled"`
	MinReplicas int  `json:"minReplicas"`
	MaxReplicas int  `json:"maxReplicas"`
	// ScaleDownUnneededMinutes: how long a worker must be under the
	// utilization threshold before it is removed (default 10).
	ScaleDownUnneededMinutes int `json:"scaleDownUnneededMinutes,omitempty"`
	// ScaleDownUtilizationThreshold: requested/allocatable below which a
	// worker counts as unneeded, as a percentage (default 50).
	ScaleDownUtilizationPercent int `json:"scaleDownUtilizationPercent,omitempty"`
	// ScaleUpCooldownSeconds between two scale-ups (default 60).
	ScaleUpCooldownSeconds int `json:"scaleUpCooldownSeconds,omitempty"`
}

// VMTemplate says how a worker VM is made in Proxmox.
type VMTemplate struct {
	TemplateVMID int    `json:"templateVMID"`
	TemplateNode string `json:"templateNode"`
	// Placement: Proxmox nodes to spread workers over (round-robin). Empty =
	// the template's node. Other nodes need shared storage (Ceph, NFS).
	Placement   []string `json:"placement,omitempty"`
	Storage     string   `json:"storage,omitempty"`
	LinkedClone bool     `json:"linkedClone,omitempty"`
	Pool        string   `json:"pool,omitempty"`
	NamePrefix  string   `json:"namePrefix,omitempty"`
	// VMIDRange keeps the pool's VMs in a block of VMIDs (empty = the
	// cluster's next free VMID).
	VMIDRange VMIDRange         `json:"vmidRange,omitempty"`
	Cores     int               `json:"cores"`
	MemoryMiB int               `json:"memoryMiB"`
	DiskSize  string            `json:"diskSize,omitempty"`
	Network   Network           `json:"network"`
	Labels    map[string]string `json:"labels,omitempty"`
	Taints    []kube.Taint      `json:"taints,omitempty"`
}

// VMIDRange is an inclusive range of Proxmox VMIDs.
type VMIDRange struct {
	First int `json:"first,omitempty"`
	Last  int `json:"last,omitempty"`
}

// Network is the static addressing of pool workers (cloud-init ipconfig0).
type Network struct {
	CIDR         string   `json:"cidr"`
	Gateway      string   `json:"gateway"`
	RangeStart   string   `json:"rangeStart"`
	RangeEnd     string   `json:"rangeEnd"`
	Nameservers  []string `json:"nameservers,omitempty"`
	SearchDomain string   `json:"searchDomain,omitempty"`
}

// NodePoolStatus is reported by the controller.
type NodePoolStatus struct {
	Replicas      int        `json:"replicas"`
	ReadyReplicas int        `json:"readyReplicas"`
	Machines      []Machine  `json:"machines,omitempty"`
	LastScaleUp   *time.Time `json:"lastScaleUp,omitempty"`
	LastScaleDown *time.Time `json:"lastScaleDown,omitempty"`
	Message       string     `json:"message,omitempty"`
}

// Machine is one worker VM.
type Machine struct {
	Name    string `json:"name"`
	VMID    int    `json:"vmid"`
	PVENode string `json:"pveNode"`
	IP      string `json:"ip,omitempty"`
	Phase   string `json:"phase"` // Provisioning, Running, Deleting, Failed
	Message string `json:"message,omitempty"`
}

// Machine phases.
const (
	PhaseProvisioning = "Provisioning"
	PhaseRunning      = "Running"
	PhaseDeleting     = "Deleting"
	PhaseFailed       = "Failed"
)

func (a *Autoscaling) unneeded() time.Duration {
	if a == nil || a.ScaleDownUnneededMinutes <= 0 {
		return 10 * time.Minute
	}
	return time.Duration(a.ScaleDownUnneededMinutes) * time.Minute
}

func (a *Autoscaling) threshold() float64 {
	if a == nil || a.ScaleDownUtilizationPercent <= 0 {
		return 0.5
	}
	return float64(a.ScaleDownUtilizationPercent) / 100
}

func (a *Autoscaling) cooldown() time.Duration {
	if a == nil || a.ScaleUpCooldownSeconds <= 0 {
		return time.Minute
	}
	return time.Duration(a.ScaleUpCooldownSeconds) * time.Second
}

// Validate checks a pool spec before the controller acts on it.
func (p *NodePool) Validate() error {
	t := p.Spec.Template
	switch {
	case p.Spec.Replicas < 0:
		return fmt.Errorf("spec.replicas must be >= 0")
	case t.TemplateVMID <= 0 || t.TemplateNode == "":
		return fmt.Errorf("spec.template.templateVMID and templateNode are required")
	case t.VMIDRange.First != 0 && (t.VMIDRange.First < 100 || t.VMIDRange.Last < t.VMIDRange.First):
		return fmt.Errorf("spec.template.vmidRange: first must be >= 100 and last >= first")
	case t.Cores <= 0 || t.MemoryMiB <= 0:
		return fmt.Errorf("spec.template.cores and memoryMiB are required")
	}
	if a := p.Spec.Autoscaling; a != nil && a.Enabled {
		if a.MinReplicas < 0 || a.MaxReplicas < a.MinReplicas {
			return fmt.Errorf("autoscaling: need 0 <= minReplicas <= maxReplicas")
		}
	}
	if _, err := t.Network.prefix(); err != nil {
		return err
	}
	if _, _, err := t.Network.bounds(); err != nil {
		return err
	}
	return nil
}

func (n Network) prefix() (netip.Prefix, error) {
	p, err := netip.ParsePrefix(n.CIDR)
	if err != nil {
		return p, fmt.Errorf("spec.template.network.cidr: %w", err)
	}
	return p.Masked(), nil
}

func (n Network) bounds() (netip.Addr, netip.Addr, error) {
	pfx, err := n.prefix()
	if err != nil {
		return netip.Addr{}, netip.Addr{}, err
	}
	s, err1 := netip.ParseAddr(n.RangeStart)
	e, err2 := netip.ParseAddr(n.RangeEnd)
	if err1 != nil || err2 != nil || !pfx.Contains(s) || !pfx.Contains(e) || e.Less(s) {
		return s, e, fmt.Errorf("spec.template.network: rangeStart/rangeEnd must be addresses inside %s, start <= end", n.CIDR)
	}
	return s, e, nil
}

// AllocateIP returns the first address in the pool range not in used.
func (n Network) AllocateIP(used map[string]bool) (string, error) {
	s, e, err := n.bounds()
	if err != nil {
		return "", err
	}
	for a := s; ; a = a.Next() {
		if !used[a.String()] && a.String() != n.Gateway {
			return a.String(), nil
		}
		if a == e {
			break
		}
	}
	return "", fmt.Errorf("no free address left in %s-%s", n.RangeStart, n.RangeEnd)
}

// IPConfig is the cloud-init ipconfig0 value for ip.
func (n Network) IPConfig(ip string) string {
	pfx, _ := n.prefix()
	s := fmt.Sprintf("ip=%s/%d", ip, pfx.Bits())
	if n.Gateway != "" {
		s += ",gw=" + n.Gateway
	}
	return s
}

// IPFromConfig reads the address back out of an ipconfig0 value.
func IPFromConfig(ipconfig string) string {
	for _, part := range strings.Split(ipconfig, ",") {
		if v, ok := strings.CutPrefix(part, "ip="); ok {
			ip, _, _ := strings.Cut(v, "/")
			return ip
		}
	}
	return ""
}

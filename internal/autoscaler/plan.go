package autoscaler

import (
	"sort"
	"time"

	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
)

// Shape is what one new worker of a pool can hold.
type Shape struct {
	MilliCPU int64
	MemBytes int64
	Pods     int
	Labels   map[string]string
	Taints   []kube.Taint
}

// ShapeFor estimates the allocatable resources of a new worker: the VM size
// minus what kubelet, containerd and the OS keep for themselves. When a Ready
// worker of the pool exists, its real allocatable is used instead.
func ShapeFor(p *NodePool, sample *kube.Node) Shape {
	t := p.Spec.Template
	s := Shape{
		MilliCPU: int64(t.Cores)*1000 - 200,
		MemBytes: int64(t.MemoryMiB)<<20 - max(int64(1)<<30, int64(t.MemoryMiB)<<20/10),
		Pods:     110,
		Labels:   map[string]string{},
		Taints:   t.Taints,
	}
	if sample != nil {
		if v := kube.ParseCPU(sample.Status.Allocatable["cpu"]); v > 0 {
			s.MilliCPU = v
		}
		if v := kube.ParseMemory(sample.Status.Allocatable["memory"]); v > 0 {
			s.MemBytes = v
		}
	}
	s.MilliCPU = max(s.MilliCPU, 100)
	s.MemBytes = max(s.MemBytes, 256<<20)
	for k, v := range t.Labels {
		s.Labels[k] = v
	}
	s.Labels[PoolLabel] = p.Metadata.Name
	s.Labels["node-role.kubernetes.io/worker"] = ""
	s.Labels["kubernetes.io/os"] = "linux"
	s.Labels["kubernetes.io/arch"] = "amd64"
	return s
}

// Fits reports whether pod could run on an empty worker of this shape:
// resources, nodeSelector and taints. (Affinity and topology spread are not
// evaluated; the scheduler has the final say once the node exists.)
func (s Shape) Fits(pod *kube.Pod) bool {
	cpu, mem := pod.Requests()
	if cpu > s.MilliCPU || mem > s.MemBytes {
		return false
	}
	for k, v := range pod.Spec.NodeSelector {
		if got, ok := s.Labels[k]; !ok || got != v {
			return false
		}
	}
	for _, t := range s.Taints {
		if t.Effect != "NoSchedule" && t.Effect != "NoExecute" {
			continue
		}
		if !tolerates(pod.Spec.Tolerations, t) {
			return false
		}
	}
	return true
}

func tolerates(tols []kube.Toleration, t kube.Taint) bool {
	for _, tol := range tols {
		if tol.Effect != "" && tol.Effect != t.Effect {
			continue
		}
		if tol.Operator == "Exists" && (tol.Key == "" || tol.Key == t.Key) {
			return true
		}
		if tol.Key == t.Key && tol.Value == t.Value {
			return true
		}
	}
	return false
}

// NodesNeeded bin-packs pods (first-fit decreasing on CPU, then memory) onto
// new workers of shape s and returns how many workers that takes.
func NodesNeeded(s Shape, pods []*kube.Pod) int {
	type bin struct {
		cpu, mem int64
		n        int
	}
	sorted := append([]*kube.Pod(nil), pods...)
	sort.SliceStable(sorted, func(i, j int) bool {
		ci, mi := sorted[i].Requests()
		cj, mj := sorted[j].Requests()
		if ci != cj {
			return ci > cj
		}
		return mi > mj
	})
	var bins []bin
	for _, p := range sorted {
		cpu, mem := p.Requests()
		placed := false
		for i := range bins {
			b := &bins[i]
			if b.cpu+cpu <= s.MilliCPU && b.mem+mem <= s.MemBytes && b.n < s.Pods {
				b.cpu += cpu
				b.mem += mem
				b.n++
				placed = true
				break
			}
		}
		if !placed {
			bins = append(bins, bin{cpu, mem, 1})
		}
	}
	return len(bins)
}

// Utilization is requested/allocatable of a node, the higher of CPU and
// memory, counting only pods that are not DaemonSet or mirror pods.
func Utilization(node *kube.Node, pods []kube.Pod) float64 {
	acpu := kube.ParseCPU(node.Status.Allocatable["cpu"])
	amem := kube.ParseMemory(node.Status.Allocatable["memory"])
	var cpu, mem int64
	for i := range pods {
		p := &pods[i]
		if p.OwnedByDaemonSet() || p.Mirror() || p.Status.Phase == "Succeeded" || p.Status.Phase == "Failed" {
			continue
		}
		c, m := p.Requests()
		cpu += c
		mem += m
	}
	u := 0.0
	if acpu > 0 {
		u = float64(cpu) / float64(acpu)
	}
	if amem > 0 {
		u = max(u, float64(mem)/float64(amem))
	}
	return u
}

// Movable reports whether every pod on the node can be evicted elsewhere:
// owned by a controller (not a bare pod), and no local storage unless the
// pod carries sk8s.io/safe-to-evict=true. It returns the blocking pod.
func Movable(pods []kube.Pod) (bool, string) {
	for i := range pods {
		p := &pods[i]
		if p.OwnedByDaemonSet() || p.Mirror() || p.Status.Phase == "Succeeded" || p.Status.Phase == "Failed" {
			continue
		}
		if p.Metadata.Annotations[AnnotationSafeToEvict] == "true" {
			continue
		}
		if p.Metadata.Annotations[AnnotationSafeToEvict] == "false" {
			return false, p.Metadata.Namespace + "/" + p.Metadata.Name + " (safe-to-evict=false)"
		}
		if len(p.Metadata.OwnerReferences) == 0 {
			return false, p.Metadata.Namespace + "/" + p.Metadata.Name + " (not managed by a controller)"
		}
		for _, v := range p.Spec.Volumes {
			if v.EmptyDir != nil || v.HostPath != nil {
				return false, p.Metadata.Namespace + "/" + p.Metadata.Name + " (local storage)"
			}
		}
	}
	return true, ""
}

// UnneededTracker remembers since when each node has been unneeded.
type UnneededTracker struct {
	since map[string]time.Time
}

// Observe records whether node is unneeded now and returns for how long it
// has been unneeded without a break.
func (u *UnneededTracker) Observe(node string, unneeded bool, now time.Time) time.Duration {
	if u.since == nil {
		u.since = map[string]time.Time{}
	}
	if !unneeded {
		delete(u.since, node)
		return 0
	}
	t, ok := u.since[node]
	if !ok {
		u.since[node] = now
		return 0
	}
	return now.Sub(t)
}

// Forget drops nodes that no longer exist.
func (u *UnneededTracker) Forget(keep map[string]bool) {
	for n := range u.since {
		if !keep[n] {
			delete(u.since, n)
		}
	}
}

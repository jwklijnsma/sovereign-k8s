package kube

import (
	"strconv"
	"strings"
	"time"
)

// ObjectMeta holds the metadata fields sovereign-k8s reads or writes.
type ObjectMeta struct {
	Name              string            `json:"name,omitempty"`
	Namespace         string            `json:"namespace,omitempty"`
	UID               string            `json:"uid,omitempty"`
	ResourceVersion   string            `json:"resourceVersion,omitempty"`
	Labels            map[string]string `json:"labels,omitempty"`
	Annotations       map[string]string `json:"annotations,omitempty"`
	CreationTimestamp *time.Time        `json:"creationTimestamp,omitempty"`
	DeletionTimestamp *time.Time        `json:"deletionTimestamp,omitempty"`
	OwnerReferences   []OwnerRef        `json:"ownerReferences,omitempty"`
}

// OwnerRef is a metadata.ownerReferences entry.
type OwnerRef struct {
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Controller *bool  `json:"controller,omitempty"`
}

// ResourceList maps "cpu"/"memory" to quantity strings.
type ResourceList map[string]string

// Container is the part of a container spec the autoscaler needs.
type Container struct {
	Name      string `json:"name"`
	Image     string `json:"image"`
	Resources struct {
		Requests ResourceList `json:"requests,omitempty"`
	} `json:"resources"`
	// RestartPolicy "Always" on an init container makes it a sidecar.
	RestartPolicy string `json:"restartPolicy,omitempty"`
}

// Toleration is a pod toleration.
type Toleration struct {
	Key      string `json:"key,omitempty"`
	Operator string `json:"operator,omitempty"`
	Value    string `json:"value,omitempty"`
	Effect   string `json:"effect,omitempty"`
}

// Pod is a trimmed core/v1 Pod.
type Pod struct {
	Metadata ObjectMeta `json:"metadata"`
	Spec     struct {
		NodeName       string            `json:"nodeName,omitempty"`
		NodeSelector   map[string]string `json:"nodeSelector,omitempty"`
		Containers     []Container       `json:"containers"`
		InitContainers []Container       `json:"initContainers,omitempty"`
		Tolerations    []Toleration      `json:"tolerations,omitempty"`
		Volumes        []struct {
			Name     string    `json:"name"`
			EmptyDir *struct{} `json:"emptyDir,omitempty"`
			HostPath *struct{} `json:"hostPath,omitempty"`
		} `json:"volumes,omitempty"`
	} `json:"spec"`
	Status struct {
		Phase      string `json:"phase"`
		Conditions []struct {
			Type    string `json:"type"`
			Status  string `json:"status"`
			Reason  string `json:"reason,omitempty"`
			Message string `json:"message,omitempty"`
		} `json:"conditions,omitempty"`
	} `json:"status"`
}

// PodList is a core/v1 PodList.
type PodList struct {
	Items []Pod `json:"items"`
}

// Unschedulable reports whether the scheduler gave up on the pod.
func (p *Pod) Unschedulable() bool {
	if p.Spec.NodeName != "" || p.Status.Phase != "Pending" {
		return false
	}
	for _, c := range p.Status.Conditions {
		if c.Type == "PodScheduled" && c.Status == "False" && c.Reason == "Unschedulable" {
			return true
		}
	}
	return false
}

// OwnedByDaemonSet reports whether a DaemonSet runs the pod (those never
// block a scale-down and never ask for a new node).
func (p *Pod) OwnedByDaemonSet() bool {
	for _, o := range p.Metadata.OwnerReferences {
		if o.Kind == "DaemonSet" {
			return true
		}
	}
	return false
}

// Mirror reports whether the pod is a static (mirror) pod.
func (p *Pod) Mirror() bool {
	_, ok := p.Metadata.Annotations["kubernetes.io/config.mirror"]
	return ok
}

// Requests sums the pod's CPU (millicores) and memory (bytes) requests the
// way the scheduler does, sidecar init containers included.
func (p *Pod) Requests() (milliCPU, memBytes int64) {
	// Like the scheduler: sidecars (init containers with restartPolicy
	// Always) keep running and add up; a plain init container runs alone,
	// next to the sidecars started before it.
	var sideCPU, sideMem, initCPU, initMem int64
	for _, c := range p.Spec.InitContainers {
		cpu, mem := ParseCPU(c.Resources.Requests["cpu"]), ParseMemory(c.Resources.Requests["memory"])
		if c.RestartPolicy == "Always" {
			sideCPU += cpu
			sideMem += mem
			initCPU = max(initCPU, sideCPU)
			initMem = max(initMem, sideMem)
			continue
		}
		initCPU = max(initCPU, sideCPU+cpu)
		initMem = max(initMem, sideMem+mem)
	}
	for _, c := range p.Spec.Containers {
		milliCPU += ParseCPU(c.Resources.Requests["cpu"])
		memBytes += ParseMemory(c.Resources.Requests["memory"])
	}
	return max(milliCPU+sideCPU, initCPU), max(memBytes+sideMem, initMem)
}

// Taint is a node taint.
type Taint struct {
	Key    string `json:"key"`
	Value  string `json:"value,omitempty"`
	Effect string `json:"effect"`
}

// Node is a trimmed core/v1 Node.
type Node struct {
	Metadata ObjectMeta `json:"metadata"`
	Spec     struct {
		Unschedulable bool    `json:"unschedulable,omitempty"`
		Taints        []Taint `json:"taints,omitempty"`
		ProviderID    string  `json:"providerID,omitempty"`
	} `json:"spec"`
	Status struct {
		Allocatable ResourceList `json:"allocatable,omitempty"`
		Conditions  []struct {
			Type   string `json:"type"`
			Status string `json:"status"`
		} `json:"conditions,omitempty"`
		Addresses []struct {
			Type    string `json:"type"`
			Address string `json:"address"`
		} `json:"addresses,omitempty"`
	} `json:"status"`
}

// NodeList is a core/v1 NodeList.
type NodeList struct {
	Items []Node `json:"items"`
}

// Ready reports the node's Ready condition.
func (n *Node) Ready() bool {
	for _, c := range n.Status.Conditions {
		if c.Type == "Ready" {
			return c.Status == "True"
		}
	}
	return false
}

// ParseCPU turns a CPU quantity ("250m", "2", "0.5") into millicores.
func ParseCPU(q string) int64 {
	q = strings.TrimSpace(q)
	if q == "" {
		return 0
	}
	if strings.HasSuffix(q, "m") {
		v, _ := strconv.ParseInt(strings.TrimSuffix(q, "m"), 10, 64)
		return v
	}
	f, err := strconv.ParseFloat(q, 64)
	if err != nil {
		return 0
	}
	return int64(f*1000 + 0.5)
}

var memSuffix = []struct {
	s string
	m float64
}{
	{"Ki", 1 << 10}, {"Mi", 1 << 20}, {"Gi", 1 << 30}, {"Ti", 1 << 40},
	{"k", 1e3}, {"M", 1e6}, {"G", 1e9}, {"T", 1e12},
}

// ParseMemory turns a memory quantity ("512Mi", "1G", "1048576") into bytes.
func ParseMemory(q string) int64 {
	q = strings.TrimSpace(q)
	if q == "" {
		return 0
	}
	for _, s := range memSuffix {
		if strings.HasSuffix(q, s.s) {
			f, err := strconv.ParseFloat(strings.TrimSuffix(q, s.s), 64)
			if err != nil {
				return 0
			}
			return int64(f * s.m)
		}
	}
	f, err := strconv.ParseFloat(q, 64)
	if err != nil {
		return 0
	}
	return int64(f)
}

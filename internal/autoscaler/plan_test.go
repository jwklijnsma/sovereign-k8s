package autoscaler

import (
	"testing"

	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
)

func pod(cpu, mem string) *kube.Pod {
	p := &kube.Pod{}
	c := kube.Container{Name: "c"}
	c.Resources.Requests = kube.ResourceList{"cpu": cpu, "memory": mem}
	p.Spec.Containers = []kube.Container{c}
	return p
}

func TestNodesNeeded(t *testing.T) {
	s := Shape{MilliCPU: 4000, MemBytes: 8 << 30, Pods: 110}
	pods := []*kube.Pod{pod("3", "1Gi"), pod("3", "1Gi"), pod("1", "1Gi"), pod("1", "1Gi")}
	if n := NodesNeeded(s, pods); n != 2 {
		t.Fatalf("got %d, want 2", n)
	}
	if n := NodesNeeded(s, nil); n != 0 {
		t.Fatalf("got %d, want 0", n)
	}
}

func TestFitsSelectorAndTaints(t *testing.T) {
	np := &NodePool{Metadata: kube.ObjectMeta{Name: "gpu"}}
	np.Spec.Template = VMTemplate{Cores: 4, MemoryMiB: 8192, Labels: map[string]string{"gpu": "yes"},
		Taints: []kube.Taint{{Key: "gpu", Value: "yes", Effect: "NoSchedule"}}}
	s := ShapeFor(np, nil)
	p := pod("1", "1Gi")
	if s.Fits(p) {
		t.Fatal("pod without toleration must not fit a tainted pool")
	}
	p.Spec.Tolerations = []kube.Toleration{{Key: "gpu", Operator: "Equal", Value: "yes", Effect: "NoSchedule"}}
	if !s.Fits(p) {
		t.Fatal("tolerating pod should fit")
	}
	p.Spec.NodeSelector = map[string]string{"gpu": "no"}
	if s.Fits(p) {
		t.Fatal("nodeSelector mismatch must not fit")
	}
	p.Spec.NodeSelector = map[string]string{PoolLabel: "gpu"}
	if !s.Fits(p) {
		t.Fatal("selecting the pool label should fit")
	}
}

func TestQuantities(t *testing.T) {
	cases := map[string]int64{"250m": 250, "2": 2000, "0.5": 500, "": 0}
	for q, want := range cases {
		if got := kube.ParseCPU(q); got != want {
			t.Errorf("ParseCPU(%q) = %d, want %d", q, got, want)
		}
	}
	mem := map[string]int64{"512Mi": 512 << 20, "1Gi": 1 << 30, "1G": 1e9, "1000": 1000}
	for q, want := range mem {
		if got := kube.ParseMemory(q); got != want {
			t.Errorf("ParseMemory(%q) = %d, want %d", q, got, want)
		}
	}
}

func TestAllocateIP(t *testing.T) {
	n := Network{CIDR: "192.168.1.0/24", Gateway: "192.168.1.101", RangeStart: "192.168.1.100", RangeEnd: "192.168.1.103"}
	ip, err := n.AllocateIP(map[string]bool{"192.168.1.100": true})
	if err != nil || ip != "192.168.1.102" {
		t.Fatalf("got %s %v, want 192.168.1.102 (gateway skipped)", ip, err)
	}
	if _, err := n.AllocateIP(map[string]bool{"192.168.1.100": true, "192.168.1.102": true, "192.168.1.103": true}); err == nil {
		t.Fatal("expected range exhausted")
	}
	if got := IPFromConfig(n.IPConfig("192.168.1.102")); got != "192.168.1.102" {
		t.Fatalf("round trip: %s", got)
	}
}

func TestMovable(t *testing.T) {
	p := *pod("1", "1Gi")
	p.Metadata.Namespace, p.Metadata.Name = "a", "bare"
	if ok, _ := Movable([]kube.Pod{p}); ok {
		t.Fatal("bare pod is not movable")
	}
	p.Metadata.OwnerReferences = []kube.OwnerRef{{Kind: "ReplicaSet", Name: "x"}}
	if ok, _ := Movable([]kube.Pod{p}); !ok {
		t.Fatal("ReplicaSet pod is movable")
	}
}

package kube

import (
	"encoding/json"
	"testing"
)

func TestParseCPU(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want int64
	}{
		{"", 0},
		{"  ", 0},
		{"250m", 250},
		{"1", 1000},
		{"2", 2000},
		{"0.5", 500},
		{"1.5", 1500},
		{"0.0015", 2}, // rounds to the nearest millicore
		{" 100m ", 100},
		{"abc", 0},
		{"xm", 0},
	} {
		if got := ParseCPU(tc.in); got != tc.want {
			t.Errorf("ParseCPU(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestParseMemory(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want int64
	}{
		{"", 0},
		{"1048576", 1 << 20},
		{"1Ki", 1 << 10},
		{"512Mi", 512 << 20},
		{"2Gi", 2 << 30},
		{"1Ti", 1 << 40},
		{"1k", 1000},
		{"1M", 1_000_000},
		{"1.5G", 1_500_000_000},
		{"1T", 1_000_000_000_000},
		{" 64Mi ", 64 << 20},
		{"Mi", 0},
		{"tenGi", 0},
		{"lots", 0},
	} {
		if got := ParseMemory(tc.in); got != tc.want {
			t.Errorf("ParseMemory(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

// The parsers read user input from pod specs; they must never panic.
func FuzzParseQuantities(f *testing.F) {
	for _, s := range []string{"", "250m", "1.5", "512Mi", "1G", "-1", "1e3", "NaN", "m", "Ki"} {
		f.Add(s)
	}
	f.Fuzz(func(_ *testing.T, s string) {
		_ = ParseCPU(s)
		_ = ParseMemory(s)
	})
}

func pod(t *testing.T, js string) *Pod {
	t.Helper()
	var p Pod
	if err := json.Unmarshal([]byte(js), &p); err != nil {
		t.Fatal(err)
	}
	return &p
}

func TestPodUnschedulable(t *testing.T) {
	for name, tc := range map[string]struct {
		js   string
		want bool
	}{
		"pending, scheduler gave up": {`{"status":{"phase":"Pending","conditions":[{"type":"PodScheduled","status":"False","reason":"Unschedulable"}]}}`, true},
		"pending, not tried yet":     {`{"status":{"phase":"Pending"}}`, false},
		"pending, other reason":      {`{"status":{"phase":"Pending","conditions":[{"type":"PodScheduled","status":"False","reason":"SchedulerError"}]}}`, false},
		"already bound to a node":    {`{"spec":{"nodeName":"w1"},"status":{"phase":"Pending","conditions":[{"type":"PodScheduled","status":"False","reason":"Unschedulable"}]}}`, false},
		"running":                    {`{"status":{"phase":"Running"}}`, false},
	} {
		if got := pod(t, tc.js).Unschedulable(); got != tc.want {
			t.Errorf("%s: Unschedulable() = %v, want %v", name, got, tc.want)
		}
	}
}

func TestPodOwnersAndMirror(t *testing.T) {
	ds := pod(t, `{"metadata":{"ownerReferences":[{"kind":"ReplicaSet","name":"a"},{"kind":"DaemonSet","name":"b"}]}}`)
	if !ds.OwnedByDaemonSet() {
		t.Error("DaemonSet owner not seen")
	}
	rs := pod(t, `{"metadata":{"ownerReferences":[{"kind":"ReplicaSet","name":"a"}]}}`)
	if rs.OwnedByDaemonSet() {
		t.Error("ReplicaSet pod reported as DaemonSet pod")
	}
	if rs.Mirror() {
		t.Error("plain pod reported as mirror pod")
	}
	static := pod(t, `{"metadata":{"annotations":{"kubernetes.io/config.mirror":"abc"}}}`)
	if !static.Mirror() {
		t.Error("mirror pod not seen")
	}
}

func TestPodRequests(t *testing.T) {
	// Sum of containers, but an init container that asks for more wins.
	p := pod(t, `{"spec":{
		"containers":[
			{"name":"a","resources":{"requests":{"cpu":"250m","memory":"128Mi"}}},
			{"name":"b","resources":{"requests":{"cpu":"0.5","memory":"256Mi"}}},
			{"name":"c"}
		],
		"initContainers":[
			{"name":"i1","resources":{"requests":{"cpu":"1","memory":"64Mi"}}},
			{"name":"i2","resources":{"requests":{"cpu":"100m","memory":"1Gi"}}}
		]}}`)
	cpu, mem := p.Requests()
	if cpu != 1000 {
		t.Errorf("cpu = %d, want 1000 (init container max)", cpu)
	}
	if mem != 1<<30 {
		t.Errorf("mem = %d, want 1Gi (init container max)", mem)
	}

	small := pod(t, `{"spec":{"containers":[{"name":"a","resources":{"requests":{"cpu":"2","memory":"2Gi"}}}],
		"initContainers":[{"name":"i","resources":{"requests":{"cpu":"1","memory":"1Gi"}}}]}}`)
	if cpu, mem := small.Requests(); cpu != 2000 || mem != 2<<30 {
		t.Errorf("Requests() = %d, %d; want 2000, 2Gi", cpu, mem)
	}

	if cpu, mem := (&Pod{}).Requests(); cpu != 0 || mem != 0 {
		t.Errorf("empty pod: %d, %d", cpu, mem)
	}
}

func TestNodeReady(t *testing.T) {
	for js, want := range map[string]bool{
		`{"status":{"conditions":[{"type":"MemoryPressure","status":"False"},{"type":"Ready","status":"True"}]}}`: true,
		`{"status":{"conditions":[{"type":"Ready","status":"False"}]}}`:                                           false,
		`{"status":{"conditions":[{"type":"Ready","status":"Unknown"}]}}`:                                         false,
		`{}`: false,
	} {
		var n Node
		if err := json.Unmarshal([]byte(js), &n); err != nil {
			t.Fatal(err)
		}
		if got := n.Ready(); got != want {
			t.Errorf("%s: Ready() = %v, want %v", js, got, want)
		}
	}
}

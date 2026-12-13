package autoscaler

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestScaleUpForPendingPod(t *testing.T) {
	api, cloud, ctl, done := setup()
	defer done()
	api.pools["workers"] = testPool("workers", 0, &Autoscaling{Enabled: true, MinReplicas: 0, MaxReplicas: 3})
	api.addPod("app", "web-1", "", "Pending", "1500m", true)
	api.addPod("app", "web-2", "", "Pending", "1500m", true)
	api.addPod("app", "huge", "", "Pending", "64", true) // never fits a 4-core worker

	if err := ctl.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := api.pool("workers").Spec.Replicas; got != 1 {
		t.Fatalf("replicas = %d, want 1 (two 1.5-core pods fit one 4-core worker)", got)
	}
	if err := waitUntil(func() bool {
		n, ok := api.node("workers-9002")
		return ok && n.Metadata.Labels[PoolLabel] == "workers"
	}); err != nil {
		t.Fatal("worker never joined and got labelled")
	}
	cloud.mu.Lock()
	argv := strings.Join(cloud.execs[0], " ")
	cfg := cloud.cfg[9002]
	cloud.mu.Unlock()
	for _, want := range []string{"--endpoint 192.168.1.50:6443", "--ca-hash sha256:", "--node-name workers-9002", "--token "} {
		if !strings.Contains(argv, want) {
			t.Errorf("join command %q lacks %q", argv, want)
		}
	}
	if cfg["ipconfig0"] != "ip=192.168.1.100/24,gw=192.168.1.1" {
		t.Errorf("ipconfig0 = %q", cfg["ipconfig0"])
	}
	if !strings.Contains(cfg["tags"], "sk8s-pool-workers") {
		t.Errorf("tags = %q", cfg["tags"])
	}
	if err := waitUntil(func() bool { api.mu.Lock(); defer api.mu.Unlock(); return len(api.secrets) == 0 }); err != nil {
		t.Error("bootstrap token not cleaned up")
	}
}

func TestReplicasRespectMax(t *testing.T) {
	api, _, ctl, done := setup()
	defer done()
	api.pools["w"] = testPool("w", 0, &Autoscaling{Enabled: true, MinReplicas: 0, MaxReplicas: 2})
	for i := 0; i < 6; i++ {
		api.addPod("app", "p"+string(rune('a'+i)), "", "Pending", "3", true)
	}
	if err := ctl.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := api.pool("w").Spec.Replicas; got != 2 {
		t.Fatalf("replicas = %d, want max 2", got)
	}
}

func TestMinReplicasWithoutLoad(t *testing.T) {
	api, cloud, ctl, done := setup()
	defer done()
	api.pools["w"] = testPool("w", 0, &Autoscaling{Enabled: true, MinReplicas: 1, MaxReplicas: 2})
	if err := ctl.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := api.pool("w").Spec.Replicas; got != 1 {
		t.Fatalf("replicas = %d, want min 1", got)
	}
	if err := waitUntil(func() bool { return cloud.count() == 1 }); err != nil {
		t.Fatal("no VM created for minReplicas")
	}
}

func TestManualScaleDown(t *testing.T) {
	api, cloud, ctl, done := setup()
	defer done()
	api.pools["w"] = testPool("w", 2, nil)
	if err := ctl.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := waitUntil(func() bool { _, a := api.node("w-9002"); _, b := api.node("w-9003"); return a && b }); err != nil {
		t.Fatal("two workers expected")
	}
	time.Sleep(50 * time.Millisecond)
	api.pools["w"] = mergePatch(api.pools["w"], map[string]any{"spec": map[string]any{"replicas": float64(1)}})
	if err := ctl.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := waitUntil(func() bool { return cloud.count() == 1 }); err != nil {
		t.Fatalf("still %d VMs", cloud.count())
	}
	if _, ok := api.node("w-9003"); ok {
		t.Error("newest worker w-9003 should have been removed")
	}
}

// testClock is a clock the test moves while the controller's create
// goroutines read it (a plain captured time.Time is a data race).
type testClock struct{ ns atomic.Int64 }

func newTestClock() *testClock {
	c := &testClock{}
	c.ns.Store(time.Now().UnixNano())
	return c
}
func (c *testClock) now() time.Time      { return time.Unix(0, c.ns.Load()) }
func (c *testClock) add(d time.Duration) { c.ns.Add(int64(d)) }

func TestAutoScaleDownIdleNode(t *testing.T) {
	api, cloud, ctl, done := setup()
	defer done()
	api.pools["w"] = testPool("w", 1, &Autoscaling{Enabled: true, MinReplicas: 0, MaxReplicas: 2, ScaleDownUnneededMinutes: 10})
	// Set before any goroutine runs: the controller reads both while it creates VMs.
	clk := newTestClock()
	ctl.now = clk.now
	ctl.JoinTimeout = time.Hour // the shifted clock must not mark the VM failed
	if err := ctl.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := waitUntil(func() bool { n, ok := api.node("w-9002"); return ok && n.Metadata.Labels[PoolLabel] == "w" }); err != nil {
		t.Fatal("worker expected")
	}
	time.Sleep(50 * time.Millisecond)
	_ = ctl.RunOnce(context.Background()) // starts the unneeded clock
	if api.pool("w").Spec.Replicas != 1 {
		t.Fatal("scaled down too early")
	}
	clk.add(11 * time.Minute)
	if err := ctl.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := api.pool("w").Spec.Replicas; got != 0 {
		t.Fatalf("replicas = %d, want 0", got)
	}
	if err := waitUntil(func() bool { return cloud.count() == 0 }); err != nil {
		t.Fatal("idle worker VM not deleted")
	}
}

func TestBusyNodeIsKept(t *testing.T) {
	api, _, ctl, done := setup()
	defer done()
	api.pools["w"] = testPool("w", 1, &Autoscaling{Enabled: true, MinReplicas: 0, MaxReplicas: 2, ScaleDownUnneededMinutes: 1})
	clk := newTestClock()
	ctl.now = clk.now
	ctl.JoinTimeout = time.Hour
	_ = ctl.RunOnce(context.Background())
	if err := waitUntil(func() bool { n, ok := api.node("w-9002"); return ok && n.Metadata.Labels[PoolLabel] == "w" }); err != nil {
		t.Fatal("worker expected")
	}
	time.Sleep(50 * time.Millisecond)
	api.addPod("app", "busy", "w-9002", "Running", "3", false) // 3 of 3.8 cores
	_ = ctl.RunOnce(context.Background())
	clk.add(5 * time.Minute)
	_ = ctl.RunOnce(context.Background())
	if got := api.pool("w").Spec.Replicas; got != 1 {
		t.Fatalf("busy worker removed: replicas = %d", got)
	}
}

func TestFailedJoinRollsBack(t *testing.T) {
	api, cloud, ctl, done := setup()
	defer done()
	cloud.joinErr = true
	api.pools["w"] = testPool("w", 1, nil)
	_ = ctl.RunOnce(context.Background())
	if err := waitUntil(func() bool { return ctl.Metrics.Get("sk8s_nodepool_failures_total", "w") == 1 }); err != nil {
		t.Fatal("failure not counted")
	}
	if cloud.count() != 0 {
		t.Fatalf("VM of a failed join left behind (%d)", cloud.count())
	}
}

func TestVMIDRange(t *testing.T) {
	api, _, ctl, done := setup()
	defer done()
	p := testPool("workers", 2, nil)
	tpl := p["spec"].(map[string]any)["template"].(map[string]any)
	tpl["vmidRange"] = map[string]any{"first": 4150, "last": 4199}
	api.pools["workers"] = p
	if err := ctl.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"workers-4150", "workers-4151"} {
		if err := waitUntil(func() bool { _, ok := api.node(name); return ok }); err != nil {
			t.Fatalf("%s never joined: VMIDs must come from the pool's range", name)
		}
	}
}

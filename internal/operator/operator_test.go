package operator

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func at() time.Time { return time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC) }

func deployment(ns, name, image string, want, ready int) kube.Object {
	return kube.Object{"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": map[string]any{"name": name, "namespace": ns, "generation": float64(1)},
		"spec":     map[string]any{"replicas": float64(want), "template": map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"name": "c", "image": image}}}}},
		"status":   map[string]any{"availableReplicas": float64(ready), "updatedReplicas": float64(ready), "observedGeneration": float64(1)}}
}

func payload(t *testing.T, name string, apply bool, objs ...kube.Object) kube.Object {
	b, _ := json.Marshal(objs)
	a := "true"
	if !apply {
		a = "false"
	}
	return kube.Object{"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{"name": "payload-" + name, "namespace": SystemNamespace, "labels": map[string]any{payloadLabel: "true"}},
		"data":     map[string]any{"name": name, "version": "1.0", "apply": a, "manifests.json": string(b)}}
}

func cond(o kube.Object, typ string) string { return condStatus(conditionsOf(o), typ) }

func TestPlatformAppliesAndReports(t *testing.T) {
	f, m := newFake(t)
	ctx := context.Background()
	f.put(kube.Object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "sk8s-release", "namespace": SystemNamespace},
		"data": map[string]any{"version": "2026.12.1", "kubernetes": "v1.37.4"}})
	cfg := kube.Object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "console-config", "namespace": "sk8s-console"}, "data": map[string]any{"a": "1"}}
	f.put(payload(t, "console", true, cfg, deployment("sk8s-console", "sk8s-console", "reg/sk8s/console:0.9.0", 2, 0)))
	// The live deployment is up: 2 of 2.
	p := &Platform{M: m, Log: quiet, Now: at}
	if err := p.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if f.get("sk8s-console/configmaps/console-config") == nil {
		t.Fatal("payload ConfigMap was not applied")
	}
	f.put(deployment("sk8s-console", "sk8s-console", "reg/sk8s/console:0.9.0", 2, 2))
	if err := p.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	co := f.get("clusteroperators/console")
	if co == nil || cond(co, "Available") != "True" || cond(co, "Degraded") != "False" {
		t.Fatalf("console operator: %v", co["status"])
	}
	if v := kube.Lookup(co, "status.versions").([]any)[0].(map[string]any)["version"]; v != "1.0" {
		t.Fatalf("version %v", v)
	}
	cv := f.get("clusterversions/version")
	if kube.Str(cv, "status.desired.version") != "2026.12.1" {
		t.Fatalf("cluster version %v", cv["status"])
	}
	// No control-plane pods in the fake: those operators are degraded, so the
	// history stays Partial and Failing is True.
	if cond(cv, "Failing") != "True" {
		t.Fatalf("expected Failing with no control plane pods: %v", cv["status"])
	}
	if co := f.get("clusteroperators/kube-apiserver"); co == nil || cond(co, "Available") != "False" {
		t.Fatal("kube-apiserver operator missing or wrongly available")
	}

	// Someone deletes the ConfigMap: the operator puts it back.
	f.mu.Lock()
	delete(f.objs, "sk8s-console/configmaps/console-config")
	f.mu.Unlock()
	if err := p.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if f.get("sk8s-console/configmaps/console-config") == nil {
		t.Fatal("drift was not repaired")
	}

	// Unmanaged: the operator leaves it alone.
	cv = f.get("clusterversions/version")
	cv["spec"] = map[string]any{"overrides": []any{map[string]any{"name": "console", "unmanaged": true}}}
	f.mu.Lock()
	delete(f.objs, "sk8s-console/configmaps/console-config")
	f.mu.Unlock()
	if err := p.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if f.get("sk8s-console/configmaps/console-config") != nil {
		t.Fatal("an unmanaged component was applied")
	}
	if cond(f.get("clusteroperators/console"), "Upgradeable") != "False" {
		t.Fatal("unmanaged component should not be upgradeable")
	}
}

func TestPlatformDegradedWhenWorkloadDown(t *testing.T) {
	f, m := newFake(t)
	f.put(payload(t, "ingress", false))
	cm := f.get(SystemNamespace + "/configmaps/payload-ingress")
	cm["data"].(map[string]any)["workloads.json"] = `[{"apiVersion":"apps/v1","kind":"Deployment","namespace":"sk8s-ingress","name":"traefik"}]`
	f.put(deployment("sk8s-ingress", "traefik", "reg/traefik:v3", 2, 0))
	p := &Platform{M: m, Log: quiet, Now: at}
	if err := p.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	co := f.get("clusteroperators/ingress")
	if cond(co, "Available") != "False" || cond(co, "Degraded") != "True" {
		t.Fatalf("ingress should be degraded: %v", co["status"])
	}
}

func gz(t *testing.T, v any) string {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_ = json.NewEncoder(zw).Encode(v)
	_ = zw.Close()
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func catalogFixture(t *testing.T, f *fakeAPI, head string) {
	ns := MarketplaceNamespace
	f.put(kube.Object{"apiVersion": opAPI, "kind": "CatalogSource", "metadata": map[string]any{"name": "sk8s-operators", "namespace": ns},
		"spec": map[string]any{"displayName": "sovereign-k8s operators", "publisher": "sovereign-k8s"}})
	pkg := Package{Name: "demo-operator", DisplayName: "Demo", Provider: "Example", DefaultChannel: "stable",
		SuggestedNamespace: "demo-system", InstallModes: []string{"AllNamespaces"},
		Channels: []Channel{{Name: "stable", CurrentCSV: head}},
		CSVs: map[string]CSVInfo{"demo.v1.0.0": {Version: "1.0.0", Owned: []OwnedCRD{{Name: "widgets.demo.example", Kind: "Widget", Version: "v1"}}},
			"demo.v1.1.0": {Version: "1.1.0", Replaces: "demo.v1.0.0"}}}
	b, _ := json.Marshal(pkg)
	f.put(kube.Object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "pkg-demo", "namespace": ns,
		"labels": map[string]any{lblCatalog: "sk8s-operators", lblType: "package"}}, "data": map[string]any{"package.json": string(b)}})
	for _, v := range []struct {
		csv, role string
	}{{"demo.v1.0.0", "demo-old-role"}, {"demo.v1.1.0", "demo-role"}} {
		objs := []kube.Object{
			{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": "demo-controller"},
				"spec": map[string]any{"replicas": float64(1), "template": map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"name": "m", "image": "reg/demo:" + v.csv}}}}}},
			{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRole", "metadata": map[string]any{"name": v.role}},
			{"apiVersion": "apiextensions.k8s.io/v1", "kind": "CustomResourceDefinition", "metadata": map[string]any{"name": "widgets.demo.example"}},
		}
		f.put(kube.Object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "bundle-" + v.csv, "namespace": ns,
			"labels": map[string]any{lblCatalog: "sk8s-operators", lblType: "bundle", lblCSV: v.csv}},
			"binaryData": map[string]any{"objects.json.gz": gz(t, objs)}})
	}
}

func TestOLMInstallUpgradeUninstall(t *testing.T) {
	f, m := newFake(t)
	ctx := context.Background()
	catalogFixture(t, f, "demo.v1.0.0")
	o := &OLM{M: m, Log: quiet, Now: at}
	f.put(kube.Object{"apiVersion": opAPI, "kind": "Subscription", "metadata": map[string]any{"name": "demo", "namespace": "demo-system"},
		"spec": map[string]any{"name": "demo-operator", "source": "sk8s-operators", "installPlanApproval": "Manual"}})

	if err := o.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	pm := f.get("packagemanifests/demo-operator")
	if pm == nil || kube.Str(pm, "status.defaultChannel") != "stable" || kube.Str(pm, "status.catalogSource") != "sk8s-operators" {
		t.Fatalf("package manifest: %v", pm)
	}
	sub := f.get("demo-system/subscriptions/demo")
	if kube.Str(sub, "status.state") != "InstallPending" || kube.Str(sub, "status.pendingCSV") != "demo.v1.0.0" {
		t.Fatalf("manual approval should wait: %v", sub["status"])
	}
	if f.get("demo-system/deployments/demo-controller") != nil {
		t.Fatal("installed without approval")
	}

	// Approve.
	sub["spec"].(map[string]any)["approvedCSV"] = "demo.v1.0.0"
	if err := o.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	dep := f.get("demo-system/deployments/demo-controller")
	if dep == nil || kube.Lookup(dep, "metadata.labels").(map[string]any)[lblOwner] != "demo-system.demo.v1.0.0" {
		t.Fatalf("deployment not installed into the subscription namespace: %v", dep)
	}
	if f.get("clusterroles/demo-old-role") == nil || f.get("customresourcedefinitions/widgets.demo.example") == nil {
		t.Fatal("cluster objects not installed")
	}
	csv := f.get("demo-system/clusterserviceversions/demo.v1.0.0")
	if csv == nil || kube.Str(csv, "spec.version") != "1.0.0" {
		t.Fatalf("csv: %v", csv)
	}
	if kube.Str(f.get("demo-system/subscriptions/demo"), "status.installedCSV") != "demo.v1.0.0" {
		t.Fatal("installedCSV not set")
	}
	// The deployment comes up: the CSV succeeds.
	d := f.get("demo-system/deployments/demo-controller")
	d["status"] = map[string]any{"availableReplicas": float64(1), "updatedReplicas": float64(1), "observedGeneration": float64(1)}
	kube.Meta(d)["generation"] = float64(1)
	if err := o.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if ph := kube.Str(f.get("demo-system/clusterserviceversions/demo.v1.0.0"), "status.phase"); ph != "Succeeded" {
		t.Fatalf("phase %s: %v", ph, f.get("demo-system/clusterserviceversions/demo.v1.0.0")["status"])
	}

	// A new version appears in the channel; Automatic approval upgrades.
	catalogFixture(t, f, "demo.v1.1.0")
	f.get("demo-system/subscriptions/demo")["spec"].(map[string]any)["installPlanApproval"] = "Automatic"
	if err := o.Reconcile(ctx); err != nil { // installs 1.1.0, deletes 1.0.0 (finalizer)
		t.Fatal(err)
	}
	if err := o.Reconcile(ctx); err != nil { // the finalizer of 1.0.0 cleans up
		t.Fatal(err)
	}
	if f.get("demo-system/clusterserviceversions/demo.v1.0.0") != nil {
		t.Fatal("the replaced CSV is still there")
	}
	if f.get("clusterroles/demo-old-role") != nil {
		t.Fatal("an object only the old version had was not removed")
	}
	if f.get("demo-system/deployments/demo-controller") == nil || f.get("clusterroles/demo-role") == nil {
		t.Fatal("objects of the new version were removed")
	}
	if f.get("customresourcedefinitions/widgets.demo.example") == nil {
		t.Fatal("a CRD was removed")
	}

	// Uninstall: delete subscription and CSV.
	f.mu.Lock()
	delete(f.objs, "demo-system/subscriptions/demo")
	f.mu.Unlock()
	csv = f.get("demo-system/clusterserviceversions/demo.v1.1.0")
	kube.Meta(csv)["deletionTimestamp"] = at().Format(time.RFC3339)
	if err := o.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if f.get("demo-system/clusterserviceversions/demo.v1.1.0") != nil || f.get("demo-system/deployments/demo-controller") != nil || f.get("clusterroles/demo-role") != nil {
		t.Fatal("uninstall left objects behind")
	}
	if f.get("customresourcedefinitions/widgets.demo.example") == nil {
		t.Fatal("uninstall removed the CRD (custom resources would be lost)")
	}
}

func TestWatchNamespace(t *testing.T) {
	d := deployment("x", "y", "i:1", 1, 1)
	setWatchNamespace(d, "a,b")
	c := kube.Lookup(d, "spec.template.spec.containers").([]any)[0].(map[string]any)
	if c["env"].([]any)[0].(map[string]any)["value"] != "a,b" {
		t.Fatal(c)
	}
}

func TestClusterVersionShowsUpdateFromAgent(t *testing.T) {
	f, m := newFake(t)
	ctx := context.Background()
	f.put(kube.Object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "sk8s-release", "namespace": SystemNamespace},
		"data": map[string]any{"version": "2026.12.1"}})
	agent := func(d map[string]any) {
		f.put(kube.Object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": UpdateConfigMap, "namespace": SystemNamespace}, "data": d})
	}
	p := &Platform{M: m, Log: quiet, Now: at}
	updates := func() []any {
		if err := p.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
		u, _ := kube.Lookup(f.get("clusterversions/version"), "status.availableUpdates").([]any)
		return u
	}

	// The imported bundle is the running one: nothing to offer.
	agent(map[string]any{"available": "2026.12.1", "state": "Idle"})
	if u := updates(); len(u) != 0 {
		t.Fatalf("no update expected, got %v", u)
	}
	// A newer bundle is imported on the installer host.
	agent(map[string]any{"available": "2026.12.13", "availableKubernetes": "v1.37.4", "state": "Idle"})
	u := updates()
	if len(u) != 1 || u[0].(map[string]any)["version"] != "2026.12.13" || u[0].(map[string]any)["kubernetes"] != "v1.37.4" {
		t.Fatalf("available updates %v", u)
	}
	// A bundle older than the running release is no update.
	f.put(kube.Object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "sk8s-release", "namespace": SystemNamespace},
		"data": map[string]any{"version": "2026.12.1", "builtAt": "2026-12-14T20:00:00Z"}})
	agent(map[string]any{"available": "2026.11.30", "availableBuiltAt": "2026-11-30T10:00:00Z", "state": "Idle"})
	if u := updates(); len(u) != 0 {
		t.Fatalf("an older bundle must not be offered: %v", u)
	}
	agent(map[string]any{"available": "2026.12.13", "availableBuiltAt": "2026-12-15T08:00:00Z", "availableKubernetes": "v1.37.4", "state": "Idle"})
	if u := updates(); len(u) != 1 {
		t.Fatalf("a newer bundle must be offered: %v", u)
	}
	// The agent is running it: Progressing says so.
	agent(map[string]any{"available": "2026.12.13", "state": "Running", "target": "2026.12.13", "message": "TASK [kubeadm : Upgrade]"})
	updates()
	cv := f.get("clusterversions/version")
	if cond(cv, "Progressing") != "True" || !strings.Contains(kube.Str(cv, "status.update.message"), "kubeadm") {
		t.Fatalf("progressing %v", cv["status"])
	}
	// It failed: Failing with the reason UpdateFailed.
	agent(map[string]any{"available": "2026.12.13", "state": "Failed", "target": "2026.12.13", "message": "deploy failed"})
	updates()
	cv = f.get("clusterversions/version")
	for _, c := range conditionsOf(cv) {
		if c.Type == "Failing" && (c.Status != "True" || c.Reason != "UpdateFailed") {
			t.Fatalf("failing %+v", c)
		}
	}
}

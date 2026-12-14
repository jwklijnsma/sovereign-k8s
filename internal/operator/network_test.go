package operator

import (
	"context"
	"strings"
	"testing"

	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
)

func daemonSet(ns, name, image string, want, ready, updated int) kube.Object {
	return kube.Object{"apiVersion": "apps/v1", "kind": "DaemonSet",
		"metadata": map[string]any{"name": name, "namespace": ns, "generation": float64(1)},
		"spec":     map[string]any{"template": map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"name": "c", "image": image}}}}},
		"status": map[string]any{"desiredNumberScheduled": float64(want), "numberAvailable": float64(ready),
			"updatedNumberScheduled": float64(updated), "observedGeneration": float64(1)}}
}

// networkPayload is what the installer writes for a pod network it installs
// itself (Calico with kustomize, Cilium from its Helm chart): no manifests,
// only the workloads to watch.
func networkPayload(t *testing.T, version, workloads string) kube.Object {
	t.Helper()
	cm := payload(t, "network", false)
	data := cm["data"].(map[string]any)
	delete(data, "manifests.json")
	data["version"] = version
	data["workloads.json"] = workloads
	return cm
}

const ciliumWorkloads = `[{"apiVersion":"apps/v1","kind":"DaemonSet","namespace":"kube-system","name":"cilium"},` +
	`{"apiVersion":"apps/v1","kind":"Deployment","namespace":"kube-system","name":"cilium-operator"},` +
	`{"apiVersion":"apps/v1","kind":"Deployment","namespace":"kube-system","name":"hubble-relay"}]`

func condOf(o kube.Object, typ string) Condition {
	for _, c := range conditionsOf(o) {
		if c.Type == typ {
			return c
		}
	}
	return Condition{}
}

func TestParsePayloadHealthOnly(t *testing.T) {
	c, err := ParsePayload(networkPayload(t, "v1.20.5", ciliumWorkloads))
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "network" || c.Version != "v1.20.5" || c.Apply || len(c.Objects) != 0 {
		t.Fatalf("unexpected component: %+v", c)
	}
	if len(c.Workloads) != 3 || c.Workloads[0].Kind != "DaemonSet" || c.Workloads[0].Name != "cilium" || c.Workloads[2].Name != "hubble-relay" {
		t.Fatalf("workloads: %+v", c.Workloads)
	}
	if _, err := ParsePayload(networkPayload(t, "v1.20.5", `{"not":"a list"}`)); err == nil {
		t.Fatal("workloads.json that is not a list must be refused")
	}
}

// The network ClusterOperator follows Cilium's agent, operator and relay from
// "not there yet" through a rollout to healthy, and never applies anything
// itself (the installer owns the pod network).
func TestNetworkOperatorWatchesCilium(t *testing.T) {
	f, m := newFake(t)
	ctx := context.Background()
	f.put(networkPayload(t, "v1.20.5", ciliumWorkloads))
	p := &Platform{M: m, Log: quiet, Now: at}

	// 1. Nothing is installed yet.
	if err := p.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	co := f.get("clusteroperators/network")
	if co == nil {
		t.Fatal("no ClusterOperator network")
	}
	if cond(co, "Available") != "False" || cond(co, "Degraded") != "True" {
		t.Fatalf("missing Cilium must be unavailable and degraded: %v", co["status"])
	}
	if msg := condOf(co, "Degraded").Message; !strings.Contains(msg, "cilium") || !strings.Contains(msg, "is missing") {
		t.Fatalf("message should name the missing workloads: %q", msg)
	}

	// 2. The agents roll out node by node: 2 of 3 up.
	f.put(daemonSet("kube-system", "cilium", "reg:5000/cilium/cilium:v1.20.5", 3, 2, 3))
	f.put(deployment("kube-system", "cilium-operator", "reg:5000/cilium/operator-generic:v1.20.5", 2, 2))
	f.put(deployment("kube-system", "hubble-relay", "reg:5000/cilium/hubble-relay:v1.20.5", 1, 1))
	if err := p.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	co = f.get("clusteroperators/network")
	if cond(co, "Available") != "True" || cond(co, "Progressing") != "True" || cond(co, "Degraded") != "False" {
		t.Fatalf("a rollout is available and progressing: %v", co["status"])
	}
	if msg := condOf(co, "Progressing").Message; !strings.Contains(msg, "2 of 3 ready") {
		t.Fatalf("progress message: %q", msg)
	}

	// 3. Every agent is up.
	f.put(daemonSet("kube-system", "cilium", "reg:5000/cilium/cilium:v1.20.5", 3, 3, 3))
	if err := p.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	co = f.get("clusteroperators/network")
	if cond(co, "Available") != "True" || cond(co, "Progressing") != "False" || cond(co, "Degraded") != "False" {
		t.Fatalf("healthy Cilium: %v", co["status"])
	}
	if up := condOf(co, "Upgradeable"); up.Status != "True" || up.Reason != "InstallerManaged" {
		t.Fatalf("the installer changes the pod network, not the operator: %+v", up)
	}
	if v, _ := kube.Lookup(co, "status.versions").([]any); len(v) == 0 || v[0].(map[string]any)["version"] != "v1.20.5" {
		t.Fatalf("version of the payload should be reported: %v", kube.Lookup(co, "status.versions"))
	}

	// 4. The agents of one node set go away entirely (no ready pod at all).
	f.put(daemonSet("kube-system", "cilium", "reg:5000/cilium/cilium:v1.20.5", 3, 0, 3))
	if err := p.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	co = f.get("clusteroperators/network")
	if cond(co, "Available") != "False" || cond(co, "Degraded") != "True" {
		t.Fatalf("no ready agents must degrade the network operator: %v", co["status"])
	}
}

// A health-only payload must leave the workloads alone: the operator would
// otherwise fight the installer over fields of the DaemonSet.
func TestNetworkOperatorDoesNotApply(t *testing.T) {
	f, m := newFake(t)
	ds := daemonSet("kube-system", "cilium", "reg:5000/cilium/cilium:v1.20.5", 3, 3, 3)
	ds["metadata"].(map[string]any)["annotations"] = map[string]any{"installer": "helm template"}
	f.put(ds)
	f.put(deployment("kube-system", "cilium-operator", "reg:5000/cilium/operator-generic:v1.20.5", 1, 1))
	f.put(networkPayload(t, "v1.20.5", `[{"apiVersion":"apps/v1","kind":"DaemonSet","namespace":"kube-system","name":"cilium"},`+
		`{"apiVersion":"apps/v1","kind":"Deployment","namespace":"kube-system","name":"cilium-operator"}]`))
	p := &Platform{M: m, Log: quiet, Now: at}
	if err := p.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := f.get("kube-system/daemonsets/cilium")
	if kube.Str(got, "metadata.annotations.installer") != "helm template" || num(got, "status.numberAvailable") != 3 {
		t.Fatalf("the operator changed an installer-managed workload: %v", got)
	}
	if cond(f.get("clusteroperators/network"), "Available") != "True" {
		t.Fatal("network should be available")
	}
}

const fluxWorkloads = `[{"apiVersion":"apps/v1","kind":"Deployment","namespace":"flux-system","name":"source-controller"},` +
	`{"apiVersion":"apps/v1","kind":"Deployment","namespace":"flux-system","name":"kustomize-controller"},` +
	`{"apiVersion":"apps/v1","kind":"Deployment","namespace":"flux-system","name":"helm-controller"},` +
	`{"apiVersion":"apps/v1","kind":"Deployment","namespace":"flux-system","name":"notification-controller"}]`

// The gitops ClusterOperator (gitops.provider: flux) follows the four Flux
// controllers; one of them down degrades GitOps but not the pod network.
func TestGitOpsOperatorWatchesFlux(t *testing.T) {
	f, m := newFake(t)
	ctx := context.Background()
	gitops := networkPayload(t, "v2.10.2", fluxWorkloads)
	gitops["metadata"].(map[string]any)["name"] = "payload-gitops"
	gitops["data"].(map[string]any)["name"] = "gitops"
	f.put(gitops)
	f.put(networkPayload(t, "v1.20.5", `[{"apiVersion":"apps/v1","kind":"DaemonSet","namespace":"kube-system","name":"cilium"}]`))
	f.put(daemonSet("kube-system", "cilium", "reg:5000/cilium/cilium:v1.20.5", 3, 3, 3))
	for _, c := range []string{"source-controller", "kustomize-controller", "helm-controller", "notification-controller"} {
		f.put(deployment("flux-system", c, "reg:5000/fluxcd/"+c+":v1.10.3", 1, 1))
	}
	p := &Platform{M: m, Log: quiet, Now: at}
	if err := p.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	co := f.get("clusteroperators/gitops")
	if co == nil {
		t.Fatal("no ClusterOperator gitops")
	}
	if cond(co, "Available") != "True" || cond(co, "Degraded") != "False" || cond(co, "Progressing") != "False" {
		t.Fatalf("healthy Flux: %v", co["status"])
	}
	if up := condOf(co, "Upgradeable"); up.Reason != "InstallerManaged" {
		t.Fatalf("Flux is installed by the installer: %+v", up)
	}

	// The kustomize-controller loses its only pod.
	f.put(deployment("flux-system", "kustomize-controller", "reg:5000/fluxcd/kustomize-controller:v1.10.3", 1, 0))
	if err := p.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	co = f.get("clusteroperators/gitops")
	if cond(co, "Available") != "False" || cond(co, "Degraded") != "True" {
		t.Fatalf("Flux without kustomize-controller must be degraded: %v", co["status"])
	}
	if msg := condOf(co, "Degraded").Message; !strings.Contains(msg, "kustomize-controller") || strings.Contains(msg, "source-controller") {
		t.Fatalf("message should name only the broken controller: %q", msg)
	}
	if net := f.get("clusteroperators/network"); cond(net, "Available") != "True" || cond(net, "Degraded") != "False" {
		t.Fatalf("the pod network is not affected by Flux: %v", net["status"])
	}
}

func statefulSet(ns, name string, want, ready int) kube.Object {
	return kube.Object{"apiVersion": "apps/v1", "kind": "StatefulSet",
		"metadata": map[string]any{"name": name, "namespace": ns, "generation": float64(1)},
		"spec":     map[string]any{"replicas": float64(want)},
		"status":   map[string]any{"readyReplicas": float64(ready), "updatedReplicas": float64(want), "observedGeneration": float64(1)}}
}

// The gitops ClusterOperator with Argo CD (gitops.provider: argocd): the
// application controller is a StatefulSet; Argo CD's own Dex is scaled to
// zero by the installer and is not part of what is watched.
func TestGitOpsOperatorWatchesArgoCD(t *testing.T) {
	f, m := newFake(t)
	ctx := context.Background()
	deployments := []string{"argocd-server", "argocd-repo-server", "argocd-applicationset-controller", "argocd-notifications-controller", "argocd-redis"}
	workloads := `[{"apiVersion":"apps/v1","kind":"StatefulSet","namespace":"argocd","name":"argocd-application-controller"}`
	for _, d := range deployments {
		workloads += `,{"apiVersion":"apps/v1","kind":"Deployment","namespace":"argocd","name":"` + d + `"}`
		f.put(deployment("argocd", d, "reg:5000/argoproj/argocd:v3.6.6", 1, 1))
	}
	workloads += "]"
	gitops := networkPayload(t, "v3.6.6", workloads)
	gitops["metadata"].(map[string]any)["name"] = "payload-gitops"
	gitops["data"].(map[string]any)["name"] = "gitops"
	f.put(gitops)
	f.put(deployment("argocd", "argocd-dex-server", "reg:5000/dex/dex:v2.46.1", 0, 0)) // switched off on purpose
	p := &Platform{M: m, Log: quiet, Now: at}

	// The application controller has not started yet.
	f.put(statefulSet("argocd", "argocd-application-controller", 1, 0))
	if err := p.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	co := f.get("clusteroperators/gitops")
	if co == nil || cond(co, "Available") != "False" || cond(co, "Degraded") != "True" {
		t.Fatalf("Argo CD without its application controller must be degraded: %v", co)
	}
	if msg := condOf(co, "Degraded").Message; !strings.Contains(msg, "argocd-application-controller") || strings.Contains(msg, "dex") {
		t.Fatalf("message should name the controller and not the unused Dex: %q", msg)
	}

	f.put(statefulSet("argocd", "argocd-application-controller", 1, 1))
	if err := p.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	co = f.get("clusteroperators/gitops")
	if cond(co, "Available") != "True" || cond(co, "Degraded") != "False" || cond(co, "Progressing") != "False" {
		t.Fatalf("healthy Argo CD: %v", co["status"])
	}
	if v, _ := kube.Lookup(co, "status.versions").([]any); len(v) == 0 || v[0].(map[string]any)["version"] != "v3.6.6" {
		t.Fatalf("version: %v", kube.Lookup(co, "status.versions"))
	}
}

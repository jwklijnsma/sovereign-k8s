import { describe, expect, it } from "vitest";
import { R, argoHealth, argoSync, bgpSession, ciliumRules, fluxReady, listPath, objPath } from "./resources";

describe("resource table", () => {
  it("gives every key its own definition", () => {
    for (const [key, r] of Object.entries(R)) {
      expect(r, key).toBeDefined();
      expect(r.key).toBe(key);
      expect(r.plural, key).toBeTruthy();
    }
    expect(R.events.kind).toBe("Event");
    // a new definition must not shift the keys of the ones after it
    expect(R.nodereplacements.kind).toBe("NodeReplacement");
    expect(R.nodepools.kind).toBe("NodePool");
    expect(R.rolebindings.kind).toBe("RoleBinding");
    expect(listPath(R.nodereplacements)).toBe("/apis/sk8s.io/v1alpha1/nodereplacements");
    expect(R.clusteroperators.kind).toBe("ClusterOperator");
  });

  it("keeps Calico and Cilium objects apart", () => {
    const calico = Object.values(R).filter((r) => r.calico);
    const cilium = Object.values(R).filter((r) => r.cilium);
    expect(calico.length).toBe(8);
    expect(cilium.map((r) => r.kind).sort()).toEqual([
      "CiliumBGPClusterConfig", "CiliumClusterwideNetworkPolicy", "CiliumL2AnnouncementPolicy",
      "CiliumLoadBalancerIPPool", "CiliumNetworkPolicy", "CiliumNode",
    ]);
    expect(calico.every((r) => r.g === "crd.projectcalico.org")).toBe(true);
    expect(cilium.every((r) => r.g === "cilium.io")).toBe(true);
    expect(cilium.some((r) => r.calico)).toBe(false);
  });

  it("builds the API paths of Cilium objects", () => {
    expect(listPath(R.ciliumnetworkpolicies, "shop")).toBe("/apis/cilium.io/v2/namespaces/shop/ciliumnetworkpolicies");
    expect(listPath(R.ciliumnetworkpolicies)).toBe("/apis/cilium.io/v2/ciliumnetworkpolicies");
    expect(listPath(R.ciliumclusterwidepolicies, "shop")).toBe("/apis/cilium.io/v2/ciliumclusterwidenetworkpolicies");
    expect(listPath(R.ciliuml2policies)).toBe("/apis/cilium.io/v2alpha1/ciliuml2announcementpolicies");
    expect(objPath(R.ciliumlbpools, "", "default")).toBe("/apis/cilium.io/v2/ciliumloadbalancerippools/default");
  });
});

describe("ciliumRules", () => {
  it("counts allow and deny rules of spec and specs", () => {
    expect(ciliumRules({ spec: { ingress: [{}, {}], egress: [{}] } })).toBe("2 ingress, 1 egress");
    expect(ciliumRules({ spec: { ingressDeny: [{}] }, specs: [{ ingress: [{}] }, { egressDeny: [{}, {}] }] })).toBe("2 ingress, 2 egress");
    expect(ciliumRules({ spec: { egress: [{}] } })).toBe("1 egress");
  });

  it("shows a dash for a policy without rules", () => {
    expect(ciliumRules({ spec: { endpointSelector: {} } })).toBe("-");
    expect(ciliumRules({})).toBe("-");
    expect(ciliumRules(undefined)).toBe("-");
  });
});

describe("GitOps (Flux) objects", () => {
  it("lists the four Flux kinds per project", () => {
    const flux = Object.values(R).filter((r) => r.gitops && r.g !== "argoproj.io");
    expect(flux.map((r) => r.kind).sort()).toEqual(["GitRepository", "HelmRelease", "HelmRepository", "Kustomization"]);
    expect(flux.every((r) => r.ns && !r.calico && !r.cilium)).toBe(true);
    expect(listPath(R.gitrepositories, "flux-system")).toBe("/apis/source.toolkit.fluxcd.io/v1/namespaces/flux-system/gitrepositories");
    expect(listPath(R.kustomizations)).toBe("/apis/kustomize.toolkit.fluxcd.io/v1/kustomizations");
    expect(objPath(R.helmreleases, "shop", "web")).toBe("/apis/helm.toolkit.fluxcd.io/v2/namespaces/shop/helmreleases/web");
  });

  it("reads the Ready condition", () => {
    const ready = (status: string, reason = "") => ({ status: { conditions: [{ type: "Ready", status, reason }] } });
    expect(fluxReady(ready("True", "Succeeded"))).toBe("Ready");
    expect(fluxReady(ready("False", "ArtifactFailed"))).toBe("Failed");
    expect(fluxReady(ready("False", "Progressing"))).toBe("Progressing");
    expect(fluxReady(ready("Unknown"))).toBe("Progressing");
    expect(fluxReady({ status: { conditions: [{ type: "Reconciling", status: "True" }] } })).toBe("Pending");
    expect(fluxReady({})).toBe("Pending");
    expect(fluxReady({ spec: { suspend: true }, ...ready("True") })).toBe("Suspended");
  });
});

describe("GitOps (Argo CD) objects", () => {
  it("lists Applications, ApplicationSets and projects", () => {
    const argo = Object.values(R).filter((r) => r.g === "argoproj.io");
    expect(argo.map((r) => r.kind).sort()).toEqual(["AppProject", "Application", "ApplicationSet"]);
    expect(argo.every((r) => r.gitops && r.ns && r.v === "v1alpha1")).toBe(true);
    expect(listPath(R.applications, "argocd")).toBe("/apis/argoproj.io/v1alpha1/namespaces/argocd/applications");
    expect(objPath(R.appprojects, "argocd", "default")).toBe("/apis/argoproj.io/v1alpha1/namespaces/argocd/appprojects/default");
  });

  it("maps sync and health to the console's statuses", () => {
    const app = (sync?: string, health?: string) => ({ status: { sync: { status: sync }, health: { status: health } } });
    expect(argoSync(app("Synced"))).toBe("Ready");
    expect(argoSync(app("OutOfSync"))).toBe("Pending");
    expect(argoSync(app("Unknown"))).toBe("Unknown");
    expect(argoSync({})).toBe("Unknown");
    expect(argoHealth(app("Synced", "Healthy"))).toBe("Available");
    expect(argoHealth(app("Synced", "Degraded"))).toBe("Degraded");
    expect(argoHealth(app("Synced", "Missing"))).toBe("Failed");
    expect(argoHealth(app("Synced", "Progressing"))).toBe("Progressing");
    expect(argoHealth(app("Synced", "Suspended"))).toBe("Suspended");
    expect(argoHealth(undefined)).toBe("Unknown");
  });
});

describe("MetalLB objects", () => {
  it("lists pools, advertisements and peers", () => {
    const mlb = Object.values(R).filter((r) => r.metallb);
    expect(mlb.map((r) => r.kind).sort()).toEqual(["BGPAdvertisement", "BGPPeer", "IPAddressPool", "L2Advertisement"]);
    expect(mlb.every((r) => r.g === "metallb.io" && r.ns && !r.cilium && !r.calico && !r.gitops)).toBe(true);
    expect(listPath(R.metallbpools, "metallb-system")).toBe("/apis/metallb.io/v1beta1/namespaces/metallb-system/ipaddresspools");
    expect(listPath(R.metallbpeers)).toBe("/apis/metallb.io/v1beta2/bgppeers");
    expect(objPath(R.metallbl2, "metallb-system", "sk8s-layer2")).toBe("/apis/metallb.io/v1beta1/namespaces/metallb-system/l2advertisements/sk8s-layer2");
  });

  it("does not take the place of Calico's objects of the same kind", () => {
    expect(R.bgppeers.g).toBe("crd.projectcalico.org");
    expect(R.metallbpeers.g).toBe("metallb.io");
    expect(new Set(Object.values(R).map((r) => r.key)).size).toBe(Object.keys(R).length);
  });

  it("names the kind of BGP session", () => {
    expect(bgpSession({ spec: { myASN: 64512, peerASN: 64512 } })).toBe("AS 64512 → 64512 (iBGP)");
    expect(bgpSession({ spec: { myASN: 64512, peerASN: 65001 } })).toBe("AS 64512 → 65001 (eBGP)");
    expect(bgpSession({ spec: { peerASN: 65001 } })).toBe("-");
    expect(bgpSession({})).toBe("-");
  });
});

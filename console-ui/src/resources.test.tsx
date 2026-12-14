import { describe, expect, it } from "vitest";
import { R, ciliumRules, fluxReady, listPath, objPath } from "./resources";

describe("resource table", () => {
  it("gives every key its own definition", () => {
    for (const [key, r] of Object.entries(R)) {
      expect(r, key).toBeDefined();
      expect(r.key).toBe(key);
      expect(r.plural, key).toBeTruthy();
    }
    expect(R.events.kind).toBe("Event");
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
    const flux = Object.values(R).filter((r) => r.gitops);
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

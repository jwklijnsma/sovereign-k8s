import { describe, expect, it } from "vitest";
import { R, ciliumRules, listPath, objPath } from "./resources";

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

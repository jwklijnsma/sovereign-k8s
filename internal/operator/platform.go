package operator

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
)

const (
	// FieldManager owns every field the operator applies.
	FieldManager = "sk8s-operator"
	// SystemNamespace holds the release payload and the operator.
	SystemNamespace = "sk8s-system"
	payloadLabel    = "config.sk8s.io/payload"
	cvAPI           = "config.sk8s.io/v1"
)

// Component is one platform part, read from a payload ConfigMap that the
// installer writes (data: name, version, apply, manifests.json,
// workloads.json). With apply=false the operator only reports its health.
type Component struct {
	Name      string
	Version   string
	Apply     bool
	Objects   []kube.Object
	Workloads []Ref
}

// staticComponents are reported without a payload: the control plane runs
// as kubeadm static pods and CoreDNS belongs to kubeadm.
var staticComponents = []struct{ name, label string }{
	{"etcd", "etcd"}, {"kube-apiserver", "kube-apiserver"},
	{"kube-controller-manager", "kube-controller-manager"}, {"kube-scheduler", "kube-scheduler"},
}

// Platform reconciles ClusterOperators and the ClusterVersion.
type Platform struct {
	M   *kube.Mapper
	Log *slog.Logger
	Now func() time.Time
}

// ParsePayload decodes one payload ConfigMap.
func ParsePayload(cm kube.Object) (Component, error) {
	data, _ := cm["data"].(map[string]any)
	s := func(k string) string { v, _ := data[k].(string); return v }
	c := Component{Name: s("name"), Version: s("version"), Apply: s("apply") != "false"}
	if c.Name == "" {
		return c, fmt.Errorf("payload %s has no name", kube.Str(cm, "metadata.name"))
	}
	if raw := s("manifests.json"); raw != "" {
		var objs []kube.Object
		if err := json.Unmarshal([]byte(raw), &objs); err != nil {
			return c, fmt.Errorf("payload %s: %w", c.Name, err)
		}
		for _, o := range objs {
			if o == nil || kube.Str(o, "kind") == "" {
				continue
			}
			c.Objects = append(c.Objects, o)
			if isWorkload(kube.Str(o, "kind")) {
				c.Workloads = append(c.Workloads, refOf(o))
			}
		}
	}
	if raw := s("workloads.json"); raw != "" {
		var refs []Ref
		if err := json.Unmarshal([]byte(raw), &refs); err != nil {
			return c, fmt.Errorf("payload %s workloads: %w", c.Name, err)
		}
		c.Workloads = append(c.Workloads, refs...)
	}
	return c, nil
}

// unmanaged reads spec.overrides of the ClusterVersion.
func unmanaged(cv kube.Object) map[string]bool {
	out := map[string]bool{}
	ovs, _ := kube.Lookup(cv, "spec.overrides").([]any)
	for _, o := range ovs {
		m, _ := o.(map[string]any)
		if n, _ := m["name"].(string); n != "" {
			if u, _ := m["unmanaged"].(bool); u {
				out[n] = true
			}
		}
	}
	return out
}

// Reconcile applies the payload and writes all statuses once.
func (p *Platform) Reconcile(ctx context.Context) error {
	now := p.Now()
	cv, err := p.clusterVersion(ctx)
	if err != nil {
		return err
	}
	skip := unmanaged(cv)

	cms, err := p.M.List(ctx, "v1", "ConfigMap", SystemNamespace, payloadLabel+"=true")
	if err != nil {
		return fmt.Errorf("list payload: %w", err)
	}
	var comps []Component
	for _, cm := range cms {
		c, err := ParsePayload(cm)
		if err != nil {
			p.Log.Warn("bad payload", "err", err)
			continue
		}
		comps = append(comps, c)
	}
	sort.Slice(comps, func(i, j int) bool { return comps[i].Name < comps[j].Name })

	type result struct {
		name, version string
		conds         []Condition
		related       []Ref
	}
	var results []result

	for _, c := range comps {
		var applyErrs []string
		managed := c.Apply && !skip[c.Name]
		if managed {
			for _, o := range c.Objects {
				if _, err := p.M.Apply(ctx, o, FieldManager); err != nil {
					applyErrs = append(applyErrs, refOf(o).String()+": "+err.Error())
				}
			}
		}
		h := workloadHealth(ctx, p.M, c.Workloads)
		var conds []Condition
		avail := Condition{Type: "Available", Status: tf(h.Available), Reason: "AsExpected"}
		if !h.Available {
			avail.Reason, avail.Message = "WorkloadsUnavailable", h.Message
		} else if len(c.Workloads) == 0 {
			avail.Message = "No workloads to watch"
		}
		prog := Condition{Type: "Progressing", Status: tf(h.Progressing), Reason: "AsExpected"}
		if h.Progressing {
			prog.Reason, prog.Message = "Rollout", h.Message
		}
		deg := Condition{Type: "Degraded", Status: tf(h.Degraded || len(applyErrs) > 0), Reason: "AsExpected"}
		switch {
		case len(applyErrs) > 0:
			deg.Reason, deg.Message = "ApplyFailed", strings.Join(applyErrs, "; ")
		case h.Degraded:
			deg.Reason, deg.Message = "WorkloadsUnavailable", h.Message
		}
		up := Condition{Type: "Upgradeable", Status: "True", Reason: "AsExpected"}
		if !managed {
			up = Condition{Type: "Upgradeable", Status: "False", Reason: "Unmanaged"}
			up.Message = "The operator does not manage this component"
			if !c.Apply {
				up = Condition{Type: "Upgradeable", Status: "True", Reason: "InstallerManaged", Message: "Changed by the installer (./sk8s.sh deploy)"}
			}
		}
		conds = append(conds, avail, prog, deg, up)
		var related []Ref
		for _, o := range c.Objects {
			related = append(related, refOf(o))
		}
		if len(related) == 0 {
			related = c.Workloads
		}
		results = append(results, result{c.Name, c.Version, conds, related})
	}

	// Control plane static pods and DNS.
	for _, sc := range staticComponents {
		pods, err := p.M.List(ctx, "v1", "Pod", "kube-system", "component="+sc.label)
		var conds []Condition
		version := ""
		if err != nil {
			conds = []Condition{{Type: "Available", Status: "Unknown", Reason: "ListFailed", Message: err.Error()}}
		} else {
			ready, notes := 0, []string{}
			for _, pod := range pods {
				ok := false
				for _, c := range conditionsOf(pod) {
					if c.Type == "Ready" && c.Status == "True" {
						ok = true
					}
				}
				if ok {
					ready++
				} else {
					notes = append(notes, kube.Str(pod, "metadata.name")+" is not ready")
				}
				if cs, _ := kube.Lookup(pod, "spec.containers").([]any); len(cs) > 0 {
					img, _ := cs[0].(map[string]any)["image"].(string)
					if i := strings.LastIndex(img, ":"); i > 0 {
						version = img[i+1:]
					}
				}
			}
			avail := ready > 0
			conds = []Condition{
				{Type: "Available", Status: tf(avail), Reason: "AsExpected", Message: fmt.Sprintf("%d of %d static pods ready", ready, len(pods))},
				{Type: "Progressing", Status: "False", Reason: "AsExpected"},
				{Type: "Degraded", Status: tf(ready < len(pods) || len(pods) == 0), Reason: "AsExpected", Message: strings.Join(notes, "; ")},
				{Type: "Upgradeable", Status: "True", Reason: "InstallerManaged", Message: "Upgraded with kubeadm by ./sk8s.sh deploy"},
			}
			if !avail {
				conds[0].Reason = "NoReadyPods"
			}
			if conds[2].Status == "True" {
				conds[2].Reason = "PodsNotReady"
			}
		}
		results = append(results, result{sc.name, version, conds, []Ref{{APIVersion: "v1", Kind: "Pod", Namespace: "kube-system", Name: sc.label}}})
	}
	dns := []Ref{{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "kube-system", Name: "coredns"}}
	dh := workloadHealth(ctx, p.M, dns)
	dv := ""
	if len(dh.Versions) > 0 {
		dv = dh.Versions[0]
	}
	results = append(results, result{"dns", dv, []Condition{
		{Type: "Available", Status: tf(dh.Available), Reason: "AsExpected", Message: dh.Message},
		{Type: "Progressing", Status: tf(dh.Progressing), Reason: "AsExpected"},
		{Type: "Degraded", Status: tf(dh.Degraded), Reason: "AsExpected"},
		{Type: "Upgradeable", Status: "True", Reason: "InstallerManaged", Message: "CoreDNS is upgraded with kubeadm"},
	}, dns})

	// Write the ClusterOperators.
	allOK, anyDegraded, progressing := true, false, []string{}
	var versions []map[string]string
	for _, r := range results {
		co, err := p.ensure(ctx, kube.Object{"apiVersion": cvAPI, "kind": "ClusterOperator",
			"metadata": map[string]any{"name": r.name, "labels": map[string]any{"app.kubernetes.io/managed-by": FieldManager}}})
		if err != nil {
			p.Log.Warn("cluster operator", "name", r.name, "err", err)
			continue
		}
		conds := conditionsOf(co)
		for _, c := range r.conds {
			conds = setCondition(conds, c, now)
		}
		status := map[string]any{
			"conditions":     conds,
			"versions":       []map[string]string{{"name": "operator", "version": r.version}},
			"relatedObjects": r.related,
		}
		if err := p.M.UpdateStatus(ctx, co, status); err != nil {
			p.Log.Warn("cluster operator status", "name", r.name, "err", err)
		}
		if condStatus(conds, "Available") != "True" {
			allOK = false
		}
		if condStatus(conds, "Degraded") == "True" {
			anyDegraded = true
		}
		if condStatus(conds, "Progressing") == "True" {
			progressing = append(progressing, r.name)
		}
		versions = append(versions, map[string]string{"name": r.name, "version": r.version})
	}
	return p.writeVersion(ctx, cv, allOK, anyDegraded, progressing, versions, len(results), now)
}

func (p *Platform) clusterVersion(ctx context.Context) (kube.Object, error) {
	return p.ensure(ctx, kube.Object{"apiVersion": cvAPI, "kind": "ClusterVersion",
		"metadata": map[string]any{"name": "version"}, "spec": map[string]any{"channel": "stable"}})
}

// ensure returns the live object, creating it from tmpl when missing.
func (p *Platform) ensure(ctx context.Context, tmpl kube.Object) (kube.Object, error) {
	o, err := p.M.Get(ctx, tmpl)
	if err == nil {
		return o, nil
	}
	if !kube.IsNotFound(err) {
		return nil, err
	}
	_, r, err := p.M.ObjectPath(ctx, tmpl)
	if err != nil {
		return nil, err
	}
	var out kube.Object
	if err := p.M.Client().Create(ctx, r.Path(kube.Str(tmpl, "metadata.namespace"), ""), tmpl, &out); err != nil && !kube.IsConflict(err) {
		return nil, err
	}
	if out == nil {
		return p.M.Get(ctx, tmpl)
	}
	return out, nil
}

// writeVersion updates the ClusterVersion: the release from the installer's
// sk8s-release ConfigMap, an update history and the overall conditions.
func (p *Platform) writeVersion(ctx context.Context, cv kube.Object, allOK, degraded bool, progressing []string, versions []map[string]string, total int, now time.Time) error {
	rel, err := p.M.Get(ctx, kube.Object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "sk8s-release", "namespace": SystemNamespace}})
	data := map[string]any{}
	if err == nil {
		data, _ = rel["data"].(map[string]any)
	}
	version, _ := data["version"].(string)
	if version == "" {
		version = "unknown"
	}
	st, _ := cv["status"].(map[string]any)
	if st == nil {
		st = map[string]any{}
	}
	hist, _ := st["history"].([]any)
	done := allOK && !degraded && len(progressing) == 0
	stamp := now.UTC().Format(time.RFC3339)
	if len(hist) == 0 || kube.Str(asObj(hist[0]), "version") != version {
		h := map[string]any{"version": version, "state": "Partial", "startedTime": stamp}
		for k, v := range data {
			if k != "version" {
				h[k] = v
			}
		}
		if len(hist) > 0 { // the previous one ended when this one started
			prev := asObj(hist[0])
			if prev["completionTime"] == nil {
				prev["completionTime"] = stamp
			}
		}
		hist = append([]any{h}, hist...)
		if len(hist) > 10 {
			hist = hist[:10]
		}
	}
	top := asObj(hist[0])
	if done && top["state"] != "Completed" {
		top["state"], top["completionTime"] = "Completed", stamp
	}
	conds := conditionsOf(cv)
	conds = setCondition(conds, Condition{Type: "Available", Status: tf(allOK), Reason: "AsExpected",
		Message: map[bool]string{true: "Done applying " + version, false: "Some cluster operators are not available"}[allOK]}, now)
	msg := "Cluster version is " + version
	if len(progressing) > 0 {
		msg = fmt.Sprintf("Working towards %s: %d of %d done (%s rolling out)", version, total-len(progressing), total, strings.Join(progressing, ", "))
	}
	builtAt, _ := data["builtAt"].(string)
	avail, upd := p.updateInfo(ctx, version, builtAt)
	running := upd["state"] == "Running"
	if running {
		msg = fmt.Sprintf("Updating to %s: %s", upd["target"], upd["message"])
	}
	conds = setCondition(conds, Condition{Type: "Progressing", Status: tf(len(progressing) > 0 || running), Reason: "AsExpected", Message: msg}, now)
	failing, failMsg, failReason := degraded, "", "AsExpected"
	if degraded {
		failMsg = "One or more cluster operators are degraded"
	}
	if upd["state"] == "Failed" && upd["target"] != version {
		failing, failReason = true, "UpdateFailed"
		failMsg = fmt.Sprintf("Update to %s failed: %s", upd["target"], upd["message"])
	}
	conds = setCondition(conds, Condition{Type: "Failing", Status: tf(failing), Reason: failReason, Message: failMsg}, now)
	return p.M.UpdateStatus(ctx, cv, map[string]any{
		"desired":          map[string]any{"version": version, "channels": []string{"stable"}},
		"history":          hist,
		"conditions":       conds,
		"components":       versions,
		"availableUpdates": avail,
		"update":           upd,
	})
}

// UpdateConfigMap is written by the update agent on the installer host
// (./sk8s.sh update-agent): the bundle it has imported and verified, and the
// state of an update it is running. The cluster cannot update itself (that
// needs the Proxmox API and kubeadm on every node), so the console's Update
// button only sets spec.desiredUpdate and the agent does the work.
const UpdateConfigMap = "sk8s-update"

// updateInfo offers the agent's bundle only when it is newer than the
// running release (by build time when both have one): an older bundle left
// on the updater must not show up as an "update".
func (p *Platform) updateInfo(ctx context.Context, current, currentBuiltAt string) ([]any, map[string]any) {
	avail, upd := []any{}, map[string]any{}
	cm, err := p.M.Get(ctx, kube.Object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": UpdateConfigMap, "namespace": SystemNamespace}})
	if err != nil {
		return avail, upd
	}
	d, _ := cm["data"].(map[string]any)
	s := func(k string) string { v, _ := d[k].(string); return v }
	newer := currentBuiltAt == "" || s("availableBuiltAt") == "" || s("availableBuiltAt") > currentBuiltAt
	if v := s("available"); v != "" && v != current && newer {
		avail = append(avail, map[string]any{"version": v, "kubernetes": s("availableKubernetes"),
			"sovereign-k8s": s("availableSovereign"), "builtIn": s("availableBuiltIn"), "builtAt": s("availableBuiltAt")})
	}
	for _, k := range []string{"state", "target", "message", "startedTime", "completionTime", "heartbeat", "agent"} {
		if v := s(k); v != "" {
			upd[k] = v
		}
	}
	return avail, upd
}

func asObj(v any) map[string]any {
	m, _ := v.(map[string]any)
	if m == nil {
		return map[string]any{}
	}
	return m
}

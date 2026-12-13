package operator

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
)

const (
	opAPI = "operators.sk8s.io/v1"
	// MarketplaceNamespace holds the CatalogSources of the bundle.
	MarketplaceNamespace = "sk8s-marketplace"

	lblCatalog = "operators.sk8s.io/catalog"
	lblType    = "operators.sk8s.io/type"
	lblCSV     = "operators.sk8s.io/csv"
	lblOwner   = "operators.sk8s.io/owner" // <namespace>.<csv> on every installed object
	finalizer  = "operators.sk8s.io/cleanup"
)

// Package is one operator in a catalog (package.json of a package ConfigMap).
type Package struct {
	Name               string             `json:"name"`
	DisplayName        string             `json:"displayName"`
	Provider           string             `json:"provider"`
	ShortDescription   string             `json:"shortDescription"`
	Description        string             `json:"description"`
	Icon               string             `json:"icon,omitempty"` // data: URI
	Categories         []string           `json:"categories,omitempty"`
	Capabilities       string             `json:"capabilities,omitempty"`
	SuggestedNamespace string             `json:"suggestedNamespace,omitempty"`
	InstallModes       []string           `json:"installModes,omitempty"` // AllNamespaces, OwnNamespace, ...
	DefaultChannel     string             `json:"defaultChannel"`
	Channels           []Channel          `json:"channels"`
	CSVs               map[string]CSVInfo `json:"csvs"`
	Links              []Link             `json:"links,omitempty"`
	Source             string             `json:"source,omitempty"` // where the code came from
}

// Channel is an update stream; its head is currentCSV.
type Channel struct {
	Name       string `json:"name"`
	CurrentCSV string `json:"currentCSV"`
}

// Link is a named URL.
type Link struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// OwnedCRD is an API the operator provides.
type OwnedCRD struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Version     string `json:"version"`
	DisplayName string `json:"displayName,omitempty"`
	Description string `json:"description,omitempty"`
}

// CSVInfo is one version of a package.
type CSVInfo struct {
	Version        string     `json:"version"`
	Replaces       string     `json:"replaces,omitempty"`
	MinKubeVersion string     `json:"minKubeVersion,omitempty"`
	Owned          []OwnedCRD `json:"owned,omitempty"`
	AlmExamples    []any      `json:"almExamples,omitempty"`
	Images         []string   `json:"images,omitempty"`
}

// catalog is what one CatalogSource offers.
type catalog struct {
	ns, name, display, publisher string
	priority                     int
	packages                     map[string]*Package
}

// OLM runs CatalogSources, PackageManifests, Subscriptions and CSVs.
type OLM struct {
	M   *kube.Mapper
	Log *slog.Logger
	Now func() time.Time
}

// Reconcile syncs catalogs and works every Subscription and CSV once.
func (o *OLM) Reconcile(ctx context.Context) error {
	cats, err := o.syncCatalogs(ctx)
	if err != nil {
		return err
	}
	subs, err := o.M.List(ctx, opAPI, "Subscription", "", "")
	if err != nil {
		return fmt.Errorf("list subscriptions: %w", err)
	}
	for _, s := range subs {
		if err := o.reconcileSub(ctx, cats, s); err != nil {
			o.Log.Warn("subscription", "ns", kube.Str(s, "metadata.namespace"), "name", kube.Str(s, "metadata.name"), "err", err)
		}
	}
	csvs, err := o.M.List(ctx, opAPI, "ClusterServiceVersion", "", "")
	if err != nil {
		return fmt.Errorf("list csvs: %w", err)
	}
	for _, c := range csvs {
		if err := o.reconcileCSV(ctx, c); err != nil {
			o.Log.Warn("csv", "ns", kube.Str(c, "metadata.namespace"), "name", kube.Str(c, "metadata.name"), "err", err)
		}
	}
	return nil
}

func (o *OLM) syncCatalogs(ctx context.Context) (map[string]*catalog, error) {
	srcs, err := o.M.List(ctx, opAPI, "CatalogSource", "", "")
	if err != nil {
		return nil, fmt.Errorf("list catalog sources: %w", err)
	}
	cats := map[string]*catalog{}
	for _, s := range srcs {
		c := &catalog{ns: kube.Str(s, "metadata.namespace"), name: kube.Str(s, "metadata.name"),
			display: kube.Str(s, "spec.displayName"), publisher: kube.Str(s, "spec.publisher"),
			priority: int(num(s, "spec.priority")), packages: map[string]*Package{}}
		state, msg := "READY", ""
		cms, err := o.M.List(ctx, "v1", "ConfigMap", c.ns, lblCatalog+"="+c.name+","+lblType+"=package")
		if err != nil {
			state, msg = "CONNECTION_FAILED", err.Error()
		}
		for _, cm := range cms {
			raw, _ := kube.Lookup(cm, "data").(map[string]any)["package.json"].(string)
			var p Package
			if err := json.Unmarshal([]byte(raw), &p); err != nil || p.Name == "" {
				msg = fmt.Sprintf("package %s: bad package.json", kube.Str(cm, "metadata.name"))
				continue
			}
			c.packages[p.Name] = &p
		}
		cats[c.ns+"/"+c.name] = c
		_ = o.M.UpdateStatus(ctx, s, map[string]any{"state": state, "message": msg, "packages": len(c.packages),
			"lastSync": o.Now().UTC().Format(time.RFC3339)})
	}

	// PackageManifests: one per package name; on a clash the catalog with
	// the higher priority wins (then the name, for a stable answer).
	keys := make([]string, 0, len(cats))
	for k := range cats {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := cats[keys[i]], cats[keys[j]]
		if a.priority != b.priority {
			return a.priority > b.priority
		}
		return keys[i] < keys[j]
	})
	want := map[string]bool{}
	for _, k := range keys {
		c := cats[k]
		for _, p := range c.packages {
			if want[p.Name] {
				continue
			}
			want[p.Name] = true
			pm := kube.Object{"apiVersion": opAPI, "kind": "PackageManifest", "metadata": map[string]any{
				"name": p.Name, "labels": map[string]any{lblCatalog: c.name, "operators.sk8s.io/catalog-namespace": c.ns, "app.kubernetes.io/managed-by": FieldManager}},
				"spec": map[string]any{}}
			live, err := o.M.Apply(ctx, pm, FieldManager)
			if err != nil {
				o.Log.Warn("package manifest", "name", p.Name, "err", err)
				continue
			}
			_ = o.M.UpdateStatus(ctx, live, packageStatus(c, p))
		}
	}
	pms, err := o.M.List(ctx, opAPI, "PackageManifest", "", "app.kubernetes.io/managed-by="+FieldManager)
	if err == nil {
		for _, pm := range pms {
			if !want[kube.Str(pm, "metadata.name")] {
				_ = o.M.Delete(ctx, pm)
			}
		}
	}
	return cats, nil
}

func packageStatus(c *catalog, p *Package) map[string]any {
	chans := []map[string]any{}
	for _, ch := range p.Channels {
		info := p.CSVs[ch.CurrentCSV]
		chans = append(chans, map[string]any{"name": ch.Name, "currentCSV": ch.CurrentCSV, "version": info.Version,
			"owned": info.Owned, "almExamples": info.AlmExamples, "minKubeVersion": info.MinKubeVersion})
	}
	return map[string]any{
		"catalogSource": c.name, "catalogSourceNamespace": c.ns, "catalogSourceDisplayName": c.display, "catalogSourcePublisher": c.publisher,
		"packageName": p.Name, "displayName": p.DisplayName, "provider": map[string]any{"name": p.Provider},
		"shortDescription": p.ShortDescription, "description": p.Description, "icon": p.Icon, "categories": p.Categories,
		"capabilities": p.Capabilities, "suggestedNamespace": p.SuggestedNamespace, "installModes": p.InstallModes,
		"defaultChannel": p.DefaultChannel, "channels": chans, "links": p.Links, "source": p.Source,
	}
}

// bundle loads the objects of csv from its bundle ConfigMap.
func (o *OLM) bundle(ctx context.Context, c *catalog, csv string) ([]kube.Object, error) {
	cms, err := o.M.List(ctx, "v1", "ConfigMap", c.ns, lblCatalog+"="+c.name+","+lblType+"=bundle,"+lblCSV+"="+csv)
	if err != nil {
		return nil, err
	}
	if len(cms) == 0 {
		return nil, fmt.Errorf("catalog %s has no bundle for %s", c.name, csv)
	}
	var raw []byte
	if b64, ok := kube.Lookup(cms[0], "binaryData").(map[string]any)["objects.json.gz"].(string); ok {
		gz, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, err
		}
		zr, err := gzip.NewReader(bytes.NewReader(gz))
		if err != nil {
			return nil, err
		}
		if raw, err = io.ReadAll(io.LimitReader(zr, 64<<20)); err != nil {
			return nil, err
		}
	} else if s, ok := kube.Lookup(cms[0], "data").(map[string]any)["objects.json"].(string); ok {
		raw = []byte(s)
	} else {
		return nil, fmt.Errorf("bundle %s has neither objects.json.gz nor objects.json", csv)
	}
	var objs []kube.Object
	if err := json.Unmarshal(raw, &objs); err != nil {
		return nil, fmt.Errorf("bundle %s: %w", csv, err)
	}
	return objs, nil
}

// kindOrder: what must exist before what.
var kindOrder = map[string]int{"CustomResourceDefinition": 0, "Namespace": 1, "ServiceAccount": 2, "ClusterRole": 3, "Role": 3,
	"ClusterRoleBinding": 4, "RoleBinding": 4, "ConfigMap": 5, "Secret": 5, "Service": 6, "Deployment": 7,
	"MutatingWebhookConfiguration": 9, "ValidatingWebhookConfiguration": 9}

func order(kind string) int {
	if v, ok := kindOrder[kind]; ok {
		return v
	}
	return 8
}

func (o *OLM) setSubStatus(ctx context.Context, sub kube.Object, st map[string]any, cond Condition) {
	conds := setCondition(conditionsOf(sub), cond, o.Now())
	st["conditions"] = conds
	st["lastUpdated"] = o.Now().UTC().Format(time.RFC3339)
	if err := o.M.UpdateStatus(ctx, sub, st); err != nil {
		o.Log.Warn("subscription status", "err", err)
	}
}

func (o *OLM) reconcileSub(ctx context.Context, cats map[string]*catalog, sub kube.Object) error {
	if kube.Lookup(sub, "metadata.deletionTimestamp") != nil {
		return nil
	}
	ns := kube.Str(sub, "metadata.namespace")
	srcNS := kube.Str(sub, "spec.sourceNamespace")
	if srcNS == "" {
		srcNS = MarketplaceNamespace
	}
	installed := kube.Str(sub, "status.installedCSV")
	c := cats[srcNS+"/"+kube.Str(sub, "spec.source")]
	if c == nil {
		o.setSubStatus(ctx, sub, map[string]any{"state": "CatalogSourceMissing", "installedCSV": installed},
			Condition{Type: "CatalogSourcesUnhealthy", Status: "True", Reason: "NotFound", Message: "CatalogSource " + srcNS + "/" + kube.Str(sub, "spec.source") + " not found"})
		return nil
	}
	p := c.packages[kube.Str(sub, "spec.name")]
	if p == nil {
		o.setSubStatus(ctx, sub, map[string]any{"state": "PackageMissing", "installedCSV": installed},
			Condition{Type: "ResolutionFailed", Status: "True", Reason: "NotFound", Message: "package " + kube.Str(sub, "spec.name") + " is not in the catalog"})
		return nil
	}
	chName := kube.Str(sub, "spec.channel")
	if chName == "" {
		chName = p.DefaultChannel
	}
	head := ""
	for _, ch := range p.Channels {
		if ch.Name == chName {
			head = ch.CurrentCSV
		}
	}
	if head == "" {
		o.setSubStatus(ctx, sub, map[string]any{"state": "ChannelMissing", "installedCSV": installed},
			Condition{Type: "ResolutionFailed", Status: "True", Reason: "NoChannel", Message: "channel " + chName + " not found"})
		return nil
	}
	target := head
	if installed == "" && kube.Str(sub, "spec.startingCSV") != "" {
		target = kube.Str(sub, "spec.startingCSV")
	}
	if target == installed {
		o.setSubStatus(ctx, sub, map[string]any{"state": "AtLatestKnown", "installedCSV": installed, "currentCSV": installed},
			Condition{Type: "ResolutionFailed", Status: "False", Reason: "AsExpected"})
		return nil
	}
	if kube.Str(sub, "spec.installPlanApproval") == "Manual" && kube.Str(sub, "spec.approvedCSV") != target {
		state := "UpgradePending"
		if installed == "" {
			state = "InstallPending"
		}
		o.setSubStatus(ctx, sub, map[string]any{"state": state, "installedCSV": installed, "currentCSV": installed, "pendingCSV": target},
			Condition{Type: "InstallPlanPending", Status: "True", Reason: "RequiresApproval", Message: target + " waits for approval"})
		return nil
	}
	info, ok := p.CSVs[target]
	if !ok {
		return fmt.Errorf("package %s has no csv %s", p.Name, target)
	}
	objs, err := o.bundle(ctx, c, target)
	if err != nil {
		o.setSubStatus(ctx, sub, map[string]any{"state": "Failed", "installedCSV": installed},
			Condition{Type: "InstallPlanFailed", Status: "True", Reason: "BundleUnpackFailed", Message: err.Error()})
		return err
	}
	if err := o.install(ctx, sub, p, target, info, objs); err != nil {
		o.setSubStatus(ctx, sub, map[string]any{"state": "Failed", "installedCSV": installed, "currentCSV": target},
			Condition{Type: "InstallPlanFailed", Status: "True", Reason: "InstallFailed", Message: err.Error()})
		return err
	}
	if installed != "" && installed != target { // the new version replaces the old one
		if err := o.M.Delete(ctx, kube.Object{"apiVersion": opAPI, "kind": "ClusterServiceVersion", "metadata": map[string]any{"name": installed, "namespace": ns}}); err != nil {
			o.Log.Warn("delete replaced csv", "csv", installed, "err", err)
		}
	}
	o.Log.Info("installed", "namespace", ns, "csv", target, "replaces", installed)
	o.setSubStatus(ctx, sub, map[string]any{"state": "AtLatestKnown", "installedCSV": target, "currentCSV": target},
		Condition{Type: "InstallPlanPending", Status: "False", Reason: "Installed", Message: target + " installed"})
	return nil
}

// install creates the CSV and applies its bundle into the subscription's namespace.
func (o *OLM) install(ctx context.Context, sub kube.Object, p *Package, name string, info CSVInfo, objs []kube.Object) error {
	ns := kube.Str(sub, "metadata.namespace")
	owner := ns + "." + name
	if len(owner) > 63 {
		owner = owner[:63]
	}
	targets := []string{}
	if ts, ok := kube.Lookup(sub, "spec.targetNamespaces").([]any); ok {
		for _, t := range ts {
			if s, _ := t.(string); s != "" {
				targets = append(targets, s)
			}
		}
	}
	csv := kube.Object{"apiVersion": opAPI, "kind": "ClusterServiceVersion",
		"metadata": map[string]any{"name": name, "namespace": ns, "finalizers": []string{finalizer},
			"labels":      map[string]any{"operators.sk8s.io/package": p.Name, "app.kubernetes.io/managed-by": FieldManager},
			"annotations": map[string]any{"operators.sk8s.io/subscription": kube.Str(sub, "metadata.name"), "olm.targetNamespaces": strings.Join(targets, ",")}},
		"spec": map[string]any{"displayName": p.DisplayName, "version": info.Version, "replaces": info.Replaces,
			"description": p.Description, "shortDescription": p.ShortDescription, "provider": map[string]any{"name": p.Provider},
			"icon": p.Icon, "installModes": p.InstallModes, "categories": p.Categories, "capabilities": p.Capabilities,
			"links": p.Links, "minKubeVersion": info.MinKubeVersion, "almExamples": info.AlmExamples,
			"customresourcedefinitions": map[string]any{"owned": info.Owned}, "package": p.Name, "source": p.Source}}
	if _, err := o.M.Apply(ctx, csv, FieldManager); err != nil {
		return fmt.Errorf("csv: %w", err)
	}

	sort.SliceStable(objs, func(i, j int) bool { return order(kube.Str(objs[i], "kind")) < order(kube.Str(objs[j], "kind")) })
	var refs []Ref
	for _, obj := range objs {
		kind := kube.Str(obj, "kind")
		r, err := o.M.Resource(ctx, kube.Str(obj, "apiVersion"), kind)
		if err != nil {
			return err
		}
		if r.Namespaced && kube.Str(obj, "metadata.namespace") == "" {
			kube.Meta(obj)["namespace"] = ns
		}
		kube.SetLabel(obj, lblOwner, owner)
		if kind == "Deployment" && len(targets) > 0 {
			setWatchNamespace(obj, strings.Join(targets, ","))
		}
		if _, err := o.M.Apply(ctx, obj, FieldManager); err != nil {
			return fmt.Errorf("%s: %w", refOf(obj), err)
		}
		refs = append(refs, refOf(obj))
	}
	live, err := o.M.Get(ctx, csv)
	if err != nil {
		return err
	}
	return o.M.UpdateStatus(ctx, live, map[string]any{"phase": "Installing", "reason": "InstallSucceeded",
		"message": "waiting for the operator deployments", "objects": refs, "lastUpdateTime": o.Now().UTC().Format(time.RFC3339)})
}

// setWatchNamespace sets WATCH_NAMESPACE on every container (the variable
// operator-sdk and kubebuilder operators read for their target namespaces).
func setWatchNamespace(dep kube.Object, value string) {
	cs, _ := kube.Lookup(dep, "spec.template.spec.containers").([]any)
	for _, ci := range cs {
		c, _ := ci.(map[string]any)
		env, _ := c["env"].([]any)
		found := false
		for _, e := range env {
			em, _ := e.(map[string]any)
			if em["name"] == "WATCH_NAMESPACE" {
				em["value"], found = value, true
				delete(em, "valueFrom")
			}
		}
		if !found {
			env = append(env, map[string]any{"name": "WATCH_NAMESPACE", "value": value})
		}
		c["env"] = env
	}
}

func refsOf(csv kube.Object) []Ref {
	raw, _ := json.Marshal(kube.Lookup(csv, "status.objects"))
	var refs []Ref
	_ = json.Unmarshal(raw, &refs)
	return refs
}

// reconcileCSV reports the health of an installed operator and, when the
// CSV is deleted (uninstall, or replaced by a newer version), removes what
// it installed and is not part of a newer CSV of the same package. CRDs
// and namespaces stay, like with OLM, so no custom resources are lost.
func (o *OLM) reconcileCSV(ctx context.Context, csv kube.Object) error {
	ns, name := kube.Str(csv, "metadata.namespace"), kube.Str(csv, "metadata.name")
	refs := refsOf(csv)
	if kube.Lookup(csv, "metadata.deletionTimestamp") != nil {
		keep := map[string]bool{}
		var others []kube.Object
		pkg := ""
		if l, ok := kube.Lookup(csv, "metadata.labels").(map[string]any); ok {
			pkg, _ = l["operators.sk8s.io/package"].(string)
		}
		if pkg != "" {
			others, _ = o.M.List(ctx, opAPI, "ClusterServiceVersion", ns, "operators.sk8s.io/package="+pkg)
		}
		for _, oc := range others {
			if kube.Str(oc, "metadata.name") == name {
				continue
			}
			for _, r := range refsOf(oc) {
				keep[r.String()] = true
			}
		}
		for i := len(refs) - 1; i >= 0; i-- {
			r := refs[i]
			if r.Kind == "CustomResourceDefinition" || r.Kind == "Namespace" || keep[r.String()] {
				continue
			}
			if err := o.M.Delete(ctx, r.object()); err != nil {
				o.Log.Warn("uninstall", "object", r.String(), "err", err)
			}
		}
		fins, _ := kube.Lookup(csv, "metadata.finalizers").([]any)
		var rest []any
		for _, f := range fins {
			if f != finalizer {
				rest = append(rest, f)
			}
		}
		path, _, err := o.M.ObjectPath(ctx, csv)
		if err != nil {
			return err
		}
		o.Log.Info("uninstalled", "namespace", ns, "csv", name)
		return o.M.Client().MergePatch(ctx, path, map[string]any{"metadata": map[string]any{"finalizers": rest}}, nil)
	}
	var deps []Ref
	for _, r := range refs {
		if r.Kind == "Deployment" {
			deps = append(deps, r)
		}
	}
	if len(refs) == 0 {
		return nil
	}
	h := workloadHealth(ctx, o.M, deps)
	phase, reason, msg := "Succeeded", "InstallSucceeded", "install strategy completed with no errors"
	switch {
	case h.Degraded && kube.Str(csv, "status.phase") == "Succeeded":
		phase, reason, msg = "Failed", "ComponentUnhealthy", h.Message
	case !h.Available || h.Progressing:
		phase, reason, msg = "Installing", "InstallWaiting", h.Message
	}
	if phase == kube.Str(csv, "status.phase") && msg == kube.Str(csv, "status.message") {
		return nil
	}
	return o.M.UpdateStatus(ctx, csv, map[string]any{"phase": phase, "reason": reason, "message": msg,
		"lastUpdateTime": o.Now().UTC().Format(time.RFC3339)})
}

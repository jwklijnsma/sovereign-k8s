package operator

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
)

// fakeAPI is a tiny generic Kubernetes API: discovery for the kinds the
// operator uses, CRUD, server-side apply (as create-or-merge), merge patch,
// the status subresource, label selectors and finalizers.
type fakeAPI struct {
	mu   sync.Mutex
	objs map[string]kube.Object // key: collectionPath + "/" + name
	t    *testing.T
}

type kindInfo struct {
	gv, kind, plural string
	namespaced       bool
}

var fakeKinds = []kindInfo{
	{"v1", "ConfigMap", "configmaps", true}, {"v1", "Pod", "pods", true}, {"v1", "Namespace", "namespaces", false},
	{"v1", "ServiceAccount", "serviceaccounts", true}, {"v1", "Service", "services", true},
	{"apps/v1", "Deployment", "deployments", true}, {"apps/v1", "DaemonSet", "daemonsets", true},
	{"apps/v1", "StatefulSet", "statefulsets", true},
	{"rbac.authorization.k8s.io/v1", "ClusterRole", "clusterroles", false},
	{"rbac.authorization.k8s.io/v1", "ClusterRoleBinding", "clusterrolebindings", false},
	{"apiextensions.k8s.io/v1", "CustomResourceDefinition", "customresourcedefinitions", false},
	{"config.sk8s.io/v1", "ClusterVersion", "clusterversions", false},
	{"config.sk8s.io/v1", "ClusterOperator", "clusteroperators", false},
	{"operators.sk8s.io/v1", "CatalogSource", "catalogsources", true},
	{"operators.sk8s.io/v1", "PackageManifest", "packagemanifests", false},
	{"operators.sk8s.io/v1", "Subscription", "subscriptions", true},
	{"operators.sk8s.io/v1", "ClusterServiceVersion", "clusterserviceversions", true},
}

func newFake(t *testing.T) (*fakeAPI, *kube.Mapper) {
	f := &fakeAPI{objs: map[string]kube.Object{}, t: t}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c := &kube.Client{Base: srv.URL, HTTP: srv.Client()}
	return f, kube.NewMapper(c)
}

func mergeInto(dst, patch map[string]any) map[string]any {
	if dst == nil {
		dst = map[string]any{}
	}
	for k, v := range patch {
		if v == nil {
			delete(dst, k)
			continue
		}
		if pm, ok := v.(map[string]any); ok {
			dm, _ := dst[k].(map[string]any)
			dst[k] = mergeInto(dm, pm)
			continue
		}
		dst[k] = v
	}
	return dst
}

func clone(o kube.Object) kube.Object {
	b, _ := json.Marshal(o)
	var out kube.Object
	_ = json.Unmarshal(b, &out)
	return out
}

func matches(o kube.Object, sel string) bool {
	if sel == "" {
		return true
	}
	labels, _ := kube.Lookup(o, "metadata.labels").(map[string]any)
	for _, part := range strings.Split(sel, ",") {
		k, v, _ := strings.Cut(part, "=")
		if labels[k] != v {
			return false
		}
	}
	return true
}

// collection splits /api(s)/.../[namespaces/x/]plural[/name[/status]].
func (f *fakeAPI) parse(path string) (ki kindInfo, ns, name, sub string, ok bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	var gv string
	if parts[0] == "api" {
		gv, parts = parts[1], parts[2:]
	} else {
		gv, parts = parts[1]+"/"+parts[2], parts[3:]
	}
	if len(parts) >= 2 && parts[0] == "namespaces" && len(parts) > 2 {
		ns, parts = parts[1], parts[2:]
	}
	for _, k := range fakeKinds {
		if k.gv == gv && len(parts) > 0 && k.plural == parts[0] {
			ki, ok = k, true
		}
	}
	if len(parts) > 1 {
		name = parts[1]
	}
	if len(parts) > 2 {
		sub = parts[2]
	}
	return
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	reply := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	notFound := func() { reply(404, map[string]any{"reason": "NotFound", "message": r.URL.Path + " not found"}) }
	// discovery
	if p := strings.Trim(r.URL.Path, "/"); p == "api/v1" || (strings.HasPrefix(p, "apis/") && strings.Count(p, "/") == 2) {
		gv := strings.TrimPrefix(strings.TrimPrefix(p, "apis/"), "api/")
		var res []map[string]any
		for _, k := range fakeKinds {
			if k.gv == gv {
				res = append(res, map[string]any{"name": k.plural, "kind": k.kind, "namespaced": k.namespaced})
			}
		}
		if res == nil {
			notFound()
			return
		}
		reply(200, map[string]any{"resources": res})
		return
	}
	ki, ns, name, sub, ok := f.parse(r.URL.Path)
	if !ok {
		notFound()
		return
	}
	coll := ki.plural
	if ns != "" {
		coll = ns + "/" + coll
	}
	key := coll + "/" + name
	body, _ := io.ReadAll(r.Body)
	var in kube.Object
	_ = json.Unmarshal(body, &in)
	switch r.Method {
	case http.MethodGet:
		if name == "" {
			var items []kube.Object
			for k, o := range f.objs {
				okNS := ns == "" || strings.HasPrefix(k, ns+"/")
				if strings.Contains(k, "/"+ki.plural+"/") || strings.HasPrefix(k, ki.plural+"/") {
					if okNS && kube.Str(o, "kind") == ki.kind && matches(o, r.URL.Query().Get("labelSelector")) {
						items = append(items, clone(o))
					}
				}
			}
			reply(200, map[string]any{"items": items})
			return
		}
		o, ok := f.objs[key]
		if !ok {
			notFound()
			return
		}
		reply(200, o)
	case http.MethodPost:
		name = kube.Str(in, "metadata.name")
		key = coll + "/" + name
		if _, ok := f.objs[key]; ok {
			reply(409, map[string]any{"reason": "AlreadyExists", "message": "exists"})
			return
		}
		in["kind"], in["apiVersion"] = ki.kind, ki.gv
		kube.Meta(in)["generation"] = float64(1)
		f.objs[key] = in
		reply(201, in)
	case http.MethodPatch:
		o, exists := f.objs[key]
		ct := r.Header.Get("Content-Type")
		if !exists {
			if ct != "application/apply-patch+yaml" || sub != "" {
				notFound()
				return
			}
			o = kube.Object{}
		}
		if sub == "status" {
			st, _ := o["status"].(map[string]any)
			o["status"] = mergeInto(st, in["status"].(map[string]any))
		} else {
			if ct == "application/apply-patch+yaml" && r.URL.Query().Get("fieldManager") == "" {
				f.t.Errorf("apply without a field manager")
			}
			delete(in, "status")
			o = mergeInto(o, in)
			o["kind"], o["apiVersion"] = ki.kind, ki.gv
		}
		f.objs[key] = o
		if fins, _ := kube.Lookup(o, "metadata.finalizers").([]any); len(fins) == 0 && kube.Lookup(o, "metadata.deletionTimestamp") != nil {
			delete(f.objs, key)
		}
		reply(200, o)
	case http.MethodDelete:
		o, ok := f.objs[key]
		if !ok {
			notFound()
			return
		}
		if fins, _ := kube.Lookup(o, "metadata.finalizers").([]any); len(fins) > 0 {
			kube.Meta(o)["deletionTimestamp"] = time.Now().UTC().Format(time.RFC3339)
		} else {
			delete(f.objs, key)
		}
		reply(200, map[string]any{})
	}
}

func (f *fakeAPI) put(o kube.Object) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, k := range fakeKinds {
		if k.kind == kube.Str(o, "kind") && k.gv == kube.Str(o, "apiVersion") {
			coll := k.plural
			if ns := kube.Str(o, "metadata.namespace"); ns != "" {
				coll = ns + "/" + coll
			}
			f.objs[coll+"/"+kube.Str(o, "metadata.name")] = o
			return
		}
	}
	f.t.Fatalf("fake: unknown kind %s", kube.Str(o, "kind"))
}

func (f *fakeAPI) get(path string) kube.Object {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.objs[path]
}

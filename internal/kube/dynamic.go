package kube

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// Object is any Kubernetes object as decoded JSON. The operator applies
// manifests it does not know the Go types of, so it works on these.
type Object = map[string]any

// Str reads a string at a dotted path ("metadata.name").
func Str(o Object, path string) string {
	v, _ := Lookup(o, path).(string)
	return v
}

// Lookup walks a dotted path through nested maps.
func Lookup(o Object, path string) any {
	var cur any = o
	for _, p := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[p]
	}
	return cur
}

// Meta returns the metadata map of o, creating it when missing.
func Meta(o Object) map[string]any {
	m, ok := o["metadata"].(map[string]any)
	if !ok {
		m = map[string]any{}
		o["metadata"] = m
	}
	return m
}

// SetLabel sets one label on o.
func SetLabel(o Object, k, v string) {
	m := Meta(o)
	l, ok := m["labels"].(map[string]any)
	if !ok {
		l = map[string]any{}
		m["labels"] = l
	}
	l[k] = v
}

// Resource is what discovery says about one kind.
type Resource struct {
	Group, Version, Plural, Kind string
	Namespaced                   bool
}

// Mapper turns apiVersion+kind into REST paths, using API discovery. It
// re-reads a group version when a kind is missing, so CRDs created a moment
// ago are found.
type Mapper struct {
	c  *Client
	mu sync.Mutex
	gv map[string]map[string]Resource // apiVersion -> kind -> resource
}

// NewMapper returns a discovery-backed mapper for c.
func NewMapper(c *Client) *Mapper { return &Mapper{c: c, gv: map[string]map[string]Resource{}} }

// Client returns the client the mapper uses.
func (m *Mapper) Client() *Client { return m.c }

// Resource looks up apiVersion/kind.
func (m *Mapper) Resource(ctx context.Context, apiVersion, kind string) (Resource, error) {
	m.mu.Lock()
	r, ok := m.gv[apiVersion][kind]
	m.mu.Unlock()
	if ok {
		return r, nil
	}
	path := "/apis/" + apiVersion
	if !strings.Contains(apiVersion, "/") {
		path = "/api/" + apiVersion
	}
	var list struct {
		Resources []struct {
			Name       string `json:"name"`
			Kind       string `json:"kind"`
			Namespaced bool   `json:"namespaced"`
		} `json:"resources"`
	}
	if err := m.c.Get(ctx, path, &list); err != nil {
		return Resource{}, fmt.Errorf("discover %s: %w", apiVersion, err)
	}
	g, v := "", apiVersion
	if i := strings.Index(apiVersion, "/"); i >= 0 {
		g, v = apiVersion[:i], apiVersion[i+1:]
	}
	kinds := map[string]Resource{}
	for _, x := range list.Resources {
		if strings.Contains(x.Name, "/") { // subresources
			continue
		}
		kinds[x.Kind] = Resource{Group: g, Version: v, Plural: x.Name, Kind: x.Kind, Namespaced: x.Namespaced}
	}
	m.mu.Lock()
	m.gv[apiVersion] = kinds
	m.mu.Unlock()
	if r, ok := kinds[kind]; ok {
		return r, nil
	}
	return Resource{}, fmt.Errorf("the API server has no kind %s in %s", kind, apiVersion)
}

// Path is the REST path of a resource collection (name == "") or object.
func (r Resource) Path(ns, name string) string {
	p := "/api/" + r.Version
	if r.Group != "" {
		p = "/apis/" + r.Group + "/" + r.Version
	}
	if r.Namespaced && ns != "" {
		p += "/namespaces/" + url.PathEscape(ns)
	}
	p += "/" + r.Plural
	if name != "" {
		p += "/" + url.PathEscape(name)
	}
	return p
}

// ObjectPath returns the REST path of o.
func (m *Mapper) ObjectPath(ctx context.Context, o Object) (string, Resource, error) {
	r, err := m.Resource(ctx, Str(o, "apiVersion"), Str(o, "kind"))
	if err != nil {
		return "", r, err
	}
	ns := Str(o, "metadata.namespace")
	if r.Namespaced && ns == "" {
		return "", r, fmt.Errorf("%s %s has no namespace", r.Kind, Str(o, "metadata.name"))
	}
	return r.Path(ns, Str(o, "metadata.name")), r, nil
}

// Apply server-side-applies o as fieldManager, taking over conflicting
// fields (the operator owns what it applies, like OpenShift's CVO).
func (m *Mapper) Apply(ctx context.Context, o Object, fieldManager string) (Object, error) {
	p, _, err := m.ObjectPath(ctx, o)
	if err != nil {
		return nil, err
	}
	q := "?fieldManager=" + url.QueryEscape(fieldManager) + "&force=true"
	var out Object
	// JSON is YAML, so the apply-patch content type takes it as it is.
	err = m.c.Do(ctx, http.MethodPatch, p+q, o, &out, "application/apply-patch+yaml")
	return out, err
}

// Get fetches the live version of o (only apiVersion, kind and metadata
// are read from o).
func (m *Mapper) Get(ctx context.Context, o Object) (Object, error) {
	p, _, err := m.ObjectPath(ctx, o)
	if err != nil {
		return nil, err
	}
	var out Object
	return out, m.c.Get(ctx, p, &out)
}

// Delete removes o; a 404 is not an error.
func (m *Mapper) Delete(ctx context.Context, o Object) error {
	p, _, err := m.ObjectPath(ctx, o)
	if err != nil {
		return err
	}
	return m.c.Delete(ctx, p)
}

// List lists the objects of apiVersion/kind (in ns, or everywhere when ns
// is "") that match labelSelector.
func (m *Mapper) List(ctx context.Context, apiVersion, kind, ns, labelSelector string) ([]Object, error) {
	r, err := m.Resource(ctx, apiVersion, kind)
	if err != nil {
		return nil, err
	}
	p := r.Path(ns, "")
	if labelSelector != "" {
		p += "?labelSelector=" + url.QueryEscape(labelSelector)
	}
	var list struct {
		Items []Object `json:"items"`
	}
	if err := m.c.Get(ctx, p, &list); err != nil {
		return nil, err
	}
	for _, it := range list.Items { // list items carry no apiVersion/kind
		it["apiVersion"], it["kind"] = apiVersion, kind
	}
	return list.Items, nil
}

// UpdateStatus replaces the status subresource of o with status.
func (m *Mapper) UpdateStatus(ctx context.Context, o Object, status any) error {
	p, _, err := m.ObjectPath(ctx, o)
	if err != nil {
		return err
	}
	return m.c.MergePatch(ctx, p+"/status", map[string]any{"status": status}, nil)
}

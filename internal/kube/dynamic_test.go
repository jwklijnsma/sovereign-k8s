package kube

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type seen struct {
	method, path, query, contentType string
	body                             map[string]any
}

func dynServer(t *testing.T) (*Mapper, *[]seen, *int) {
	t.Helper()
	var (
		mu    sync.Mutex
		calls []seen
		disc  int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		calls = append(calls, seen{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Content-Type"), body})
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1":
			disc++
			_, _ = w.Write([]byte(`{"resources":[{"name":"configmaps","kind":"ConfigMap","namespaced":true},{"name":"pods/log","kind":"Pod","namespaced":true},{"name":"namespaces","kind":"Namespace","namespaced":false}]}`))
		case "/apis/example.io/v1":
			disc++
			_, _ = w.Write([]byte(`{"resources":[{"name":"widgets","kind":"Widget","namespaced":false}]}`))
		case "/apis/missing.io/v1":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"reason":"NotFound","message":"no group"}`))
		case "/api/v1/namespaces/x/configmaps":
			_, _ = w.Write([]byte(`{"items":[{"metadata":{"name":"a"}}]}`))
		case "/api/v1/namespaces/x/configmaps/gone":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"reason":"NotFound","message":"gone"}`))
		default:
			_, _ = w.Write([]byte(`{"metadata":{"name":"a","namespace":"x"}}`))
		}
	}))
	t.Cleanup(srv.Close)
	return NewMapper(&Client{Base: srv.URL, HTTP: srv.Client()}), &calls, &disc
}

func TestObjectHelpers(t *testing.T) {
	o := Object{"metadata": map[string]any{"name": "n"}, "spec": map[string]any{"a": map[string]any{"b": "c"}}}
	if Str(o, "metadata.name") != "n" || Str(o, "spec.a.b") != "c" || Str(o, "spec.x.y") != "" || Lookup(o, "spec.a.b.c") != nil {
		t.Fatal("lookup")
	}
	SetLabel(o, "k", "v")
	SetLabel(Object{}, "k", "v") // creates metadata and labels
	if Lookup(o, "metadata.labels").(map[string]any)["k"] != "v" {
		t.Fatal("label")
	}
}

func TestMapperDiscoveryAndPaths(t *testing.T) {
	m, _, disc := dynServer(t)
	ctx := context.Background()
	r, err := m.Resource(ctx, "v1", "ConfigMap")
	if err != nil || r.Plural != "configmaps" || !r.Namespaced || r.Path("x", "a") != "/api/v1/namespaces/x/configmaps/a" {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := m.Resource(ctx, "v1", "ConfigMap"); err != nil || *disc != 1 {
		t.Fatalf("discovery not cached: %d", *disc)
	}
	// A kind not (yet) served: discovery is read again, then an error.
	if _, err := m.Resource(ctx, "v1", "Secret"); err == nil || *disc != 2 {
		t.Fatalf("missing kind: %v, %d", err, *disc)
	}
	w, err := m.Resource(ctx, "example.io/v1", "Widget")
	if err != nil || w.Path("ignored", "w1") != "/apis/example.io/v1/widgets/w1" || w.Path("", "") != "/apis/example.io/v1/widgets" {
		t.Fatalf("%+v %v", w, err)
	}
	if _, err := m.Resource(ctx, "missing.io/v1", "X"); err == nil || !strings.Contains(err.Error(), "discover") {
		t.Fatal("missing group")
	}
	if _, _, err := m.ObjectPath(ctx, Object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "a"}}); err == nil {
		t.Fatal("a namespaced object without a namespace was accepted")
	}
	if m.Client() == nil {
		t.Fatal("client")
	}
}

func TestMapperVerbs(t *testing.T) {
	m, calls, _ := dynServer(t)
	ctx := context.Background()
	cm := Object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "a", "namespace": "x"}}
	if _, err := m.Apply(ctx, cm, "mgr"); err != nil {
		t.Fatal(err)
	}
	last := (*calls)[len(*calls)-1]
	if last.method != http.MethodPatch || last.contentType != "application/apply-patch+yaml" || !strings.Contains(last.query, "fieldManager=mgr") || !strings.Contains(last.query, "force=true") {
		t.Fatalf("apply: %+v", last)
	}
	if o, err := m.Get(ctx, cm); err != nil || Str(o, "metadata.name") != "a" {
		t.Fatal(err)
	}
	items, err := m.List(ctx, "v1", "ConfigMap", "x", "a=b")
	if err != nil || len(items) != 1 || Str(items[0], "kind") != "ConfigMap" || Str(items[0], "apiVersion") != "v1" {
		t.Fatalf("list %v %v", items, err)
	}
	if q := (*calls)[len(*calls)-1].query; q != "labelSelector=a%3Db" {
		t.Fatalf("selector %q", q)
	}
	if err := m.UpdateStatus(ctx, cm, map[string]any{"ok": true}); err != nil {
		t.Fatal(err)
	}
	last = (*calls)[len(*calls)-1]
	if !strings.HasSuffix(last.path, "/status") || last.contentType != "application/merge-patch+json" || last.body["status"] == nil {
		t.Fatalf("status: %+v", last)
	}
	gone := Object{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "gone", "namespace": "x"}}
	if err := m.Delete(ctx, gone); err != nil {
		t.Fatalf("a 404 on delete is not an error: %v", err)
	}
	if _, err := m.Get(ctx, gone); !IsNotFound(err) {
		t.Fatalf("expected not found, got %v", err)
	}
	bad := Object{"apiVersion": "nope.io/v1", "kind": "X", "metadata": map[string]any{"name": "a"}}
	if _, err := m.Apply(ctx, bad, "m"); err == nil {
		t.Fatal("unknown kind applied")
	}
	if _, err := m.Get(ctx, bad); err == nil {
		t.Fatal("unknown kind fetched")
	}
	if err := m.Delete(ctx, bad); err == nil {
		t.Fatal("unknown kind deleted")
	}
	if err := m.UpdateStatus(ctx, bad, nil); err == nil {
		t.Fatal("unknown kind status")
	}
	if _, err := m.List(ctx, "nope.io/v1", "X", "", ""); err == nil {
		t.Fatal("unknown kind listed")
	}
}

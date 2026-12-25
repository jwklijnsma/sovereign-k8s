package console

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
)

// Projects are namespaces with the label sk8s.io/project=true, made the way
// OpenShift makes them: a user who may "create projectrequests.sk8s.io"
// (ClusterRole sk8s-self-provisioner, bound to all authenticated users by
// default) asks for one; the console creates the namespace, makes the user
// its admin, and applies the project template (quota, limit range, default
// network policy) from the ConfigMap <namespace>/project-template.
const (
	ProjectLabel          = "sk8s.io/project"
	AnnotationDisplayName = "sk8s.io/display-name"
	AnnotationDescription = "sk8s.io/description"
	AnnotationRequester   = "sk8s.io/requester"
	templateConfigMap     = "project-template"
)

// Project is what the console shows for one.
type Project struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName,omitempty"`
	Description string `json:"description,omitempty"`
	Requester   string `json:"requester,omitempty"`
	Status      string `json:"status"`
	Created     string `json:"created,omitempty"`
	IsProject   bool   `json:"isProject"`
}

type namespace struct {
	Metadata kube.ObjectMeta `json:"metadata"`
	Status   struct {
		Phase string `json:"phase"`
	} `json:"status"`
}

func toProject(ns namespace) Project {
	p := Project{
		Name: ns.Metadata.Name, Status: ns.Status.Phase,
		DisplayName: ns.Metadata.Annotations[AnnotationDisplayName],
		Description: ns.Metadata.Annotations[AnnotationDescription],
		Requester:   ns.Metadata.Annotations[AnnotationRequester],
		IsProject:   ns.Metadata.Labels[ProjectLabel] == "true",
	}
	if ns.Metadata.CreationTimestamp != nil {
		p.Created = ns.Metadata.CreationTimestamp.UTC().Format("2006-01-02T15:04:05Z")
	}
	return p
}

// listProjects: cluster admins (and anyone who may list namespaces) get all
// namespaces; everyone else gets the projects in which they may list pods.
func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uc := s.user(r)
	var list struct {
		Items []namespace `json:"items"`
	}
	if err := uc.Get(ctx, "/api/v1/namespaces", &list); err == nil {
		out := make([]Project, 0, len(list.Items))
		for _, ns := range list.Items {
			out = append(out, toProject(ns))
		}
		writeJSON(w, out)
		return
	}
	u, err := whoami(ctx, uc)
	if err != nil {
		kubeError(w, err)
		return
	}
	if err := s.API.Get(ctx, "/api/v1/namespaces?labelSelector="+ProjectLabel+"%3Dtrue", &list); err != nil {
		kubeError(w, err)
		return
	}
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		out = []Project{}
		sem = make(chan struct{}, 10)
	)
	for _, ns := range list.Items {
		wg.Add(1)
		sem <- struct{}{}
		go func(ns namespace) {
			defer func() { <-sem; wg.Done() }()
			ok, err := s.can(ctx, u, ResourceAttributes{Namespace: ns.Metadata.Name, Verb: "list", Resource: "pods"})
			if err == nil && ok {
				mu.Lock()
				out = append(out, toProject(ns))
				mu.Unlock()
			}
		}(ns)
	}
	wg.Wait()
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	writeJSON(w, out)
}

var dns1123 = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// reserved prefixes nobody gets as a project.
var reservedPrefixes = []string{"kube-", "sk8s-", "default", "openshift"}

// ProjectRequest is the body of POST /api/projects.
type ProjectRequest struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	Description string `json:"description"`
}

// Validate checks the requested name.
func (p ProjectRequest) Validate() error {
	if len(p.Name) == 0 || len(p.Name) > 63 || !dns1123.MatchString(p.Name) {
		return fmt.Errorf("name must be 1-63 lower-case letters, digits or '-', starting and ending with a letter or digit")
	}
	for _, pre := range reservedPrefixes {
		if strings.HasPrefix(p.Name, pre) {
			return fmt.Errorf("names starting with %q are reserved", pre)
		}
	}
	if len(p.DisplayName) > 256 || len(p.Description) > 2048 {
		return fmt.Errorf("display name or description too long")
	}
	return nil
}

func (s *Server) createProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req ProjectRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		httpError(w, http.StatusBadRequest, "bad request body")
		return
	}
	if err := req.Validate(); err != nil {
		httpError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	u, err := whoami(ctx, s.user(r))
	if err != nil {
		kubeError(w, err)
		return
	}
	ok, err := s.can(ctx, u, ResourceAttributes{Verb: "create", Group: "sk8s.io", Resource: "projectrequests"})
	if err != nil {
		kubeError(w, err)
		return
	}
	if !ok {
		httpError(w, http.StatusForbidden, fmt.Sprintf("%s may not request projects (needs create on projectrequests.sk8s.io, e.g. ClusterRole sk8s-self-provisioner)", u.Username))
		return
	}
	if err := s.provision(ctx, req, u.Username); err != nil {
		if kube.IsConflict(err) {
			httpError(w, http.StatusConflict, "a project or namespace named "+req.Name+" already exists")
			return
		}
		kubeError(w, err)
		return
	}
	s.Log.Info("project created", "project", req.Name, "user", u.Username)
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, Project{Name: req.Name, DisplayName: req.DisplayName, Description: req.Description, Requester: u.Username, Status: "Active", IsProject: true})
}

func (s *Server) provision(ctx context.Context, req ProjectRequest, user string) error {
	// The name becomes part of API server paths. Checked here as well as in
	// Validate, so the paths below can never be built from an unchecked name.
	name := req.Name
	if !dns1123.MatchString(name) {
		return fmt.Errorf("invalid project name")
	}
	ns := map[string]any{
		"apiVersion": "v1", "kind": "Namespace",
		"metadata": map[string]any{
			"name":   name,
			"labels": map[string]string{ProjectLabel: "true", "pod-security.kubernetes.io/enforce": "restricted", "pod-security.kubernetes.io/warn": "restricted"},
			"annotations": map[string]string{
				AnnotationDisplayName: req.DisplayName, AnnotationDescription: req.Description, AnnotationRequester: user,
			},
		},
	}
	if err := s.API.Create(ctx, "/api/v1/namespaces", ns, nil); err != nil {
		return err
	}
	rollback := func(err error) error {
		s.Log.Warn("project rollback", "project", name, "err", err)
		_ = s.API.Delete(context.WithoutCancel(ctx), "/api/v1/namespaces/"+name)
		return err
	}
	rb := map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding",
		"metadata": map[string]any{"name": "admin", "namespace": name},
		"roleRef":  map[string]string{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "admin"},
		"subjects": []map[string]string{{"apiGroup": "rbac.authorization.k8s.io", "kind": "User", "name": user}},
	}
	if err := s.API.Create(ctx, "/apis/rbac.authorization.k8s.io/v1/namespaces/"+name+"/rolebindings", rb, nil); err != nil {
		return rollback(err)
	}
	objs, err := s.template(ctx, req, user)
	if err != nil {
		return rollback(err)
	}
	for _, o := range objs {
		path, err := collectionPath(o, name)
		if err != nil {
			return rollback(err)
		}
		if err := s.API.Create(ctx, path, o, nil); err != nil && !kube.IsConflict(err) {
			return rollback(fmt.Errorf("project template: %w", err))
		}
	}
	return nil
}

// template reads the project template ConfigMap (key template.json: a JSON
// list of objects) and fills in ${PROJECT_NAME}, ${PROJECT_DISPLAYNAME},
// ${PROJECT_DESCRIPTION} and ${PROJECT_REQUESTING_USER}.
func (s *Server) template(ctx context.Context, req ProjectRequest, user string) ([]map[string]any, error) {
	var cm struct {
		Data map[string]string `json:"data"`
	}
	err := s.API.Get(ctx, "/api/v1/namespaces/"+s.Namespace+"/configmaps/"+templateConfigMap, &cm)
	if kube.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	raw := cm.Data["template.json"]
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var objs []map[string]any
	if err := json.Unmarshal([]byte(raw), &objs); err != nil {
		return nil, fmt.Errorf("project template is not a JSON list: %w", err)
	}
	repl := map[string]string{
		"${PROJECT_NAME}": req.Name, "${PROJECT_DISPLAYNAME}": req.DisplayName,
		"${PROJECT_DESCRIPTION}": req.Description, "${PROJECT_REQUESTING_USER}": user,
	}
	for i, o := range objs {
		objs[i] = substitute(o, repl).(map[string]any)
	}
	return objs, nil
}

// substitute replaces parameters in every string of a decoded JSON value
// (never in keys, and never by re-parsing text, so a user-chosen display
// name can't inject structure).
func substitute(v any, repl map[string]string) any {
	switch t := v.(type) {
	case string:
		for k, r := range repl {
			t = strings.ReplaceAll(t, k, r)
		}
		return t
	case map[string]any:
		for k, x := range t {
			t[k] = substitute(x, repl)
		}
		return t
	case []any:
		for i, x := range t {
			t[i] = substitute(x, repl)
		}
		return t
	}
	return v
}

var templateKinds = map[string]string{
	"v1/ResourceQuota":                         "/api/v1/namespaces/%s/resourcequotas",
	"v1/LimitRange":                            "/api/v1/namespaces/%s/limitranges",
	"v1/ServiceAccount":                        "/api/v1/namespaces/%s/serviceaccounts",
	"v1/ConfigMap":                             "/api/v1/namespaces/%s/configmaps",
	"networking.k8s.io/v1/NetworkPolicy":       "/apis/networking.k8s.io/v1/namespaces/%s/networkpolicies",
	"rbac.authorization.k8s.io/v1/RoleBinding": "/apis/rbac.authorization.k8s.io/v1/namespaces/%s/rolebindings",
	"rbac.authorization.k8s.io/v1/Role":        "/apis/rbac.authorization.k8s.io/v1/namespaces/%s/roles",
	"policy/v1/PodDisruptionBudget":            "/apis/policy/v1/namespaces/%s/poddisruptionbudgets",
}

func collectionPath(o map[string]any, ns string) (string, error) {
	key := fmt.Sprint(o["apiVersion"]) + "/" + fmt.Sprint(o["kind"])
	p, ok := templateKinds[key]
	if !ok {
		return "", fmt.Errorf("project template: kind %s is not supported", key)
	}
	if md, ok := o["metadata"].(map[string]any); ok {
		md["namespace"] = ns
	} else {
		return "", fmt.Errorf("project template: %s without metadata", key)
	}
	return fmt.Sprintf(p, ns), nil
}

// deleteProject: project admins may delete their own project (verb delete on
// projects.sk8s.io in that namespace, aggregated into ClusterRole admin).
func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	name := r.PathValue("name")
	u, err := whoami(ctx, s.user(r))
	if err != nil {
		kubeError(w, err)
		return
	}
	var ns namespace
	if err := s.API.Get(ctx, "/api/v1/namespaces/"+name, &ns); err != nil {
		kubeError(w, err)
		return
	}
	if ns.Metadata.Labels[ProjectLabel] != "true" {
		// Not a project: only someone who may delete namespaces themselves.
		if err := s.user(r).Delete(ctx, "/api/v1/namespaces/"+name); err != nil {
			kubeError(w, err)
			return
		}
		writeJSON(w, map[string]string{"status": "deleting"})
		return
	}
	ok, err := s.can(ctx, u, ResourceAttributes{Namespace: name, Verb: "delete", Group: "sk8s.io", Resource: "projects", Name: name})
	if err != nil {
		kubeError(w, err)
		return
	}
	if !ok {
		httpError(w, http.StatusForbidden, u.Username+" may not delete project "+name)
		return
	}
	if err := s.API.Delete(ctx, "/api/v1/namespaces/"+name); err != nil {
		kubeError(w, err)
		return
	}
	s.Log.Info("project deleted", "project", name, "user", u.Username)
	writeJSON(w, map[string]string{"status": "deleting"})
}

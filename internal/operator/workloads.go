package operator

import (
	"context"
	"fmt"
	"strings"

	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
)

// Ref points at one object.
type Ref struct {
	APIVersion string `json:"apiVersion,omitempty"`
	Kind       string `json:"kind"`
	Namespace  string `json:"namespace,omitempty"`
	Name       string `json:"name"`
}

func refOf(o kube.Object) Ref {
	return Ref{APIVersion: kube.Str(o, "apiVersion"), Kind: kube.Str(o, "kind"), Namespace: kube.Str(o, "metadata.namespace"), Name: kube.Str(o, "metadata.name")}
}

func (r Ref) String() string {
	if r.Namespace != "" {
		return r.Kind + " " + r.Namespace + "/" + r.Name
	}
	return r.Kind + " " + r.Name
}

func (r Ref) object() kube.Object {
	av := r.APIVersion
	if av == "" {
		av = defaultAPIVersion[r.Kind]
	}
	m := map[string]any{"name": r.Name}
	if r.Namespace != "" {
		m["namespace"] = r.Namespace
	}
	return kube.Object{"apiVersion": av, "kind": r.Kind, "metadata": m}
}

var defaultAPIVersion = map[string]string{"Deployment": "apps/v1", "DaemonSet": "apps/v1", "StatefulSet": "apps/v1", "Pod": "v1"}

func isWorkload(kind string) bool {
	return kind == "Deployment" || kind == "DaemonSet" || kind == "StatefulSet"
}

// health is the state of a set of workloads.
type health struct {
	Available   bool // every workload serves (at least one ready replica, or none wanted)
	Progressing bool // a rollout is going on
	Degraded    bool // a workload is missing or has nothing ready
	Message     string
	Versions    []string // image tags seen, for "operand" versions
}

func num(o kube.Object, path string) int64 {
	switch v := kube.Lookup(o, path).(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	case int:
		return int64(v)
	}
	return 0
}

// workloadHealth reads Deployments, DaemonSets and StatefulSets the way
// OpenShift operators judge their operands.
func workloadHealth(ctx context.Context, m *kube.Mapper, refs []Ref) health {
	h := health{Available: true}
	var notes []string
	seen := map[string]bool{}
	for _, r := range refs {
		o, err := m.Get(ctx, r.object())
		if err != nil {
			h.Available, h.Degraded = false, true
			if kube.IsNotFound(err) {
				notes = append(notes, r.String()+" is missing")
			} else {
				notes = append(notes, r.String()+": "+err.Error())
			}
			continue
		}
		var want, ready, updated int64
		switch r.Kind {
		case "DaemonSet":
			want, ready, updated = num(o, "status.desiredNumberScheduled"), num(o, "status.numberAvailable"), num(o, "status.updatedNumberScheduled")
		case "Deployment":
			want, ready, updated = 1, num(o, "status.availableReplicas"), num(o, "status.updatedReplicas")
			if v, ok := kube.Lookup(o, "spec.replicas").(float64); ok {
				want = int64(v)
			}
		default: // StatefulSet
			want, ready, updated = 1, num(o, "status.readyReplicas"), num(o, "status.updatedReplicas")
			if v, ok := kube.Lookup(o, "spec.replicas").(float64); ok {
				want = int64(v)
			}
		}
		gen, obs := num(o, "metadata.generation"), num(o, "status.observedGeneration")
		switch {
		case want > 0 && ready == 0:
			h.Available, h.Degraded = false, true
			notes = append(notes, fmt.Sprintf("%s has no ready pods (0 of %d)", r, want))
		case obs < gen || updated < want || ready < want:
			h.Progressing = true
			notes = append(notes, fmt.Sprintf("%s: %d of %d ready, %d updated", r, ready, want, updated))
		}
		if cs, ok := kube.Lookup(o, "spec.template.spec.containers").([]any); ok {
			for _, c := range cs {
				img, _ := c.(map[string]any)["image"].(string)
				if i := strings.LastIndex(img, ":"); i > 0 && !strings.Contains(img[i:], "/") {
					if t := img[i+1:]; !seen[t] {
						seen[t] = true
						h.Versions = append(h.Versions, t)
					}
				}
			}
		}
	}
	h.Message = strings.Join(notes, "; ")
	return h
}

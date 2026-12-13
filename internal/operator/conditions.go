// Package operator is sk8s-operator: the platform's ClusterVersion and
// ClusterOperators (like OpenShift's cluster-version operator) and a small
// Operator Lifecycle Manager (CatalogSource, PackageManifest, Subscription,
// ClusterServiceVersion) for installing operators from offline catalogs.
package operator

import (
	"time"
)

// Condition is a status condition as OpenShift writes them.
type Condition struct {
	Type               string `json:"type"`
	Status             string `json:"status"` // "True", "False", "Unknown"
	Reason             string `json:"reason,omitempty"`
	Message            string `json:"message,omitempty"`
	LastTransitionTime string `json:"lastTransitionTime,omitempty"`
}

func tf(b bool) string {
	if b {
		return "True"
	}
	return "False"
}

// setCondition updates c in conds, keeping lastTransitionTime when the
// status did not change.
func setCondition(conds []Condition, c Condition, now time.Time) []Condition {
	for i := range conds {
		if conds[i].Type != c.Type {
			continue
		}
		if conds[i].Status == c.Status && conds[i].LastTransitionTime != "" {
			c.LastTransitionTime = conds[i].LastTransitionTime
		} else {
			c.LastTransitionTime = now.UTC().Format(time.RFC3339)
		}
		conds[i] = c
		return conds
	}
	c.LastTransitionTime = now.UTC().Format(time.RFC3339)
	return append(conds, c)
}

// conditionsOf decodes status.conditions of a dynamic object.
func conditionsOf(o map[string]any) []Condition {
	st, _ := o["status"].(map[string]any)
	raw, _ := st["conditions"].([]any)
	var out []Condition
	for _, r := range raw {
		m, ok := r.(map[string]any)
		if !ok {
			continue
		}
		s := func(k string) string { v, _ := m[k].(string); return v }
		out = append(out, Condition{Type: s("type"), Status: s("status"), Reason: s("reason"), Message: s("message"), LastTransitionTime: s("lastTransitionTime")})
	}
	return out
}

func condStatus(conds []Condition, t string) string {
	for _, c := range conds {
		if c.Type == t {
			return c.Status
		}
	}
	return "Unknown"
}

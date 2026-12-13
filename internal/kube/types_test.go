package kube

import (
	"encoding/json"
	"testing"
)

func TestPodRequestsWithSidecars(t *testing.T) {
	var p Pod
	// A runner pod: an init container that copies files, a dind sidecar,
	// and the runner.
	err := json.Unmarshal([]byte(`{"spec":{
	  "initContainers":[
	    {"name":"init","resources":{"requests":{"cpu":"3","memory":"1Gi"}}},
	    {"name":"dind","restartPolicy":"Always","resources":{"requests":{"cpu":"1","memory":"2Gi"}}}],
	  "containers":[{"name":"runner","resources":{"requests":{"cpu":"500m","memory":"1Gi"}}}]}}`), &p)
	if err != nil {
		t.Fatal(err)
	}
	cpu, mem := p.Requests()
	// init alone needs 3 CPU (more than dind+runner = 1.5); memory: dind+runner = 3Gi.
	if cpu != 3000 || mem != 3<<30 {
		t.Fatalf("Requests() = %d m, %d B; want 3000 m, %d B", cpu, mem, int64(3<<30))
	}
}

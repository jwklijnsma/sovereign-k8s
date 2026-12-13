package pve

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestExecAndTasks(t *testing.T) {
	polls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "PVEAPIToken=sk8s@pve!as=s3cret" {
			t.Errorf("auth header %q", got)
		}
		_ = r.ParseForm()
		switch {
		case strings.HasSuffix(r.URL.Path, "/agent/exec"):
			if got := r.PostForm["command"]; len(got) != 3 || got[0] != "/usr/local/sbin/sk8s-node-join" {
				t.Errorf("command = %v", got)
			}
			_, _ = w.Write([]byte(`{"data":{"pid":42}}`))
		case strings.HasSuffix(r.URL.Path, "/agent/exec-status"):
			polls++
			if polls < 2 {
				_, _ = w.Write([]byte(`{"data":{"exited":0}}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":{"exited":1,"exitcode":0,"out-data":"joined"}}`))
		case strings.HasSuffix(r.URL.Path, "/clone"):
			if r.PostForm.Get("full") != "1" || r.PostForm.Get("target") != "pve2" {
				t.Errorf("clone form %v", r.PostForm)
			}
			_, _ = w.Write([]byte(`{"data":"UPID:pve1:1"}`))
		case strings.Contains(r.URL.Path, "/tasks/"):
			_, _ = w.Write([]byte(`{"data":{"status":"stopped","exitstatus":"OK"}}`))
		case r.URL.Path == "/api2/json/cluster/resources":
			_, _ = w.Write([]byte(`{"data":[{"vmid":101,"node":"pve1","name":"w-101","tags":"sk8s;sk8s-pool-w"},{"vmid":9000,"node":"pve1","name":"tpl","tags":"sk8s-pool-w","template":1},{"vmid":102,"node":"pve1","name":"x","tags":"other"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &Client{Base: srv.URL, TokenID: "sk8s@pve!as", Secret: "s3cret", HTTP: srv.Client(), Poll: time.Millisecond}
	ctx := context.Background()
	res, err := c.Exec(ctx, "pve1", 101, []string{"/usr/local/sbin/sk8s-node-join", "--token", "abc"})
	if err != nil || res.Stdout != "joined" {
		t.Fatalf("exec: %+v %v", res, err)
	}
	if err := c.Clone(ctx, CloneSpec{SourceNode: "pve1", TemplateID: 9000, NewID: 101, Name: "w-101", TargetNode: "pve2", Full: true}); err != nil {
		t.Fatal(err)
	}
	vms, err := c.VMsWithTag(ctx, "sk8s-pool-w")
	if err != nil || len(vms) != 1 || vms[0].VMID != 101 {
		t.Fatalf("VMsWithTag = %+v %v (templates must be skipped)", vms, err)
	}
}

func TestNextIDInRange(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api2/json/cluster/resources":
			_, _ = w.Write([]byte(`{"data":[{"vmid":4150,"node":"pve1"},{"vmid":4151,"node":"pve1"}]}`))
		case "/api2/json/cluster/nextid":
			switch r.URL.Query().Get("vmid") {
			case "4152": // reserved elsewhere: Proxmox refuses it
				http.Error(w, `{"errors":{"vmid":"VM 4152 already exists"}}`, http.StatusBadRequest)
			case "":
				_, _ = w.Write([]byte(`{"data":"100"}`))
			default:
				_, _ = w.Write([]byte(`{"data":"` + r.URL.Query().Get("vmid") + `"}`))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := &Client{Base: srv.URL, TokenID: "a@pve!b", Secret: "s", HTTP: srv.Client()}
	ctx := context.Background()
	if id, err := c.NextID(ctx, 4150, 4199); err != nil || id != 4153 {
		t.Fatalf("NextID in range = %d %v, want 4153", id, err)
	}
	if _, err := c.NextID(ctx, 4150, 4152); err == nil {
		t.Fatal("full range: want an error")
	}
	if id, err := c.NextID(ctx, 0, 0); err != nil || id != 100 {
		t.Fatalf("NextID without range = %d %v", id, err)
	}
}

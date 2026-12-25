package pve

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakePVE records every call and answers like the Proxmox VE API for one VM.
type fakePVE struct {
	mu     sync.Mutex
	calls  []string
	status string // answer of status/current; "" = the VM does not exist
	code   int    // status code for "does not exist" (404 or 500)
	fail   string // path suffix that answers 500
}

func (f *fakePVE) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_ = r.ParseForm()
	path := strings.TrimPrefix(r.URL.Path, "/api2/json")
	call := r.Method + " " + path
	if enc := r.Form.Encode(); enc != "" {
		call += " " + enc
	}
	if !strings.Contains(path, "/tasks/") {
		f.calls = append(f.calls, call)
	}
	switch {
	case f.fail != "" && strings.HasSuffix(path, f.fail):
		http.Error(w, "storage is offline", http.StatusInternalServerError)
	case strings.HasSuffix(path, "/status/current"):
		if f.status == "" {
			http.Error(w, "Configuration file 'nodes/pve1/qemu-server/101.conf' does not exist", f.code)
			return
		}
		_, _ = w.Write([]byte(`{"data":{"status":"` + f.status + `"}}`))
	case strings.HasSuffix(path, "/config") && r.Method == http.MethodGet:
		_, _ = w.Write([]byte(`{"data":{"ipconfig0":"ip=192.168.1.21/24,gw=192.168.1.1","cores":4,"onboot":1}}`))
	case strings.HasSuffix(path, "/config"), strings.HasSuffix(path, "/agent/ping"):
		_, _ = w.Write([]byte(`{"data":null}`))
	case strings.Contains(path, "/tasks/"):
		_, _ = w.Write([]byte(`{"data":{"status":"stopped","exitstatus":"OK"}}`))
	default:
		_, _ = w.Write([]byte(`{"data":"UPID:pve1:0001"}`))
	}
}

func newFakePVE(t *testing.T, f *fakePVE) *Client {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return &Client{Base: srv.URL + "/", TokenID: "sk8s@pve!as", Secret: "s3cret", HTTP: srv.Client(), Poll: time.Millisecond}
}

func TestVMSettingsAndPower(t *testing.T) {
	f := &fakePVE{}
	c := newFakePVE(t, f)
	ctx := context.Background()

	cfg, err := c.Config(ctx, "pve1", 101)
	if err != nil {
		t.Fatal(err)
	}
	// Numbers come back as strings too, so callers can treat every setting alike.
	if cfg["ipconfig0"] != "ip=192.168.1.21/24,gw=192.168.1.1" || cfg["cores"] != "4" || cfg["onboot"] != "1" {
		t.Errorf("Config = %v", cfg)
	}
	steps := []struct {
		name string
		do   func() error
	}{
		{"SetConfig", func() error {
			return c.SetConfig(ctx, "pve1", 101, map[string]string{"description": "worker", "tags": "sk8s"})
		}},
		{"ResizeDisk", func() error { return c.ResizeDisk(ctx, "pve1", 101, "scsi0", "40G") }},
		{"Start", func() error { return c.Start(ctx, "pve1", 101) }},
		{"Stop", func() error { return c.Stop(ctx, "pve1", 101) }},
	}
	for _, s := range steps {
		if err := s.do(); err != nil {
			t.Errorf("%s: %v", s.name, err)
		}
	}
	if !c.AgentReady(ctx, "pve1", 101) {
		t.Error("AgentReady = false for an agent that answers")
	}
	want := []string{
		"GET /nodes/pve1/qemu/101/config",
		"PUT /nodes/pve1/qemu/101/config description=worker&tags=sk8s",
		"PUT /nodes/pve1/qemu/101/resize disk=scsi0&size=40G",
		"POST /nodes/pve1/qemu/101/status/start",
		"POST /nodes/pve1/qemu/101/status/stop",
		"POST /nodes/pve1/qemu/101/agent/ping",
	}
	if strings.Join(f.calls, "\n") != strings.Join(want, "\n") {
		t.Errorf("calls:\n%s\nwant:\n%s", strings.Join(f.calls, "\n"), strings.Join(want, "\n"))
	}
}

func TestDestroy(t *testing.T) {
	const del = "DELETE /nodes/pve1/qemu/101 destroy-unreferenced-disks=1&purge=1"
	for name, tc := range map[string]struct {
		pve     *fakePVE
		want    []string
		wantErr bool
	}{
		"running VM is stopped first": {pve: &fakePVE{status: "running"}, want: []string{"GET /nodes/pve1/qemu/101/status/current", "POST /nodes/pve1/qemu/101/status/stop", del}},
		"stopped VM is deleted":       {pve: &fakePVE{status: "stopped"}, want: []string{"GET /nodes/pve1/qemu/101/status/current", del}},
		"VM already gone (404)":       {pve: &fakePVE{code: 404}, want: []string{"GET /nodes/pve1/qemu/101/status/current"}},
		"VM already gone (500)":       {pve: &fakePVE{code: 500}, want: []string{"GET /nodes/pve1/qemu/101/status/current"}},
		"status unknown: do nothing":  {pve: &fakePVE{fail: "/status/current"}, want: []string{"GET /nodes/pve1/qemu/101/status/current"}, wantErr: true},
		"stop fails: do not delete":   {pve: &fakePVE{status: "running", fail: "/status/stop"}, want: []string{"GET /nodes/pve1/qemu/101/status/current", "POST /nodes/pve1/qemu/101/status/stop"}, wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := tc.pve
			err := newFakePVE(t, f).Destroy(context.Background(), "pve1", 101)
			if (err != nil) != tc.wantErr {
				t.Errorf("err = %v, want an error: %v", err, tc.wantErr)
			}
			if strings.Join(f.calls, "\n") != strings.Join(tc.want, "\n") {
				t.Errorf("calls:\n%s\nwant:\n%s", strings.Join(f.calls, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}

func TestErrorsNameTheProxmoxAnswer(t *testing.T) {
	c := newFakePVE(t, &fakePVE{fail: "/config"})
	_, err := c.Config(context.Background(), "pve1", 101)
	var ae *APIError
	if !errors.As(err, &ae) || ae.Code != 500 {
		t.Fatalf("err = %v, want an *APIError with code 500", err)
	}
	if msg := err.Error(); !strings.Contains(msg, "500") || !strings.Contains(msg, "storage is offline") {
		t.Errorf("message %q does not carry the status and the Proxmox text", msg)
	}
	c.Base = "http://127.0.0.1:1"
	if c.AgentReady(context.Background(), "pve1", 101) {
		t.Error("AgentReady = true for an unreachable API")
	}
}

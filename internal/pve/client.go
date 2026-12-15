// Package pve is a small Proxmox VE API client (standard library only) with
// the calls the sovereign-k8s autoscaler needs: clone a template, configure
// and start the VM, run commands in it through the QEMU guest agent, and
// delete it again.
package pve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Client is one Proxmox VE API endpoint (any node of a cluster).
type Client struct {
	Base    string // https://pve:8006 (no /api2/json)
	TokenID string // user@realm!tokenname
	Secret  string
	HTTP    *http.Client
	// Poll is how often task and guest-agent status is polled.
	Poll time.Duration
}

// APIError is a non-2xx answer from Proxmox.
type APIError struct {
	Code int
	Body string
}

func (e *APIError) Error() string { return fmt.Sprintf("proxmox API: %d: %s", e.Code, e.Body) }

func (c *Client) poll() time.Duration {
	if c.Poll > 0 {
		return c.Poll
	}
	return 2 * time.Second
}

func (c *Client) do(ctx context.Context, method, path string, form url.Values, out any) error {
	u := strings.TrimRight(c.Base, "/") + "/api2/json" + path
	var body io.Reader
	if form != nil && (method == http.MethodGet || method == http.MethodDelete) {
		u += "?" + form.Encode()
	} else if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "PVEAPIToken="+c.TokenID+"="+c.Secret)
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &APIError{Code: resp.StatusCode, Body: strings.TrimSpace(string(data))}
	}
	if out == nil {
		return nil
	}
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(data, &env); err != nil {
		return err
	}
	if len(env.Data) == 0 || string(env.Data) == "null" {
		return nil
	}
	return json.Unmarshal(env.Data, out)
}

// VM is one entry of /cluster/resources?type=vm.
type VM struct {
	VMID     int    `json:"vmid"`
	Type     string `json:"type"` // qemu or lxc
	Node     string `json:"node"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	Tags     string `json:"tags"`
	Template int    `json:"template"`
}

// HasTag reports whether the VM carries tag.
func (v VM) HasTag(tag string) bool {
	for _, t := range strings.FieldsFunc(v.Tags, func(r rune) bool { return r == ';' || r == ',' || r == ' ' }) {
		if t == tag {
			return true
		}
	}
	return false
}

// VMs lists every VM in the Proxmox cluster.
func (c *Client) VMs(ctx context.Context) ([]VM, error) {
	var out []VM
	err := c.do(ctx, http.MethodGet, "/cluster/resources", url.Values{"type": {"vm"}}, &out)
	sort.Slice(out, func(i, j int) bool { return out[i].VMID < out[j].VMID })
	return out, err
}

// VMsWithTag lists the (non-template) VMs that carry tag.
func (c *Client) VMsWithTag(ctx context.Context, tag string) ([]VM, error) {
	all, err := c.VMs(ctx)
	if err != nil {
		return nil, err
	}
	var out []VM
	for _, v := range all {
		if v.Template == 0 && v.HasTag(tag) {
			out = append(out, v)
		}
	}
	return out, nil
}

// NextID asks Proxmox for a free VMID.
func (c *Client) NextID(ctx context.Context, first, last int) (int, error) {
	if first <= 0 {
		var s json.Number
		if err := c.do(ctx, http.MethodGet, "/cluster/nextid", nil, &s); err != nil {
			return 0, err
		}
		return strconv.Atoi(s.String())
	}
	// The lowest free VMID in [first, last]: skip what the cluster lists,
	// then let Proxmox confirm the ID is free (it also knows reserved IDs).
	vms, err := c.VMs(ctx)
	if err != nil {
		return 0, err
	}
	used := make(map[int]bool, len(vms))
	for _, vm := range vms {
		used[vm.VMID] = true
	}
	for id := first; id <= last; id++ {
		if used[id] {
			continue
		}
		var s json.Number
		if err := c.do(ctx, http.MethodGet, "/cluster/nextid", url.Values{"vmid": {strconv.Itoa(id)}}, &s); err == nil {
			return id, nil
		}
	}
	return 0, fmt.Errorf("no free VMID in %d-%d", first, last)
}

// WaitTask waits for a task (UPID) to finish and returns an error when it
// did not end with "OK".
func (c *Client) WaitTask(ctx context.Context, node, upid string) error {
	for {
		var st struct {
			Status     string `json:"status"`
			ExitStatus string `json:"exitstatus"`
		}
		if err := c.do(ctx, http.MethodGet, "/nodes/"+node+"/tasks/"+url.PathEscape(upid)+"/status", nil, &st); err != nil {
			return err
		}
		if st.Status == "stopped" {
			if st.ExitStatus != "OK" && !strings.HasPrefix(st.ExitStatus, "WARNINGS") {
				return fmt.Errorf("proxmox task %s: %s", upid, st.ExitStatus)
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(c.poll()):
		}
	}
}

func (c *Client) task(ctx context.Context, node, method, path string, form url.Values) error {
	var upid string
	if err := c.do(ctx, method, path, form, &upid); err != nil {
		return err
	}
	if upid == "" {
		return nil
	}
	return c.WaitTask(ctx, node, upid)
}

// CloneSpec describes a new VM cloned from a template.
type CloneSpec struct {
	SourceNode string // node that holds the template
	TemplateID int
	NewID      int
	Name       string
	TargetNode string // node to place the clone on (shared storage needed if different)
	Storage    string // target storage for a full clone ("" = same as template)
	Pool       string // Proxmox resource pool ("" = none)
	Full       bool
}

// Clone clones a template and waits for the clone to finish.
func (c *Client) Clone(ctx context.Context, s CloneSpec) error {
	f := url.Values{"newid": {strconv.Itoa(s.NewID)}, "name": {s.Name}}
	if s.TargetNode != "" && s.TargetNode != s.SourceNode {
		f.Set("target", s.TargetNode)
	}
	if s.Full {
		f.Set("full", "1")
		if s.Storage != "" {
			f.Set("storage", s.Storage)
		}
	}
	if s.Pool != "" {
		f.Set("pool", s.Pool)
	}
	return c.task(ctx, s.SourceNode, http.MethodPost, fmt.Sprintf("/nodes/%s/qemu/%d/clone", s.SourceNode, s.TemplateID), f)
}

// Config returns the VM's configuration as flat strings (ipconfig0,
// description, ...).
func (c *Client) Config(ctx context.Context, node string, vmid int) (map[string]string, error) {
	var raw map[string]any
	if err := c.do(ctx, http.MethodGet, fmt.Sprintf("/nodes/%s/qemu/%d/config", node, vmid), nil, &raw); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		out[k] = fmt.Sprint(v)
	}
	return out, nil
}

// SetConfig changes VM settings (synchronous PUT).
func (c *Client) SetConfig(ctx context.Context, node string, vmid int, cfg map[string]string) error {
	f := url.Values{}
	for k, v := range cfg {
		f.Set(k, v)
	}
	return c.do(ctx, http.MethodPut, fmt.Sprintf("/nodes/%s/qemu/%d/config", node, vmid), f, nil)
}

// ResizeDisk sets disk (e.g. "scsi0") to size (e.g. "40G"); growing only.
func (c *Client) ResizeDisk(ctx context.Context, node string, vmid int, disk, size string) error {
	return c.task(ctx, node, http.MethodPut, fmt.Sprintf("/nodes/%s/qemu/%d/resize", node, vmid),
		url.Values{"disk": {disk}, "size": {size}})
}

// Start powers the VM on.
func (c *Client) Start(ctx context.Context, node string, vmid int) error {
	return c.task(ctx, node, http.MethodPost, fmt.Sprintf("/nodes/%s/qemu/%d/status/start", node, vmid), url.Values{})
}

// Stop powers the VM off hard.
func (c *Client) Stop(ctx context.Context, node string, vmid int) error {
	return c.task(ctx, node, http.MethodPost, fmt.Sprintf("/nodes/%s/qemu/%d/status/stop", node, vmid), url.Values{})
}

// Destroy stops (if needed) and deletes the VM with its disks.
func (c *Client) Destroy(ctx context.Context, node string, vmid int) error {
	var st struct {
		Status string `json:"status"`
	}
	if err := c.do(ctx, http.MethodGet, fmt.Sprintf("/nodes/%s/qemu/%d/status/current", node, vmid), nil, &st); err != nil {
		var ae *APIError
		if errors.As(err, &ae) && (ae.Code == 404 || ae.Code == 500 && strings.Contains(ae.Body, "does not exist")) {
			return nil
		}
		return err
	}
	if st.Status == "running" {
		if err := c.Stop(ctx, node, vmid); err != nil {
			return err
		}
	}
	return c.task(ctx, node, http.MethodDelete, fmt.Sprintf("/nodes/%s/qemu/%d", node, vmid),
		url.Values{"purge": {"1"}, "destroy-unreferenced-disks": {"1"}})
}

// AgentReady reports whether the QEMU guest agent answers.
func (c *Client) AgentReady(ctx context.Context, node string, vmid int) bool {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/nodes/%s/qemu/%d/agent/ping", node, vmid), url.Values{}, nil) == nil
}

// ExecResult is the outcome of a guest-agent command.
type ExecResult struct {
	ExitCode int
	Stdout   string
	Stderr   string
}

// Exec runs argv inside the VM through the guest agent and waits for it.
// The secret parts of argv never leave the Proxmox API: no SSH, no network
// path from the controller to the VM is needed.
func (c *Client) Exec(ctx context.Context, node string, vmid int, argv []string) (ExecResult, error) {
	if len(argv) == 0 {
		return ExecResult{}, errors.New("empty command")
	}
	f := url.Values{}
	for _, a := range argv {
		f.Add("command", a)
	}
	var started struct {
		PID int `json:"pid"`
	}
	if err := c.do(ctx, http.MethodPost, fmt.Sprintf("/nodes/%s/qemu/%d/agent/exec", node, vmid), f, &started); err != nil {
		return ExecResult{}, err
	}
	for {
		var st struct {
			Exited   int    `json:"exited"`
			ExitCode int    `json:"exitcode"`
			OutData  string `json:"out-data"`
			ErrData  string `json:"err-data"`
		}
		err := c.do(ctx, http.MethodGet, fmt.Sprintf("/nodes/%s/qemu/%d/agent/exec-status", node, vmid),
			url.Values{"pid": {strconv.Itoa(started.PID)}}, &st)
		if err != nil {
			return ExecResult{}, err
		}
		if st.Exited == 1 {
			return ExecResult{ExitCode: st.ExitCode, Stdout: st.OutData, Stderr: st.ErrData}, nil
		}
		select {
		case <-ctx.Done():
			return ExecResult{}, ctx.Err()
		case <-time.After(c.poll()):
		}
	}
}

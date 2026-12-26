// Package updater is sk8s-updater: it runs cluster updates from inside the
// cluster, so nobody needs a shell on a Proxmox host for them.
//
//   - Bundles come in over HTTPS (the console's Upload button, or the EU
//     builder pushing after a build), authenticated with a Kubernetes token
//     and allowed by RBAC ("create bundles.update.sk8s.io"). Each one is
//     verified (builder signature, checksums, archive shape) before it is
//     kept; nothing unverified is ever used.
//   - The imported bundle is published as ConfigMap sk8s-system/sk8s-update;
//     sk8s-operator turns it into ClusterVersion status.availableUpdates and
//     the console shows the Update button.
//   - When a cluster-admin sets ClusterVersion spec.desiredUpdate to that
//     bundle, the Runner installs it (see runner.go). With
//     spec.autoUpdate.enabled the agent asks itself, once per bundle.
//
// The registry stays read-only for the cluster: the registry VM pulls the
// signed image archives from here and verifies them itself.
package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jwklijnsma/sovereign-k8s/internal/bundle"
	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
)

const (
	// UpdateConfigMap is the contract with sk8s-operator (operator.UpdateConfigMap).
	UpdateConfigMap = "sk8s-update"
	fieldManager    = "sk8s-updater"
)

// Runner installs a verified bundle. progress reports what it is doing.
type Runner interface {
	Update(ctx context.Context, bundleDir string, m *bundle.Manifest, progress func(string)) error
}

// Updater is the in-cluster update agent.
type Updater struct {
	M         *kube.Mapper
	Log       *slog.Logger
	Now       func() time.Time
	Namespace string // sk8s-system
	Data      string // persistent volume: bundles, state of the agent, logs
	PubKey    []byte // trusted builder public key (PEM)
	Runner    Runner
	MaxUpload int64 // bytes; 0 = 40 GiB

	mu     sync.Mutex
	busy   bool // an upload or an update is running
	status Status
}

// Status is what the agent reports (persisted, so a restart keeps it).
type Status struct {
	State     string `json:"state"` // Idle, Running, Completed, Failed
	Target    string `json:"target"`
	Message   string `json:"message"`
	Started   string `json:"startedTime"`
	Completed string `json:"completionTime"`
	Request   string `json:"request"` // version@requestedTime last acted on
	From      string `json:"from"`    // the cluster's version when it started
}

func (u *Updater) now() string { return u.Now().UTC().Format(time.RFC3339) }

func (u *Updater) statusFile() string { return filepath.Join(u.Data, "agent.json") }

// Load restores the persisted status. An update that was running when the
// pod stopped did not finish.
func (u *Updater) Load() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if b, err := os.ReadFile(u.statusFile()); err == nil {
		_ = json.Unmarshal(b, &u.status)
	}
	if u.status.State == "Running" {
		u.status.State, u.status.Completed = "Failed", u.now()
		u.status.Message = "The updater restarted during the update. Click Update again to retry."
		u.saveLocked()
	}
	if u.status.State == "" {
		u.status.State = "Idle"
	}
}

func (u *Updater) saveLocked() {
	b, _ := json.Marshal(u.status)
	tmp := u.statusFile() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err == nil {
		_ = os.Rename(tmp, u.statusFile())
	}
}

func (u *Updater) set(f func(s *Status)) {
	u.mu.Lock()
	f(&u.status)
	u.saveLocked()
	u.mu.Unlock()
}

// BundleDir is the current verified bundle ("" when there is none).
func (u *Updater) BundleDir() string {
	d, err := filepath.EvalSymlinks(filepath.Join(u.Data, "bundle"))
	if err != nil {
		return ""
	}
	return d
}

// Manifest of the current bundle (nil when there is none).
func (u *Updater) Manifest() *bundle.Manifest {
	d := u.BundleDir()
	if d == "" {
		return nil
	}
	m, err := bundle.CheckManifest(d, nil)
	if err != nil {
		return nil
	}
	return m
}

// Publish writes the agent's view to ConfigMap sk8s-update.
func (u *Updater) Publish(ctx context.Context) error {
	u.mu.Lock()
	s := u.status
	u.mu.Unlock()
	d := map[string]any{
		"state": s.State, "target": s.Target, "message": s.Message,
		"startedTime": s.Started, "completionTime": s.Completed, "heartbeat": u.now(),
		"agent": "sk8s-updater",
	}
	// Always set (also empty), so values another writer left (the old host
	// agent) do not linger: server-side apply keeps fields it does not own.
	for _, k := range []string{"available", "availableKubernetes", "availableSovereign", "availableBuiltIn", "availableBuiltAt"} {
		d[k] = ""
	}
	if m := u.Manifest(); m != nil {
		d["available"] = m.BundleVersion
		d["availableKubernetes"] = m.Versions["kubernetes"]
		d["availableSovereign"] = m.Versions["sovereign-k8s"]
		d["availableBuiltIn"] = m.Provenance.Country
		d["availableBuiltAt"] = m.Provenance.BuiltAt
	}
	_, err := u.M.Apply(ctx, kube.Object{
		"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{"name": UpdateConfigMap, "namespace": u.Namespace},
		"data":     d,
	}, fieldManager)
	return err
}

// Step looks at ClusterVersion spec.desiredUpdate and runs an update when
// one is asked for. It blocks while the update runs.
func (u *Updater) Step(ctx context.Context) error {
	rel, err := u.M.Get(ctx, kube.Object{"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{"name": "sk8s-release", "namespace": u.Namespace}})
	if err != nil && !kube.IsNotFound(err) {
		return err
	}
	current := kube.Str(rel, "data.version")
	cv, err := u.M.Get(ctx, kube.Object{"apiVersion": "config.sk8s.io/v1", "kind": "ClusterVersion",
		"metadata": map[string]any{"name": "version"}})
	if err != nil && !kube.IsNotFound(err) {
		return err
	}
	want := kube.Str(cv, "spec.desiredUpdate.version")
	key := want + "@" + kube.Str(cv, "spec.desiredUpdate.requestedTime")
	// Automatic updates: nobody asked, but the cluster-admin turned them on
	// (spec.autoUpdate.enabled) and a verified bundle that is not older than
	// the running release is waiting. Each bundle is tried once; after a
	// failure a person asks again with the Update button.
	if want == "" && kube.Lookup(cv, "spec.autoUpdate.enabled") == true {
		if m := u.Manifest(); m != nil && autoNewer(m.BundleVersion, current) {
			want, key = m.BundleVersion, "auto:"+m.BundleVersion
		}
	}
	u.mu.Lock()
	// A failure is about the release the cluster had then: once the cluster
	// runs another one (installed from the installer host, say), it is old news.
	if u.status.State == "Failed" && u.status.From != "" && current != "" && current != u.status.From {
		u.status.State, u.status.Message = "Idle", ""
		u.saveLocked()
	}
	last, busy := u.status.Request, u.busy
	u.mu.Unlock()
	if want == "" || want == current || key == last || busy {
		return u.Publish(ctx)
	}
	m := u.Manifest()
	if m == nil || m.BundleVersion != want {
		have := "no bundle"
		if m != nil {
			have = "bundle " + m.BundleVersion
		}
		u.set(func(s *Status) {
			*s = Status{State: "Failed", Target: want, Request: key, Completed: u.now(), From: current,
				Message: fmt.Sprintf("The updater has %s, not %s. Upload that bundle first (Cluster Settings > Upload bundle).", have, want)}
		})
		return u.Publish(ctx)
	}
	return u.run(ctx, want, key, current, m)
}

func (u *Updater) run(ctx context.Context, want, key, current string, m *bundle.Manifest) error {
	u.mu.Lock()
	if u.busy {
		u.mu.Unlock()
		return nil
	}
	u.busy = true
	u.status = Status{State: "Running", Target: want, Request: key, Started: u.now(), Message: "Starting", From: current}
	u.saveLocked()
	u.mu.Unlock()
	defer func() { u.mu.Lock(); u.busy = false; u.mu.Unlock() }()
	_ = u.Publish(ctx)
	u.Log.Info("update started", "version", want, "automatic", strings.HasPrefix(key, "auto:"))

	err := u.Runner.Update(ctx, u.BundleDir(), m, func(msg string) {
		u.set(func(s *Status) { s.Message = msg })
		if err := u.Publish(ctx); err != nil {
			u.Log.Warn("publish", "err", err)
		}
	})
	u.set(func(s *Status) {
		s.Completed = u.now()
		if err != nil {
			s.State, s.Message = "Failed", err.Error()
		} else {
			s.State, s.Message = "Completed", "Updated to "+want
		}
	})
	if err != nil {
		u.Log.Error("update failed", "version", want, "err", err)
	} else {
		u.Log.Info("update completed", "version", want)
	}
	return u.Publish(ctx)
}

// --- HTTP -----------------------------------------------------------------

// Handler serves the upload API and the signed files for the registry VM.
func (u *Updater) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("PUT /api/bundle", u.upload)
	mux.HandleFunc("POST /api/bundle", u.upload)
	// Read-only and unauthenticated on purpose: the registry VM pulls the
	// signed image archives and checks the signature itself.
	mux.HandleFunc("GET /bundle/current", u.current)
	mux.HandleFunc("GET /bundle/files/{path...}", u.file)
	return mux
}

func jsonOut(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (u *Updater) current(w http.ResponseWriter, _ *http.Request) {
	m := u.Manifest()
	if m == nil {
		jsonOut(w, http.StatusNotFound, map[string]string{"error": "no bundle"})
		return
	}
	jsonOut(w, http.StatusOK, map[string]any{"version": m.BundleVersion, "images": len(m.Images)})
}

// file serves SHA256SUMS, its signature, manifest.json and the image
// archives the manifest names; nothing else of the bundle.
func (u *Updater) file(w http.ResponseWriter, r *http.Request) {
	p := r.PathValue("path")
	m := u.Manifest()
	if m == nil {
		http.NotFound(w, r)
		return
	}
	allowed := p == bundle.Sums || p == bundle.Sig || p == "manifest.json"
	for _, im := range m.Images {
		if p == "images/"+im.File {
			allowed = true
		}
	}
	rel, err := bundle.SafeRel(p)
	if !allowed || err != nil {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, filepath.Join(u.BundleDir(), filepath.FromSlash(rel)))
}

// authorize checks the caller's bearer token: TokenReview, then a
// SubjectAccessReview for "create bundles.update.sk8s.io".
func (u *Updater) authorize(ctx context.Context, r *http.Request) (string, error) {
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || strings.TrimSpace(tok) == "" {
		return "", errors.New("no bearer token")
	}
	c := u.M.Client()
	var tr struct {
		Status struct {
			Authenticated bool `json:"authenticated"`
			User          struct {
				Username string              `json:"username"`
				UID      string              `json:"uid"`
				Groups   []string            `json:"groups"`
				Extra    map[string][]string `json:"extra"`
			} `json:"user"`
		} `json:"status"`
	}
	if err := c.Do(ctx, http.MethodPost, "/apis/authentication.k8s.io/v1/tokenreviews", map[string]any{
		"apiVersion": "authentication.k8s.io/v1", "kind": "TokenReview", "spec": map[string]any{"token": strings.TrimSpace(tok)},
	}, &tr); err != nil {
		return "", fmt.Errorf("token review: %w", err)
	}
	if !tr.Status.Authenticated {
		return "", errors.New("token not accepted")
	}
	usr := tr.Status.User
	var sar struct {
		Status struct {
			Allowed bool `json:"allowed"`
		} `json:"status"`
	}
	if err := c.Do(ctx, http.MethodPost, "/apis/authorization.k8s.io/v1/subjectaccessreviews", map[string]any{
		"apiVersion": "authorization.k8s.io/v1", "kind": "SubjectAccessReview",
		"spec": map[string]any{"user": usr.Username, "uid": usr.UID, "groups": usr.Groups, "extra": usr.Extra,
			"resourceAttributes": map[string]any{"group": "update.sk8s.io", "resource": "bundles", "verb": "create"}},
	}, &sar); err != nil {
		return "", fmt.Errorf("access review: %w", err)
	}
	if !sar.Status.Allowed {
		return usr.Username, fmt.Errorf("%s may not upload bundles (needs create bundles.update.sk8s.io)", usr.Username)
	}
	return usr.Username, nil
}

func (u *Updater) upload(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	who, err := u.authorize(ctx, r)
	if err != nil {
		u.Log.Warn("upload refused", "user", who, "err", err)
		jsonOut(w, http.StatusForbidden, map[string]string{"error": err.Error()})
		return
	}
	u.mu.Lock()
	if u.busy {
		u.mu.Unlock()
		jsonOut(w, http.StatusConflict, map[string]string{"error": "an upload or update is running; try again later"})
		return
	}
	u.busy = true
	u.mu.Unlock()
	defer func() { u.mu.Lock(); u.busy = false; u.mu.Unlock() }()

	m, err := u.receive(r.Body)
	if err != nil {
		u.Log.Warn("bundle refused", "user", who, "err", err)
		jsonOut(w, uploadStatus(err), map[string]string{"error": err.Error()})
		return
	}
	u.Log.Info("bundle imported", "user", who, "version", m.BundleVersion, "country", m.Provenance.Country)
	_ = u.Publish(context.WithoutCancel(ctx))
	jsonOut(w, http.StatusOK, map[string]any{"version": m.BundleVersion, "kubernetes": m.Versions["kubernetes"],
		"builtIn": m.Provenance.Country, "builtAt": m.Provenance.BuiltAt})
}

var errTooLarge = errors.New("the upload is larger than the limit")

// uploadStatus maps a failed receive to its HTTP status: a bundle that does
// not pass verification is the client's fault (400), a volume without room
// is the cluster's (507, named as such so the push does not look like a
// broken archive), anything else is a server error (500).
func uploadStatus(err error) int {
	var ref *bundle.Refused
	switch {
	case errors.As(err, &ref), errors.Is(err, errTooLarge):
		return http.StatusBadRequest
	case errors.Is(err, syscall.ENOSPC):
		return http.StatusInsufficientStorage
	default:
		return http.StatusInternalServerError
	}
}

// receive stores the archive, verifies it and makes it the current bundle
// (the one before stays as bundle.prev).
func (u *Updater) receive(body io.Reader) (*bundle.Manifest, error) {
	max := u.MaxUpload
	if max <= 0 {
		max = 40 << 30
	}
	in := filepath.Join(u.Data, "incoming")
	if err := os.MkdirAll(in, 0o700); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(in, "upload-*.tar")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	n, err := io.Copy(f, io.LimitReader(body, max+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, fmt.Errorf("receiving the bundle: %w", err)
	}
	if n > max {
		return nil, errTooLarge
	}
	root, m, err := bundle.Verify(f.Name(), u.PubKey, in)
	if err != nil {
		return nil, err
	}
	stage := filepath.Dir(root)
	defer os.RemoveAll(stage)
	bundles := filepath.Join(u.Data, "bundles")
	if err := os.MkdirAll(bundles, 0o755); err != nil {
		return nil, err
	}
	dst := filepath.Join(bundles, filepath.Base(root))
	if err := os.RemoveAll(dst); err != nil {
		return nil, err
	}
	if err := os.Rename(root, dst); err != nil {
		return nil, err
	}
	prev := u.BundleDir()
	if err := relink(filepath.Join(u.Data, "bundle"), dst); err != nil {
		return nil, err
	}
	if prev != "" && prev != dst {
		_ = relink(filepath.Join(u.Data, "bundle.prev"), prev)
	}
	// Keep only the current and the previous bundle.
	keep := map[string]bool{dst: true, prev: true}
	if ents, err := os.ReadDir(bundles); err == nil {
		for _, e := range ents {
			if p := filepath.Join(bundles, e.Name()); !keep[p] {
				_ = os.RemoveAll(p)
			}
		}
	}
	return m, nil
}

// relink points link at target atomically.
func relink(link, target string) error {
	tmp := link + ".new"
	_ = os.Remove(tmp)
	if err := os.Symlink(target, tmp); err != nil {
		return err
	}
	return os.Rename(tmp, link)
}

// autoNewer reports whether bundle may be installed by itself on a cluster
// running current: it is a different release whose build date (the
// YYYY.MM.DD in front of the version) is not before the running one's.
// A version it cannot read is never installed automatically.
func autoNewer(bundleVer, current string) bool {
	if bundleVer == "" || current == "" || bundleVer == current {
		return false
	}
	b, ok1 := versionDate(bundleVer)
	c, ok2 := versionDate(current)
	if !ok1 || !ok2 {
		return false
	}
	for i := range b {
		if b[i] != c[i] {
			return b[i] > c[i]
		}
	}
	return true
}

// versionDate reads the YYYY.MM.DD at the start of a bundle version.
func versionDate(v string) ([3]int, bool) {
	var d [3]int
	head, _, _ := strings.Cut(v, "-")
	parts := strings.Split(head, ".")
	if len(parts) != 3 {
		return d, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return d, false
		}
		d[i] = n
	}
	return d, true
}

// Loop publishes and steps until ctx ends.
func (u *Updater) Loop(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := u.Step(ctx); err != nil {
			u.Log.Warn("step", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

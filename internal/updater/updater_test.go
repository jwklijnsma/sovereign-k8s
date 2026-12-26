package updater

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jwklijnsma/sovereign-k8s/internal/bundle"
	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
)

// --- a small fake API server -------------------------------------------------

type fake struct {
	mu      sync.Mutex
	objs    map[string]kube.Object // path -> object
	users   map[string]string      // token -> user
	allowed map[string]bool        // user -> may create bundles
	puts    []string
}

var kinds = map[string][]map[string]any{
	"api/v1": {
		{"name": "configmaps", "kind": "ConfigMap", "namespaced": true},
		{"name": "secrets", "kind": "Secret", "namespaced": true},
		{"name": "pods", "kind": "Pod", "namespaced": true},
		{"name": "nodes", "kind": "Node", "namespaced": false},
	},
	"apis/config.sk8s.io/v1": {{"name": "clusterversions", "kind": "ClusterVersion", "namespaced": false}},
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	reply := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	p := strings.Trim(r.URL.Path, "/")
	if res, ok := kinds[p]; ok {
		reply(200, map[string]any{"resources": res})
		return
	}
	var in map[string]any
	_ = json.NewDecoder(r.Body).Decode(&in)
	switch {
	case strings.HasSuffix(p, "/tokenreviews"):
		u, ok := f.users[kube.Str(in, "spec.token")]
		reply(201, map[string]any{"status": map[string]any{"authenticated": ok, "user": map[string]any{"username": u}}})
		return
	case strings.HasSuffix(p, "/subjectaccessreviews"):
		ok := f.allowed[kube.Str(in, "spec.user")] && kube.Str(in, "spec.resourceAttributes.resource") == "bundles" &&
			kube.Str(in, "spec.resourceAttributes.verb") == "create"
		reply(201, map[string]any{"status": map[string]any{"allowed": ok}})
		return
	}
	switch r.Method {
	case http.MethodGet:
		if o, ok := f.objs[p]; ok {
			reply(200, o)
			return
		}
		reply(404, map[string]any{"reason": "NotFound"})
	case http.MethodPatch:
		if strings.Contains(p, "/pods/") {
			in["status"] = map[string]any{"phase": "Running"}
		}
		f.objs[p] = in
		reply(200, in)
	case http.MethodPut:
		f.puts = append(f.puts, p)
		reply(200, in)
	case http.MethodDelete:
		delete(f.objs, p)
		reply(200, map[string]any{})
	}
}

func (f *fake) put(p string, o kube.Object) { f.mu.Lock(); f.objs[p] = o; f.mu.Unlock() }
func (f *fake) get(p string) kube.Object    { f.mu.Lock(); defer f.mu.Unlock(); return f.objs[p] }

const cmPath = "api/v1/namespaces/sk8s-system/configmaps/"

// --- bundles -----------------------------------------------------------------

func signer(t *testing.T) (*ecdsa.PrivateKey, []byte) {
	k, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
	return k, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
}

func mkBundle(t *testing.T, k *ecdsa.PrivateKey, version string) []byte {
	top := "sk8s-bundle-" + version
	files := map[string]string{
		"manifest.json": fmt.Sprintf(`{"bundle_version":%q,"versions":{"kubernetes":"v1.37.5","sovereign-k8s":"v0.3.0"},
"provenance":{"country":"NL","built_at":"2026-12-14T08:00:00Z"},
"images":{"pause":{"repo":"k8s/pause","tag":"3.10","file":"pause.tar","digest":"sha256:%064d"}}}`, version, 0),
		"images/pause.tar": "image",
		"installer.tar":    "installer",
	}
	var names []string
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	var sums strings.Builder
	for _, n := range names {
		h := sha256.Sum256([]byte(files[n]))
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(h[:]), n)
	}
	h := sha512.Sum384([]byte(sums.String()))
	sig, _ := ecdsa.SignASN1(rand.Reader, k, h[:])
	files[bundle.Sums], files[bundle.Sig] = sums.String(), string(sig)
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	_ = tw.WriteHeader(&tar.Header{Name: top + "/", Typeflag: tar.TypeDir, Mode: 0o755})
	for n, b := range files {
		_ = tw.WriteHeader(&tar.Header{Name: top + "/" + n, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(b))})
		_, _ = tw.Write([]byte(b))
	}
	_ = tw.Close()
	return buf.Bytes()
}

type fakeRunner struct {
	calls []string
	err   error
}

func (r *fakeRunner) Update(_ context.Context, dir string, m *bundle.Manifest, progress func(string)) error {
	progress("TASK [kubeadm : something]")
	r.calls = append(r.calls, m.BundleVersion+" "+filepath.Base(dir))
	return r.err
}

func setup(t *testing.T) (*fake, *Updater, *fakeRunner, *ecdsa.PrivateKey) {
	f := &fake{objs: map[string]kube.Object{}, users: map[string]string{"admin-token": "admin", "dev-token": "dev"},
		allowed: map[string]bool{"admin": true}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	k, pub := signer(t)
	run := &fakeRunner{}
	u := &Updater{M: kube.NewMapper(&kube.Client{Base: srv.URL, HTTP: srv.Client()}),
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC) },
		Namespace: "sk8s-system", Data: t.TempDir(), PubKey: pub, Runner: run}
	u.Load()
	return f, u, run, k
}

func upload(t *testing.T, u *Updater, token string, body []byte) (int, map[string]any) {
	req := httptest.NewRequest(http.MethodPut, "/api/bundle", bytes.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	u.Handler().ServeHTTP(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestUploadNeedsPermission(t *testing.T) {
	_, u, _, k := setup(t)
	b := mkBundle(t, k, "2026.12.14-abc")
	if code, _ := upload(t, u, "", b); code != http.StatusForbidden {
		t.Fatalf("no token: %d", code)
	}
	if code, _ := upload(t, u, "nonsense", b); code != http.StatusForbidden {
		t.Fatalf("unknown token: %d", code)
	}
	if code, out := upload(t, u, "dev-token", b); code != http.StatusForbidden || !strings.Contains(fmt.Sprint(out["error"]), "may not upload") {
		t.Fatalf("user without the right: %d %v", code, out)
	}
	if u.Manifest() != nil {
		t.Fatal("a refused upload must not become the bundle")
	}
}

func TestUploadVerifiesAndPublishes(t *testing.T) {
	f, u, _, k := setup(t)
	code, out := upload(t, u, "admin-token", mkBundle(t, k, "2026.12.14-abc"))
	if code != http.StatusOK || out["version"] != "2026.12.14-abc" {
		t.Fatalf("upload: %d %v", code, out)
	}
	cm := f.get(cmPath + UpdateConfigMap)
	if kube.Str(cm, "data.available") != "2026.12.14-abc" || kube.Str(cm, "data.availableKubernetes") != "v1.37.5" {
		t.Fatalf("published %v", cm)
	}
	// A bundle signed by another key is refused; the good one stays.
	other, _ := signer(t)
	if code, _ := upload(t, u, "admin-token", mkBundle(t, other, "2026.12.15-evil")); code != http.StatusBadRequest {
		t.Fatalf("foreign bundle: %d", code)
	}
	if m := u.Manifest(); m == nil || m.BundleVersion != "2026.12.14-abc" {
		t.Fatalf("current bundle %v", m)
	}
	// A second good bundle becomes current, the first one is kept as previous.
	if code, _ := upload(t, u, "admin-token", mkBundle(t, k, "2026.12.16-def")); code != http.StatusOK {
		t.Fatal(code)
	}
	if prev, err := filepath.EvalSymlinks(filepath.Join(u.Data, "bundle.prev")); err != nil || !strings.HasSuffix(prev, "2026.12.14-abc") {
		t.Fatalf("previous bundle %q %v", prev, err)
	}
	if left, _ := os.ReadDir(filepath.Join(u.Data, "incoming")); len(left) != 0 {
		t.Fatalf("incoming not cleaned: %v", left)
	}
}

func TestFilesForTheRegistry(t *testing.T) {
	_, u, _, k := setup(t)
	upload(t, u, "admin-token", mkBundle(t, k, "2026.12.14-abc"))
	get := func(p string) int {
		w := httptest.NewRecorder()
		u.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, p, nil))
		return w.Code
	}
	for p, want := range map[string]int{
		"/bundle/current": 200, "/bundle/files/SHA256SUMS": 200, "/bundle/files/SHA256SUMS.sig": 200,
		"/bundle/files/manifest.json": 200, "/bundle/files/images/pause.tar": 200,
		"/bundle/files/installer.tar": 404, "/bundle/files/../agent.json": 404, "/bundle/files/images/other.tar": 404,
	} {
		if got := get(p); got != want && !(want == 404 && got != 200) {
			t.Errorf("%s: %d, want %d", p, got, want)
		}
	}
}

func cv(f *fake, version, requested string) {
	f.put("apis/config.sk8s.io/v1/clusterversions/version", kube.Object{"apiVersion": "config.sk8s.io/v1", "kind": "ClusterVersion",
		"metadata": map[string]any{"name": "version"},
		"spec":     map[string]any{"desiredUpdate": map[string]any{"version": version, "requestedTime": requested}}})
}

func TestStepRunsTheAskedForUpdate(t *testing.T) {
	f, u, run, k := setup(t)
	ctx := context.Background()
	f.put(cmPath+"sk8s-release", kube.Object{"data": map[string]any{"version": "2026.12.13-old"}})
	// Without a bundle the agent still owns (empties) the bundle fields.
	_ = u.Step(ctx)
	if d, _ := f.get(cmPath + UpdateConfigMap)["data"].(map[string]any); d == nil || d["available"] != "" {
		t.Fatalf("available must be set empty without a bundle: %v", d)
	}
	upload(t, u, "admin-token", mkBundle(t, k, "2026.12.14-abc"))

	// Nothing asked: nothing runs.
	if err := u.Step(ctx); err != nil || len(run.calls) != 0 {
		t.Fatalf("idle step: %v %v", err, run.calls)
	}
	// A version the updater does not have is refused with a reason.
	cv(f, "2099.01.01", "t1")
	_ = u.Step(ctx)
	cm := f.get(cmPath + UpdateConfigMap)
	if kube.Str(cm, "data.state") != "Failed" || !strings.Contains(kube.Str(cm, "data.message"), "Upload that bundle first") || len(run.calls) != 0 {
		t.Fatalf("wrong version: %v %v", cm["data"], run.calls)
	}
	// The uploaded bundle runs and completes.
	cv(f, "2026.12.14-abc", "t2")
	_ = u.Step(ctx)
	cm = f.get(cmPath + UpdateConfigMap)
	if len(run.calls) != 1 || kube.Str(cm, "data.state") != "Completed" {
		t.Fatalf("update: %v %v", run.calls, cm["data"])
	}
	// The same request is not run twice.
	_ = u.Step(ctx)
	if len(run.calls) != 1 {
		t.Fatalf("ran again: %v", run.calls)
	}
	// A failure is reported; asking again (new requestedTime) retries.
	run.err = errors.New("the playbook failed: kubeadm")
	cv(f, "2026.12.14-abc", "t3")
	_ = u.Step(ctx)
	if cm = f.get(cmPath + UpdateConfigMap); kube.Str(cm, "data.state") != "Failed" || !strings.Contains(kube.Str(cm, "data.message"), "kubeadm") {
		t.Fatalf("failure: %v", cm["data"])
	}
	run.err = nil
	cv(f, "2026.12.14-abc", "t4")
	_ = u.Step(ctx)
	if len(run.calls) != 3 || kube.Str(f.get(cmPath+UpdateConfigMap), "data.state") != "Completed" {
		t.Fatalf("retry: %v", run.calls)
	}
	// A failure is cleared once the cluster runs another release.
	run.err = errors.New("boom")
	cv(f, "2026.12.14-abc", "t5")
	f.put(cmPath+"sk8s-release", kube.Object{"data": map[string]any{"version": "2026.12.13-old"}})
	_ = u.Step(ctx)
	if kube.Str(f.get(cmPath+UpdateConfigMap), "data.state") != "Failed" {
		t.Fatal("expected a failure first")
	}
	run.err = nil
	f.put(cmPath+"sk8s-release", kube.Object{"data": map[string]any{"version": "2026.12.15-installed-by-hand"}})
	_ = u.Step(ctx)
	if st := kube.Str(f.get(cmPath+UpdateConfigMap), "data.state"); st != "Idle" {
		t.Fatalf("a failure from an older release must clear, state %q", st)
	}
	// A restart in the middle of an update is reported as a failure.
	u.set(func(s *Status) { s.State = "Running" })
	u2 := &Updater{Data: u.Data, Now: u.Now}
	u2.Load()
	if u2.status.State != "Failed" || !strings.Contains(u2.status.Message, "restarted") {
		t.Fatalf("after restart: %+v", u2.status)
	}
}

func TestStateTarSkipsSSH(t *testing.T) {
	src := t.TempDir()
	for p, b := range map[string]string{"pki/ca.crt": "ca", "secrets/admin": "pw", "ssh/id_ed25519": "KEY", "update-agent/state": "x"} {
		_ = os.MkdirAll(filepath.Join(src, filepath.Dir(p)), 0o700)
		_ = os.WriteFile(filepath.Join(src, p), []byte(b), 0o600)
	}
	arc := filepath.Join(t.TempDir(), "s.tar.gz")
	f, _ := os.Create(arc)
	if err := tarGz(src, f); err != nil {
		t.Fatal(err)
	}
	f.Close()
	dst := t.TempDir()
	if err := untar(arc, dst, true); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "pki/ca.crt")); string(b) != "ca" {
		t.Fatal("pki missing")
	}
	for _, p := range []string{"ssh/id_ed25519", "update-agent/state"} {
		if _, err := os.Stat(filepath.Join(dst, p)); err == nil {
			t.Fatalf("%s must not leave the installer host", p)
		}
	}
}

func tarFiles(t *testing.T, files map[string]string) string {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for n, b := range files {
		_ = tw.WriteHeader(&tar.Header{Name: n, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(b))})
		_, _ = tw.Write([]byte(b))
	}
	_ = tw.Close()
	p := filepath.Join(t.TempDir(), "x.tar")
	_ = os.WriteFile(p, buf.Bytes(), 0o600)
	return p
}

func TestAnsibleRunner(t *testing.T) {
	f, u, _, _ := setup(t)
	ctx := context.Background()
	bdir := t.TempDir()
	inst, _ := os.ReadFile(tarFiles(t, map[string]string{"site.yml": "- hosts: all", "roles/x/tasks/main.yml": "[]"}))
	_ = os.WriteFile(filepath.Join(bdir, "installer.tar"), inst, 0o600)
	stateSrc := t.TempDir()
	_ = os.MkdirAll(filepath.Join(stateSrc, "pki"), 0o700)
	_ = os.WriteFile(filepath.Join(stateSrc, "pki", "ca.crt"), []byte("CA"), 0o600)
	var st bytes.Buffer
	_ = tarGz(stateSrc, &st)
	f.put(cmPath+InstallerConfig, kube.Object{"data": map[string]any{"cluster": "demo", "cluster.yml": "cluster_name: demo",
		"hosts.yml": "all: {}", "sk8s-builder.pub": "KEY"}})
	f.put("api/v1/namespaces/sk8s-system/secrets/"+InstallerState, kube.Object{"data": map[string]any{
		"state.tar.gz": base64Std(st.Bytes())}})
	f.put("api/v1/nodes", kube.Object{"items": []any{map[string]any{"metadata": map[string]any{"name": "cp-1"}},
		map[string]any{"metadata": map[string]any{"name": "worker-1"}}}})
	f.put("api/v1/secrets", kube.Object{"items": []any{map[string]any{"metadata": map[string]any{"name": "s", "namespace": "ns"}}}})

	var gotArgs []string
	var sawShells int
	var shellSC map[string]any
	a := &Ansible{M: u.M, Log: u.Log, Namespace: "sk8s-system", Data: u.Data, Image: "reg/sk8s/updater:1",
		Command: func(_ context.Context, dir string, args []string, out io.Writer) error {
			gotArgs = args
			for _, n := range []string{"cp-1", "worker-1"} {
				if p := f.get("api/v1/namespaces/" + NodeShellNamespace + "/pods/sk8s-node-shell-" + n); p != nil {
					sawShells++
					c, _ := kube.Lookup(p, "spec.containers").([]any)
					if len(c) == 1 {
						shellSC, _ = c[0].(map[string]any)["securityContext"].(map[string]any)
					}
				}
			}
			for _, p := range []string{"site.yml", "group_vars/all/cluster.yml", "inventory/hosts.yml", "keys/sk8s-builder.pub", ".work/state/demo/pki/ca.crt"} {
				if _, err := os.Stat(filepath.Join(dir, p)); err != nil {
					t.Errorf("not prepared: %s", p)
				}
			}
			_ = os.WriteFile(filepath.Join(dir, ".work/state/demo/pki/new.crt"), []byte("NEW"), 0o600)
			fmt.Fprintln(out, "TASK [kubeadm : Upgrade]")
			return nil
		}}
	var msgs []string
	m := &bundle.Manifest{BundleVersion: "2026.12.14-abc"}
	if err := a.Update(ctx, bdir, m, func(s string) { msgs = append(msgs, s) }); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(gotArgs, " "), "ansible_become=false") {
		t.Fatalf("in-cluster runs must not use sudo: %v", gotArgs)
	}
	if !strings.Contains(strings.Join(gotArgs, " "), "sk8s_in_cluster=true") || !strings.Contains(strings.Join(gotArgs, " "), "--skip-tags proxmox,registry") {
		t.Fatalf("args %v", gotArgs)
	}
	if sawShells != 2 {
		t.Fatalf("node shells during the run: %d", sawShells)
	}
	if shellSC["runAsUser"] != float64(0) || shellSC["privileged"] != true {
		t.Fatalf("node shells must run as root and privileged: %v", shellSC)
	}
	if f.get("api/v1/namespaces/"+NodeShellNamespace+"/pods/sk8s-node-shell-cp-1") != nil {
		t.Fatal("node shells must be removed after the run")
	}
	if len(f.puts) != 1 {
		t.Fatalf("re-encrypt puts %v", f.puts)
	}
	saved := f.get("api/v1/namespaces/sk8s-system/secrets/" + InstallerState)
	if dataKey(saved, "state.tar.gz") == base64Std(st.Bytes()) {
		t.Fatal("the changed state was not saved")
	}
	// A failing playbook gives the fatal line.
	a.Command = func(_ context.Context, _ string, _ []string, out io.Writer) error {
		fmt.Fprintln(out, "fatal: [cp-1]: FAILED! => kubeadm broke")
		return errors.New("exit 2")
	}
	if err := a.Update(ctx, bdir, m, func(string) {}); err == nil || !strings.Contains(err.Error(), "kubeadm broke") {
		t.Fatalf("failure: %v", err)
	}
}

func base64Std(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

func TestAnsibleEnvHasAUser(t *testing.T) {
	env := strings.Join(ansibleEnv([]string{"PATH=/bin"}, "/data/home"), " ")
	for _, want := range []string{"USER=sk8s-updater", "LOGNAME=sk8s-updater", "HOME=/data/home", "PATH=/bin"} {
		if !strings.Contains(env, want) {
			t.Fatalf("%s missing in %s", want, env)
		}
	}
	if env := strings.Join(ansibleEnv([]string{"USER=root"}, "/h"), " "); strings.Contains(env, "USER=sk8s-updater") {
		t.Fatalf("an existing USER must stay: %s", env)
	}
}

func cvAuto(f *fake, enabled bool) {
	f.put("apis/config.sk8s.io/v1/clusterversions/version", kube.Object{"apiVersion": "config.sk8s.io/v1", "kind": "ClusterVersion",
		"metadata": map[string]any{"name": "version"},
		"spec":     map[string]any{"autoUpdate": map[string]any{"enabled": enabled}}})
}

func TestAutoNewer(t *testing.T) {
	for _, c := range []struct {
		bundle, current string
		want            bool
	}{
		{"2026.12.17-abc", "2026.12.14-old", true},
		{"2026.12.14-new", "2026.12.14-old", true}, // same day, other build
		{"2026.12.14-same", "2026.12.14-same", false},
		{"2026.12.10-abc", "2026.12.14-old", false}, // older: never by itself
		{"2027.01.02-abc", "2026.12.31-old", true},
		{"latest", "2026.12.14-old", false},
		{"2026.12.17-abc", "", false},
		{"", "2026.12.14-old", false},
		{"2026.12-abc", "2026.12.14-old", false},
	} {
		if got := autoNewer(c.bundle, c.current); got != c.want {
			t.Errorf("autoNewer(%q, %q) = %v, want %v", c.bundle, c.current, got, c.want)
		}
	}
}

func TestStepAutoUpdate(t *testing.T) {
	f, u, run, k := setup(t)
	ctx := context.Background()
	f.put(cmPath+"sk8s-release", kube.Object{"data": map[string]any{"version": "2026.12.13-old"}})
	upload(t, u, "admin-token", mkBundle(t, k, "2026.12.14-abc"))

	// Off: a waiting bundle is only offered in the console.
	cvAuto(f, false)
	_ = u.Step(ctx)
	if len(run.calls) != 0 {
		t.Fatalf("auto update is off, yet it ran: %v", run.calls)
	}
	// On: the bundle is installed without anyone clicking Update, and only once.
	cvAuto(f, true)
	_ = u.Step(ctx)
	if cm := f.get(cmPath + UpdateConfigMap); len(run.calls) != 1 || kube.Str(cm, "data.state") != "Completed" {
		t.Fatalf("auto update: %v %v", run.calls, cm["data"])
	}
	_ = u.Step(ctx)
	if len(run.calls) != 1 {
		t.Fatalf("ran the same bundle twice: %v", run.calls)
	}
	// A bundle that fails is reported and not retried by itself; the Update button retries.
	upload(t, u, "admin-token", mkBundle(t, k, "2026.12.15-def"))
	run.err = errors.New("kubeadm upgrade failed")
	_ = u.Step(ctx)
	if cm := f.get(cmPath + UpdateConfigMap); len(run.calls) != 2 || kube.Str(cm, "data.state") != "Failed" {
		t.Fatalf("failing auto update: %v %v", run.calls, cm["data"])
	}
	_ = u.Step(ctx)
	if len(run.calls) != 2 {
		t.Fatalf("retried a failed automatic update: %v", run.calls)
	}
	run.err = nil
	cv(f, "2026.12.15-def", "t-retry")
	f.put("apis/config.sk8s.io/v1/clusterversions/version", kube.Object{"apiVersion": "config.sk8s.io/v1", "kind": "ClusterVersion",
		"metadata": map[string]any{"name": "version"},
		"spec": map[string]any{"autoUpdate": map[string]any{"enabled": true},
			"desiredUpdate": map[string]any{"version": "2026.12.15-def", "requestedTime": "t-retry"}}})
	_ = u.Step(ctx)
	if len(run.calls) != 3 || kube.Str(f.get(cmPath+UpdateConfigMap), "data.state") != "Completed" {
		t.Fatalf("manual retry: %v", run.calls)
	}
	// A bundle older than the running release is never installed by itself.
	f.put(cmPath+"sk8s-release", kube.Object{"data": map[string]any{"version": "2026.12.20-newer"}})
	cvAuto(f, true)
	upload(t, u, "admin-token", mkBundle(t, k, "2026.12.16-old-build"))
	_ = u.Step(ctx)
	if len(run.calls) != 3 {
		t.Fatalf("installed an older bundle: %v", run.calls)
	}
}

func TestUploadStatus(t *testing.T) {
	cases := map[string]struct {
		err  error
		want int
	}{
		"refused bundle": {&bundle.Refused{Reason: "bad signature"}, http.StatusBadRequest},
		"too large":      {errTooLarge, http.StatusBadRequest},
		"volume full":    {fmt.Errorf("receiving the bundle: %w", syscall.ENOSPC), http.StatusInsufficientStorage},
		"anything else":  {errors.New("boom"), http.StatusInternalServerError},
	}
	for name, c := range cases {
		if got := uploadStatus(c.err); got != c.want {
			t.Errorf("%s: got %d, want %d", name, got, c.want)
		}
	}
}

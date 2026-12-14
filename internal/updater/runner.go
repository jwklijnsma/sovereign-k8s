package updater

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jwklijnsma/sovereign-k8s/internal/bundle"
	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
)

const (
	// InstallerConfig holds cluster.yml, hosts.yml and the builder's public
	// key; InstallerState the installer's state directory (PKI, generated
	// secrets) without SSH keys. Both are written by the installer on
	// the installer host the first time and kept up to date by the updater after that.
	InstallerConfig = "sk8s-installer"
	InstallerState  = "sk8s-installer-state"
	// NodeShellNamespace holds the short-lived per-node pods through which
	// Ansible reaches the nodes (kubectl exec + nsenter; no SSH).
	NodeShellNamespace = "sk8s-node-shell"
)

// Ansible runs the installer's playbook from inside the cluster: the
// installer comes from the signed bundle (installer.tar), its config and
// state from the cluster, and it reaches the nodes through the Kubernetes
// API instead of SSH.
type Ansible struct {
	M         *kube.Mapper
	Log       *slog.Logger
	Namespace string // sk8s-system
	Data      string
	Image     string // this pod's image; the node-shell pods use it too
	Registry  string // host:port of the cluster registry
	// RegistryHTTP checks image digests in the registry (trusts the cluster CA).
	RegistryHTTP *http.Client
	// Wait for the registry VM to import the images.
	RegistryTimeout time.Duration
	// Command runs ansible-playbook (tests replace it).
	Command func(ctx context.Context, dir string, args []string, out io.Writer) error
}

var taskRe = regexp.MustCompile(`^(PLAY|TASK) \[(.+)\]`)

// Update implements Runner.
func (a *Ansible) Update(ctx context.Context, bundleDir string, m *bundle.Manifest, progress func(string)) error {
	if a.Command == nil {
		a.Command = runAnsible
	}
	work := filepath.Join(a.Data, "run")
	progress("Preparing the installer from the signed bundle")
	cluster, err := a.prepare(ctx, work, bundleDir)
	if err != nil {
		return fmt.Errorf("preparing the installer: %w", err)
	}
	if err := a.waitRegistry(ctx, m, progress); err != nil {
		return err
	}
	progress("Starting a node shell on every node")
	nodes, err := a.nodeShells(ctx)
	defer a.removeNodeShells(context.WithoutCancel(ctx), nodes)
	if err != nil {
		return err
	}

	logs := filepath.Join(a.Data, "logs")
	_ = os.MkdirAll(logs, 0o700)
	logPath := filepath.Join(logs, "update-"+m.BundleVersion+".log")
	lf, err := os.Create(logPath)
	if err != nil {
		return err
	}
	defer lf.Close()
	pr, pw := io.Pipe()
	done := make(chan struct{})
	var lastFatal string
	go func() {
		defer close(done)
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		last := time.Time{}
		for sc.Scan() {
			line := sc.Text()
			_, _ = lf.WriteString(line + "\n")
			if strings.Contains(line, "fatal:") || strings.Contains(line, "FAILED!") || strings.HasPrefix(line, "[ERROR]") {
				lastFatal = line
			}
			if mm := taskRe.FindStringSubmatch(line); mm != nil && time.Since(last) > 5*time.Second {
				last = time.Now()
				progress(mm[1] + " [" + mm[2] + "]")
			}
		}
	}()
	args := []string{"-i", "inventory/hosts.yml", "site.yml",
		"--tags", "kubernetes,addons", "--skip-tags", "proxmox,registry,template,vms",
		"-e", "sk8s_in_cluster=true", "-e", "sk8s_node_shell_namespace=" + NodeShellNamespace,
		// No sudo anywhere in here: the node shells are root in the host
		// already, and this pod has no sudo (extra vars beat play keywords).
		"-e", "ansible_become=false"}
	err = a.Command(ctx, work, args, pw)
	_ = pw.Close()
	<-done
	if err != nil {
		msg := strings.TrimSpace(lastFatal)
		if len(msg) > 240 {
			msg = msg[:240]
		}
		return fmt.Errorf("the playbook failed: %s (log: %s in the updater volume)", msg, filepath.Base(logPath))
	}

	progress("Re-encrypting Secrets with the current key")
	if err := a.reencrypt(ctx); err != nil {
		return fmt.Errorf("re-encrypting Secrets: %w", err)
	}
	progress("Saving the installer state")
	if err := a.saveState(ctx, filepath.Join(work, ".work", "state", cluster)); err != nil {
		return fmt.Errorf("saving the installer state: %w", err)
	}
	if im, ok := m.Images["sk8s-updater"]; ok && a.Registry != "" {
		img := a.Registry + "/" + im.Repo + ":" + im.Tag
		if img != a.Image {
			progress("Updating the updater itself to " + im.Tag)
			if err := a.selfUpdate(ctx, img); err != nil {
				return fmt.Errorf("updating sk8s-updater: %w", err)
			}
		}
	}
	return nil
}

// prepare unpacks the installer and puts the cluster's config and state in
// place. It returns the cluster name.
func (a *Ansible) prepare(ctx context.Context, work, bundleDir string) (string, error) {
	if err := os.RemoveAll(work); err != nil {
		return "", err
	}
	if err := os.MkdirAll(work, 0o700); err != nil {
		return "", err
	}
	if err := untar(filepath.Join(bundleDir, "installer.tar"), work, false); err != nil {
		return "", fmt.Errorf("installer.tar: %w", err)
	}
	cm, err := a.M.Get(ctx, kube.Object{"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{"name": InstallerConfig, "namespace": a.Namespace}})
	if err != nil {
		return "", fmt.Errorf("ConfigMap %s (written by the installer): %w", InstallerConfig, err)
	}
	files := map[string]string{
		"cluster.yml":      "group_vars/all/cluster.yml",
		"hosts.yml":        "inventory/hosts.yml",
		"sk8s-builder.pub": "keys/sk8s-builder.pub",
	}
	for key, rel := range files {
		v := dataKey(cm, key)
		if v == "" {
			return "", fmt.Errorf("ConfigMap %s has no %s", InstallerConfig, key)
		}
		p := filepath.Join(work, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return "", err
		}
		if err := os.WriteFile(p, []byte(v), 0o600); err != nil {
			return "", err
		}
	}
	cluster := dataKey(cm, "cluster")
	if cluster == "" {
		return "", fmt.Errorf("ConfigMap %s has no cluster name", InstallerConfig)
	}
	if err := os.MkdirAll(filepath.Join(work, ".work"), 0o700); err != nil {
		return "", err
	}
	if err := os.Symlink(bundleDir, filepath.Join(work, ".work", "bundle")); err != nil {
		return "", err
	}
	sec, err := a.M.Get(ctx, kube.Object{"apiVersion": "v1", "kind": "Secret",
		"metadata": map[string]any{"name": InstallerState, "namespace": a.Namespace}})
	if err != nil {
		return "", fmt.Errorf("Secret %s (written by the installer): %w", InstallerState, err)
	}
	raw, err := base64.StdEncoding.DecodeString(dataKey(sec, "state.tar.gz"))
	if err != nil || len(raw) == 0 {
		return "", fmt.Errorf("Secret %s has no state.tar.gz", InstallerState)
	}
	stateDir := filepath.Join(work, ".work", "state", cluster)
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return "", err
	}
	tmp := filepath.Join(work, ".state.tar.gz")
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return "", err
	}
	defer os.Remove(tmp)
	if err := untar(tmp, stateDir, true); err != nil {
		return "", fmt.Errorf("installer state: %w", err)
	}
	return cluster, nil
}

// waitRegistry waits until the registry VM has imported every image of
// the bundle with the digest the signed manifest gives.
func (a *Ansible) waitRegistry(ctx context.Context, m *bundle.Manifest, progress func(string)) error {
	if a.Registry == "" || a.RegistryHTTP == nil {
		return nil
	}
	timeout := a.RegistryTimeout
	if timeout <= 0 {
		timeout = 45 * time.Minute
	}
	deadline := time.Now().Add(timeout)
	for {
		missing := 0
		for _, im := range m.Images {
			if d, err := a.digest(ctx, im.Repo, im.Tag); err != nil || d != im.Digest {
				missing++
			}
		}
		if missing == 0 {
			return nil
		}
		progress(fmt.Sprintf("Waiting for the registry VM to import the images (%d of %d still missing)", missing, len(m.Images)))
		if time.Now().After(deadline) {
			return fmt.Errorf("the registry did not import %d images within %s: is sk8s-registry-pull.timer running on the registry VM?", missing, timeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(15 * time.Second):
		}
	}
}

func (a *Ansible) digest(ctx context.Context, repo, tag string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, "https://"+a.Registry+"/v2/"+repo+"/manifests/"+tag, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", strings.Join([]string{
		"application/vnd.oci.image.index.v1+json", "application/vnd.oci.image.manifest.v1+json",
		"application/vnd.docker.distribution.manifest.list.v2+json", "application/vnd.docker.distribution.manifest.v2+json"}, ", "))
	resp, err := a.RegistryHTTP.Do(req)
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s:%s: %s", repo, tag, resp.Status)
	}
	return resp.Header.Get("Docker-Content-Digest"), nil
}

// dataKey reads data[key] (keys may contain dots, so not kube.Str).
func dataKey(o kube.Object, key string) string {
	d, _ := o["data"].(map[string]any)
	v, _ := d[key].(string)
	return v
}

func shellName(node string) string { return "sk8s-node-shell-" + node }

// nodeShells starts one privileged pod per node (in a namespace only the
// updater can create pods in) and waits until they run.
func (a *Ansible) nodeShells(ctx context.Context) ([]string, error) {
	nodes, err := a.M.List(ctx, "v1", "Node", "", "")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, n := range nodes {
		name := kube.Str(n, "metadata.name")
		names = append(names, name)
		pod := kube.Object{
			"apiVersion": "v1", "kind": "Pod",
			"metadata": map[string]any{"name": shellName(name), "namespace": NodeShellNamespace,
				"labels": map[string]any{"app": "sk8s-node-shell"}},
			"spec": map[string]any{
				"nodeName": name, "hostPID": true, "hostNetwork": true, "restartPolicy": "Never",
				"automountServiceAccountToken": false, "terminationGracePeriodSeconds": 1,
				"activeDeadlineSeconds": 4 * 3600, // never outlives a stuck update for long
				"tolerations":           []any{map[string]any{"operator": "Exists"}},
				"priorityClassName":     "system-node-critical",
				"containers": []any{map[string]any{
					"name": "shell", "image": a.Image, "command": []any{"sleep", "14400"},
					// Root: the image's default user (65532) would keep no
					// privileges, and nsenter and the host's root-owned
					// paths (Ansible's ~/.ansible/tmp) need them.
					"securityContext": map[string]any{"privileged": true, "runAsUser": 0, "runAsGroup": 0, "runAsNonRoot": false},
					"env":             []any{map[string]any{"name": "HOME", "value": "/root"}},
					"resources":       map[string]any{"requests": map[string]any{"cpu": "10m", "memory": "16Mi"}},
				}},
			},
		}
		_ = a.M.Delete(ctx, pod)
		if _, err := a.M.Apply(ctx, pod, fieldManager); err != nil {
			return names, fmt.Errorf("node shell on %s: %w", name, err)
		}
	}
	deadline := time.Now().Add(5 * time.Minute)
	for _, name := range names {
		for {
			p, err := a.M.Get(ctx, kube.Object{"apiVersion": "v1", "kind": "Pod",
				"metadata": map[string]any{"name": shellName(name), "namespace": NodeShellNamespace}})
			if err == nil && kube.Str(p, "status.phase") == "Running" {
				break
			}
			if time.Now().After(deadline) {
				return names, fmt.Errorf("the node shell on %s does not start (phase %q)", name, kube.Str(p, "status.phase"))
			}
			select {
			case <-ctx.Done():
				return names, ctx.Err()
			case <-time.After(3 * time.Second):
			}
		}
	}
	return names, nil
}

func (a *Ansible) removeNodeShells(ctx context.Context, nodes []string) {
	for _, n := range nodes {
		_ = a.M.Delete(ctx, kube.Object{"apiVersion": "v1", "kind": "Pod",
			"metadata": map[string]any{"name": shellName(n), "namespace": NodeShellNamespace}})
	}
}

// reencrypt rewrites every Secret, so etcd holds it encrypted with the
// first (current) key.
func (a *Ansible) reencrypt(ctx context.Context) error {
	secrets, err := a.M.List(ctx, "v1", "Secret", "", "")
	if err != nil {
		return err
	}
	c := a.M.Client()
	for _, s := range secrets {
		ns, name := kube.Str(s, "metadata.namespace"), kube.Str(s, "metadata.name")
		err := c.Do(ctx, http.MethodPut, "/api/v1/namespaces/"+ns+"/secrets/"+name, s, nil)
		if err != nil && !kube.IsConflict(err) && !kube.IsNotFound(err) {
			return fmt.Errorf("%s/%s: %w", ns, name, err)
		}
	}
	return nil
}

// saveState keeps the installer state (without SSH keys) in its Secret.
func (a *Ansible) saveState(ctx context.Context, dir string) error {
	var buf strings.Builder
	enc := base64.NewEncoder(base64.StdEncoding, &buf)
	if err := tarGz(dir, enc); err != nil {
		return err
	}
	_ = enc.Close()
	_, err := a.M.Apply(ctx, kube.Object{
		"apiVersion": "v1", "kind": "Secret", "type": "Opaque",
		"metadata": map[string]any{"name": InstallerState, "namespace": a.Namespace},
		"data":     map[string]any{"state.tar.gz": buf.String()},
	}, fieldManager)
	return err
}

func (a *Ansible) selfUpdate(ctx context.Context, img string) error {
	return a.M.Client().Do(ctx, http.MethodPatch,
		"/apis/apps/v1/namespaces/"+a.Namespace+"/deployments/sk8s-updater",
		[]byte(`{"spec":{"template":{"spec":{"containers":[{"name":"updater","image":"`+img+`"}]}}}}`),
		nil, "application/strategic-merge-patch+json")
}

func runAnsible(ctx context.Context, dir string, args []string, out io.Writer) error {
	cmd := exec.CommandContext(ctx, "ansible-playbook", args...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = out, out
	cmd.Env = ansibleEnv(os.Environ(), filepath.Join(filepath.Dir(dir), "home"))
	return cmd.Run()
}

// ansibleEnv is the environment for ansible-playbook. The updater runs as
// a UID without a passwd entry, and Ansible asks getpass.getuser() at
// start-up, which then fails ("No username set in the environment") unless
// USER or LOGNAME is set.
func ansibleEnv(base []string, home string) []string {
	env := append([]string{}, base...)
	has := func(k string) bool {
		for _, e := range env {
			if strings.HasPrefix(e, k+"=") {
				return true
			}
		}
		return false
	}
	for _, k := range []string{"USER", "LOGNAME"} {
		if !has(k) {
			env = append(env, k+"=sk8s-updater")
		}
	}
	return append(env, "ANSIBLE_FORCE_COLOR=0", "ANSIBLE_NOCOLOR=1", "ANSIBLE_HOST_KEY_CHECKING=False", "HOME="+home)
}

// --- tar helpers -----------------------------------------------------------

// skipState are parts of the state directory that never leave the installer
// host: the SSH key and the old update agent's files.
var skipState = []string{"ssh", "update-agent"}

func tarGz(dir string, w io.Writer) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if rel == "." {
			return nil
		}
		for _, s := range skipState {
			if rel == s || strings.HasPrefix(rel, s+string(os.PathSeparator)) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() && !info.IsDir() {
			return nil
		}
		h, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		h.Name = filepath.ToSlash(rel)
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(tw, f)
		return err
	})
	return errors.Join(err, tw.Close(), gz.Close())
}

// untar unpacks a (gzipped) tar into dir: regular files and directories
// only, nothing outside dir.
func untar(archive, dir string, gzipped bool) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	var r io.Reader = f
	if gzipped {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		defer gz.Close()
		r = gz
	}
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(strings.TrimPrefix(h.Name, "./"), "/")
		if name == "" || name == "pax_global_header" {
			continue
		}
		dst := filepath.Join(dir, filepath.FromSlash(name))
		if !strings.HasPrefix(dst, filepath.Clean(dir)+string(os.PathSeparator)) {
			return fmt.Errorf("%q escapes the directory", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dst, 0o700); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
				return err
			}
			mode := os.FileMode(0o600)
			if h.Mode&0o100 != 0 {
				mode = 0o700
			}
			out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			_, cerr := io.Copy(out, tr)
			if err := errors.Join(cerr, out.Close()); err != nil {
				return err
			}
		}
	}
}

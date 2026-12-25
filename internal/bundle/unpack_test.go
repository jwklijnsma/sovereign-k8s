package bundle

import (
	"archive/tar"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifyKeepsEmptyDirectories(t *testing.T) {
	k, pub := key(t)
	_, es := good(t, k)
	const top = "sk8s-bundle-2026.12.14-abc"
	es = append(es, entry{name: top + "/sbom/", typ: tar.TypeDir}, entry{name: top + "/sbom/empty/", typ: tar.TypeDir})
	parent := t.TempDir()
	root, _, err := Verify(writeTar(t, es), pub, parent)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(filepath.Join(root, "sbom", "empty")); err != nil || !st.IsDir() {
		t.Errorf("empty directory not unpacked: %v", err)
	}
	if rel, err := filepath.Rel(parent, root); err != nil || strings.HasPrefix(rel, "..") {
		t.Errorf("bundle directory %q is not under the staging parent %q", root, parent)
	}
}

func TestRefusedBundleLeavesNothingBehind(t *testing.T) {
	k, pub := key(t)
	_, es := good(t, k)
	const top = "sk8s-bundle-2026.12.14-abc"
	for name, extra := range map[string]entry{
		"directory outside the bundle": {name: top + "/../escape/", typ: tar.TypeDir},
		"absolute directory":           {name: "/etc/cron.d/", typ: tar.TypeDir},
		"second top-level directory":   {name: "other/", typ: tar.TypeDir},
		"file not in SHA256SUMS":       {name: top + "/extra.sh", body: "#!/bin/sh"},
	} {
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
			_, _, err := Verify(writeTar(t, append(append([]entry{}, es...), extra)), pub, parent)
			var r *Refused
			if !errors.As(err, &r) {
				t.Fatalf("err = %v, want *Refused", err)
			}
			if !strings.HasPrefix(err.Error(), "bundle refused: ") || r.Reason == "" {
				t.Errorf("message %q", err.Error())
			}
			if left, _ := os.ReadDir(parent); len(left) != 0 {
				t.Errorf("a refused bundle left %d entries in the staging directory", len(left))
			}
		})
	}
}

func TestSafeRel(t *testing.T) {
	for _, ok := range []string{"manifest.json", "images/pause.tar", "bin/kubectl", "a/b/c/d.e", "pkgs/libc6_2.41-12+deb13u1_amd64.deb"} {
		if got, err := SafeRel(ok); err != nil || got != ok {
			t.Errorf("SafeRel(%q) = %q, %v", ok, got, err)
		}
	}
	for _, bad := range []string{"", "/etc/passwd", "..", "a/../b", "a/./b", "a//b", "a/", `a\b`, "a\x00b", "a b", "a/b;rm"} {
		if _, err := SafeRel(bad); err == nil {
			t.Errorf("SafeRel(%q) accepted", bad)
		}
	}
}

package bundle

import (
	"archive/tar"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

type entry struct {
	name, body string
	typ        byte
	link       string
}

func key(t *testing.T) (*ecdsa.PrivateKey, []byte) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
	return k, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
}

const manifest = `{"bundle_version":"2026.12.14-abc","versions":{"kubernetes":"v1.37.4"},
 "provenance":{"country":"NL","builder":"b","built_at":"2026-12-14T08:00:00Z"},
 "images":{"pause":{"repo":"k8s/pause","tag":"3.10","file":"pause.tar","digest":"sha256:` + "0000000000000000000000000000000000000000000000000000000000000000" + `"}}}`

// signedFiles returns SHA256SUMS + signature entries for files.
func signedFiles(t *testing.T, k *ecdsa.PrivateKey, top string, files map[string]string) []entry {
	t.Helper()
	var names []string
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		h := sha256.Sum256([]byte(files[n]))
		fmt.Fprintf(&b, "%s  %s\n", hex.EncodeToString(h[:]), n)
	}
	h := sha512.Sum384([]byte(b.String()))
	sig, err := ecdsa.SignASN1(rand.Reader, k, h[:])
	if err != nil {
		t.Fatal(err)
	}
	return []entry{{name: top + "/" + Sums, body: b.String()}, {name: top + "/" + Sig, body: string(sig)}}
}

func good(t *testing.T, k *ecdsa.PrivateKey) (map[string]string, []entry) {
	const top = "sk8s-bundle-2026.12.14-abc"
	files := map[string]string{"manifest.json": manifest, "images/pause.tar": "image bytes", "bin/kubectl": "binary"}
	es := []entry{{name: top + "/", typ: tar.TypeDir}}
	for n, b := range files {
		es = append(es, entry{name: top + "/" + n, body: b})
	}
	return files, append(es, signedFiles(t, k, top, files)...)
}

func writeTar(t *testing.T, es []entry) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "b.tar")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(f)
	for _, e := range es {
		typ := e.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		h := &tar.Header{Name: e.name, Typeflag: typ, Mode: 0o644, Size: int64(len(e.body)), Linkname: e.link}
		if typ != tar.TypeReg {
			h.Size = 0
		}
		if strings.HasSuffix(e.name, "/kubectl") {
			h.Mode = 0o755
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if typ == tar.TypeReg {
			_, _ = tw.Write([]byte(e.body))
		}
	}
	_ = tw.Close()
	_ = f.Close()
	return p
}

func TestVerifyGoodBundle(t *testing.T) {
	k, pub := key(t)
	_, es := good(t, k)
	parent := t.TempDir()
	root, m, err := Verify(writeTar(t, es), pub, parent)
	if err != nil {
		t.Fatal(err)
	}
	if m.BundleVersion != "2026.12.14-abc" || m.Versions["kubernetes"] != "v1.37.4" {
		t.Fatalf("manifest %+v", m)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "images/pause.tar")); string(b) != "image bytes" {
		t.Fatalf("unpacked %q", b)
	}
	if st, _ := os.Stat(filepath.Join(root, "bin/kubectl")); st.Mode().Perm() != 0o755 {
		t.Fatalf("mode %v", st.Mode())
	}
}

func TestVerifyRefuses(t *testing.T) {
	k, pub := key(t)
	other, _ := key(t)
	const top = "sk8s-bundle-2026.12.14-abc"
	cases := map[string]func() []entry{
		"traversal": func() []entry {
			_, es := good(t, k)
			return append(es, entry{name: top + "/../etc/passwd", body: "x"})
		},
		"absolute": func() []entry { _, es := good(t, k); return append(es, entry{name: "/etc/passwd", body: "x"}) },
		"symlink": func() []entry {
			_, es := good(t, k)
			return append(es, entry{name: top + "/bin/sh", typ: tar.TypeSymlink, link: "/bin/sh"})
		},
		"hardlink": func() []entry {
			_, es := good(t, k)
			return append(es, entry{name: top + "/bin/x", typ: tar.TypeLink, link: top + "/bin/kubectl"})
		},
		"unsigned extra file": func() []entry {
			_, es := good(t, k)
			return append(es, entry{name: top + "/bin/evil", body: "x"})
		},
		"tampered file": func() []entry {
			_, es := good(t, k)
			for i := range es {
				if strings.HasSuffix(es[i].name, "/bin/kubectl") {
					es[i].body = "changed"
				}
			}
			return es
		},
		"other key": func() []entry {
			files, es := good(t, k)
			es = es[:len(es)-2]
			return append(es, signedFiles(t, other, top, files)...)
		},
		"two top-level dirs": func() []entry {
			_, es := good(t, k)
			return append(es, entry{name: "sk8s-bundle-other/x", body: "x"})
		},
		"duplicate": func() []entry {
			_, es := good(t, k)
			return append(es, entry{name: top + "/bin/kubectl", body: "binary"})
		},
		"no signature": func() []entry { _, es := good(t, k); return es[:len(es)-1] },
	}
	for name, mk := range cases {
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
			_, _, err := Verify(writeTar(t, mk()), pub, parent)
			var r *Refused
			if !errors.As(err, &r) {
				t.Fatalf("want Refused, got %v", err)
			}
			if left, _ := os.ReadDir(parent); len(left) != 0 {
				t.Fatalf("staging left behind: %v", left)
			}
		})
	}
}

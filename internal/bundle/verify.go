// Package bundle verifies a signed sovereign-k8s bundle archive before
// anything of it is trusted. It is the in-cluster twin of
// bundle/verify-import.py (same rules, same order):
//
//  1. list the archive without writing anything: refuse absolute paths, "..",
//     links, devices, duplicates and more than one top-level directory;
//  2. verify the ECDSA P-384 / SHA-384 signature over SHA256SUMS with the
//     trusted builder key;
//  3. stream every member into a fresh staging directory while hashing it;
//     refuse anything unsigned, changed or missing;
//  4. check manifest.json.
package bundle

import (
	"archive/tar"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	Sums = "SHA256SUMS"
	Sig  = "SHA256SUMS.sig"
	// MaxSums bounds the checksum list read into memory.
	MaxSums = 4 << 20
)

var (
	topRe  = regexp.MustCompile(`^sk8s-bundle-[A-Za-z0-9._+-]{1,80}$`)
	partRe = regexp.MustCompile(`^[A-Za-z0-9._+@=~%-][A-Za-z0-9._+@=,~%-]*$`)
	sumRe  = regexp.MustCompile(`^([0-9a-f]{64})  (.+)$`)
	ccRe   = regexp.MustCompile(`^[A-Z]{2}$`)
	digRe  = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// Refused is a bundle that must not be used.
type Refused struct{ Reason string }

func (r *Refused) Error() string { return "bundle refused: " + r.Reason }

func refuse(f string, a ...any) error { return &Refused{fmt.Sprintf(f, a...)} }

// Image is one image of the manifest.
type Image struct {
	Repo   string `json:"repo"`
	Tag    string `json:"tag"`
	File   string `json:"file"`
	Digest string `json:"digest"`
}

// Manifest is the part of manifest.json the platform uses.
type Manifest struct {
	BundleVersion string            `json:"bundle_version"`
	Versions      map[string]string `json:"versions"`
	Provenance    struct {
		Country string `json:"country"`
		Builder string `json:"builder"`
		BuiltAt string `json:"built_at"`
	} `json:"provenance"`
	Images map[string]Image `json:"images"`
}

// SafeRel returns a cleaned relative path inside the bundle, or an error.
func SafeRel(p string) (string, error) {
	if p == "" || strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\\x00") {
		return "", refuse("unsafe path %q", p)
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." || !partRe.MatchString(part) {
			return "", refuse("unsafe path %q", p)
		}
	}
	return p, nil
}

// ParsePublicKey reads a PEM ECDSA public key.
func ParsePublicKey(pemBytes []byte) (*ecdsa.PublicKey, error) {
	b, _ := pem.Decode(pemBytes)
	if b == nil {
		return nil, errors.New("builder key: no PEM block")
	}
	k, err := x509.ParsePKIXPublicKey(b.Bytes)
	if err != nil {
		return nil, fmt.Errorf("builder key: %w", err)
	}
	ek, ok := k.(*ecdsa.PublicKey)
	if !ok {
		return nil, errors.New("builder key: not an ECDSA key")
	}
	return ek, nil
}

// VerifySums checks the signature over SHA256SUMS and parses it.
func VerifySums(pub *ecdsa.PublicKey, sums, sig []byte) (map[string]string, error) {
	h := sha512.Sum384(sums)
	if !ecdsa.VerifyASN1(pub, h[:], sig) {
		return nil, refuse("the signature of SHA256SUMS does not verify with the trusted builder key")
	}
	out := map[string]string{}
	for n, line := range strings.Split(string(sums), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		m := sumRe.FindStringSubmatch(line)
		if m == nil {
			return nil, refuse("SHA256SUMS line %d is malformed", n+1)
		}
		rel, err := SafeRel(m[2])
		if err != nil {
			return nil, err
		}
		if _, dup := out[rel]; dup {
			return nil, refuse("SHA256SUMS lists %q twice", rel)
		}
		if rel == Sums || rel == Sig {
			return nil, refuse("SHA256SUMS lists %q", rel)
		}
		out[rel] = m[1]
	}
	if len(out) == 0 {
		return nil, refuse("SHA256SUMS is empty")
	}
	return out, nil
}

type member struct {
	size int64
	exec bool
}

// Verify checks archive with the builder key and unpacks it into a new
// directory under stageParent. It returns the bundle directory and its
// manifest. On error nothing is left behind.
func Verify(archive string, pubPEM []byte, stageParent string) (string, *Manifest, error) {
	pub, err := ParsePublicKey(pubPEM)
	if err != nil {
		return "", nil, err
	}
	// Pass 1: shape, and SHA256SUMS + signature in memory.
	f, err := os.Open(archive)
	if err != nil {
		return "", nil, err
	}
	defer f.Close()
	top := ""
	files := map[string]member{}
	dirs := map[string]bool{}
	var sums, sig []byte
	tr := tar.NewReader(f)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", nil, refuse("not a tar archive: %v", err)
		}
		name := h.Name
		if h.Typeflag == tar.TypeDir {
			name = strings.TrimSuffix(name, "/")
		}
		rel, err := SafeRel(name)
		if err != nil {
			return "", nil, err
		}
		first, rest, _ := strings.Cut(rel, "/")
		if top == "" {
			if !topRe.MatchString(first) {
				return "", nil, refuse("unexpected top-level directory %q", first)
			}
			top = first
		} else if first != top {
			return "", nil, refuse("more than one top-level directory (%q, %q)", top, first)
		}
		if _, dup := files[rest]; dup || (rest != "" && dirs[rest]) {
			return "", nil, refuse("duplicate entry %q", rel)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if rest != "" {
				dirs[rest] = true
			}
		case tar.TypeReg:
			if rest == "" {
				return "", nil, refuse("file %q outside the bundle directory", rel)
			}
			files[rest] = member{size: h.Size, exec: h.Mode&0o100 != 0}
			switch rest {
			case Sums, Sig:
				if (rest == Sums && h.Size > MaxSums) || (rest == Sig && h.Size > 4096) {
					return "", nil, refuse("SHA256SUMS or its signature is implausibly large")
				}
				b, err := io.ReadAll(tr)
				if err != nil {
					return "", nil, err
				}
				if rest == Sums {
					sums = b
				} else {
					sig = b
				}
			}
		case tar.TypeSymlink, tar.TypeLink:
			return "", nil, refuse("%q is a link; bundles only hold files and directories", rel)
		default:
			return "", nil, refuse("%q is a special file; bundles only hold files and directories", rel)
		}
	}
	if top == "" {
		return "", nil, refuse("empty archive")
	}
	for _, need := range []string{Sums, Sig, "manifest.json"} {
		if _, ok := files[need]; !ok {
			return "", nil, refuse("the bundle has no %s", need)
		}
	}
	signed, err := VerifySums(pub, sums, sig)
	if err != nil {
		return "", nil, err
	}
	var unsigned, missing []string
	for rel := range files {
		if _, ok := signed[rel]; !ok && rel != Sums && rel != Sig {
			unsigned = append(unsigned, rel)
		}
	}
	for rel := range signed {
		if _, ok := files[rel]; !ok {
			missing = append(missing, rel)
		}
	}
	sort.Strings(unsigned)
	sort.Strings(missing)
	if len(unsigned) > 0 {
		return "", nil, refuse("files not covered by the signature: %s", strings.Join(first5(unsigned), ", "))
	}
	if len(missing) > 0 {
		return "", nil, refuse("signed files missing from the archive: %s", strings.Join(first5(missing), ", "))
	}

	// Pass 2: unpack into a private staging directory, hashing as we go.
	stage, err := os.MkdirTemp(stageParent, "stage.")
	if err != nil {
		return "", nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(stage)
		}
	}()
	root := filepath.Join(stage, top)
	// top already matched topRe; this keeps the guarantee next to the use.
	if !strings.HasPrefix(root, stage+string(os.PathSeparator)) {
		return "", nil, refuse("%q escapes the staging directory", top)
	}
	if err := os.Mkdir(root, 0o755); err != nil {
		return "", nil, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", nil, err
	}
	tr = tar.NewReader(f)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", nil, refuse("tar: %v", err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		_, rel, _ := strings.Cut(h.Name, "/")
		dst := filepath.Join(root, filepath.FromSlash(rel))
		if !strings.HasPrefix(dst, root+string(os.PathSeparator)) {
			return "", nil, refuse("%q escapes the staging directory", rel)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return "", nil, err
		}
		mode := os.FileMode(0o644)
		if files[rel].exec {
			mode = 0o755
		}
		out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode) // never follow or overwrite
		if err != nil {
			return "", nil, err
		}
		hs := sha256.New()
		_, cerr := io.Copy(io.MultiWriter(out, hs), tr)
		if err := errors.Join(cerr, out.Close()); err != nil {
			return "", nil, err
		}
		if want, isSigned := signed[rel]; isSigned && hex.EncodeToString(hs.Sum(nil)) != want {
			return "", nil, refuse("%s does not match its signed checksum", rel)
		}
	}
	for d := range dirs {
		dst := filepath.Join(root, filepath.FromSlash(d))
		if !strings.HasPrefix(dst, root+string(os.PathSeparator)) {
			return "", nil, refuse("%q escapes the staging directory", d)
		}
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return "", nil, err
		}
	}
	m, err := CheckManifest(root, signed)
	if err != nil {
		return "", nil, err
	}
	ok = true
	return root, m, nil
}

// CheckManifest reads and checks manifest.json of an unpacked bundle.
func CheckManifest(root string, signed map[string]string) (*Manifest, error) {
	b, err := os.ReadFile(filepath.Join(root, "manifest.json"))
	if err != nil {
		return nil, refuse("manifest.json: %v", err)
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, refuse("manifest.json: %v", err)
	}
	switch {
	case m.BundleVersion == "":
		return nil, refuse("manifest.json: no bundle_version")
	case !ccRe.MatchString(m.Provenance.Country):
		return nil, refuse("manifest.json: provenance.country must be a two-letter code")
	case m.Versions == nil:
		return nil, refuse("manifest.json: no versions")
	case len(m.Images) == 0:
		return nil, refuse("manifest.json: no images")
	}
	for k, im := range m.Images {
		if im.Repo == "" || im.Tag == "" || im.File == "" {
			return nil, refuse("manifest.json: image %q needs repo, tag and file", k)
		}
		if !digRe.MatchString(im.Digest) {
			return nil, refuse("manifest.json: image %q needs a sha256 digest", k)
		}
		rel, err := SafeRel(im.File)
		if err != nil {
			return nil, err
		}
		if signed != nil {
			if _, ok := signed[path.Join("images", rel)]; !ok {
				return nil, refuse("manifest.json: image file %q is not in the signed SHA256SUMS", im.File)
			}
		}
	}
	return &m, nil
}

func first5(s []string) []string {
	if len(s) > 5 {
		return s[:5]
	}
	return s
}

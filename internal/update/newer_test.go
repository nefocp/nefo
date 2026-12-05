package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		release, current string
		newer, known     bool
	}{
		{"v0.25.0", "0.24.1", true, true},
		{"v0.24.1", "0.24.1", false, true},
		{"0.24.1", "v0.24.1", false, true},
		{"v0.24.0", "0.24.1", false, true},
		{"v0.9.0", "0.10.0", false, true},
		{"v1.0.0", "0.99.99", true, true},
		{"v0.25.0", "0.25.0-rc.2", true, true},
		{"v0.25.0-rc.2", "0.25.0", false, true},
		{"v0.25.0-rc.10", "0.25.0-rc.2", true, true},
		{"v0.25.0-rc.2", "0.25.0-rc.10", false, true},
		{"v0.25.0-beta", "0.25.0-alpha", true, true},
		{"v0.25.0-alpha.1", "0.25.0-alpha", true, true},
		{"v0.25.0+build.5", "0.25.0", false, true},
		{"v0.24.2", "0.24.1-fixapi", true, true},
		{"nightly", "0.24.1", false, true},
		{"v0.24", "0.24.1", false, true},
		{"v01.2.3", "0.24.1", false, true},
		{"v0.25.0", "dev", false, false},
		{"v0.25.0", "c0c1e49", false, false},
	} {
		newer, known := Newer(c.release, c.current)
		if newer != c.newer || known != c.known {
			t.Errorf("Newer(%q, %q) = %v, %v; want %v, %v", c.release, c.current, newer, known, c.newer, c.known)
		}
	}
}

// fakeRelease serves a signed release whose VERSION is version. sumVersion
// says whether checksums.txt lists VERSION (releases after 0.24.1 do).
type fakeRelease struct {
	files map[string][]byte
	priv  ed25519.PrivateKey
}

func newFakeRelease(t *testing.T, version string, sumVersion bool) (*fakeRelease, *httptest.Server) {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKIXPublicKey(pub)
	withKey(t, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	f := &fakeRelease{files: map[string][]byte{}, priv: priv}
	binary := []byte("panel binary " + version)
	f.files["nefo-linux-"+goarch()] = binary
	f.files["VERSION"] = []byte(version + "\n")
	sum := sha256.Sum256(binary)
	sums := hex.EncodeToString(sum[:]) + "  nefo-linux-" + goarch() + "\n"
	if sumVersion {
		vs := sha256.Sum256(f.files["VERSION"])
		sums += hex.EncodeToString(vs[:]) + "  VERSION\n"
	}
	f.sign(sums)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := f.files[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(b)
	}))
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeRelease) sign(sums string) {
	f.files["checksums.txt"] = []byte(sums)
	f.files["checksums.txt.sig"] = ed25519.Sign(f.priv, []byte(sums))
}

func updaterFor(t *testing.T, base, current string) (*Updater, string) {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "nefo")
	os.WriteFile(bin, []byte("old"), 0o755)
	u, err := New(base, bin, fakeRun{})
	if err != nil {
		t.Fatal(err)
	}
	u.current = current
	return u, bin
}

func installed(t *testing.T, bin string) string {
	b, _ := os.ReadFile(bin)
	return string(b)
}

// INPUT-8: the signed checksums.txt names the version, so an older signed
// release is refused unless the administrator asks for a downgrade.
func TestApplyRefusesDowngrade(t *testing.T) {
	_, srv := newFakeRelease(t, "v0.24.0", true)

	u, bin := updaterFor(t, srv.URL, "0.24.1")
	_, err := u.Apply(context.Background(), nopLog{})
	var nn *NotNewerError
	if !errors.As(err, &nn) || nn.Latest != "v0.24.0" || installed(t, bin) != "old" {
		t.Fatalf("older release: %v (installed %q)", err, installed(t, bin))
	}
	// The same version is not an update either.
	u, bin = updaterFor(t, srv.URL, "0.24.0")
	if _, err := u.Apply(context.Background(), nopLog{}); !errors.As(err, &nn) || installed(t, bin) != "old" {
		t.Fatalf("same release: %v", err)
	}
	// Asked for: installed.
	u, bin = updaterFor(t, srv.URL, "0.24.1")
	u.AllowDowngrade = true
	if v, err := u.Apply(context.Background(), nopLog{}); err != nil || v != "v0.24.0" || installed(t, bin) != "panel binary v0.24.0" {
		t.Fatalf("downgrade asked for: %q %v (installed %q)", v, err, installed(t, bin))
	}
	// A newer one installs; so does any release over a development build.
	for _, cur := range []string{"0.23.9", "dev"} {
		u, bin = updaterFor(t, srv.URL, cur)
		if v, err := u.Apply(context.Background(), nopLog{}); err != nil || v != "v0.24.0" || installed(t, bin) != "panel binary v0.24.0" {
			t.Errorf("over %s: %q %v", cur, v, err)
		}
	}
}

// The version itself is signed: a VERSION file changed after signing (to
// pass an old release off as new) is refused, and so is a release that
// does not list VERSION in checksums.txt, as releases up to 0.24.1 did.
func TestApplyNeedsSignedVersion(t *testing.T) {
	f, srv := newFakeRelease(t, "v0.24.0", true)
	f.files["VERSION"] = []byte("v9.0.0\n") // an attacker's claim
	u, bin := updaterFor(t, srv.URL, "0.24.1")
	if _, err := u.Apply(context.Background(), nopLog{}); err == nil || !strings.Contains(err.Error(), "VERSION file does not match") || installed(t, bin) != "old" {
		t.Fatalf("changed VERSION: %v", err)
	}

	_, srv = newFakeRelease(t, "v9.0.0", false)
	u, bin = updaterFor(t, srv.URL, "0.24.1")
	u.AllowDowngrade = true // does not help
	if _, err := u.Apply(context.Background(), nopLog{}); err == nil || !strings.Contains(err.Error(), "does not sign its version") || installed(t, bin) != "old" {
		t.Fatalf("no VERSION in checksums.txt: %v", err)
	}
}

// checksums.txt with a VERSION line stays readable by install.sh and by
// panels up to 0.24.1: both look for their binary's line only.
func TestChecksumOf(t *testing.T) {
	sums := "aaa  nefo-linux-amd64\nbbb *nefo-linux-arm64\nccc  install.sh\nddd  VERSION\n"
	for name, want := range map[string]string{"nefo-linux-amd64": "aaa", "nefo-linux-arm64": "bbb", "VERSION": "ddd", "nefo-linux-riscv64": ""} {
		if got := checksumOf(sums, name); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// Package update replaces the panel binary with the latest release.
//
// A release publishes VERSION, checksums.txt and nefo-linux-<arch>. The
// downloaded binary must match its SHA-256 in checksums.txt, and is moved
// into place atomically before the service restarts. checksums.txt also
// lists the SHA-256 of VERSION (releases after 0.24.1), so the signature covers the
// version: an older signed release, replayed by whoever can change the
// download, is refused unless the administrator asks for a downgrade.
package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/run"
	"github.com/nefocp/nefo/internal/version"
)

// DefaultBase is where releases are downloaded from.
var DefaultBase = "https://github.com/" + version.Repo + "/releases/latest/download"

// Logger receives progress messages.
type Logger interface {
	Logf(format string, args ...any)
}

// Updater checks for and installs releases.
type Updater struct {
	base   string
	binary string
	run    run.Runner
	client *http.Client

	// AllowDowngrade lets Apply install a release that is not newer than
	// the running version ("nefo update --downgrade").
	AllowDowngrade bool
	// Restart restarts the panel once the new binary is in place; nil runs
	// "systemctl --no-block restart nefo.service". The panel sets it while
	// it does not serve on its socket units yet, so that the restart keeps
	// its ports (listeners.Switch).
	Restart func(context.Context) error
	current string // the running version: version.Version, replaced in tests
}

// New returns an Updater. base must be https (http is allowed for localhost,
// for testing). binary is the installed panel executable.
func New(base, binary string, r run.Runner) (*Updater, error) {
	if base == "" {
		base = DefaultBase
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost"))) {
		return nil, fmt.Errorf("update_url must be an https:// address")
	}
	return &Updater{base: strings.TrimRight(base, "/"), binary: binary, run: r, client: &http.Client{Timeout: 10 * time.Minute},
		current: version.Version}, nil
}

var versionRe = regexp.MustCompile(`^v?[0-9A-Za-z.+-]{1,40}$`)

func (u *Updater) get(ctx context.Context, name string, max int64, w io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.base+"/"+name, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", version.AppName+"/"+version.Version)
	resp, err := u.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: HTTP %d", name, resp.StatusCode)
	}
	n, err := io.Copy(w, io.LimitReader(resp.Body, max+1))
	if err == nil && n > max {
		err = fmt.Errorf("download %s: larger than expected", name)
	}
	return err
}

// Latest returns the version of the latest release, to show what is
// available. It is not checked against the signature: Apply checks it.
func (u *Updater) Latest(ctx context.Context) (string, error) {
	v, _, err := u.latest(ctx)
	return v, err
}

// latest returns the version of the latest release and its VERSION file as
// downloaded.
func (u *Updater) latest(ctx context.Context) (string, []byte, error) {
	var b bytes.Buffer
	if err := u.get(ctx, "VERSION", 100, &b); err != nil {
		return "", nil, err
	}
	v := strings.TrimSpace(b.String())
	if !versionRe.MatchString(v) {
		return "", nil, errors.New("the release has an invalid VERSION file")
	}
	return v, b.Bytes(), nil
}

// Apply downloads the latest binary, checks it and replaces the installed
// one, then asks systemd to restart the panel. It refuses a release whose
// checksums.txt does not list VERSION (releases up to 0.24.1: their version
// is not signed), and one that is not newer than the running version
// unless AllowDowngrade.
func (u *Updater) Apply(ctx context.Context, lg Logger) (string, error) {
	latest, versionFile, err := u.latest(ctx)
	if err != nil {
		return "", err
	}
	asset := "nefo-linux-" + runtime.GOARCH
	var sums strings.Builder
	if err := u.get(ctx, "checksums.txt", 64<<10, &sums); err != nil {
		return "", err
	}
	pub, err := signingKey()
	if err != nil {
		return "", err
	}
	if pub != nil {
		var sig bytes.Buffer
		if err := u.get(ctx, "checksums.txt.sig", 1024, &sig); err != nil {
			return "", fmt.Errorf("the release has no signature: %w", err)
		}
		if err := checkSignature(pub, []byte(sums.String()), sig.Bytes()); err != nil {
			return "", err
		}
		lg.Logf("Release signature verified")
	} else {
		lg.Logf("Development build: the release signature is not checked")
	}
	want, wantVersion := checksumOf(sums.String(), asset), checksumOf(sums.String(), "VERSION")
	if len(want) != 64 {
		return "", fmt.Errorf("checksums.txt has no entry for %s", asset)
	}
	if len(wantVersion) != 64 {
		return "", errors.New("the release does not sign its version (checksums.txt has no entry for VERSION): not installed")
	}
	if sum := sha256.Sum256(versionFile); hex.EncodeToString(sum[:]) != wantVersion {
		return "", errors.New("the VERSION file does not match checksums.txt: not installed")
	}
	switch newer, known := Newer(latest, u.current); {
	case !known:
		// A development build ("dev", a commit): any release is an update.
	case !newer && !u.AllowDowngrade:
		return "", &NotNewerError{Latest: latest, Current: u.current}
	case !newer:
		lg.Logf("Installing %s over %s, as asked: a downgrade", latest, u.current)
	}

	lg.Logf("Downloading %s %s", asset, latest)
	dir := filepath.Dir(u.binary)
	tmp, err := os.CreateTemp(dir, ".nefo-update-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	err = u.get(ctx, asset, 200<<20, io.MultiWriter(tmp, h))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	if hex.EncodeToString(h.Sum(nil)) != want {
		return "", errors.New("the download does not match checksums.txt: not installed")
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return "", err
	}
	// Make sure the new binary runs on this machine before switching.
	out, err := u.run.Output(ctx, tmp.Name(), "version")
	if err != nil {
		return "", fmt.Errorf("the new binary does not run here: %v", err)
	}
	lg.Logf("Checked: %s", strings.TrimSpace(out))
	if err := os.Rename(tmp.Name(), u.binary); err != nil {
		return "", err
	}
	lg.Logf("Installed. The panel restarts now; reload the page in a few seconds.")
	if u.Restart != nil {
		if err := u.Restart(ctx); err == nil {
			return latest, nil
		}
	}
	_, err = u.run.Output(ctx, "systemctl", "--no-block", "restart", "nefo.service")
	return latest, err
}

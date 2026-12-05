package docker

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/pgpkey"
	"github.com/nefocp/nefo/internal/run"
)

// Compose v2 where the distribution has none. Ubuntu packages it as
// docker-compose-v2, Debian 13 (trixie) as docker-compose 2.x (the CLI
// plugin, with /usr/bin/docker-compose pointing at it). Debian 12
// (bookworm) only has the old Python Compose v1 (docker-compose 1.29),
// which the panel does not use, as Ubuntu's docker-compose. There the panel
// takes the Compose plugin from Docker's own apt repository
// (download.docker.com), and only it:
//
//   - the repository's signing key is downloaded over HTTPS and accepted
//     only if it is exactly the pinned key, then trusted for that
//     repository only (signed-by), not for all of apt;
//   - apt is pinned so that nothing else ever comes from there: every
//     package of download.docker.com gets priority -1 (never installed or
//     upgraded to), but docker-compose-plugin gets 500, like Debian's own.
//     Docker itself (docker.io, containerd, runc) stays Debian's, with
//     Debian's security updates; the plugin gets Docker's updates with the
//     next "apt upgrade", as other packages do.
//
// The plugin is one static program (/usr/libexec/docker/cli-plugins/
// docker-compose) without dependencies: nothing runs at rest, apt reads
// one more small package list at each update. A static download with
// pinned checksums was the other choice; it would get no updates without
// a new panel release.
//
// Other systems are unchanged. Removing Docker on the Software page removes
// the plugin and these files.

const (
	// dockerRepoFingerprint is "Docker Release (CE deb)
	// <docker@docker.com>" (RSA 4096, 2017-02-22, no expiry), which signs
	// the Release files of download.docker.com/linux/{debian,ubuntu}.
	// Source: https://docs.docker.com/engine/install/debian/ (the key at
	// https://download.docker.com/linux/debian/gpg, checked 2026-12-05).
	dockerRepoFingerprint = "9DC858229FC7DD38854AE2D88D81803C0EBFCD88"
	dockerRepoKeyURL      = "https://download.docker.com/linux/debian/gpg"
	dockerRepoURL         = "https://download.docker.com/linux/debian"
	// composePluginPkg is the package taken from there.
	composePluginPkg = "docker-compose-plugin"
	// debianComposePkg is Compose v2 in Debian 13, v1 before.
	debianComposePkg = "docker-compose"
)

// Where the repository's files go; tests change them.
var (
	composeKeyring = "/etc/apt/keyrings/nefo-docker.gpg"
	composeList    = "/etc/apt/sources.list.d/nefo-docker-compose.list"
	composePin     = "/etc/apt/preferences.d/nefo-docker-compose"
)

// composeRepo is what the repository's setup needs to know about the
// system; tests replace it.
type composeRepo struct {
	keyURL    string
	osRelease func() (id, codename string)
	arch      func() string
	client    *http.Client
}

func defaultComposeRepo() composeRepo {
	return composeRepo{
		keyURL:    dockerRepoKeyURL,
		osRelease: func() (string, string) { return readOSRelease("/etc/os-release") },
		arch:      func() string { return runtime.GOARCH },
		client:    &http.Client{Timeout: 2 * time.Minute},
	}
}

// readOSRelease returns ID and VERSION_CODENAME from an os-release file.
func readOSRelease(path string) (id, codename string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok {
			continue
		}
		v = strings.Trim(v, `"'`)
		switch k {
		case "ID":
			id = v
		case "VERSION_CODENAME":
			codename = v
		}
	}
	return id, codename
}

// composePackage returns the package that brings Compose v2 here, and
// whether it comes from Docker's repository through the panel (Debian 12).
// apt's package lists must be up to date.
func (m *Manager) composePackage(ctx context.Context) (pkg string, dockerRepo bool) {
	// Docker itself from Docker's repository (set up by the administrator):
	// its own plugin.
	if out, _ := m.run.Output(ctx, "dpkg-query", "-W", "-f", "${Status}", "docker-ce"); strings.Contains(out, "install ok installed") {
		return composePluginPkg, false
	}
	if out, _ := m.run.Output(ctx, "apt-cache", "show", "docker-compose-v2"); strings.Contains(out, "Package:") {
		return "docker-compose-v2", false
	}
	if out, _ := m.run.Output(ctx, "apt-cache", "policy", debianComposePkg); composeV2Candidate(out) {
		return debianComposePkg, false
	}
	if id, codename := m.repo.osRelease(); id == "debian" && codename == "bookworm" {
		return composePluginPkg, true
	}
	return "docker-compose-v2", false // apt says why not
}

// candidateRe finds the version apt would install in apt-cache policy's
// answer, without its epoch.
var candidateRe = regexp.MustCompile(`(?m)^\s*Candidate:\s*(?:[0-9]+:)?([0-9]+)\.`)

// composeV2Candidate reports whether apt-cache policy's answer for
// docker-compose offers version 2 or later (Debian 13), not Compose v1.
func composeV2Candidate(policy string) bool {
	mm := candidateRe.FindStringSubmatch(policy)
	if mm == nil {
		return false
	}
	major, err := strconv.Atoi(mm[1])
	return err == nil && major >= 2
}

// addComposeRepo writes the pinned key, the repository's source list and
// the apt pin that limits it to the Compose plugin.
func (m *Manager) addComposeRepo(ctx context.Context) error {
	_, codename := m.repo.osRelease()
	arch := m.repo.arch()
	if arch != "amd64" && arch != "arm64" {
		return fmt.Errorf("Docker's Compose plugin is set up for amd64 and arm64 only, not %s", arch)
	}
	key, err := m.fetchComposeKey(ctx)
	if err != nil {
		return err
	}
	if err := fsutil.MkdirAll(filepath.Dir(composeKeyring), 0o755); err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(composeKeyring, key, 0o644); err != nil {
		return err
	}
	// The pin first: from the moment the list exists, apt must only take
	// the plugin from there.
	if err := fsutil.MkdirAll(filepath.Dir(composePin), 0o755); err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(composePin, []byte(composePinText), 0o644); err != nil {
		return err
	}
	list := fmt.Sprintf("# Managed by Nefo: Docker's repository, for the Docker Compose plugin only (%s).\n"+
		"# Debian 12 has no Compose v2. Removed with Docker on the Software page.\n"+
		"deb [arch=%s signed-by=%s] %s %s stable\n", composePin, arch, composeKeyring, dockerRepoURL, codename)
	return fsutil.WriteFileAtomic(composeList, []byte(list), 0o644)
}

// composePinText keeps every package of Docker's repository out (-1) but
// the Compose plugin (500, as packages of the distribution).
const composePinText = `# Managed by Nefo. Docker's repository (download.docker.com) is only for
# the Docker Compose plugin: Docker itself stays the distribution's.
Package: *
Pin: origin download.docker.com
Pin-Priority: -1

Package: ` + composePluginPkg + `
Pin: origin download.docker.com
Pin-Priority: 500
`

// ComposeFromDockerRepo reports whether the panel set up Docker's
// repository for the Compose plugin.
func ComposeFromDockerRepo() bool { return fsutil.Exists(composeList) }

// RemoveComposeRepo removes the repository's files, if they are there.
func RemoveComposeRepo(lg Logger) error {
	for _, p := range []string{composeList, composePin, composeKeyring} {
		if err := os.Remove(p); err == nil {
			lg.Logf("Removed %s", p)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// fetchComposeKey downloads Docker's signing key (armored or binary) and
// returns it in the binary form apt reads, only if it is the pinned key.
func (m *Manager) fetchComposeKey(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.repo.keyURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := m.repo.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", m.repo.keyURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: HTTP %d", m.repo.keyURL, resp.StatusCode)
	}
	const max = 256 << 10
	b, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, err
	}
	if len(b) > max {
		return nil, fmt.Errorf("download %s: larger than expected", m.repo.keyURL)
	}
	if bytes.Contains(b, []byte("-----BEGIN PGP")) {
		if b, err = pgpkey.Dearmor(b); err != nil {
			return nil, fmt.Errorf("Docker's repository signing key could not be read: %w", err)
		}
	}
	fp, err := pgpkey.Fingerprint(b)
	if err != nil {
		return nil, fmt.Errorf("Docker's repository signing key could not be read: %w", err)
	}
	if fp != dockerRepoFingerprint {
		return nil, fmt.Errorf("Docker's repository signing key has the fingerprint %s, not the expected %s: not installed", fp, dockerRepoFingerprint)
	}
	return b, nil
}

// installCompose installs pkg, after setting up Docker's repository when
// it comes from there. apt may not remove any package to do it.
func (m *Manager) installCompose(ctx context.Context, pkg string, dockerRepo bool, lg Logger) error {
	if dockerRepo {
		lg.Logf("This system has no Compose v2: adding Docker's repository (download.docker.com) for the Compose plugin only")
		if err := m.addComposeRepo(ctx); err != nil {
			return err
		}
		if err := run.Apt(ctx, m.run, lg, "update"); err != nil {
			return err
		}
	}
	lg.Logf("Installing the Docker Compose plugin (%s)", pkg)
	return run.Apt(ctx, m.run, lg, "install", "-y", "--no-remove", pkg)
}

// ComposeVersion returns the version of the Compose plugin ("2.29.7",
// "2.24.6+ds1-0ubuntu1~22.04.1"), or "" without it.
func (m *Manager) ComposeVersion(ctx context.Context) string {
	out, err := m.run.Output(ctx, "docker", "compose", "version")
	if err != nil {
		return ""
	}
	if mm := composeVersionRe.FindStringSubmatch(out); mm != nil {
		return mm[1]
	}
	line, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
	return line
}

// composeVersionRe finds the version in "Docker Compose version v2.29.7".
var composeVersionRe = regexp.MustCompile(`\bv?([0-9]+\.[0-9]+\.[0-9]+[^\s,]*)`)

// InstallComposeWithDocker runs right after Docker's installation: where
// Compose v2 is not docker-compose-v2 (Debian 13's docker-compose, Docker's
// plugin on Debian 12), it installs it now, so the Docker page has it from
// the start. Elsewhere it does nothing: docker-compose-v2 came with Docker,
// and EnsureCompose still installs it when a project needs it.
func (m *Manager) InstallComposeWithDocker(ctx context.Context, lg Logger) error {
	if m.ComposeInstalled(ctx) {
		return nil
	}
	pkg, dockerRepo := m.composePackage(ctx)
	if !dockerRepo && pkg != debianComposePkg {
		return nil
	}
	if err := m.installCompose(ctx, pkg, dockerRepo, lg); err != nil {
		return err
	}
	if !m.ComposeInstalled(ctx) {
		return fmt.Errorf("docker compose still does not work after installing %s", pkg)
	}
	return nil
}

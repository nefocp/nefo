package docker

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nefocp/nefo/internal/pgpkey"
)

// composeRepoTest is a Manager on the given system, with the repository's
// files in a temporary folder and Docker's key served by a test server
// (key: the file served).
func composeRepoTest(t *testing.T, id, codename, key string) (*Manager, *script, *bool) {
	t.Helper()
	dir := t.TempDir()
	oldK, oldL, oldP := composeKeyring, composeList, composePin
	composeKeyring = filepath.Join(dir, "keyrings", "nefo-docker.gpg")
	composeList = filepath.Join(dir, "sources.list.d", "nefo-docker-compose.list")
	composePin = filepath.Join(dir, "preferences.d", "nefo-docker-compose")
	t.Cleanup(func() { composeKeyring, composeList, composePin = oldK, oldL, oldP })
	b, err := os.ReadFile(filepath.Join("testdata", key))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(b) }))
	t.Cleanup(srv.Close)

	installed := false
	s := &script{}
	s.respond = func(cmd string) (string, error) {
		switch {
		case strings.HasPrefix(cmd, "docker compose version"):
			if installed {
				return "Docker Compose version v2.40.3\n", nil
			}
			return "", failed("docker: 'compose' is not a docker command.")
		case strings.HasPrefix(cmd, "dpkg-query"):
			return "", failed("dpkg-query: no packages found matching docker-ce")
		case cmd == "apt-cache show docker-compose-v2":
			if id == "ubuntu" {
				return "Package: docker-compose-v2\nVersion: 2.37.1+ds1-0ubuntu2~24.04.1\n", nil
			}
			return "", failed("E: No packages found")
		case cmd == "apt-cache policy docker-compose":
			// Compose v1 in Ubuntu and Debian 12, v2 in Debian 13.
			v := map[string]string{"noble": "1.29.2-6ubuntu1", "bookworm": "1.29.2-3", "trixie": "2.26.1-4"}[codename]
			return "docker-compose:\n  Installed: (none)\n  Candidate: " + v + "\n  Version table:\n", nil
		case strings.Contains(cmd, "apt-get") && strings.Contains(cmd, " install "):
			installed = true
		}
		return "", nil
	}
	m := New(s)
	m.repo = composeRepo{
		keyURL:    srv.URL + "/linux/debian/gpg",
		osRelease: func() (string, string) { return id, codename },
		arch:      func() string { return "amd64" },
		client:    srv.Client(),
	}
	return m, s, &installed
}

func TestComposePackage(t *testing.T) {
	for _, c := range []struct {
		id, codename, pkg string
		dockerRepo        bool
	}{
		{"ubuntu", "noble", "docker-compose-v2", false},
		{"debian", "bookworm", "docker-compose-plugin", true},
		{"debian", "trixie", "docker-compose", false},
		{"debian", "forky", "docker-compose-v2", false}, // unknown: apt says why not
	} {
		m, _, _ := composeRepoTest(t, c.id, c.codename, "docker-repo-key.asc")
		if pkg, repo := m.composePackage(context.Background()); pkg != c.pkg || repo != c.dockerRepo {
			t.Errorf("%s %s: %s %v", c.id, c.codename, pkg, repo)
		}
	}
	// Docker from Docker's repository: its own plugin, nothing added.
	m, s, _ := composeRepoTest(t, "debian", "bookworm", "docker-repo-key.asc")
	s.respond = func(cmd string) (string, error) { return "install ok installed", nil }
	if pkg, repo := m.composePackage(context.Background()); pkg != "docker-compose-plugin" || repo {
		t.Errorf("docker-ce: %s %v", pkg, repo)
	}
}

// Debian 12: Docker's repository, for the plugin only, with the pinned key.
func TestEnsureComposeDebian12(t *testing.T) {
	m, s, installed := composeRepoTest(t, "debian", "bookworm", "docker-repo-key.asc")
	lg := &testLog{}
	if err := m.EnsureCompose(context.Background(), lg); err != nil {
		t.Fatalf("%v\n%s", err, lg.String())
	}
	var apt []string
	for _, c := range s.calls {
		if strings.Contains(c, "apt-get") {
			apt = append(apt, c[strings.LastIndex(c, "Dpkg::Options::=--force-confold")+len("Dpkg::Options::=--force-confold"):])
		}
	}
	if strings.Join(apt, "|") != " update| update| install -y --no-remove docker-compose-plugin" || !*installed {
		t.Errorf("apt: %q", apt)
	}
	key, err := os.ReadFile(composeKeyring)
	if err != nil {
		t.Fatal(err)
	}
	if fp, err := pgpkey.Fingerprint(key); err != nil || fp != dockerRepoFingerprint {
		t.Errorf("keyring: %s %v (binary, the pinned key)", fp, err)
	}
	list, _ := os.ReadFile(composeList)
	if !strings.Contains(string(list), "\ndeb [arch=amd64 signed-by="+composeKeyring+"] https://download.docker.com/linux/debian bookworm stable\n") {
		t.Errorf("list:\n%s", list)
	}
	pin, _ := os.ReadFile(composePin)
	if !strings.Contains(string(pin), "Package: *\nPin: origin download.docker.com\nPin-Priority: -1\n") ||
		!strings.Contains(string(pin), "Package: docker-compose-plugin\nPin: origin download.docker.com\nPin-Priority: 500\n") {
		t.Errorf("pin:\n%s", pin)
	}
	if !ComposeFromDockerRepo() {
		t.Error("ComposeFromDockerRepo: false")
	}
	if v := m.ComposeVersion(context.Background()); v != "2.40.3" {
		t.Errorf("version %q", v)
	}
	// Removing Docker removes them.
	if err := RemoveComposeRepo(lg); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{composeKeyring, composeList, composePin} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s still there", p)
		}
	}
	if ComposeFromDockerRepo() {
		t.Error("ComposeFromDockerRepo: true")
	}
}

// Another key at Docker's address: nothing is written, nothing installed.
func TestEnsureComposeWrongKey(t *testing.T) {
	m, s, installed := composeRepoTest(t, "debian", "bookworm", "../../pgpkey/testdata/RPM-GPG-KEY-mysql-2025")
	err := m.EnsureCompose(context.Background(), &testLog{})
	if err == nil || !strings.Contains(err.Error(), "not the expected "+dockerRepoFingerprint) {
		t.Fatalf("err = %v", err)
	}
	for _, p := range []string{composeKeyring, composeList, composePin} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s written", p)
		}
	}
	if *installed || s.ran(" install ") {
		t.Errorf("installed: %q", s.calls)
	}
}

// Right after Docker's install: Ubuntu's docker-compose-v2 came with
// Docker; Debian 13 gets its own docker-compose (v2), Debian 12 Docker's
// plugin.
func TestInstallComposeWithDocker(t *testing.T) {
	m, s, _ := composeRepoTest(t, "ubuntu", "noble", "docker-repo-key.asc")
	if err := m.InstallComposeWithDocker(context.Background(), &testLog{}); err != nil || s.ran("apt-get") || ComposeFromDockerRepo() {
		t.Errorf("ubuntu: %v %q", err, s.calls)
	}
	m, s, installed := composeRepoTest(t, "debian", "trixie", "docker-repo-key.asc")
	if err := m.InstallComposeWithDocker(context.Background(), &testLog{}); err != nil || !*installed ||
		!s.ran("install -y --no-remove docker-compose") || s.ran("docker-compose-plugin") || ComposeFromDockerRepo() {
		t.Errorf("trixie: %v %q", err, s.calls)
	}
	if _, err := os.Stat(composeList); !os.IsNotExist(err) {
		t.Errorf("trixie: Docker's repository added (%v)", err)
	}
	m, s, installed = composeRepoTest(t, "debian", "bookworm", "docker-repo-key.asc")
	if err := m.InstallComposeWithDocker(context.Background(), &testLog{}); err != nil || !*installed || !ComposeFromDockerRepo() ||
		!s.ran("install -y --no-remove docker-compose-plugin") {
		t.Errorf("bookworm: %v %q", err, s.calls)
	}
}

func TestComposeV2Candidate(t *testing.T) {
	for policy, want := range map[string]bool{
		"docker-compose:\n  Installed: (none)\n  Candidate: 2.26.1-4\n":        true,  // Debian 13
		"docker-compose:\n  Installed: (none)\n  Candidate: 1.29.2-3\n":        false, // Debian 12
		"docker-compose:\n  Installed: (none)\n  Candidate: 1.29.2-6ubuntu1\n": false, // Ubuntu 24.04
		"docker-compose:\n  Installed: 1.29.2-3\n  Candidate: 1:2.30.0-1\n":    true,
		"docker-compose:\n  Installed: 2.26.1-4\n  Candidate: (none)\n":        false,
		"docker-compose:\n  Installed: (none)\n  Candidate: 10.0.0\n":          true,
		"": false,
		"N: Unable to locate package docker-compose\n": false,
	} {
		if got := composeV2Candidate(policy); got != want {
			t.Errorf("%q: %v", policy, got)
		}
	}
}

func TestComposeVersion(t *testing.T) {
	for out, want := range map[string]string{
		"Docker Compose version v2.29.7\n":                     "2.29.7",
		"Docker Compose version 2.24.6+ds1-0ubuntu1~22.04.1\n": "2.24.6+ds1-0ubuntu1~22.04.1",
		"Docker Compose version 2.37.1+ds1-0ubuntu2~24.04.1\n": "2.37.1+ds1-0ubuntu2~24.04.1",
		"Docker Compose version dev\n":                         "Docker Compose version dev",
	} {
		m := New(&script{respond: func(string) (string, error) { return out, nil }})
		if got := m.ComposeVersion(context.Background()); got != want {
			t.Errorf("%q: %q", out, got)
		}
	}
	m := New(&script{respond: func(string) (string, error) { return "", failed("unknown command") }})
	if got := m.ComposeVersion(context.Background()); got != "" {
		t.Errorf("without compose: %q", got)
	}
}

func TestReadOSRelease(t *testing.T) {
	p := filepath.Join(t.TempDir(), "os-release")
	os.WriteFile(p, []byte("PRETTY_NAME=\"Debian GNU/Linux 12 (bookworm)\"\nNAME=\"Debian GNU/Linux\"\nVERSION_ID=\"12\"\nVERSION_CODENAME=bookworm\nID=debian\n"), 0o644)
	if id, c := readOSRelease(p); id != "debian" || c != "bookworm" {
		t.Errorf("%s %s", id, c)
	}
	if id, c := readOSRelease(filepath.Join(t.TempDir(), "none")); id != "" || c != "" {
		t.Errorf("missing file: %s %s", id, c)
	}
}

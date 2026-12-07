package docker

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/run"
	"github.com/nefocp/nefo/internal/usererr"
)

// Private registries
//
// The administrator saves a user name and a password or token for a
// registry host (the panel's database keeps them, like its other secrets).
// A command that pulls images from such a host (docker pull, docker run,
// docker compose pull and up) then gets them, and only for that command:
//
//   - the panel writes a Docker client configuration with the credentials
//     of the hosts the command needs into a new folder of its own in
//     /run/nefo-docker (root only, 0700; /run is in memory), runs
//     "docker --config <folder> …", and removes the folder when the
//     command ends. Leftovers of a panel that stopped in the middle are
//     removed when it starts again. The secret is never in a command line.
//   - The file holds "auths" only, so the Docker client reads it as it is:
//     with credentials in the file, it does not look for a credential
//     helper (docker-credential-pass or -secretservice), and no helper
//     receives them. The test button's "docker login" writes into that
//     folder too, never into /root/.docker.
//   - A command whose images come from no saved host runs exactly as
//     before, without --config: a "docker login" made by hand in a
//     terminal keeps working for it. A command that does use saved
//     credentials sees only those (see the docs).
//
// Registries are reached over HTTPS, as Docker does; Docker itself allows
// plain HTTP for registries on 127.0.0.0/8 (localhost:5000 and the like).
// The panel never changes the daemon's insecure-registries setting.

const (
	// DockerHub is the registry of images named without a host, such as
	// "nginx" or "user/app".
	DockerHub = "docker.io"
	// dockerHubKey is how the Docker client names Docker Hub in its
	// configuration.
	dockerHubKey = "https://index.docker.io/v1/"
	// MaxRegistries is how many registries the panel keeps credentials for.
	MaxRegistries = 20
	// maxSecret is the longest password or token (cloud registries' tokens
	// are a few kilobytes).
	maxSecret = 8 << 10
)

// RegistryAuth is the credentials of a registry.
type RegistryAuth struct {
	Host     string // host[:port], as RegistryHost names it
	Username string
	Secret   string
}

// authConfigDir holds the short-lived client configurations; tests
// replace it.
var authConfigDir = "/run/nefo-docker"

// SetRegistries tells the manager where the saved credentials are. Until
// it is called, every command runs without them.
func (m *Manager) SetRegistries(fn func(ctx context.Context) ([]RegistryAuth, error)) {
	m.registries = fn
}

// CleanAuthConfigs removes the client configurations made before a time:
// those a panel that stopped while a command ran left behind. The panel
// calls it when it starts, with its start time.
func CleanAuthConfigs(before time.Time) {
	entries, err := os.ReadDir(authConfigDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if fi, err := e.Info(); err == nil && fi.ModTime().Before(before) {
			os.RemoveAll(filepath.Join(authConfigDir, e.Name()))
		}
	}
}

var (
	registryLabelRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	// usernameRe: what registries use as user names (Docker Hub, GitHub,
	// GitLab's deploy tokens, cloud registries' "AWS", "oauth2accesstoken",
	// "_json_key"…). No ":" (it separates the password) and no spaces.
	usernameRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@+=/-]{0,254}$`)
)

// NormalizeRegistryHost checks a registry's address as the administrator
// wrote it ("ghcr.io", "https://registry.example.com:5000/",
// "localhost:5000") and returns its host[:port], lowercased. Docker Hub is
// "docker.io".
func NormalizeRegistryHost(s string) (string, error) {
	in := strings.TrimSpace(s)
	h := strings.ToLower(in)
	plain := false
	switch {
	case strings.HasPrefix(h, "https://"):
		h = strings.TrimPrefix(h, "https://")
	case strings.HasPrefix(h, "http://"):
		h, plain = strings.TrimPrefix(h, "http://"), true
	case strings.Contains(h, "://"):
		return "", usererr.New("invalid_registry", truncate(in, 80))
	}
	h = strings.TrimSuffix(h, "/")
	// The API's path, as in Docker's own name for Docker Hub,
	// "https://index.docker.io/v1/".
	h = strings.TrimSuffix(strings.TrimSuffix(h, "/v1"), "/v2")
	if h == "" || len(h) > 255 || strings.ContainsAny(h, "/@?#[] \t") {
		return "", usererr.New("invalid_registry", truncate(in, 80))
	}
	host, port := h, ""
	if i := strings.LastIndexByte(h, ':'); i >= 0 {
		host, port = h[:i], h[i+1:]
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
			return "", usererr.New("invalid_registry", truncate(in, 80))
		}
	}
	local := host == "localhost"
	if addr, err := netip.ParseAddr(host); err == nil {
		if !addr.Is4() || addr.IsUnspecified() || addr.IsMulticast() {
			return "", usererr.New("invalid_registry", truncate(in, 80))
		}
		local = addr.IsLoopback()
	} else if !local {
		labels := strings.Split(host, ".")
		for _, l := range labels {
			if !registryLabelRe.MatchString(l) {
				return "", usererr.New("invalid_registry", truncate(in, 80))
			}
		}
		// Docker reads the first part of an image name as a registry only
		// when it has a dot or a port ("registry:5000/app"); "registry/app"
		// is Docker Hub's user "registry".
		if len(labels) < 2 && port == "" {
			return "", usererr.New("invalid_registry", truncate(in, 80))
		}
	}
	if plain && !local {
		return "", usererr.New("registry_not_https", truncate(in, 80))
	}
	if dockerHubHosts[host] && port == "" {
		return DockerHub, nil
	}
	return h, nil
}

// dockerHubHosts are the names Docker Hub goes by in image names and
// "docker login": the panel saves and matches them all as "docker.io".
var dockerHubHosts = map[string]bool{"docker.io": true, "index.docker.io": true, "registry-1.docker.io": true}

// CheckRegistryAuth checks credentials before they are saved or tested.
// An empty secret is allowed when keep is set (the saved one stays).
func CheckRegistryAuth(a RegistryAuth, keep bool) error {
	if !usernameRe.MatchString(a.Username) {
		return usererr.New("invalid_registry_user", truncate(a.Username, 60))
	}
	if a.Secret == "" && keep {
		return nil
	}
	if a.Secret == "" || len(a.Secret) > maxSecret || strings.ContainsFunc(a.Secret, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return usererr.New("invalid_registry_secret")
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// RegistryHost returns the registry an image comes from, as Docker reads
// its name: the part before the first "/" when it has a dot or a port, is
// "localhost" or has capitals; Docker Hub otherwise.
func RegistryHost(image string) string {
	name, _, _ := strings.Cut(image, "@")
	first, _, ok := strings.Cut(name, "/")
	if !ok || (!strings.ContainsAny(first, ".:") && first != "localhost" && strings.ToLower(first) == first) {
		return DockerHub
	}
	first = strings.ToLower(first)
	if dockerHubHosts[first] {
		return DockerHub
	}
	return first
}

// configKey is how the Docker client names a registry in its configuration.
func configKey(host string) string {
	if host == DockerHub {
		return dockerHubKey
	}
	return host
}

// authsFor returns the saved credentials of the registries images come
// from, sorted by host.
func (m *Manager) authsFor(ctx context.Context, images []string) ([]RegistryAuth, error) {
	if m.registries == nil || len(images) == 0 {
		return nil, nil
	}
	saved, err := m.registries(ctx)
	if err != nil {
		return nil, err
	}
	need := map[string]bool{}
	for _, img := range images {
		need[RegistryHost(img)] = true
	}
	var out []RegistryAuth
	for _, a := range saved {
		if need[a.Host] {
			out = append(out, a)
		}
	}
	slices.SortFunc(out, func(a, b RegistryAuth) int { return strings.Compare(a.Host, b.Host) })
	return out, nil
}

// clientConfig is the Docker client's config.json, with what the panel
// writes into it.
type clientConfig struct {
	Auths map[string]clientAuth `json:"auths"`
	// CLIPluginsExtraDirs keeps the plugins of the usual configuration
	// folder (root's ~/.docker/cli-plugins) when there are any: --config
	// moves where the client looks for them. The panel installs Compose
	// in a system folder, which the client always reads.
	CLIPluginsExtraDirs []string `json:"cliPluginsExtraDirs,omitempty"`
}

type clientAuth struct {
	Auth string `json:"auth,omitempty"`
}

// userPluginDir is where the Docker client finds the plugins of root's own
// configuration; tests replace it.
var userPluginDir = func() string {
	dir := os.Getenv("DOCKER_CONFIG")
	if dir == "" {
		home := os.Getenv("HOME")
		if home == "" {
			home = "/root"
		}
		dir = filepath.Join(home, ".docker")
	}
	return filepath.Join(dir, "cli-plugins")
}

// writeAuthConfig creates a folder with a config.json holding auths, and
// returns it. With login set, the entries are empty: "docker login" fills
// in the one it tests.
func writeAuthConfig(auths []RegistryAuth, login bool) (string, error) {
	if err := os.MkdirAll(authConfigDir, 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(authConfigDir, 0o700); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(authConfigDir, "cfg-")
	if err != nil {
		return "", err
	}
	cfg := clientConfig{Auths: map[string]clientAuth{}}
	for _, a := range auths {
		e := clientAuth{}
		if !login {
			e.Auth = base64.StdEncoding.EncodeToString([]byte(a.Username + ":" + a.Secret))
		}
		cfg.Auths[configKey(a.Host)] = e
	}
	if p := userPluginDir(); p != "" {
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			cfg.CLIPluginsExtraDirs = []string{p}
		}
	}
	b, err := json.Marshal(cfg)
	if err == nil {
		err = writeNew(filepath.Join(dir, "config.json"), b)
	}
	if err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// writeNew writes a file that must not exist yet, readable by root only.
func writeNew(name string, data []byte) error {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// withAuth runs fn with the docker options that give it the saved
// credentials of the registries images come from: none when there are
// none, so the command runs as it always did. w gets a line naming the
// registries.
func (m *Manager) withAuth(ctx context.Context, images []string, w io.Writer, fn func(global []string) error) error {
	auths, err := m.authsFor(ctx, images)
	if err != nil {
		return err
	}
	if len(auths) == 0 {
		return fn(nil)
	}
	dir, err := writeAuthConfig(auths, false)
	if err != nil {
		return fmt.Errorf("prepare the registry credentials: %w", err)
	}
	defer os.RemoveAll(dir)
	hosts := make([]string, len(auths))
	for i, a := range auths {
		hosts[i] = a.Host
	}
	if w != nil {
		fmt.Fprintf(w, "Using the saved credentials of %s\n", strings.Join(hosts, ", "))
	}
	return fn([]string{"--config", dir})
}

// WithRegistryAuth is withAuth for the App store's apps (internal/hosting):
// images is asked for only when credentials are saved, so a server without
// saved registries runs the command exactly as before, and nothing more.
// It also runs fn without options when no saved host matches the images.
func (m *Manager) WithRegistryAuth(ctx context.Context, images func(context.Context) ([]string, error), w io.Writer, fn func(global []string) error) error {
	if m.registries == nil {
		return fn(nil)
	}
	saved, err := m.registries(ctx)
	if err != nil {
		return err
	}
	if len(saved) == 0 {
		return fn(nil)
	}
	list, err := images(ctx)
	if err != nil {
		return err
	}
	return m.withAuth(ctx, list, w, fn)
}

// loginTimeout bounds the test of a registry's credentials.
const loginTimeout = 45 * time.Second

// TestRegistry logs in to a registry with the credentials, as "docker
// pull" would, and keeps nothing: the client writes them into a folder of
// its own that is removed at once. The password goes on standard input.
// The answer says what went wrong: wrong credentials, a registry that
// cannot be reached, or a TLS problem.
func (m *Manager) TestRegistry(ctx context.Context, a RegistryAuth) error {
	host, err := NormalizeRegistryHost(a.Host)
	if err != nil {
		return err
	}
	a.Host = host
	if err := CheckRegistryAuth(a, false); err != nil {
		return err
	}
	dir, err := writeAuthConfig([]RegistryAuth{a}, true)
	if err != nil {
		return fmt.Errorf("prepare the registry credentials: %w", err)
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()
	args := []string{"--config", dir, "login", "--username=" + a.Username, "--password-stdin"}
	if a.Host != DockerHub {
		args = append(args, a.Host)
	}
	out, err := m.run.Input(ctx, []byte(a.Secret), "docker", args...)
	if err == nil {
		return nil
	}
	var re *run.Error
	if errors.As(err, &re) {
		out = re.Output
	}
	return loginError(scrub(out, a), errors.Is(ctx.Err(), context.DeadlineExceeded))
}

// scrub removes credentials from a program's output before it is shown.
func scrub(out string, a RegistryAuth) string {
	if a.Secret != "" {
		out = strings.ReplaceAll(out, a.Secret, "****")
		out = strings.ReplaceAll(out, base64.StdEncoding.EncodeToString([]byte(a.Username+":"+a.Secret)), "****")
	}
	return out
}

// loginError tells what a failed "docker login" means from its output.
func loginError(out string, timedOut bool) error {
	low := strings.ToLower(out)
	detail := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(run.Tail(out, 2)), "Error response from daemon: "))
	detail = truncate(detail, 300)
	has := func(parts ...string) bool {
		return slices.ContainsFunc(parts, func(p string) bool { return strings.Contains(low, p) })
	}
	switch {
	case has("x509", "tls:", "certificate", "http response to https client", "does not look like a tls handshake"):
		return usererr.New("registry_tls", detail)
	case has("unauthorized", "incorrect username or password", "authentication required", "invalid username", "access denied", "denied:"):
		return usererr.New("registry_denied", detail)
	case timedOut || has("no such host", "connection refused", "i/o timeout", "network is unreachable", "no route to host",
		"deadline exceeded", "timeout", "dial tcp", "connection reset", "server misbehaving"):
		return usererr.New("registry_unreachable", detail)
	}
	return usererr.New("registry_login_failed", detail)
}

// hostAddrs lists the server's own networks, for the overlap check of a
// new Docker network; tests replace it.
var hostAddrs = func() ([]netip.Prefix, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	var out []netip.Prefix
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			if p, err := netip.ParsePrefix(n.String()); err == nil {
				out = append(out, p.Masked())
			}
		}
	}
	return out, nil
}

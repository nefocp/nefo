package docker

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNormalizeRegistryHost(t *testing.T) {
	for in, want := range map[string]string{
		"ghcr.io":                            "ghcr.io",
		" GHCR.io ":                          "ghcr.io",
		"https://registry.example.com:5000/": "registry.example.com:5000",
		"registry.gitlab.com":                "registry.gitlab.com",
		"localhost:5000":                     "localhost:5000",
		"http://localhost:5000":              "localhost:5000",
		"http://127.0.0.1:5000":              "127.0.0.1:5000",
		"127.0.0.1:5000":                     "127.0.0.1:5000",
		"10.0.0.5:5000":                      "10.0.0.5:5000",
		"registry:5000":                      "registry:5000",
		"docker.io":                          "docker.io",
		"index.docker.io":                    "docker.io",
		"https://index.docker.io":            "docker.io",
		"https://index.docker.io/v1/":        "docker.io",
		"registry-1.docker.io":               "docker.io",
		"https://registry.example.com/v2/":   "registry.example.com",
		"localhost":                          "localhost",
	} {
		got, err := NormalizeRegistryHost(in)
		if err != nil || got != want {
			t.Errorf("%q: %q, %v; want %q", in, got, err, want)
		}
	}
	for in, want := range map[string]string{
		"":                            "invalid_registry",
		"http://registry.example.com": "registry_not_https",
		"http://10.0.0.5:5000":        "registry_not_https",
		"ftp://x.example.com":         "invalid_registry",
		"ghcr.io/owner":               "invalid_registry",
		"user@ghcr.io":                "invalid_registry",
		"registry":                    "invalid_registry",
		"-x.example.com":              "invalid_registry",
		"x.example.com:0":             "invalid_registry",
		"x.example.com:65536":         "invalid_registry",
		"x.example.com:05000":         "invalid_registry",
		"[::1]:5000":                  "invalid_registry",
		"0.0.0.0:5000":                "invalid_registry",
		"exa mple.com":                "invalid_registry",
		"ghcr.io\n--password=x":       "invalid_registry",
		"ghcr.io?x=1":                 "invalid_registry",
	} {
		if got := code(func() error { _, err := NormalizeRegistryHost(in); return err }()); !strings.HasPrefix(got, want+":") {
			t.Errorf("%q: %s, want %s", in, got, want)
		}
	}
}

func TestCheckRegistryAuth(t *testing.T) {
	ok := []RegistryAuth{{Username: "me", Secret: "pw"}, {Username: "AWS", Secret: strings.Repeat("x", 3000)},
		{Username: "_json_key", Secret: `{"type": "service_account"}`}, {Username: "gitlab+deploy-token-1", Secret: "tok"}}
	for _, a := range ok {
		if err := CheckRegistryAuth(a, false); err != nil {
			t.Errorf("%q refused: %v", a.Username, err)
		}
	}
	for _, a := range []RegistryAuth{{Username: "", Secret: "x"}, {Username: "-u", Secret: "x"}, {Username: "a:b", Secret: "x"},
		{Username: "a b", Secret: "x"}, {Username: "me", Secret: ""}, {Username: "me", Secret: "a\nb"},
		{Username: "me", Secret: strings.Repeat("x", 9000)}} {
		if CheckRegistryAuth(a, false) == nil {
			t.Errorf("%+v accepted", a)
		}
	}
	if err := CheckRegistryAuth(RegistryAuth{Username: "me"}, true); err != nil {
		t.Errorf("keeping the secret: %v", err)
	}
}

func TestRegistryHost(t *testing.T) {
	for image, want := range map[string]string{
		"nginx":                           DockerHub,
		"nginx:alpine":                    DockerHub,
		"library/nginx:1":                 DockerHub,
		"user/app":                        DockerHub,
		"docker.io/user/app":              DockerHub,
		"index.docker.io/user/app":        DockerHub,
		"registry-1.docker.io/user/app":   DockerHub,
		"Docker.IO/library/nginx:1":       DockerHub,
		"docker.io:443/user/app":          "docker.io:443",
		"ghcr.io/org/app:1.2":             "ghcr.io",
		"GHCR.io/org/app":                 "ghcr.io",
		"localhost/app":                   "localhost",
		"localhost:5000/app":              "localhost:5000",
		"127.0.0.1:5000/team/app:v1":      "127.0.0.1:5000",
		"registry:5000/app":               "registry:5000",
		"Registry/app":                    "registry",
		"ghcr.io/org/app@sha256:" + hex64: "ghcr.io",
	} {
		if got := RegistryHost(image); got != want {
			t.Errorf("%s: %s, want %s", image, got, want)
		}
	}
}

const hex64 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestValidImage(t *testing.T) {
	for _, img := range []string{"nginx", "nginx:alpine", "traefik/whoami", "ghcr.io/org/app:1.2", "localhost:5000/team/app:v1",
		"127.0.0.1:5000/app", "registry.example.com:5000/a/b/c:latest", "app@sha256:" + hex64, "my_app/a__b", "a-b--c/d.e:1.0-rc_1",
		"Registry.Example.com/app"} {
		if err := ValidImage(img); err != nil {
			t.Errorf("%s refused: %v", img, err)
		}
	}
	for _, img := range []string{"", "-x", "--privileged", "nginx; rm -rf /", "Nginx", "nginx:", "nginx:-x", "a//b",
		"ghcr.io/Org/app", "app@sha256:short", "localhost:5000/", "nginx\n", strings.Repeat("a", 256)} {
		if ValidImage(img) == nil {
			t.Errorf("%q accepted", img)
		}
	}
}

// registryEnv points the credentials' folder and the plugin folder at
// temporary ones.
func registryEnv(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "nefo-docker")
	oldDir, oldPlugins := authConfigDir, userPluginDir
	authConfigDir = dir
	userPluginDir = func() string { return "" }
	t.Cleanup(func() { authConfigDir, userPluginDir = oldDir, oldPlugins })
	return dir
}

// configOf reads the client configuration a command was given with
// --config, while the command runs.
func configOf(t *testing.T, cmd string) (string, *clientConfig) {
	t.Helper()
	_, rest, ok := strings.Cut(cmd, " --config ")
	if !ok {
		return "", nil
	}
	dir, _, _ := strings.Cut(rest, " ")
	b, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Errorf("%s: %v", cmd, err)
		return dir, nil
	}
	fi, _ := os.Stat(filepath.Join(dir, "config.json"))
	if fi != nil && fi.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("config.json is %v", fi.Mode())
	}
	var c clientConfig
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	return dir, &c
}

func savedRegistries(list ...RegistryAuth) func(context.Context) ([]RegistryAuth, error) {
	return func(context.Context) ([]RegistryAuth, error) { return list, nil }
}

func TestPullRunComposeUseCredentials(t *testing.T) {
	base := registryEnv(t)
	const secret = "s3cr3t-T0KEN-value"
	var configs []*clientConfig
	var dirs []string
	s := &script{}
	s.respond = func(cmd string) (string, error) {
		if dir, c := configOf(t, cmd); c != nil {
			configs, dirs = append(configs, c), append(dirs, dir)
		}
		if strings.Contains(cmd, " config --format json") {
			return `{"services":{"web":{"image":"127.0.0.1:5000/team/web:1"},"db":{"image":"postgres:17"},"w2":{"image":"127.0.0.1:5000/team/web:1"}}}`, nil
		}
		return "", nil
	}
	m := newCompose(t, s)
	m.SetRegistries(savedRegistries(
		RegistryAuth{Host: "127.0.0.1:5000", Username: "alice", Secret: secret},
		RegistryAuth{Host: "ghcr.io", Username: "bob", Secret: "other"},
	))
	ctx := context.Background()
	lg := &testLog{}

	// An image of a registry with credentials: --config, with those only.
	if err := m.Pull(ctx, "127.0.0.1:5000/team/web:1", lg); err != nil {
		t.Fatal(err)
	}
	if len(s.calls) != 1 || !strings.HasPrefix(s.calls[0], "docker --config "+base+string(filepath.Separator)+"cfg-") ||
		!strings.HasSuffix(s.calls[0], " pull 127.0.0.1:5000/team/web:1") {
		t.Fatalf("pull ran %q", s.calls)
	}
	want := base64.StdEncoding.EncodeToString([]byte("alice:" + secret))
	if len(configs) != 1 || len(configs[0].Auths) != 1 || configs[0].Auths["127.0.0.1:5000"].Auth != want {
		t.Fatalf("config: %+v", configs)
	}
	if !strings.Contains(lg.String(), "Using the saved credentials of 127.0.0.1:5000") {
		t.Errorf("log: %s", lg.String())
	}

	// Docker Hub and others without credentials: exactly as before.
	s.calls, configs = nil, nil
	if err := m.Pull(ctx, "nginx:alpine", lg); err != nil {
		t.Fatal(err)
	}
	if strings.Join(s.calls, "|") != "docker pull nginx:alpine" || len(configs) != 0 {
		t.Errorf("pull of a public image ran %q", s.calls)
	}

	// Run: the global option before "run".
	s.calls = nil
	err := m.Run(ctx, RunRequest{Image: "ghcr.io/org/app:2", Name: "app", HostPort: 8081, ContainerPort: 80}, lg)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.calls) != 1 || !strings.HasPrefix(s.calls[0], "docker --config ") ||
		!strings.HasSuffix(s.calls[0], " run -d --name app --restart unless-stopped -p 127.0.0.1:8081:80 ghcr.io/org/app:2") {
		t.Errorf("run ran %q", s.calls)
	}
	if c := configs[len(configs)-1]; len(c.Auths) != 1 || c.Auths["ghcr.io"].Auth == "" {
		t.Errorf("run config: %+v", c)
	}

	// Compose: up and pull get the credentials of the project's images
	// (127.0.0.1:5000, once), the config check none.
	if err := m.SaveProject("demo", "services: {}"); err != nil {
		t.Fatal(err)
	}
	noLinks(t, nil)
	s.calls, configs = nil, nil
	if err := m.ProjectAction(ctx, "demo", "update", lg); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range s.calls {
		pre, rest, _ := strings.Cut(c, " compose ")
		got = append(got, pre+" … "+rest[strings.Index(rest, " -p panel-demo ")+len(" -p panel-demo "):])
	}
	wantCalls := []string{"docker … config --format json", "docker --config … pull", "docker … config --format json", "docker --config … up --detach --remove-orphans"}
	for i, g := range got {
		if strings.HasPrefix(g, "docker --config ") {
			got[i] = "docker --config … " + g[strings.Index(g, " … ")+len(" … "):]
		}
	}
	if strings.Join(got, "; ") != strings.Join(wantCalls, "; ") {
		t.Errorf("update ran %q", got)
	}
	for _, c := range configs {
		if len(c.Auths) != 1 || c.Auths["127.0.0.1:5000"].Auth != want {
			t.Errorf("compose config: %+v", c)
		}
	}

	// No secret in any command line, and nothing left behind.
	for _, c := range s.calls {
		if strings.Contains(c, secret) || strings.Contains(c, want) {
			t.Errorf("secret in %q", c)
		}
	}
	if left, _ := os.ReadDir(base); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	for _, d := range dirs {
		if _, err := os.Stat(d); !os.IsNotExist(err) {
			t.Errorf("%s still there", d)
		}
	}
}

func TestDockerHubCredentialsAndPlugins(t *testing.T) {
	registryEnv(t)
	plugins := t.TempDir()
	userPluginDir = func() string { return plugins }
	var cfg *clientConfig
	s := &script{respond: func(cmd string) (string, error) {
		_, cfg = configOf(t, cmd)
		return "", nil
	}}
	m := New(s)
	m.SetRegistries(savedRegistries(RegistryAuth{Host: DockerHub, Username: "me", Secret: "dckr_pat_x"}))
	if err := m.Pull(context.Background(), "me/private:1", &testLog{}); err != nil {
		t.Fatal(err)
	}
	if cfg == nil || cfg.Auths[dockerHubKey].Auth == "" || len(cfg.Auths) != 1 {
		t.Fatalf("Docker Hub's key: %+v", cfg)
	}
	if len(cfg.CLIPluginsExtraDirs) != 1 || cfg.CLIPluginsExtraDirs[0] != plugins {
		t.Errorf("plugins: %v", cfg.CLIPluginsExtraDirs)
	}
	// A failure while listing the credentials stops the command.
	m.SetRegistries(func(context.Context) ([]RegistryAuth, error) { return nil, os.ErrPermission })
	s.calls = nil
	if m.Pull(context.Background(), "nginx", &testLog{}) == nil || len(s.calls) != 0 {
		t.Error("ran without knowing the credentials")
	}
	// Without a source of credentials (as before this version), nothing.
	m.SetRegistries(nil)
	if err := m.Pull(context.Background(), "nginx", &testLog{}); err != nil || strings.Join(s.calls, "|") != "docker pull nginx" {
		t.Errorf("%v %q", err, s.calls)
	}
}

func TestTestRegistry(t *testing.T) {
	base := registryEnv(t)
	const secret = "pa55-w0rd-xyz"
	var stdin []byte
	var cfg *clientConfig
	answer := ""
	in := &inputScript{script: script{}}
	in.respond = func(cmd string) (string, error) {
		_, cfg = configOf(t, cmd)
		if answer == "" {
			return "Login Succeeded", nil
		}
		return answer, failed(answer)
	}
	in.stdin = func(b []byte) { stdin = b }
	m := New(in)
	ctx := context.Background()
	if err := m.TestRegistry(ctx, RegistryAuth{Host: "https://Reg.Example.com:5000/", Username: "me", Secret: secret}); err != nil {
		t.Fatal(err)
	}
	cmd := in.calls[0]
	if !strings.HasPrefix(cmd, "docker --config "+base) || !strings.HasSuffix(cmd, " login --username=me --password-stdin reg.example.com:5000") {
		t.Errorf("login ran %q", cmd)
	}
	if string(stdin) != secret || strings.Contains(cmd, secret) {
		t.Errorf("stdin %q, argv %q", stdin, cmd)
	}
	// The entry is empty (docker login fills it in): with an entry, the
	// client does not look for a credential helper.
	if cfg == nil || len(cfg.Auths) != 1 {
		t.Fatalf("config: %+v", cfg)
	}
	if e, ok := cfg.Auths["reg.example.com:5000"]; !ok || e.Auth != "" {
		t.Errorf("config: %+v", cfg)
	}
	// Docker Hub: no server argument.
	in.calls = nil
	m.TestRegistry(ctx, RegistryAuth{Host: "docker.io", Username: "me", Secret: secret})
	if !strings.HasSuffix(in.calls[0], " login --username=me --password-stdin") {
		t.Errorf("Docker Hub login ran %q", in.calls[0])
	}
	for out, want := range map[string]string{
		"Error response from daemon: Get \"https://reg.example.com:5000/v2/\": unauthorized: incorrect username or password":                                     "registry_denied",
		"Error response from daemon: login attempt to http://127.0.0.1:5000/v2/ failed with status: 401 Unauthorized":                                            "registry_denied",
		"Error response from daemon: Get \"https://reg.example.com:5000/v2/\": dial tcp: lookup reg.example.com on 127.0.0.53:53: no such host":                  "registry_unreachable",
		"Error response from daemon: Get \"https://reg.example.com:5000/v2/\": dial tcp 10.0.0.1:5000: connect: connection refused":                              "registry_unreachable",
		"Error response from daemon: Get \"https://reg.example.com:5000/v2/\": tls: failed to verify certificate: x509: certificate signed by unknown authority": "registry_tls",
		"Error response from daemon: Get \"https://reg.example.com:5000/v2/\": http: server gave HTTP response to HTTPS client":                                  "registry_tls",
		"Error response from daemon: something else " + secret:                                                                                                   "registry_login_failed",
	} {
		answer = out
		err := m.TestRegistry(ctx, RegistryAuth{Host: "reg.example.com:5000", Username: "me", Secret: secret})
		got := code(err)
		if !strings.HasPrefix(got, want+":") {
			t.Errorf("%q: %s, want %s", out, got, want)
		}
		if strings.Contains(got, secret) || strings.Contains(got, "Error response from daemon") {
			t.Errorf("detail %q", got)
		}
	}
	if left, _ := os.ReadDir(base); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	// Bad input never reaches docker.
	in.calls = nil
	for _, a := range []RegistryAuth{{Host: "http://reg.example.com", Username: "me", Secret: "x"},
		{Host: "reg.example.com", Username: "--password=x", Secret: "x"}, {Host: "reg.example.com", Username: "me"}} {
		if m.TestRegistry(ctx, a) == nil {
			t.Errorf("%+v accepted", a)
		}
	}
	if len(in.calls) != 0 {
		t.Errorf("ran %q", in.calls)
	}
}

// inputScript is a script that also records standard input.
type inputScript struct {
	script
	stdin func([]byte)
}

func (s *inputScript) Input(_ context.Context, b []byte, name string, args ...string) (string, error) {
	if s.stdin != nil {
		s.stdin(b)
	}
	return s.do(name, args)
}

func TestCleanAuthConfigs(t *testing.T) {
	base := registryEnv(t)
	os.MkdirAll(filepath.Join(base, "cfg-old"), 0o700)
	os.WriteFile(filepath.Join(base, "cfg-old", "config.json"), []byte("{}"), 0o600)
	past := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(base, "cfg-old"), past, past)
	os.MkdirAll(filepath.Join(base, "cfg-new"), 0o700)
	CleanAuthConfigs(time.Now().Add(-time.Minute))
	if _, err := os.Stat(filepath.Join(base, "cfg-old")); !os.IsNotExist(err) {
		t.Error("an old configuration stayed")
	}
	if _, err := os.Stat(filepath.Join(base, "cfg-new")); err != nil {
		t.Error("a configuration of a running command was removed")
	}
}

// The App store's path (hosting): the images are asked for only when
// credentials are saved; --config only when one of their hosts matches,
// Docker Hub under any of its names; no secret in the command line, and
// the folder is gone afterwards.
func TestWithRegistryAuth(t *testing.T) {
	base := registryEnv(t)
	const secret = "hub-T0KEN-9x"
	m := New(&script{})
	ctx := context.Background()
	asked := 0
	imagesOf := func(list ...string) func(context.Context) ([]string, error) {
		return func(context.Context) ([]string, error) { asked++; return list, nil }
	}
	var got [][]string
	cmd := func(global []string) error {
		got = append(got, global)
		if len(global) == 2 {
			b, err := os.ReadFile(filepath.Join(global[1], "config.json"))
			if err != nil {
				t.Fatalf("no config.json while the command runs: %v", err)
			}
			if strings.Contains(string(b), secret) {
				t.Error("the secret in clear in config.json")
			}
		}
		return nil
	}

	// No source of credentials, then none saved: images not even asked.
	for _, src := range []func(context.Context) ([]RegistryAuth, error){nil, savedRegistries()} {
		m.SetRegistries(src)
		got, asked = nil, 0
		if err := m.WithRegistryAuth(ctx, imagesOf("ghost:5"), nil, cmd); err != nil || len(got) != 1 || got[0] != nil || asked != 0 {
			t.Fatalf("without saved registries: %v %q asked %d", err, got, asked)
		}
	}
	// Saved, but for another host: as before.
	m.SetRegistries(savedRegistries(RegistryAuth{Host: "127.0.0.1:5000", Username: "alice", Secret: "x-secret"}))
	got, asked = nil, 0
	if err := m.WithRegistryAuth(ctx, imagesOf("ghost:5", "mysql:8.4"), nil, cmd); err != nil || len(got) != 1 || got[0] != nil || asked != 1 {
		t.Fatalf("no matching host: %v %q asked %d", err, got, asked)
	}
	// Docker Hub saved: every way of naming a Docker Hub image matches.
	m.SetRegistries(savedRegistries(RegistryAuth{Host: DockerHub, Username: "me", Secret: secret}))
	for _, img := range []string{"ghost:5", "library/ghost:5", "docker.io/library/ghost:5", "index.docker.io/library/ghost:5", "registry-1.docker.io/library/ghost:5", "ghost@sha256:" + hex64} {
		got = nil
		lg := &testLog{}
		if err := m.WithRegistryAuth(ctx, imagesOf(img, "ghcr.io/org/x:1"), lg, cmd); err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || len(got[0]) != 2 || got[0][0] != "--config" || !strings.HasPrefix(got[0][1], base) {
			t.Fatalf("%s: options %q", img, got)
		}
		if strings.Contains(strings.Join(got[0], " "), secret) {
			t.Errorf("%s: the secret in the options", img)
		}
		if !strings.Contains(lg.String(), "Using the saved credentials of docker.io") {
			t.Errorf("%s: log %q", img, lg.String())
		}
		if _, err := os.Stat(got[0][1]); !os.IsNotExist(err) {
			t.Errorf("%s: %s still there", img, got[0][1])
		}
	}
	// Images that cannot be listed, or credentials that cannot be read:
	// nothing runs.
	got = nil
	if m.WithRegistryAuth(ctx, func(context.Context) ([]string, error) { return nil, os.ErrInvalid }, nil, cmd) == nil || len(got) != 0 {
		t.Error("ran without knowing the images")
	}
	m.SetRegistries(func(context.Context) ([]RegistryAuth, error) { return nil, os.ErrPermission })
	if m.WithRegistryAuth(ctx, imagesOf("ghost:5"), nil, cmd) == nil || len(got) != 0 {
		t.Error("ran without knowing the credentials")
	}
	if left, _ := os.ReadDir(base); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

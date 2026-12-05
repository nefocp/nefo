package hosting

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/appstore"
	"github.com/nefocp/nefo/internal/store"
)

// recRunner records the commands it is given and answers "docker compose
// … config" with config.
type recRunner struct {
	mu     sync.Mutex
	config string
	cmds   []string
}

func (r *recRunner) Output(_ context.Context, name string, args ...string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cmds = append(r.cmds, name+" "+strings.Join(args, " "))
	if name == "docker" && slices.Contains(args, "config") {
		return r.config, nil
	}
	return "", nil
}

func (r *recRunner) Input(ctx context.Context, _ []byte, name string, args ...string) (string, error) {
	return r.Output(ctx, name, args...)
}

func (r *recRunner) Stream(ctx context.Context, _ io.Writer, name string, args ...string) error {
	_, err := r.Output(ctx, name, args...)
	return err
}

func (r *recRunner) Pipe(ctx context.Context, _ io.Reader, _ io.Writer, name string, args ...string) error {
	_, err := r.Output(ctx, name, args...)
	return err
}

// ran reports whether a docker compose command with this subcommand ran.
func (r *recRunner) ran(sub string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.ContainsFunc(r.cmds, func(c string) bool { return strings.Contains(c, " "+sub+" ") || strings.HasSuffix(c, " "+sub) })
}

const (
	goodConfig = `{"services":{"app":{"image":"example/app:1"}}}`
	badConfig  = `{"services":{"app":{"image":"example/app:1","privileged":true}}}`
)

// useAppsDir points the instances' folder at a temporary one.
func useAppsDir(t *testing.T) string {
	t.Helper()
	old := AppsDir
	AppsDir = filepath.Join(t.TempDir(), "panel-apps")
	t.Cleanup(func() { AppsDir = old })
	return AppsDir
}

// layoutApp is a recipe with a volume, a file written once in it and a
// secret mounted as a file.
func layoutApp() *appstore.App {
	owner := fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
	return &appstore.App{ID: "layouttest", Name: "Layout test", Kind: appstore.KindDocker, Version: "1", Docker: &appstore.Recipe{
		Services: map[string]*appstore.Service{"app": {Image: "example/app:1", MemoryMB: 64,
			SecretFiles: map[string]string{"/run/secrets/db_password": "db_password"},
			Volumes:     []appstore.Volume{{Source: "db", Target: "/var/lib/db", Owner: owner, Mode: "0750"}},
			Files:       []appstore.File{{Volume: "db", Path: "conf/app.ini", Mode: "0640", Owner: owner, Text: "written once"}},
		}},
		Secrets: map[string]*appstore.SecretSpec{"db_password": {Gen: "random", Length: 20}},
	}}
}

func layoutEnv(name string) *appstore.Env {
	return &appstore.Env{Name: name, ProjectDir: filepath.ToSlash(filepath.Join(AppsDir, name)),
		Secrets: map[string]string{"db_password": "Secret123abc"}}
}

// ensureLayout works inside the instance's folder and never follows a
// symbolic link at a path it manages: data/, secrets/, a volume folder or
// a secret file that is a link is refused, a link where a file written
// once goes is left alone, and the folders the links point to stay as
// they were.
func TestEnsureLayoutRefusesLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links")
	}
	useAppsDir(t)
	app := layoutApp()

	// A clean instance.
	env := layoutEnv("clean_test")
	if err := ensureLayout(app, env); err != nil {
		t.Fatal(err)
	}
	dir := filepath.FromSlash(env.ProjectDir)
	if b, err := os.ReadFile(filepath.Join(dir, "secrets", "db_password")); err != nil || string(b) != "Secret123abc" {
		t.Fatalf("secret file %q %v", b, err)
	}
	if fi, err := os.Stat(filepath.Join(dir, "data", "db")); err != nil || fi.Mode().Perm() != 0o750 {
		t.Fatalf("volume folder %v %v", fi, err)
	}
	ini := filepath.Join(dir, "data", "db", "conf", "app.ini")
	os.WriteFile(ini, []byte("changed by the app"), 0o640)
	if err := ensureLayout(app, env); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(ini); string(b) != "changed by the app" {
		t.Fatalf("a file written once was written again: %q", b)
	}

	for _, tc := range []struct {
		name    string
		link    string // in the instance's folder
		target  string // "dir" or "file"
		refused bool
	}{
		{"data", "data", "dir", true},
		{"secrets", "secrets", "dir", true},
		{"volume", "data/db", "dir", true},
		{"secret file", "secrets/db_password", "file", true},
		{"file written once", "data/db/conf/app.ini", "file", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := strings.ReplaceAll(tc.name, " ", "_") + "_test"
			env := layoutEnv(name)
			dir := filepath.FromSlash(env.ProjectDir)
			if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(tc.link)), 0o700); err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(tc.link, "data/db/") {
				os.MkdirAll(filepath.Join(dir, "data", "db", "conf"), 0o750)
			}
			outside := filepath.Join(t.TempDir(), "host-folder")
			if tc.target == "dir" {
				os.Mkdir(outside, 0o755)
				os.WriteFile(filepath.Join(outside, "keep"), []byte("host"), 0o644)
			} else {
				os.WriteFile(outside, []byte("host file"), 0o644)
			}
			if err := os.Symlink(outside, filepath.Join(dir, tc.link)); err != nil {
				t.Fatal(err)
			}
			err := ensureLayout(app, env)
			if tc.refused && (err == nil || !strings.Contains(err.Error(), "not a real folder") && !strings.Contains(err.Error(), "not a regular file")) {
				t.Fatalf("a link at %s was used: %v", tc.link, err)
			}
			if !tc.refused && err != nil {
				t.Fatal(err)
			}
			fi, err := os.Lstat(outside)
			if err != nil {
				t.Fatal(err)
			}
			if tc.target == "dir" {
				if fi.Mode().Perm() != 0o755 {
					t.Errorf("the folder the link points to was changed to %v", fi.Mode())
				}
				entries, _ := os.ReadDir(outside)
				if len(entries) != 1 {
					t.Errorf("files were written in the folder the link points to: %v", entries)
				}
			} else if b, _ := os.ReadFile(outside); string(b) != "host file" || fi.Mode().Perm() != 0o644 {
				t.Errorf("the file the link points to was changed: %q %v", b, fi.Mode())
			}
		})
	}

	// The instance's folder itself.
	env = layoutEnv("top_test")
	outside := t.TempDir()
	os.Symlink(outside, filepath.FromSlash(env.ProjectDir))
	if err := ensureLayout(app, env); err == nil {
		t.Fatal("an instance folder that is a link was used")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("written through the link: %v", entries)
	}
}

// writeCompose never leaves a compose.json that fails the checks: not the
// new one, and not the previous one put back.
func TestWriteComposeRemovesUncheckedFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("instance folders are Linux paths")
	}
	useAppsDir(t)
	m := newTestManager(t)
	r := &recRunner{config: badConfig}
	m.run = r
	app := layoutApp()
	env := layoutEnv("compose_test")
	dir := filepath.FromSlash(env.ProjectDir)
	os.MkdirAll(dir, 0o700)
	file := composeFile(dir)
	os.WriteFile(file, []byte(`{"services":{"app":{"image":"example/app:1","privileged":true}}}`), 0o600)
	ctx := context.Background()

	if err := m.writeCompose(ctx, app, env); err == nil || !strings.Contains(err.Error(), "privileged") {
		t.Fatalf("err %v", err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("compose.json is still there after failing the check: %v", err)
	}

	// Rendering fails (a secret is missing): a file that fails the check
	// is removed, one that passes stays.
	broken := layoutApp()
	broken.Docker.Services["app"].Env = map[string]string{"PASSWORD": "${secret.missing}"}
	os.WriteFile(file, []byte("{}"), 0o600)
	if err := m.writeCompose(ctx, broken, env); err == nil {
		t.Fatal("rendered without the secret")
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("an unchecked compose.json stayed: %v", err)
	}
	r.config = goodConfig
	os.WriteFile(file, []byte("{}"), 0o600)
	if err := m.writeCompose(ctx, broken, env); err == nil {
		t.Fatal("rendered without the secret")
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("a compose.json that passes the check was removed: %v", err)
	}
	if err := m.writeCompose(ctx, app, env); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(file); !strings.Contains(string(b), "example/app:1") {
		t.Fatalf("compose.json %s", b)
	}
}

// Every way of starting an instance checks compose.json first: a file that
// fails the checks starts nothing.
func TestAppStartChecksCompose(t *testing.T) {
	useAppsDir(t)
	m := newTestManager(t)
	ctx := context.Background()
	inst := &store.App{Name: "gotify", AppID: "gotify", Kind: appstore.KindDocker, Version: "1", Port: 40100,
		ExtraPorts: map[int]int{}, Inputs: map[string]string{}}
	if err := m.store.CreateApp(ctx, inst); err != nil {
		t.Fatal(err)
	}
	for _, start := range []struct {
		name string
		run  func(ctx context.Context) error
		cmd  string
	}{
		{"start", func(ctx context.Context) error { return m.AppInstanceAction(ctx, "gotify", "start") }, "up"},
		{"restart", func(ctx context.Context) error { return m.AppInstanceAction(ctx, "gotify", "restart") }, "restart"},
		{"AppStart", func(ctx context.Context) error { return m.AppStart(ctx, "gotify", nopLogger{}) }, "up"},
	} {
		r := &recRunner{config: badConfig}
		m.run = r
		short, cancel := context.WithTimeout(ctx, 2*time.Second) // AppStart waits for the app to answer
		err := start.run(short)
		cancel()
		if err == nil || !strings.Contains(err.Error(), "privileged") {
			t.Errorf("%s: %v", start.name, err)
		}
		if r.ran(start.cmd) || !r.ran("config") {
			t.Errorf("%s ran %q", start.name, r.cmds)
		}
		r = &recRunner{config: goodConfig}
		m.run = r
		short, cancel = context.WithTimeout(ctx, 2*time.Second)
		start.run(short)
		cancel()
		if !r.ran("config") || !r.ran(start.cmd) {
			t.Errorf("%s with a good compose.json ran %q", start.name, r.cmds)
		}
	}
}

// The secrets of an app backup go into compose.json, files and secret
// files: one that the panel would never generate is refused.
func TestAppRestoredRefusesOddSecrets(t *testing.T) {
	useAppsDir(t)
	m := newTestManager(t)
	m.run = &recRunner{config: goodConfig}
	ctx := context.Background()
	inst := &store.App{Name: "gotify", AppID: "gotify", Kind: appstore.KindDocker, Version: "1", Port: 40100,
		ExtraPorts: map[int]int{}, Inputs: map[string]string{}}
	if err := m.store.CreateApp(ctx, inst); err != nil {
		t.Fatal(err)
	}
	if err := m.store.SetAppSecrets(ctx, inst.ID, map[string]string{"admin_password": "Original123"}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"two words", "x\ny: 1", "${secret.other}", `a"b`, strings.Repeat("a", 300)} {
		err := m.AppRestored(ctx, "gotify", map[string]string{"admin_password": bad}, nopLogger{})
		if err == nil || !strings.Contains(err.Error(), "refused") {
			t.Errorf("%q: %v", bad, err)
		}
		if s, _ := m.store.AppSecrets(ctx, inst.ID); s["admin_password"] != "Original123" {
			t.Fatalf("%q was stored", bad)
		}
	}
}

// A legacy app's data folder belongs to the website's user: a link there
// is not moved or chowned.
func TestConvertLegacyRefusesLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links")
	}
	useAppsDir(t)
	m := newTestManager(t)
	m.paths.WWW = t.TempDir()
	r := &recRunner{config: goodConfig}
	m.run = r
	ctx := context.Background()
	app, ok := appstore.Lookup("uptime-kuma")
	if !ok || app.Docker.Legacy == nil {
		t.Skip("no legacy app in the catalog")
	}
	site := &store.Site{Domain: "kuma.test", SysUser: "kuma_test", ProxyPort: 40200, App: "docker:uptime-kuma"}
	if err := m.store.CreateSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "etc")
	os.Mkdir(outside, 0o755)
	os.WriteFile(filepath.Join(outside, "passwd"), []byte("root"), 0o644)
	os.MkdirAll(filepath.Join(m.paths.WWW, site.Domain), 0o755)
	if err := os.Symlink(outside, filepath.Join(m.paths.WWW, site.Domain, "data")); err != nil {
		t.Fatal(err)
	}
	err := m.convertLegacy(ctx, app, site, nopLogger{})
	if err == nil || !strings.Contains(err.Error(), "not a real folder") {
		t.Fatalf("err %v", err)
	}
	if r.ran("rm") || len(r.cmds) != 0 {
		t.Fatalf("ran %q", r.cmds)
	}
	if apps, _ := m.store.ListApps(ctx); len(apps) != 0 {
		t.Fatalf("an instance was created: %+v", apps)
	}
	if b, err := os.ReadFile(filepath.Join(outside, "passwd")); err != nil || string(b) != "root" {
		t.Fatal("the linked folder changed")
	}
}

// What an instance mounts from its folder must not go through a link: an
// archive restored by an older panel may have left one, and Docker (root)
// would mount what it points to. Checked before every start.
func TestAppStartRefusesMountLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links")
	}
	apps := useAppsDir(t)
	m := newTestManager(t)
	ctx := context.Background()
	inst := &store.App{Name: "gotify", AppID: "gotify", Kind: appstore.KindDocker, Version: "1", Port: 40100,
		ExtraPorts: map[int]int{}, Inputs: map[string]string{}}
	if err := m.store.CreateApp(ctx, inst); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(apps, "gotify")
	outside := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "data"), 0o700)
	os.MkdirAll(filepath.Join(dir, "secrets"), 0o700)
	config := func(source, secret string) string {
		return fmt.Sprintf(`{"services":{"app":{"image":"example/app:1","volumes":[{"type":"bind","source":%q,"target":"/app/data"}]}},`+
			`"secrets":{"pw":{"name":"pw","file":%q}}}`, source, secret)
	}
	vol, secret := filepath.Join(dir, "data", "data"), filepath.Join(dir, "secrets", "pw")
	for _, c := range []struct {
		name string
		make func()
	}{
		{"volume", func() { os.Symlink(outside, vol); os.WriteFile(secret, []byte("x"), 0o444) }},
		{"data", func() {
			os.RemoveAll(filepath.Join(dir, "data"))
			os.Symlink(outside, filepath.Join(dir, "data"))
			os.WriteFile(secret, []byte("x"), 0o444)
		}},
		{"secret", func() {
			os.Mkdir(vol, 0o700)
			os.WriteFile(filepath.Join(outside, "pw"), []byte("x"), 0o444)
			os.Symlink(filepath.Join(outside, "pw"), secret)
		}},
	} {
		os.RemoveAll(filepath.Join(dir, "data"))
		os.RemoveAll(filepath.Join(dir, "secrets"))
		os.Mkdir(filepath.Join(dir, "data"), 0o700)
		os.Mkdir(filepath.Join(dir, "secrets"), 0o700)
		c.make()
		r := &recRunner{config: config(vol, secret)}
		m.run = r
		err := m.AppInstanceAction(ctx, "gotify", "start")
		if err == nil || !strings.Contains(err.Error(), "symbolic link") || r.ran("up") {
			t.Errorf("%s: %v, ran %q", c.name, err, r.cmds)
		}
	}
	os.RemoveAll(filepath.Join(dir, "data"))
	os.RemoveAll(filepath.Join(dir, "secrets"))
	os.MkdirAll(vol, 0o700)
	os.Mkdir(filepath.Join(dir, "secrets"), 0o700)
	os.WriteFile(secret, []byte("x"), 0o444)
	r := &recRunner{config: config(vol, secret)}
	m.run = r
	if err := m.AppInstanceAction(ctx, "gotify", "start"); err != nil || !r.ran("up") {
		t.Errorf("real folders: %v, ran %q", err, r.cmds)
	}
	// A source outside the instance's folder is for the Compose checks.
	r = &recRunner{config: config(filepath.Join(outside, "x"), secret)}
	m.run = r
	if err := m.AppInstanceAction(ctx, "gotify", "start"); err != nil || !r.ran("up") {
		t.Errorf("outside: %v, ran %q", err, r.cmds)
	}
}

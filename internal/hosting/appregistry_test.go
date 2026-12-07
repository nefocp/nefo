package hosting

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/appstore"
	"github.com/nefocp/nefo/internal/docker"
	"github.com/nefocp/nefo/internal/store"
)

// fakeRegistryAuth stands for docker.Manager.WithRegistryAuth with
// credentials saved for 127.0.0.1:5000: the options go to commands whose
// images include one of that host. asked records the image lists.
func fakeRegistryAuth(asked *[][]string) RegistryAuth {
	return func(ctx context.Context, images func(context.Context) ([]string, error), _ io.Writer, fn func([]string) error) error {
		list, err := images(ctx)
		if err != nil {
			return err
		}
		*asked = append(*asked, list)
		for _, img := range list {
			if docker.RegistryHost(img) == "127.0.0.1:5000" {
				return fn([]string{"--config", "/run/nefo-docker/cfg-test"})
			}
		}
		return fn(nil)
	}
}

func appTestInstance(t *testing.T, m *Manager) *store.App {
	t.Helper()
	inst := &store.App{Name: "gotify", AppID: "gotify", Kind: appstore.KindDocker, Version: "1", Port: 40100,
		ExtraPorts: map[int]int{}, Inputs: map[string]string{}}
	if err := m.store.CreateApp(context.Background(), inst); err != nil {
		t.Fatal(err)
	}
	return inst
}

// isPullOrUp reports whether a command may pull images: compose pull or
// up, or a legacy app's docker run.
func isPullOrUp(c string) bool {
	return strings.Contains(c, " compose ") && (strings.Contains(c, " pull ") || strings.Contains(c, " up ")) ||
		strings.Contains(c, " run -d --name ")
}

// splitReads separates the readings of an instance's configuration from
// the other commands.
func splitReads(cmds []string) (rest []string, reads int) {
	for _, c := range cmds {
		if strings.HasSuffix(c, " config --format json") {
			reads++
		} else {
			rest = append(rest, c)
		}
	}
	return rest, reads
}

// The App store's pulls and starts go through the saved registries'
// credentials: compose pull and every compose up of an instance, and a
// legacy app's docker run, get the options before the subcommand when one
// of their images matches, and the very same commands as before
// otherwise.
func TestAppPullsUseRegistryAuth(t *testing.T) {
	useAppsDir(t)
	m := newTestManager(t)
	ctx := context.Background()
	inst := appTestInstance(t, m)
	app := layoutApp()
	const private = `{"services":{"app":{"image":"127.0.0.1:5000/team/app:1"},"db":{"image":"postgres:17"}}}`

	// runAll starts the instance the ways the App store does and returns
	// the commands that ran.
	runAll := func(config string) []string {
		r := &recRunner{config: config}
		m.run = r
		if err := m.AppInstanceAction(ctx, "gotify", "start"); err != nil {
			t.Fatal(err)
		}
		short, cancel := context.WithTimeout(ctx, time.Second) // the start waits for the app to answer
		m.startInstance(short, app, inst, nil, false, nopLogger{})
		cancel()
		if err := m.runLegacy(ctx, &store.Site{Domain: "legacy.test", SysUser: "legacy", ProxyPort: 8090}, legacyApps["ghost"]); err != nil {
			t.Fatal(err)
		}
		return r.cmds
	}

	// Without a source of credentials (as before this version): the
	// reference.
	m.SetRegistryAuth(nil)
	before := runAll(goodConfig)
	n := 0
	for _, c := range before {
		if strings.Contains(c, "--config") {
			t.Fatalf("--config without credentials: %q", c)
		}
		if isPullOrUp(c) {
			n++
		}
	}
	if n != 4 { // start's up, the install's pull and up, the legacy run
		t.Fatalf("pull, up and run commands: %q", before)
	}

	// Saved, but no image matches: the same commands, plus one reading of
	// the instance's configuration (its images) before each of the three
	// compose pulls and ups.
	var asked [][]string
	m.SetRegistryAuth(fakeRegistryAuth(&asked))
	got := runAll(goodConfig)
	gotRest, gotReads := splitReads(got)
	beforeRest, beforeReads := splitReads(before)
	if strings.Join(gotRest, "\n") != strings.Join(beforeRest, "\n") || gotReads != beforeReads+3 {
		t.Errorf("no match ran %q, want %q and three more reads", got, before)
	}
	if len(asked) != 4 || strings.Join(asked[0], ",") != "example/app:1" || strings.Join(asked[3], ",") != "ghost:6-alpine" {
		t.Errorf("images asked: %q", asked)
	}

	// An image of the saved host: --config before the subcommand on every
	// pull, up and run, and nowhere else.
	asked = nil
	got = runAll(private)
	n = 0
	for _, c := range got {
		has := strings.HasPrefix(c, "docker --config /run/nefo-docker/cfg-test ")
		if strings.Contains(c, " run -d --name ") {
			// ghost:6-alpine is Docker Hub's: no credentials for it.
			if has {
				t.Errorf("legacy run with the credentials of another host: %q", c)
			}
			continue
		}
		if isPullOrUp(c) != has {
			t.Errorf("%q: pull/up %v, --config %v", c, isPullOrUp(c), has)
		}
		if has {
			n++
			if !strings.HasPrefix(c, "docker --config /run/nefo-docker/cfg-test compose --ansi never ") {
				t.Errorf("options not before compose: %q", c)
			}
		}
	}
	if n != 3 {
		t.Errorf("%d commands with the credentials: %q", n, got)
	}
	if len(asked) != 4 || strings.Join(asked[0], ",") != "127.0.0.1:5000/team/app:1,postgres:17" {
		t.Errorf("images asked: %q", asked)
	}

	// A legacy app's image of the saved host gets them too.
	r := &recRunner{config: goodConfig}
	m.run = r
	l := legacyApps["ghost"]
	l.image = "127.0.0.1:5000/team/ghost:6"
	if err := m.runLegacy(ctx, &store.Site{Domain: "legacy.test", SysUser: "legacy", ProxyPort: 8090}, l); err != nil {
		t.Fatal(err)
	}
	if last := r.cmds[len(r.cmds)-1]; !strings.HasPrefix(last, "docker --config /run/nefo-docker/cfg-test run -d --name ") {
		t.Errorf("legacy run: %q", r.cmds)
	}
}

// With docker's own WithRegistryAuth: no saved registry, then one for a
// host the instance doesn't use. Nothing gets --config, nothing is written
// for it (the folder would be /run/nefo-docker, which a test must not
// touch: the matching case is docker's TestWithRegistryAuth), and the
// images are read only when a registry is saved.
func TestAppPullsWithDockerManager(t *testing.T) {
	useAppsDir(t)
	m := newTestManager(t)
	ctx := context.Background()
	inst := appTestInstance(t, m)
	dm := docker.New(nil)
	var saved []docker.RegistryAuth
	dm.SetRegistries(func(context.Context) ([]docker.RegistryAuth, error) { return saved, nil })
	m.SetRegistryAuth(dm.WithRegistryAuth)
	for _, list := range [][]docker.RegistryAuth{nil, {{Host: "127.0.0.1:5000", Username: "alice", Secret: "x-secret-1"}}} {
		saved = list
		r := &recRunner{config: goodConfig}
		m.run = r
		short, cancel := context.WithTimeout(ctx, time.Second)
		m.startInstance(short, layoutApp(), inst, nil, false, nopLogger{})
		cancel()
		for _, c := range r.cmds {
			if strings.Contains(c, "--config") || strings.Contains(c, "x-secret-1") {
				t.Errorf("%d saved: %q", len(list), c)
			}
		}
		// The checks' two reads, plus one for the pull and one for the up
		// when a registry is saved.
		_, reads := splitReads(r.cmds)
		if want := 2 + 2*len(list); reads != want || !r.ran("pull") || !r.ran("up") {
			t.Errorf("%d saved: %d reads (want %d): %q", len(list), reads, want, r.cmds)
		}
	}
}

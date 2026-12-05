package main

import (
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/nefocp/nefo/internal/config"
	"github.com/nefocp/nefo/internal/listeners"
)

func freePort(t *testing.T) (net.Listener, int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return ln, ln.Addr().(*net.TCPAddr).Port
}

// closedPort returns a port that was free a moment ago.
func closedPort(t *testing.T) int {
	ln, p := freePort(t)
	ln.Close()
	return p
}

func addr(p int) string { return "127.0.0.1:" + strconv.Itoa(p) }

// openListeners: the sockets systemd passes, else the panel listens itself,
// and the administrator always keeps a way in.
func TestOpenListeners(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	// Nothing passed: the panel listens itself on both ports.
	cfg := &config.Config{Listen: addr(closedPort(t)), ToolsPort: closedPort(t)}
	sv, err := openListeners(cfg, nil, false, log)
	if err != nil || !sv.selfPanel || !sv.selfTools || len(sv.panel) != 1 || len(sv.tools) != 1 {
		t.Fatalf("self: %v %+v", err, sv)
	}
	sv.panel[0].Close()
	sv.tools[0].Close()

	// Passed by systemd: used as they are.
	panelLn, pp := freePort(t)
	toolsLn, tp2 := freePort(t)
	cfg = &config.Config{Listen: addr(pp), ToolsPort: tp2}
	sv, err = openListeners(cfg, []listeners.Named{{Name: "tools", Listener: toolsLn}, {Name: "panel", Listener: panelLn}}, false, log)
	if err != nil || sv.selfPanel || sv.selfTools || sv.oldPanel || len(sv.panel) != 1 || sv.panel[0] != panelLn || sv.tools[0] != toolsLn {
		t.Fatalf("passed: %v %+v", err, sv)
	}

	// config.json has a new panel port that something else holds: the
	// panel stays on the old socket, and its unit is left alone.
	busy, bp := freePort(t)
	defer busy.Close()
	cfg = &config.Config{Listen: addr(bp), ToolsPort: tp2}
	sv, err = openListeners(cfg, []listeners.Named{{Name: "panel", Listener: panelLn}, {Name: "tools", Listener: toolsLn}}, false, log)
	if err != nil || !sv.keepPanel || !sv.oldPanel || sv.selfPanel || len(sv.panel) != 1 || sv.panel[0] != panelLn {
		t.Fatalf("busy new port: %v %+v", err, sv)
	}

	// No old socket to fall back on: the start fails (systemd restarts it).
	if _, err := openListeners(cfg, nil, false, log); err == nil {
		t.Fatal("busy port without a socket from systemd")
	}

	// The tools port is busy: the panel runs without the tools.
	cfg = &config.Config{Listen: addr(closedPort(t)), ToolsPort: bp}
	sv, err = openListeners(cfg, nil, false, log)
	if err != nil || len(sv.panel) != 1 || len(sv.tools) != 0 || sv.selfTools {
		t.Fatalf("busy tools port: %v %+v", err, sv)
	}
	sv.panel[0].Close()
	panelLn.Close()
	toolsLn.Close()
}

func TestChooseToolsPortSaves(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	ln, p := freePort(t)
	defer ln.Close()
	cfg := &config.Config{Listen: addr(p), Entrance: "abcdefgh", DataDir: dir}
	if err := chooseToolsPort(cfg, path, nil); err != nil || cfg.ToolsPort == 0 || cfg.ToolsPort == p {
		t.Fatalf("%v %d", err, cfg.ToolsPort)
	}
	got, err := config.Load(path)
	if err != nil || got.ToolsPort != cfg.ToolsPort {
		t.Fatalf("saved: %v %+v", err, got)
	}
	// Chosen once: a second call keeps it.
	before := cfg.ToolsPort
	if err := chooseToolsPort(cfg, path, nil); err != nil || cfg.ToolsPort != before {
		t.Fatalf("again: %v %d", err, cfg.ToolsPort)
	}
}

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/api"
	"github.com/nefocp/nefo/internal/config"
	"github.com/nefocp/nefo/internal/gitdeploy"
	"github.com/nefocp/nefo/internal/listeners"
	"github.com/nefocp/nefo/internal/run"
	"github.com/nefocp/nefo/internal/store"
)

// ---- the panel's listening sockets (internal/listeners) ----

// served are the sockets the panel serves on.
type served struct {
	panel, tools []net.Listener
	// selfPanel and selfTools: the panel opened the configured address
	// itself (systemd passed no socket for it).
	selfPanel, selfTools bool
	// oldPanel and oldTools: systemd passed a socket on a port that is no
	// longer the configured one (config.json changed).
	oldPanel, oldTools bool
	// keepPanel and keepTools: the configured address could not be opened,
	// so the panel serves on the old socket and leaves its unit alone.
	keepPanel, keepTools bool
}

// systemdSockets reports whether the panel manages socket units: it runs
// as nefo.service under systemd, outside development mode.
func systemdSockets(cfg *config.Config) bool {
	if cfg.Dev {
		return false
	}
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return false
	}
	return api.PanelUnit() == listeners.ServiceUnit
}

// openListeners takes the sockets systemd passed and opens the ones it did
// not pass. It never leaves the administrator without a way in: when the
// configured port cannot be opened but systemd passed the old one, the
// panel serves there (and says so in the journal).
func openListeners(cfg *config.Config, inherited []listeners.Named, reusePort bool, log *slog.Logger) (*served, error) {
	s := listeners.Sort(inherited, cfg.Port(), cfg.ToolsPort)
	out := &served{oldPanel: len(s.OldPanel) > 0, oldTools: len(s.OldTools) > 0}
	for _, n := range s.Panel {
		out.panel = append(out.panel, n.Listener)
	}
	if len(out.panel) == 0 {
		ln, err := listeners.Listen(cfg.Listen, reusePort)
		switch {
		case err == nil:
			out.panel, out.selfPanel = append(out.panel, ln), true
		case len(s.OldPanel) > 0:
			log.Error("cannot listen on the panel's address from config.json: the panel stays on its old port",
				"listen", cfg.Listen, "old_port", s.OldPanel[0].Port(), "err", err)
			out.keepPanel = true
		default:
			return nil, err
		}
	}
	for _, n := range s.OldPanel { // until the switch closes them
		out.panel = append(out.panel, n.Listener)
	}
	for _, n := range s.Tools {
		out.tools = append(out.tools, n.Listener)
	}
	if len(out.tools) == 0 && cfg.ToolsPort != 0 {
		ln, err := listeners.Listen(cfg.ToolsListen(), reusePort)
		if err == nil {
			out.tools, out.selfTools = append(out.tools, ln), true
		} else {
			log.Error("cannot listen on the database tools' port: phpMyAdmin and Adminer are not available",
				"listen", cfg.ToolsListen(), "err", err)
			out.keepTools = len(s.OldTools) > 0
		}
	}
	for _, n := range s.OldTools {
		out.tools = append(out.tools, n.Listener)
	}
	return out, nil
}

// chooseToolsPort gives an existing install (or a new one, at "nefo init")
// its database tools' port and saves it in config.json.
func chooseToolsPort(cfg *config.Config, cfgPath string, st *store.Store) error {
	if cfg.ToolsPort != 0 {
		return nil
	}
	used := map[int]bool{gitdeploy.LegacyHookPort: true, 3306: true, 6379: true}
	if st != nil {
		ctx := context.Background()
		if sites, err := st.ListSites(ctx); err == nil {
			for _, s := range sites {
				used[s.ProxyPort] = true
			}
		}
		if apps, err := st.ListApps(ctx); err == nil {
			for _, a := range apps {
				used[a.Port] = true
				for _, p := range a.ExtraPorts {
					used[p] = true
				}
			}
		}
	}
	host, _, _ := net.SplitHostPort(cfg.Listen)
	p := cfg.ChooseToolsPort(func(p int) bool {
		if used[p] {
			return false
		}
		ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(p)))
		if err != nil {
			return false
		}
		ln.Close()
		return true
	})
	if p == 0 {
		return fmt.Errorf("no free port for the database tools")
	}
	cfg.ToolsPort = p
	return config.Save(cfgPath, cfg)
}

// switchKey is the setting that remembers the last switch to the socket
// units, so that one that did not work is not tried again in a loop.
const switchKey = "sockets_switch"

// ensureSockets writes the socket units for the configured addresses and,
// when the panel does not serve on systemd's sockets yet (an update from a
// version without them, a new port in config.json), moves it there with
// "nefo sockets switch". It runs once the start-up refresh is done, and
// waits for running jobs (Switch restarts the panel).
func ensureSockets(ctx context.Context, srv *api.Server, st *store.Store, cfg *config.Config, cfgPath string, sv *served, log *slog.Logger) {
	r := run.System{}
	want := listeners.Want{Panel: cfg.Listen, Tools: cfg.ToolsListen(), KeepPanel: sv.keepPanel, KeepTools: sv.keepTools}
	if len(sv.tools) == 0 && !sv.keepTools {
		want.KeepTools = true // the tools' port could not be opened: leave its unit alone
	}
	if _, err := listeners.Write(ctx, r, want); err != nil {
		log.Error("write the socket units", "err", err)
		return
	}
	present := listeners.Present()
	var units, addrs []string
	need := false
	if present.Panel && !want.KeepPanel && listeners.Enabled(ctx, r, listeners.PanelSocket) {
		units, addrs = append(units, listeners.PanelSocket), append(addrs, cfg.Listen)
		need = need || sv.selfPanel || sv.oldPanel
	}
	if present.Tools && !want.KeepTools && listeners.Enabled(ctx, r, listeners.ToolsSocket) {
		units, addrs = append(units, listeners.ToolsSocket), append(addrs, cfg.ToolsListen())
		need = need || sv.selfTools || sv.oldTools
	}
	if !need {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		log.Error("socket units", "err", err)
		return
	}
	// Until the switch is done, Restart in Settings restarts the panel the
	// same way, without freeing its ports.
	srv.SetPanelRestart(func(ctx context.Context) error { return listeners.Launch(ctx, r, exe, cfgPath) })
	sum := sha256.Sum256([]byte(strings.Join(append(append([]string{}, units...), addrs...), "\n")))
	key := hex.EncodeToString(sum[:8])
	if last, _ := st.Setting(ctx, switchKey); last != "" {
		k, at, _ := strings.Cut(last, "@")
		if t, err := strconv.ParseInt(at, 10, 64); err == nil && k == key && time.Since(time.Unix(t, 0)) < time.Hour {
			log.Warn("the panel does not serve on its socket units, and moving it there did not work in the last hour; see journalctl -u "+listeners.SwitchUnit,
				"units", units)
			return
		}
	}
	// Switch restarts the panel: not in the middle of a job.
	for i := 0; srv.JobRunning(); i++ {
		if i >= 120 {
			log.Warn("a job is still running: the panel moves to its socket units at its next start")
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
	if err := st.SetSetting(ctx, switchKey, key+"@"+strconv.FormatInt(time.Now().Unix(), 10)); err != nil {
		log.Warn("remember the socket switch", "err", err)
	}
	log.Info("moving the panel to its socket units", "units", units)
	if err := listeners.Launch(ctx, r, exe, cfgPath); err != nil {
		log.Error("start "+listeners.SwitchUnit, "err", err)
	}
}

// ---- nefo sockets ----

func cmdSockets(args []string) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return fmt.Errorf(`usage: nefo sockets install|switch|show [--config FILE]`)
	}
	action := args[0]
	fs := flag.NewFlagSet("sockets "+action, flag.ExitOnError)
	cfgPath := configFlag(fs)
	fs.Parse(args[1:])
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	ctx := context.Background()
	r := run.System{}
	switch action {
	case "show":
		for _, c := range []struct{ name, listen string }{{listeners.NamePanel, cfg.Listen}, {listeners.NameTools, cfg.ToolsListen()}} {
			if c.listen == "" {
				continue
			}
			u, err := listeners.SocketUnit(c.name, c.listen)
			if err != nil {
				return err
			}
			fmt.Println(u)
		}
		return nil
	case "install":
		// For the installer: the units exist and listen before nefo.service
		// first starts, so it starts on them.
		if _, err := listeners.Write(ctx, r, listeners.Want{Panel: cfg.Listen, Tools: cfg.ToolsListen()}); err != nil {
			return err
		}
		var units []string
		p := listeners.Present()
		if p.Panel {
			units = append(units, listeners.PanelSocket)
		}
		if p.Tools {
			units = append(units, listeners.ToolsSocket)
		}
		if len(units) == 0 {
			return nil
		}
		_, err := r.Output(ctx, "systemctl", append([]string{"start"}, units...)...)
		return err
	case "switch":
		var sockets []listeners.Socket
		p := listeners.Present()
		if p.Panel {
			sockets = append(sockets, listeners.Socket{Unit: listeners.PanelSocket, Addr: cfg.Listen})
		}
		if p.Tools && cfg.ToolsListen() != "" {
			sockets = append(sockets, listeners.Socket{Unit: listeners.ToolsSocket, Addr: cfg.ToolsListen(), Optional: true})
		}
		return listeners.Switch(ctx, r, sockets, stdoutLogger{})
	}
	return fmt.Errorf("unknown action %q (install, switch or show)", action)
}

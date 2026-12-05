package listeners

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/run"
)

// The systemd units of the panel.
const (
	ServiceUnit = "nefo.service"
	PanelSocket = "nefo.socket"
	ToolsSocket = "nefo-tools.socket"
)

// UnitDir is where the panel writes its socket units; tests change it.
var UnitDir = "/etc/systemd/system"

func unitPath(name string) string { return filepath.Join(UnitDir, name) }

// dropInPath is the service's drop-in the panel manages.
func dropInPath() string { return filepath.Join(UnitDir, ServiceUnit+".d", "10-nefo-sockets.conf") }

// SocketUnit renders the socket unit that holds listen (a Go listen
// address, see ListenStream) and passes it to nefo.service under name.
func SocketUnit(name, listen string) (string, error) {
	stream, err := ListenStream(listen)
	if err != nil {
		return "", err
	}
	what := "the panel's port"
	if name == NameTools {
		what = "the database tools' port (phpMyAdmin, Adminer)"
	}
	return fmt.Sprintf(`# Managed by Nefo: the panel rewrites this file from /etc/nefo/config.json.
# systemd keeps %[1]s taken while the panel restarts, so that no other
# program can listen on it meanwhile. To stop the panel, stop this unit too:
#   systemctl stop %[2]s %[3]s %[4]s
[Unit]
Description=Nefo: %[1]s
Documentation=https://nefo.io/docs/security

[Socket]
ListenStream=%[5]s
# Like the panel itself: IPv4 and IPv6 on one socket.
BindIPv6Only=both
# The panel opens its port with SO_REUSEPORT too, so that it can move to
# this unit without a moment where the port is free. Linux lets only root
# share the port.
ReusePort=yes
FileDescriptorName=%[6]s
Service=%[4]s

[Install]
WantedBy=sockets.target
`, what, PanelSocket, ToolsSocket, ServiceUnit, stream, name), nil
}

// dropIn is nefo.service's drop-in: a start limit would also make systemd
// give up the socket units ("service-start-limit-hit") and so free the
// panel's ports, for example after a few restarts in a row.
const dropIn = `# Managed by Nefo: the panel rewrites this file.
[Unit]
# Keep restarting the panel however often it restarts: when systemd gives up
# on it, it also closes nefo.socket and nefo-tools.socket, which frees the
# panel's ports for anyone.
StartLimitIntervalSec=0
`

// Want says which socket units the panel wants. An empty address means no
// unit (it is removed); Keep leaves the unit as it is (the panel could not
// open the new address, so it still serves on the old socket).
type Want struct {
	Panel, Tools         string
	KeepPanel, KeepTools bool
}

// Units are the panel's socket units as they are on disk.
type Units struct {
	Panel, Tools bool // the unit file exists
}

// Write brings the socket units and the drop-in to want, runs systemctl
// daemon-reload when a file changed, and enables a socket unit it creates
// (one that exists keeps its state: "systemctl disable" turns socket
// activation off for good). It reports whether a file changed.
func Write(ctx context.Context, r run.Runner, want Want) (bool, error) {
	files := map[string]string{} // path -> content, "" to remove
	created := []string{}
	for _, u := range []struct {
		unit, name, listen string
		keep               bool
	}{{PanelSocket, NamePanel, want.Panel, want.KeepPanel}, {ToolsSocket, NameTools, want.Tools, want.KeepTools}} {
		if u.keep {
			continue
		}
		content := ""
		if u.listen != "" {
			c, err := SocketUnit(u.name, u.listen)
			if err != nil && !errors.Is(err, ErrNotActivatable) {
				return false, err
			}
			content = c
		}
		files[unitPath(u.unit)] = content
		if _, err := os.Stat(unitPath(u.unit)); content != "" && errors.Is(err, os.ErrNotExist) {
			created = append(created, u.unit)
		}
	}
	files[dropInPath()] = ""
	if want.Panel != "" || want.Tools != "" || want.KeepPanel || want.KeepTools {
		files[dropInPath()] = dropIn
	}
	changed := false
	for path, content := range files {
		old, err := os.ReadFile(path)
		switch {
		case content == "" && errors.Is(err, os.ErrNotExist):
			continue
		case content == "":
			if err := disable(ctx, r, filepath.Base(path)); err != nil {
				return changed, err
			}
			if err := os.Remove(path); err != nil {
				return changed, err
			}
		case err == nil && string(old) == content:
			continue
		default:
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return changed, err
			}
			if err := fsutil.WriteFileAtomic(path, []byte(content), 0o644); err != nil {
				return changed, err
			}
		}
		changed = true
	}
	if !changed {
		return false, nil
	}
	if _, err := r.Output(ctx, "systemctl", "daemon-reload"); err != nil {
		return true, err
	}
	if len(created) > 0 {
		// Only the [Install] symlinks: the units start at the next boot,
		// or when Switch starts them.
		if _, err := r.Output(ctx, "systemctl", append([]string{"enable"}, created...)...); err != nil {
			return true, err
		}
	}
	return true, nil
}

// disable turns a socket unit off before its file goes; nothing for the
// drop-in.
func disable(ctx context.Context, r run.Runner, unit string) error {
	if !strings.HasSuffix(unit, ".socket") {
		return nil
	}
	_, err := r.Output(ctx, "systemctl", "disable", unit)
	return err
}

// Present reports which of the panel's socket units exist.
func Present() Units {
	_, p := os.Stat(unitPath(PanelSocket))
	_, t := os.Stat(unitPath(ToolsSocket))
	return Units{Panel: p == nil, Tools: t == nil}
}

// Enabled reports whether socket units are turned on: systemd starts them
// at boot. "systemctl disable" (or mask) turns socket activation off: the
// panel then listens itself and never starts them again.
func Enabled(ctx context.Context, r run.Runner, unit string) bool {
	out, err := r.Output(ctx, "systemctl", "is-enabled", unit)
	return err == nil && strings.TrimSpace(out) == "enabled"
}

// Active reports whether a unit is active (a socket unit: it listens).
func Active(ctx context.Context, r run.Runner, unit string) bool {
	out, _ := r.Output(ctx, "systemctl", "is-active", unit)
	return strings.TrimSpace(out) == "active"
}

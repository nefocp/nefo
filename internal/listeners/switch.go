package listeners

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/nefocp/nefo/internal/run"
)

// SwitchUnit is the transient unit Launch runs Switch in.
const SwitchUnit = "nefo-switch-sockets.service"

// Launch starts "<exe> sockets switch --config <cfgPath>" as a transient
// systemd unit of its own, outside nefo.service, so it keeps running while
// it restarts the panel.
func Launch(ctx context.Context, r run.Runner, exe, cfgPath string) error {
	_, err := r.Output(ctx, "systemd-run", "--unit="+SwitchUnit, "--collect", "--no-block", "--quiet",
		"--description=Nefo: move the panel's ports to its socket units",
		exe, "sockets", "switch", "--config", cfgPath)
	return err
}

// Logger receives Switch's progress.
type Logger interface {
	Logf(format string, args ...any)
}

// Socket is a socket unit Switch starts, and the address it listens on.
type Socket struct {
	Unit, Addr string
	// Optional: when Switch cannot open Addr, it leaves this unit out
	// rather than change nothing (the database tools' port).
	Optional bool
}

// Hooks are replaced in tests.
var (
	holdFn      = hold
	switchWait  = 30 * time.Second
	switchGrace = 5 * time.Second
	switchPoll  = 200 * time.Millisecond
	switchSleep = time.Sleep
)

// Switch moves the panel to its socket units (or to new ports in them)
// without a moment where one of its ports is free: it opens each address
// itself (SO_REUSEPORT, as root, next to the panel's own socket), stops the
// panel and the socket units, starts the units and the panel again, and
// closes its own sockets once systemd's listen. When it cannot open a
// required address, someone else holds it: Switch then changes nothing.
func Switch(ctx context.Context, r run.Runner, sockets []Socket, log Logger) error {
	var held []net.Listener
	defer func() {
		for _, ln := range held {
			ln.Close()
		}
	}()
	var units []string
	for _, s := range sockets {
		ln, err := holdFn(s.Addr)
		if err != nil {
			if s.Optional {
				log.Logf("cannot keep %s (%v): %s stays as it is", s.Addr, err, s.Unit)
				continue
			}
			return fmt.Errorf("cannot keep %s while the panel restarts (%v): nothing changed", s.Addr, err)
		}
		held = append(held, ln)
		units = append(units, s.Unit)
	}
	if len(units) == 0 {
		return fmt.Errorf("no socket unit to start")
	}
	log.Logf("holding the ports of %v; restarting the panel on them", units)
	// One transaction: once the units stop, nothing can start the panel
	// through them until they start again.
	stop := append([]string{"stop", ServiceUnit}, units...)
	if out, err := r.Output(ctx, "systemctl", stop...); err != nil {
		log.Logf("systemctl stop: %v %s", err, run.Tail(out, 5))
	}
	start := append(append([]string{"start"}, units...), ServiceUnit)
	if out, err := r.Output(ctx, "systemctl", start...); err != nil {
		log.Logf("systemctl start: %v %s", err, run.Tail(out, 5))
		// Whatever failed, the panel must run: without a socket from
		// systemd, it listens itself.
		if out, err := r.Output(ctx, "systemctl", "start", ServiceUnit); err != nil {
			log.Logf("systemctl start %s: %v %s", ServiceUnit, err, run.Tail(out, 5))
		}
	}
	// Keep the ports until systemd's sockets have them, or the panel had
	// time to open them itself.
	deadline := time.Now().Add(switchWait)
	for !Active(ctx, r, ServiceUnit) && time.Now().Before(deadline) {
		switchSleep(switchPoll)
	}
	for _, u := range units {
		if !Active(ctx, r, u) {
			log.Logf("%s is not active: the panel listens itself", u)
			switchSleep(switchGrace)
			break
		}
	}
	log.Logf("done")
	return nil
}

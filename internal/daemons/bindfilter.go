package daemons

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/store"
)

// The bind filter (internal/bindfilter) of background programs: each may
// listen on the TCP ports the administrator allowed it (Ports), and on no
// other, so a program of one website cannot take the port of another
// website's app, of Redis or of a database while it restarts.
//
// Programs made before the panel had the filter (0.26 and older) run
// without it until the panel has seen them running and knows the ports
// they listen on (LearnPorts), so none of them loses its port.

// BindUnits lists the units of the programs that have the filter, and the
// ports each may listen on.
func (m *Manager) BindUnits(ctx context.Context) (map[string][]int, error) {
	list, err := m.store.ListDaemons(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string][]int{}
	for _, d := range list {
		if d.BindFilter && fsutil.Exists(m.unitPath(d.ID)) {
			out[Unit(d.ID)] = d.Ports
		}
	}
	return out, nil
}

// Pending lists the programs that run without the filter because their
// ports are not known yet (see LearnPorts).
func (m *Manager) Pending(ctx context.Context) ([]string, error) {
	list, err := m.store.ListDaemons(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, d := range list {
		if !d.BindFilter && fsutil.Exists(m.unitPath(d.ID)) {
			out = append(out, d.Name)
		}
	}
	return out, nil
}

// Refresh rewrites the programs' units from the current template (with or
// without the filter, see bindfilter.Enabled), without restarting them,
// and reports whether a file changed (then systemd needs a daemon-reload).
func (m *Manager) Refresh(ctx context.Context) (bool, error) {
	if !m.supported() {
		return false, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := m.store.ListDaemons(ctx)
	if err != nil {
		return false, err
	}
	changed := false
	var errs []error
	for _, d := range list {
		old, err := os.ReadFile(m.unitPath(d.ID))
		if err != nil {
			continue // not installed: Action writes it
		}
		site, err := m.store.SiteByID(ctx, d.SiteID)
		if err != nil || checkFields(d, site) != nil {
			continue
		}
		if unit := m.unit(d, site); string(old) != unit {
			if err := fsutil.WriteFileAtomic(m.unitPath(d.ID), []byte(unit), 0o644); err != nil {
				errs = append(errs, err)
				continue
			}
			changed = true
		}
	}
	return changed, errors.Join(errs...)
}

// learnAfter is how long a program must have run before the ports it
// listens on count as all it needs: a server opens its port as it starts.
const learnAfter = 30 * time.Second

// LearnPorts gives the filter to the programs made before the panel had
// it, once each has run for a while: they may keep listening on the TCP
// ports they listen on now (none for a queue worker; a websocket server
// such as Laravel Reverb keeps its port). A port that a website, app,
// service or other program has is left out, and logged. A program that is
// not running is left for a later pass (the panel's start, and every
// hour). It returns how many programs got the filter; their units need
// Refresh, a daemon-reload and bindfilter.Apply then.
func (m *Manager) LearnPorts(ctx context.Context, log *slog.Logger) (int, error) {
	if !m.supported() {
		return 0, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := m.store.ListDaemons(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, d := range list {
		if d.BindFilter || !fsutil.Exists(m.unitPath(d.ID)) {
			continue
		}
		ports, ok := m.learn(ctx, d)
		if !ok {
			continue
		}
		var keep []int
		for _, p := range ports {
			if err := m.portCheck(ctx, p, d.ID); err != nil {
				log.Warn("background program: a port it listens on is not allowed to it", "program", d.Name, "port", p, "err", err)
				continue
			}
			keep = append(keep, p)
		}
		d.BindFilter, d.Ports = true, mergePorts(nil, keep)
		if err := m.store.SaveDaemon(ctx, d); err != nil {
			return n, err
		}
		if len(d.Ports) > 0 {
			log.Info("background program: it may keep listening on its ports", "program", d.Name, "ports", fmt.Sprint(d.Ports))
		}
		n++
	}
	return n, nil
}

// learn returns the TCP ports (from 1024) a program listens on now, and
// whether it has been running long enough (learnAfter) for that to be
// what it needs.
func (m *Manager) learn(ctx context.Context, d *store.Daemon) ([]int, bool) {
	out, err := m.run.Output(ctx, "systemctl", "show", "--no-pager",
		"--property=ActiveState,SubState,ControlGroup,ActiveEnterTimestampMonotonic", Unit(d.ID))
	if err != nil {
		return nil, false
	}
	props := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			props[k] = v
		}
	}
	if props["ActiveState"] != "active" || props["SubState"] != "running" || props["ControlGroup"] == "" {
		return nil, false
	}
	since, err := strconv.ParseInt(props["ActiveEnterTimestampMonotonic"], 10, 64)
	up, err2 := m.uptime()
	if err != nil || err2 != nil || since <= 0 || up-time.Duration(since)*time.Microsecond < learnAfter {
		return nil, false
	}
	ports, err := m.listening(props["ControlGroup"])
	if err != nil {
		return nil, false
	}
	var out2 []int
	for _, p := range ports {
		if p >= 1024 {
			out2 = append(out2, p)
		}
	}
	return out2, true
}

// mergePorts adds ports to a list: sorted, without duplicates, at most
// MaxPorts.
func mergePorts(a, b []int) []int {
	out := append(slices.Clone(a), b...)
	slices.Sort(out)
	out = slices.Compact(out)
	if out == nil {
		out = []int{}
	}
	return out[:min(len(out), MaxPorts)]
}

// uptime reads the time since boot (/proc/uptime), the clock of systemd's
// monotonic timestamps.
func uptime() (time.Duration, error) {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0, err
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0, errors.New("empty /proc/uptime")
	}
	s, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0, err
	}
	return time.Duration(s * float64(time.Second)), nil
}

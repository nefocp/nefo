package api

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"

	"github.com/nefocp/nefo/internal/bindfilter"
	"github.com/nefocp/nefo/internal/run"
	"github.com/nefocp/nefo/internal/seccheck"
)

// The bind filter (internal/bindfilter): website code may not listen on
// other programs' ports. At start the panel tests whether the filter works
// on this server, gives the units that run website code the filter (or
// takes it away), attaches it to those already running (nothing
// restarts), and reserves the listening ports that are inside the
// kernel's range for automatic ports (hosting.ReserveListenPorts). Every
// hour, and when the web stack or software was installed, it does the
// same without the test: a unit installed since (PHP, at), a background
// program that has run long enough for its ports to be known
// (daemons.LearnPorts).

// exePathRe is a path a unit can name without quoting.
var exePathRe = regexp.MustCompile(`^/[A-Za-z0-9._/+-]+$`)

// panelExe is the panel's binary, which the units run to attach the
// filter: the running one, as the service starts it.
func panelExe() string {
	exe, err := os.Executable()
	if err == nil {
		if p, err := filepath.EvalSymlinks(exe); err == nil {
			exe = p
		}
	}
	if err != nil || !exePathRe.MatchString(exe) {
		return "/usr/local/bin/nefo"
	}
	return exe
}

// probeTries: a probe that failed for no reason it could name (systemd
// busy at boot) is tried again before the filter counts as unavailable.
const probeTries = 3

// bindRefresh: one refresh at a time (the start, the hourly maintenance,
// an install that just finished).
var bindRefresh sync.Mutex

// refreshBindFilter brings the filter up to date; probe tests first
// whether it works (at start).
func (s *Server) refreshBindFilter(ctx context.Context, probe bool) {
	if !s.hosting.Supported() {
		return
	}
	bindRefresh.Lock()
	defer bindRefresh.Unlock()
	if probe {
		exe := panelExe()
		bindfilter.SetExe(exe)
		var st bindfilter.Status
		for i := range probeTries {
			if st = bindfilter.Probe(ctx, run.System{}, exe); st.Working || st.Reason != bindfilter.ReasonProbe || ctx.Err() != nil {
				break
			}
			if i < probeTries-1 {
				select {
				case <-ctx.Done():
				case <-time.After(3 * time.Second):
				}
			}
		}
		bindfilter.Set(st)
		if st.Working {
			s.log.Info("bind filter: website code may not listen on other programs' ports", "commands", st.Scopes)
		} else {
			s.log.Warn("bind filter: not available on this server", "reason", st.Reason, "detail", st.Detail)
		}
	} else if bindfilter.Current().CheckedAt.IsZero() {
		return // the start has not tested it yet
	}
	dm := s.daemonsManager()
	if bindfilter.Enabled() {
		if n, err := dm.LearnPorts(ctx, s.log); err != nil {
			s.log.Warn("bind filter: background programs' ports", "err", err)
		} else if n > 0 {
			s.log.Info("bind filter: background programs that have it now", "programs", n)
		}
	}
	hostChanged, err := s.hosting.RefreshBindFilter(ctx)
	if err != nil {
		s.log.Warn("bind filter: websites' units", "err", err)
	}
	daemonsChanged, err := dm.Refresh(ctx)
	if err != nil {
		s.log.Warn("bind filter: background programs' units", "err", err)
	}
	if hostChanged || daemonsChanged {
		if _, err := (run.System{}).Output(ctx, "systemctl", "daemon-reload"); err != nil {
			s.log.Warn("bind filter: systemctl daemon-reload", "err", err)
		}
	}
	units := s.bindUnits(ctx)
	if bindfilter.Enabled() {
		if n, err := bindfilter.Apply(ctx, run.System{}, units); err != nil {
			s.log.Warn("bind filter: running units", "err", err)
		} else if n > 0 && probe {
			s.log.Debug("bind filter: running units checked", "units", n)
		}
		bindfilter.KeepPins(units)
	}
	if _, err := s.hosting.ReserveListenPorts(ctx); err != nil {
		s.log.Warn("reserve the listening ports", "err", err)
	}
}

// bindUnits are the units that run website code, with the ports each may
// listen on.
func (s *Server) bindUnits(ctx context.Context) map[string][]int {
	units, err := s.hosting.BindUnits(ctx)
	if err != nil {
		s.log.Warn("bind filter: websites' units", "err", err)
		units = map[string][]int{}
	}
	more, err := s.daemonsManager().BindUnits(ctx)
	if err != nil {
		s.log.Warn("bind filter: background programs' units", "err", err)
	}
	for u, p := range more {
		units[u] = p
	}
	return units
}

// bindFilterFacts is the security check's view of the filter (nil before
// the panel tested it, or on a server without systemd).
func (s *Server) bindFilterFacts(ctx context.Context) func(*seccheck.Facts) {
	st := bindfilter.Current()
	if !s.hosting.Supported() || st.CheckedAt.IsZero() {
		return func(*seccheck.Facts) {}
	}
	bf := &seccheck.BindFilter{Working: st.Working, Reason: st.Reason, Detail: st.Detail}
	if st.Working {
		units := s.bindUnits(ctx)
		names := make([]string, 0, len(units))
		for u := range units {
			names = append(names, u)
		}
		sort.Strings(names)
		bf.Unfiltered = bindfilter.Unfiltered(ctx, run.System{}, names)
		// And the slice of website users' cron jobs every few seconds
		// (internal/cron): listed like a unit without the filter.
		var more []string
		if bf.CronJobs, more = s.cron.SliceUnfiltered(ctx); len(more) > 0 {
			bf.Unfiltered = append(bf.Unfiltered, more...)
			sort.Strings(bf.Unfiltered)
		}
		bf.Pending, _ = s.daemonsManager().Pending(ctx)
	}
	return func(f *seccheck.Facts) { f.BindFilter = bf }
}

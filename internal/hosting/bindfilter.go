package hosting

import (
	"context"
	"errors"
	"os"
	"regexp"
	"slices"

	"github.com/nefocp/nefo/internal/bindfilter"
	"github.com/nefocp/nefo/internal/validate"
)

// The bind filter (internal/bindfilter) on the units that run website
// code: every PHP-FPM version, cron and at (the websites' cron jobs, and
// anything a website's user schedules), and the app websites.

// siteCodeUnits are the system's units that run website code, besides
// PHP-FPM: cron runs the panel's cron jobs as the websites' users, and a
// website's user may hand at(1) a job when at is installed. The jobs of
// the system's other users get the filter too (none of the usual ones
// listens on a port); root's do not, as the filter lets root through.
var siteCodeUnits = []string{"cron.service", "atd.service"}

var phpUnitRe = regexp.MustCompile(`^php([0-9]+\.[0-9]+)-fpm\.service$`)

func phpUnit(version string) string { return "php" + version + "-fpm.service" }

// BindUnits lists the units that run website code, with the TCP ports
// each may listen on: the PHP-FPM versions installed, cron and at when
// installed (none: the filter lets root through, so PHP-FPM's master
// process still opens any pool's socket, TCP too, and root's cron jobs
// may listen), and the app websites' services (their own port).
func (m *Manager) BindUnits(ctx context.Context) (map[string][]int, error) {
	units := map[string][]int{}
	for _, v := range m.phpVersions() {
		if bindfilter.UnitInstalled(phpUnit(v)) {
			units[phpUnit(v)] = nil
		}
	}
	for _, u := range siteCodeUnits {
		if bindfilter.UnitInstalled(u) {
			units[u] = nil
		}
	}
	sites, err := m.store.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range sites {
		if s.AppCommand != "" && validate.SystemUsername(s.SysUser) == nil && fileExists(appUnitFile(s.SysUser)) {
			if _, docker := siteDockerApp(s); !docker {
				units[appUnit(s.SysUser)] = []int{s.ProxyPort}
			}
		}
	}
	return units, nil
}

// RefreshBindFilter gives the units that run website code the filter, or
// takes it away when it does not work on this server (bindfilter.Enabled):
// the drop-ins of PHP-FPM, cron and at, and the app websites' units, whose
// files are rewritten without restarting them. It reports whether a file
// changed: then systemd needs a daemon-reload, and the running units get
// the filter with bindfilter.Apply.
func (m *Manager) RefreshBindFilter(ctx context.Context) (bool, error) {
	if !m.Supported() {
		return false, nil
	}
	m.ops.Lock()
	defer m.ops.Unlock()
	return m.refreshBindFilter(ctx)
}

func (m *Manager) refreshBindFilter(ctx context.Context) (bool, error) {
	changed := false
	var errs []error
	note := func(c bool, err error) {
		changed = changed || c
		if err != nil {
			errs = append(errs, err)
		}
	}
	want := map[string]bool{}
	for _, v := range m.phpVersions() {
		if u := phpUnit(v); bindfilter.UnitInstalled(u) {
			want[u] = true
			note(bindfilter.WriteDropIn(u, nil))
		}
	}
	for _, u := range siteCodeUnits {
		if bindfilter.UnitInstalled(u) {
			want[u] = true
			note(bindfilter.WriteDropIn(u, nil))
		}
	}
	// PHP versions removed since, and units that are gone.
	for _, u := range bindfilter.DropInUnits() {
		if !want[u] && (phpUnitRe.MatchString(u) || slices.Contains(siteCodeUnits, u)) {
			note(bindfilter.RemoveDropIn(u))
		}
	}
	sites, err := m.store.ListSites(ctx)
	if err != nil {
		return changed, errors.Join(append(errs, err)...)
	}
	for _, s := range sites {
		if s.AppCommand == "" || validate.SystemUsername(s.SysUser) != nil || validate.Domain(s.Domain) != nil {
			continue
		}
		if _, docker := siteDockerApp(s); docker {
			continue
		}
		path := appUnitFile(s.SysUser)
		old, err := os.ReadFile(path)
		if err != nil {
			continue // not set up (yet): writeApp writes it
		}
		if unit := m.appUnitText(s); string(old) != unit {
			note(true, writeFile(path, []byte(unit), 0o644))
		}
	}
	return changed, errors.Join(errs...)
}

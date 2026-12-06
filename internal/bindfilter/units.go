package bindfilter

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/run"
)

// UnitDir holds the units and drop-ins the panel writes; tests replace it.
var UnitDir = "/etc/systemd/system"

// PackageUnitDirs are where packages install their units; tests replace
// it (with UnitDir, where the administrator's are).
var PackageUnitDirs = []string{"/usr/lib/systemd/system", "/lib/systemd/system"}

func systemUnitDirs() []string { return append([]string{UnitDir}, PackageUnitDirs...) }

// DropInName is the panel's drop-in in a unit's .d folder. It sorts
// before "override.conf", which "systemctl edit" makes.
const DropInName = "nefo-bind.conf"

var unitNameRe = regexp.MustCompile(`^[A-Za-z0-9@._-]+\.service$`)

// DropIn is the drop-in that gives a unit the filter allowing ports.
func DropIn(ports []int) string {
	return "# Managed by the panel. Do not edit: the panel rewrites this file.\n[Service]\n" + UnitLines(ports)
}

func dropInPath(unit string) string { return filepath.Join(UnitDir, unit+".d", DropInName) }

// UnitInstalled reports whether a package or the administrator installed
// unit (its unit file exists).
func UnitInstalled(unit string) bool {
	for _, d := range systemUnitDirs() {
		if fsutil.Exists(filepath.Join(d, unit)) {
			return true
		}
	}
	return false
}

// WriteDropIn gives a unit the filter allowing ports, and reports whether
// the file changed (then systemd needs a daemon-reload). Without the
// filter (Enabled false) it removes the drop-in instead.
func WriteDropIn(unit string, ports []int) (bool, error) {
	if !unitNameRe.MatchString(unit) {
		return false, fmt.Errorf("invalid unit %q", unit)
	}
	if !Enabled() {
		return RemoveDropIn(unit)
	}
	path := dropInPath(unit)
	want := DropIn(ports)
	if old, err := os.ReadFile(path); err == nil && string(old) == want {
		return false, nil
	}
	if err := fsutil.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	return true, fsutil.WriteFileAtomic(path, []byte(want), 0o644)
}

// RemoveDropIn takes the filter's drop-in away from a unit, and its .d
// folder when that is then empty. It reports whether a file was removed.
func RemoveDropIn(unit string) (bool, error) {
	if !unitNameRe.MatchString(unit) {
		return false, fmt.Errorf("invalid unit %q", unit)
	}
	path := dropInPath(unit)
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	os.Remove(filepath.Dir(path)) // only if empty
	return true, nil
}

// DropInUnits lists the units that have the panel's drop-in.
func DropInUnits() []string {
	m, _ := filepath.Glob(filepath.Join(UnitDir, "*.service.d", DropInName))
	var out []string
	for _, p := range m {
		out = append(out, strings.TrimSuffix(filepath.Base(filepath.Dir(p)), ".d"))
	}
	sort.Strings(out)
	return out
}

// unitState is what systemctl show says about a unit.
type unitState struct {
	active       bool
	controlGroup string
}

func states(ctx context.Context, r run.Runner, units []string) map[string]unitState {
	out := map[string]unitState{}
	if len(units) == 0 {
		return out
	}
	text, err := r.Output(ctx, "systemctl", append([]string{"show", "--no-pager", "--property=Id,ActiveState,ControlGroup"}, units...)...)
	if err != nil {
		return out
	}
	for _, block := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n\n") {
		props := map[string]string{}
		for _, line := range strings.Split(block, "\n") {
			if k, v, ok := strings.Cut(line, "="); ok {
				props[k] = strings.TrimSpace(v)
			}
		}
		if props["Id"] != "" {
			out[props["Id"]] = unitState{active: props["ActiveState"] == "active" || props["ActiveState"] == "reloading",
				controlGroup: props["ControlGroup"]}
		}
	}
	return out
}

// Hooks that tests replace.
var (
	attachNow = AttachNow
	attached  = Attached
	ensure    = Ensure
)

// Apply attaches the filter to the units that are running now, each
// allowing its ports: their unit files got the filter while they ran
// (after an update of the panel), and systemd only runs ExecStartPre= when
// a unit starts. Nothing restarts. It returns how many units got it.
func Apply(ctx context.Context, r run.Runner, units map[string][]int) (int, error) {
	if !Enabled() || len(units) == 0 {
		return 0, nil
	}
	names := make([]string, 0, len(units))
	for u := range units {
		names = append(names, u)
	}
	sort.Strings(names)
	st := states(ctx, r, names)
	n := 0
	var errs []error
	for _, u := range names {
		s := st[u]
		if !s.active || s.controlGroup == "" || s.controlGroup == "/" {
			continue
		}
		if err := ensure(units[u]); err != nil {
			errs = append(errs, err)
			continue
		}
		if err := attachNow(s.controlGroup, units[u]); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", u, err))
			continue
		}
		n++
	}
	return n, errors.Join(errs...)
}

// Unfiltered lists the units among units that run without the filter.
func Unfiltered(ctx context.Context, r run.Runner, units []string) []string {
	st := states(ctx, r, units)
	var out []string
	for _, u := range units {
		s := st[u]
		if !s.active || s.controlGroup == "" {
			continue
		}
		if ok, err := attached(s.controlGroup); err != nil || !ok {
			out = append(out, u)
		}
	}
	sort.Strings(out)
	return out
}

// KeepPins unpins the panel's programs that none of units allows, so the
// pins of removed apps go. Running units keep what they have.
func KeepPins(units map[string][]int) {
	keep := map[string]bool{pinName(4, nil): true, pinName(6, nil): true}
	for _, ports := range units {
		keep[pinName(4, ports)] = true
		keep[pinName(6, ports)] = true
	}
	Prune(keep)
}

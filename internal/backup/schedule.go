package backup

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

// Schedules
//
// A schedule backs up one website, database, folder or app, or with the
// target AllTargets every website, every database (MariaDB/MySQL and
// PostgreSQL) or every app, including the ones added later; or the panel's
// own state (KindPanel, see panel.go). It runs every day, every week or
// every few hours (EveryHours); retention keeps its Keep newest backups of
// each target. An "all" schedule backs up its targets one after another in
// one job, and starts a few minutes after the hour (spreadMinute), so two
// "all" schedules set to the same hour do not both wait on the hour.

// AllTargets is the target of a schedule that backs up every website,
// database or app (and of a panel backup schedule).
const AllTargets = "*"

// Frequencies of a schedule.
const (
	Daily  = "daily"
	Weekly = "weekly"
	Hourly = "hourly"
)

// EveryHoursChoices are the intervals an hourly schedule may have: the
// divisors of 24, so that it runs at the same hours every day.
var EveryHoursChoices = []int{1, 2, 3, 4, 6, 8, 12}

// maxSkip is the most targets an "all" schedule may leave out.
const maxSkip = 500

// spreadMinute is the minute past the hour a schedule runs at: 0 for one
// target (as always), 5 to 25 for an "all" schedule (from its ID).
func spreadMinute(sc *store.Schedule) int {
	if sc.Target != AllTargets {
		return 0
	}
	return 5 + int(sc.ID%5)*5
}

// ScheduleMinute is the minute past the hour a schedule runs at.
func ScheduleMinute(sc *store.Schedule) int { return spreadMinute(sc) }

// lastPlanned is the most recent time at or before now that the schedule
// was planned for.
func lastPlanned(sc *store.Schedule, now time.Time) time.Time {
	loc := now.Location()
	minute := spreadMinute(sc)
	switch sc.Frequency {
	case Hourly:
		n := sc.EveryHours
		if n < 1 || n > 24 {
			n = 24
		}
		t := time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), minute, 0, 0, loc)
		if t.After(now) {
			t = t.Add(-time.Hour)
		}
		for range 25 {
			if ((t.Hour()-sc.Hour)%n+n)%n == 0 {
				return t
			}
			t = t.Add(-time.Hour)
		}
		return t
	case Weekly:
		planned := time.Date(now.Year(), now.Month(), now.Day(), sc.Hour, minute, 0, 0, loc)
		back := (int(now.Weekday()) - sc.Weekday + 7) % 7
		planned = planned.AddDate(0, 0, -back)
		if planned.After(now) {
			planned = planned.AddDate(0, 0, -7)
		}
		return planned
	}
	planned := time.Date(now.Year(), now.Month(), now.Day(), sc.Hour, minute, 0, 0, loc)
	if planned.After(now) {
		planned = planned.AddDate(0, 0, -1)
	}
	return planned
}

// Due reports whether a schedule should run at now: its most recent planned
// time has passed and it has not run since (nor was it created after it).
func Due(sc *store.Schedule, now time.Time) bool {
	since := sc.LastRunAt
	if sc.CreatedAt.After(since) {
		since = sc.CreatedAt
	}
	return since.Before(lastPlanned(sc, now))
}

// CheckSchedule validates a new schedule and cleans its lists (exclude
// patterns, targets to skip).
func (m *Manager) CheckSchedule(ctx context.Context, sc *store.Schedule) error {
	switch {
	case sc.Kind == KindPanel:
		sc.Target = AllTargets
	case sc.Target == AllTargets:
		if sc.Kind != KindSite && sc.Kind != KindDatabase && sc.Kind != KindApp {
			return usererr.New("invalid_target", sc.Target)
		}
	default:
		if err := m.CheckTarget(ctx, sc.Kind, sc.Target); err != nil {
			return err
		}
	}
	switch sc.Frequency {
	case Daily, Weekly:
		sc.EveryHours = 0
	case Hourly:
		if !slices.Contains(EveryHoursChoices, sc.EveryHours) {
			return usererr.New("invalid_schedule")
		}
		sc.Weekday = 0
	default:
		return usererr.New("invalid_schedule")
	}
	if sc.Hour < 0 || sc.Hour > 23 || sc.Weekday < 0 || sc.Weekday > 6 || sc.Keep < 1 || sc.Keep > 365 {
		return usererr.New("invalid_schedule")
	}
	if sc.Frequency == Hourly {
		sc.Hour %= sc.EveryHours
	}
	if len(sc.Exclude) > 0 && sc.Kind != KindSite {
		return usererr.New("backup_exclude_sites_only")
	}
	ex, err := CheckExcludes(sc.Exclude)
	if err != nil {
		return err
	}
	sc.Exclude = ex
	skip := []string{}
	for _, t := range sc.Skip {
		if t == "" || slices.Contains(skip, t) {
			continue
		}
		if sc.Target != AllTargets || sc.Kind == KindPanel || checkTarget(sc.Kind, t) != nil {
			return usererr.New("invalid_target", t)
		}
		skip = append(skip, t)
	}
	if len(skip) > maxSkip {
		return usererr.New("invalid_schedule")
	}
	sc.Skip = skip
	if sc.Remote {
		if names, err := m.ConfiguredRemotes(ctx); err != nil {
			return err
		} else if len(names) == 0 {
			return usererr.New("storage_not_configured")
		}
	}
	return nil
}

// ScheduleTargets lists what a schedule backs up now: its one target, or
// for an "all" schedule every website, database or app on this server
// (sorted, without the ones it skips). A panel schedule has one target,
// AllTargets.
func (m *Manager) ScheduleTargets(ctx context.Context, sc *store.Schedule) ([]string, error) {
	if sc.Target != AllTargets || sc.Kind == KindPanel {
		return []string{sc.Target}, nil
	}
	var all []string
	switch sc.Kind {
	case KindSite:
		sites, err := m.store.ListSites(ctx)
		if err != nil {
			return nil, err
		}
		for _, s := range sites {
			all = append(all, s.Domain)
		}
	case KindDatabase:
		dbs, err := m.store.ListDatabases(ctx)
		if err != nil {
			return nil, err
		}
		pg, err := m.store.ListPGDatabases(ctx)
		if err != nil {
			return nil, err
		}
		for _, d := range append(dbs, pg...) {
			all = append(all, d.Name)
		}
	case KindApp:
		apps, err := m.store.ListApps(ctx)
		if err != nil {
			return nil, err
		}
		for _, a := range apps {
			all = append(all, a.Name)
		}
	default:
		return nil, fmt.Errorf("a schedule of kind %q cannot back up everything", sc.Kind)
	}
	sort.Strings(all)
	out := []string{}
	for _, t := range all {
		if !slices.Contains(sc.Skip, t) && checkTarget(sc.Kind, t) == nil {
			out = append(out, t)
		}
	}
	return out, nil
}

// Prune deletes a schedule's oldest backups beyond the number it keeps, of
// each target it backed up: one website's, and its app's, or each website
// of an "all" schedule (also of one deleted since). Backups made by hand
// are never pruned.
func (m *Manager) Prune(ctx context.Context, sc *store.Schedule, lg Logger) error {
	list, err := m.store.BackupsBySchedule(ctx, sc.ID)
	if err != nil {
		return err
	}
	seen := map[string]int{}
	var errs []error
	for _, b := range list { // newest first
		k := b.Kind + " " + b.Target
		seen[k]++
		if seen[k] <= sc.Keep {
			continue
		}
		lg.Logf("Deleting old backup %s", filepath.Base(b.File))
		if err := m.remove(ctx, b, lg); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

package backup

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/store"
)

func TestDueHourlyAndSpread(t *testing.T) {
	loc := time.UTC
	at := func(day, hour, min int) time.Time { return time.Date(2026, 11, day, hour, min, 0, 0, loc) }
	// Every 6 hours from 01:00: 01, 07, 13, 19.
	sc := &store.Schedule{ID: 1, Kind: KindSite, Target: "a.example", Frequency: Hourly, EveryHours: 6, Hour: 1, CreatedAt: at(2, 2, 0)}
	if Due(sc, at(2, 6, 59)) {
		t.Error("due before 07:00")
	}
	if !Due(sc, at(2, 7, 0)) {
		t.Error("not due at 07:00")
	}
	sc.LastRunAt = at(2, 7, 1)
	if Due(sc, at(2, 12, 59)) || !Due(sc, at(2, 13, 0)) {
		t.Error("13:00 run")
	}
	sc.LastRunAt = at(2, 19, 2)
	if Due(sc, at(3, 0, 30)) || !Due(sc, at(3, 1, 0)) {
		t.Error("the next day's 01:00 run")
	}
	// Every hour.
	every := &store.Schedule{Frequency: Hourly, EveryHours: 1, Hour: 0, CreatedAt: at(2, 10, 30)}
	if Due(every, at(2, 10, 59)) || !Due(every, at(2, 11, 0)) {
		t.Error("hourly")
	}
	// An "all" schedule starts a few minutes after its hour, from its ID.
	all := &store.Schedule{ID: 7, Target: AllTargets, Frequency: Daily, Hour: 3, CreatedAt: at(1, 12, 0)}
	min := ScheduleMinute(all)
	if min < 5 || min > 25 {
		t.Fatalf("minute %d", min)
	}
	if Due(all, at(2, 3, min-1)) || !Due(all, at(2, 3, min)) {
		t.Errorf("all schedule at 03:%02d", min)
	}
	if ScheduleMinute(&store.Schedule{ID: 7, Target: "a.example"}) != 0 {
		t.Error("one target runs on the hour, as before")
	}
	other := &store.Schedule{ID: 8, Target: AllTargets}
	if ScheduleMinute(other) == min {
		t.Error("two all schedules with the same minute")
	}
}

func TestCheckSchedule(t *testing.T) {
	m, st := newTestManager(t)
	ctx := context.Background()
	if err := st.CreateSite(ctx, &store.Site{Domain: "a.example.com", SysUser: "a_example_com"}); err != nil {
		t.Fatal(err)
	}
	ok := func(sc store.Schedule) *store.Schedule {
		t.Helper()
		if err := m.CheckSchedule(ctx, &sc); err != nil {
			t.Fatalf("%+v: %v", sc, err)
		}
		return &sc
	}
	bad := func(sc store.Schedule, code string) {
		t.Helper()
		if err := m.CheckSchedule(ctx, &sc); userCode(err) != code {
			t.Errorf("%+v: %v, want %s", sc, err, code)
		}
	}
	base := store.Schedule{Kind: KindSite, Target: AllTargets, Frequency: Daily, Hour: 3, Keep: 7}
	sc := base
	sc.Exclude = []string{" node_modules/ ", "*.log", "*.log"}
	sc.Skip = []string{"a.example.com", "a.example.com", "gone.example.com"}
	got := ok(sc)
	if !slices.Equal(got.Exclude, []string{"node_modules/", "*.log"}) || !slices.Equal(got.Skip, []string{"a.example.com", "gone.example.com"}) {
		t.Fatalf("cleaned %+v", got)
	}
	sc = base
	sc.Frequency, sc.EveryHours, sc.Hour = Hourly, 6, 13
	if got := ok(sc); got.Hour != 1 {
		t.Fatalf("hour %d, want 13 %% 6", got.Hour)
	}
	sc.EveryHours = 5
	bad(sc, "invalid_schedule")
	sc = base
	sc.Frequency = "monthly"
	bad(sc, "invalid_schedule")
	sc = base
	sc.Kind = KindFolder
	bad(sc, "invalid_target")
	sc = base
	sc.Kind, sc.Exclude = KindDatabase, []string{"*.log"}
	bad(sc, "backup_exclude_sites_only")
	sc = base
	sc.Exclude = []string{"../x"}
	bad(sc, "backup_invalid_exclude")
	sc = base
	sc.Skip = []string{"../x"}
	bad(sc, "invalid_target")
	sc = base
	sc.Target, sc.Skip = "a.example.com", []string{"b.example.com"}
	bad(sc, "invalid_target") // only an "all" schedule skips
	sc = base
	sc.Kind, sc.Target = KindPanel, "anything"
	if got := ok(sc); got.Target != AllTargets {
		t.Fatalf("panel schedule target %q", got.Target)
	}
	sc = base
	sc.Remote = true
	bad(sc, "storage_not_configured")
}

// An "all" schedule backs up the websites that exist when it runs, without
// the skipped ones; retention keeps the newest of each target.
func TestScheduleTargetsAndPrune(t *testing.T) {
	m, st := newTestManager(t)
	ctx := context.Background()
	for _, d := range []string{"b.example.com", "a.example.com", "skip.example.com"} {
		if err := st.CreateSite(ctx, &store.Site{Domain: d, SysUser: d[:1] + "_user"}); err != nil {
			t.Fatal(err)
		}
	}
	sc := &store.Schedule{Kind: KindSite, Target: AllTargets, Frequency: Daily, Keep: 2, Skip: []string{"skip.example.com"}}
	if err := st.CreateSchedule(ctx, sc); err != nil {
		t.Fatal(err)
	}
	got, err := m.ScheduleTargets(ctx, sc)
	if err != nil || !slices.Equal(got, []string{"a.example.com", "b.example.com"}) {
		t.Fatalf("targets %v %v", got, err)
	}
	if got, _ := m.ScheduleTargets(ctx, &store.Schedule{Kind: KindSite, Target: "x.example.com"}); !slices.Equal(got, []string{"x.example.com"}) {
		t.Fatalf("one target: %v", got)
	}
	// Three backups of each website, and one made by hand.
	at := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	mk := func(target string, schedule int64, i int) *store.Backup {
		f := filepath.Join(m.dir, KindSite, target, target+"_"+at.Add(time.Duration(i)*time.Hour).Format("20060102-150405")+".tar.gz")
		os.MkdirAll(filepath.Dir(f), 0o700)
		os.WriteFile(f, []byte("x"), 0o600)
		b := &store.Backup{Kind: KindSite, Target: target, File: f, SHA256: "x", ScheduleID: schedule, CreatedAt: at.Add(time.Duration(i) * time.Hour)}
		if err := st.CreateBackup(ctx, b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	var all []*store.Backup
	for i := range 3 {
		all = append(all, mk("a.example.com", sc.ID, i), mk("b.example.com", sc.ID, i))
	}
	manual := mk("a.example.com", 0, 0)
	if err := m.Prune(ctx, sc, testLog{t}); err != nil {
		t.Fatal(err)
	}
	left, _ := st.BackupsBySchedule(ctx, sc.ID)
	if len(left) != 4 {
		t.Fatalf("%d left, want 2 of each website", len(left))
	}
	for _, b := range all[:2] { // the oldest of each
		if _, err := st.BackupByID(ctx, b.ID); err == nil {
			t.Errorf("%s not pruned", b.File)
		}
	}
	if _, err := st.BackupByID(ctx, manual.ID); err != nil {
		t.Fatal("a backup made by hand was pruned")
	}
}

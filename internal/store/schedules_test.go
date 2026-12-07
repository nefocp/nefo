package store

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Schedules keep every few hours, exclude patterns and skips; a schedule
// from before them (migration 32) keeps working as it
// was: daily or weekly, nothing left out.
func TestScheduleFieldsAndMigration(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	sc := &Schedule{Kind: "site", Target: "*", Frequency: "hourly", Hour: 1, EveryHours: 6, Keep: 4, Remote: true,
		Exclude: []string{"wp-content/cache/", "*.log"}, Skip: []string{"old.test"}}
	if err := st.CreateSchedule(ctx, sc); err != nil {
		t.Fatal(err)
	}
	got, err := st.ScheduleByID(ctx, sc.ID)
	if err != nil || got.EveryHours != 6 || !slices.Equal(got.Exclude, sc.Exclude) || !slices.Equal(got.Skip, sc.Skip) || !got.Remote {
		t.Fatalf("%+v %v", got, err)
	}
	for _, b := range []*Backup{
		{Kind: "site", Target: "a.test", File: "/x/a1", SHA256: "a", ScheduleID: sc.ID, CreatedAt: time.Unix(10, 0)},
		{Kind: "site", Target: "b.test", File: "/x/b1", SHA256: "b", ScheduleID: sc.ID, CreatedAt: time.Unix(20, 0)},
		{Kind: "site", Target: "a.test", File: "/x/a2", SHA256: "c", CreatedAt: time.Unix(30, 0)},
	} {
		if err := st.CreateBackup(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	if list, err := st.BackupsBySchedule(ctx, sc.ID); err != nil || len(list) != 2 || list[0].File != "/x/b1" {
		t.Fatalf("by schedule: %+v %v", list, err)
	}

	// A panel from before migration 32. The later migrations run again
	// below: the daemons' ports are undone here with it, and the site_php,
	// docker_registries and site_rules tables are created IF NOT EXISTS.
	i := migrationIndex(t, "ADD COLUMN every_hours")
	if i != len(migrations)-5 || !strings.Contains(migrations[i+1], "IF NOT EXISTS site_php") ||
		migrationIndex(t, "daemons ADD COLUMN ports") != i+2 || !strings.Contains(migrations[i+3], "IF NOT EXISTS docker_registries") ||
		!strings.Contains(migrations[i+4], "IF NOT EXISTS site_rules") {
		t.Fatalf("migration %d is not the last but four: undo the later ones in this test", i+1)
	}
	if _, err := st.db.Exec(`DELETE FROM backup_schedules;` + undoScheduleOptions + undoDaemonPorts + `
		INSERT INTO backup_schedules (kind, target, frequency, hour, weekday, keep, remote, created_at)
			VALUES ('database', 'shop', 'weekly', 2, 3, 5, 0, 1);
		PRAGMA user_version = ` + strconv.Itoa(i)); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if st, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	list, err := st.ListSchedules(ctx)
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	old := list[0]
	if old.Kind != "database" || old.Target != "shop" || old.Frequency != "weekly" || old.Hour != 2 || old.Weekday != 3 || old.Keep != 5 ||
		old.EveryHours != 0 || len(old.Exclude) != 0 || len(old.Skip) != 0 {
		t.Fatalf("old schedule %+v", old)
	}
}

// A deleted website, database or app loses its own schedules, and its name
// leaves the skip lists of the schedules for all of its kind: a later one
// with the same name is backed up again.
func TestDeleteSchedulesForSkip(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	for _, sc := range []*Schedule{
		{Kind: "site", Target: "shop.test", Frequency: "daily", Keep: 3},
		{Kind: "site", Target: "*", Frequency: "daily", Keep: 3, Skip: []string{"old.test", "shop.test", "blog.test"}},
		{Kind: "site", Target: "*", Frequency: "weekly", Keep: 3, Skip: []string{"blog.test"}},
		{Kind: "database", Target: "*", Frequency: "daily", Keep: 3, Skip: []string{"shop.test"}},
	} {
		if err := st.CreateSchedule(ctx, sc); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.DeleteSchedulesFor(ctx, "site", "shop.test"); err != nil {
		t.Fatal(err)
	}
	list, err := st.ListSchedules(ctx)
	if err != nil || len(list) != 3 {
		t.Fatalf("schedules %+v %v", list, err)
	}
	for _, sc := range list {
		var want []string
		switch {
		case sc.Kind == "database":
			want = []string{"shop.test"} // another kind: its own name space
		case sc.Frequency == "daily":
			want = []string{"old.test", "blog.test"}
		default:
			want = []string{"blog.test"}
		}
		if !slices.Equal(sc.Skip, want) {
			t.Errorf("%s %s skip %v, want %v", sc.Kind, sc.Frequency, sc.Skip, want)
		}
	}
	if err := st.DeleteSchedulesFor(ctx, "site", "blog.test"); err != nil {
		t.Fatal(err)
	}
	list, _ = st.ListSchedules(ctx)
	for _, sc := range list {
		if sc.Kind == "site" && slices.Contains(sc.Skip, "blog.test") {
			t.Errorf("blog.test still skipped: %+v", sc)
		}
	}
}

// The rows the newer features keep for a website go with it: its PHP-FPM
// times and its domain expiry opt-out (ON DELETE CASCADE).
func TestSiteRowsGoWithSite(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	site := &Site{Domain: "shop.test", SysUser: "shop_test", PHPVersion: "8.3"}
	if err := st.CreateSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSitePHP(ctx, &SitePHP{SiteID: site.ID, SlowLog: 5}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetDomainIgnored(ctx, site.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteSite(ctx, site.ID); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"site_php", "domain_ignore"} {
		var n int
		if err := st.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s: %d rows after the site went (%v)", table, n, err)
		}
	}
}

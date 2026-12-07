package store

import (
	"context"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"
)

// undoMetricsIO undoes the migration that added disk I/O, swap and span to
// the monitoring history and the domain expiry tables, for the tests that
// run the later migrations again on an older database.
const undoMetricsIO = ` ALTER TABLE metrics DROP COLUMN span; ALTER TABLE metrics DROP COLUMN disk_rd;
	ALTER TABLE metrics DROP COLUMN disk_wr; ALTER TABLE metrics DROP COLUMN disk_rio; ALTER TABLE metrics DROP COLUMN disk_wio;
	ALTER TABLE metrics DROP COLUMN iowait; ALTER TABLE metrics DROP COLUMN swap_used; ALTER TABLE metrics DROP COLUMN swap_total;
	DROP TABLE domain_expiry; DROP TABLE domain_ignore;`

func fp(v float64) *float64 { return &v }

func openTest(t *testing.T) *Store {
	t.Helper()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

// A database from 0.26.0 keeps its samples: the new columns are NULL in
// them, and they read as before.
func TestMetricsMigration(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	i := migrationIndex(t, "ADD COLUMN disk_rd")
	// The later migrations run again below: the schedules' every_hours and
	// the daemons' ports are undone here with it, and the dns_accounts,
	// site_php, docker_registries and site_rules tables are created IF NOT
	// EXISTS.
	if i != len(migrations)-7 || !strings.Contains(migrations[i+1], "IF NOT EXISTS dns_accounts") ||
		migrationIndex(t, "ADD COLUMN every_hours") != i+2 || !strings.Contains(migrations[i+3], "IF NOT EXISTS site_php") ||
		migrationIndex(t, "daemons ADD COLUMN ports") != i+4 || !strings.Contains(migrations[i+5], "IF NOT EXISTS docker_registries") ||
		!strings.Contains(migrations[i+6], "IF NOT EXISTS site_rules") {
		t.Fatalf("migration %d is not the last but six: undo the later ones in this test", i+1)
	}
	if _, err := st.db.Exec(undoMetricsIO + undoScheduleOptions + undoDaemonPorts); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Minute)
	if _, err := st.db.Exec(`INSERT INTO metrics (ts, cpu, mem, disk, load1, net_rx, net_tx) VALUES (?, 10, 20, 30, 0.5, 100, 200), (?, 30, 40, 30, 1.5, NULL, NULL)`,
		now.Add(-2*time.Minute).Unix(), now.Add(-time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`PRAGMA user_version = ` + strconv.Itoa(i)); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if st, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	pts, err := st.Metrics(ctx, now.Add(-time.Hour), time.Minute)
	if err != nil || len(pts) != 2 {
		t.Fatalf("points: %+v, %v", pts, err)
	}
	p := pts[0]
	if p.CPU != 10 || p.Mem != 20 || p.NetRx == nil || *p.NetRx != 100 || p.DiskRead != nil || p.SwapUsed != nil || p.IOWait != nil {
		t.Errorf("old sample: %+v", p)
	}
	if pts[1].NetRx != nil {
		t.Errorf("old sample without traffic: %+v", pts[1])
	}
	if rx, tx, err := st.NetTotals(ctx, now.Add(-time.Hour)); err != nil || rx != 6000 || tx != 12000 {
		t.Errorf("totals of old samples: %v %v %v", rx, tx, err)
	}
	// A new sample next to the old ones.
	if err := st.AddMetric(ctx, Metric{Time: now, CPU: 50, Mem: 50, Disk: 30, DiskRead: fp(1024), DiskWrite: fp(2048), DiskRIO: fp(1), DiskWIO: fp(2),
		IOWait: fp(3), SwapUsed: fp(0), SwapTotal: fp(0)}); err != nil {
		t.Fatal(err)
	}
	pts, _ = st.Metrics(ctx, now.Add(-time.Hour), time.Hour)
	if len(pts) < 1 {
		t.Fatal("no points")
	}
	last := pts[len(pts)-1]
	if last.DiskRead == nil || *last.DiskRead != 1024 || last.SwapTotal == nil || *last.SwapTotal != 0 {
		t.Errorf("hour bucket: %+v", last)
	}
}

func TestDownsampleMetrics(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	base := time.Unix(1_800_000_000/3600*3600, 0) // a whole hour
	// 10 minutes of samples; minute 7 is missing (the server was off) and
	// the disk counters are known from minute 2 on.
	for m := range 10 {
		if m == 7 {
			continue
		}
		mt := Metric{Time: base.Add(time.Duration(m) * time.Minute), CPU: float64(m * 10), Mem: 50, Disk: 40, Load1: 1,
			NetRx: fp(float64(m)), NetTx: fp(1)}
		if m >= 2 {
			mt.DiskRead, mt.DiskWrite, mt.DiskRIO, mt.DiskWIO, mt.IOWait = fp(100), fp(float64(m)), fp(1), fp(1), fp(2)
			mt.SwapUsed, mt.SwapTotal = fp(1<<20), fp(4<<20)
		}
		if err := st.AddMetric(ctx, mt); err != nil {
			t.Fatal(err)
		}
	}
	rxBefore, _, _ := st.NetTotals(ctx, base)
	// Rows before minute 8 (rounded down to 5 minutes: before minute 5)
	// become one 5-minute row; minutes 5-9 stay.
	removed, err := st.DownsampleMetrics(ctx, base.Add(8*time.Minute), 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 4 {
		t.Errorf("removed %d rows, want 4", removed)
	}
	pts, _ := st.Metrics(ctx, base, time.Minute)
	if len(pts) != 5 { // the average, and minutes 5, 6, 8, 9
		t.Fatalf("%d points: %+v", len(pts), pts)
	}
	a := pts[0]
	if !a.Time.Equal(base) || !near(a.CPU, 20) || a.DiskRead == nil || !near(*a.DiskRead, 100) || !near(*a.DiskWrite, 3) || !near(*a.NetRx, 2) {
		t.Errorf("5-minute average: %+v (rd %v wr %v)", a, deref(a.DiskRead), deref(a.DiskWrite))
	}
	// Again: nothing changes.
	if removed, err := st.DownsampleMetrics(ctx, base.Add(8*time.Minute), 5*time.Minute); err != nil || removed != 0 {
		t.Errorf("second run removed %d, %v", removed, err)
	}
	// The bytes in the range stay the same: rows weigh their seconds.
	if rx, _, _ := st.NetTotals(ctx, base); !near(rx, rxBefore) {
		t.Errorf("rx total %v after, %v before", rx, rxBefore)
	}
	// The whole hour into one row: the 5-minute row weighs 5 samples, the
	// others one each, so the average is that of the 9 samples.
	if _, err := st.DownsampleMetrics(ctx, base.Add(2*time.Hour), time.Hour); err != nil {
		t.Fatal(err)
	}
	pts, _ = st.Metrics(ctx, base, time.Minute)
	want := (0 + 10 + 20 + 30 + 40 + 50 + 60 + 80 + 90) / 9.0
	if len(pts) != 1 || !near(pts[0].CPU, want) {
		t.Fatalf("hour: %+v, want cpu %v", pts, want)
	}
	// Disk I/O averages the samples that had it; the 5-minute row's value
	// (the average of its 3 samples that had one) counts for its whole 5
	// minutes: rows don't keep a span per column.
	if wr := deref(pts[0].DiskWrite); !near(wr, (3*300+(5+6+8+9)*60)/540.0) {
		t.Errorf("hour write rate %v", wr)
	}
	if rx, _, _ := st.NetTotals(ctx, base); !near(rx, rxBefore) {
		t.Errorf("rx total %v after the hour, %v before", rx, rxBefore)
	}
	if p, err := st.MetricSummary(ctx, base); err != nil || p.Seconds != 9*60 || !near(p.CPUAvg, want) || !near(p.CPUMax, want) || p.MemAvg != 50 {
		t.Errorf("summary %+v %v", p, err)
	}
	if _, err := st.DownsampleMetrics(ctx, base, time.Minute); err == nil {
		t.Error("a one-minute step: accepted")
	}
}

func deref(p *float64) float64 {
	if p == nil {
		return math.NaN()
	}
	return *p
}

// TestMetricsRetentionSize fills 90 days of samples as the monitor keeps
// them with each retention (raw for 7 days, 5-minute averages to 30 days,
// hourly to 90), and logs the database space and the time of a 90-day
// chart. Run with -v to see them.
func TestMetricsRetentionSize(t *testing.T) {
	if testing.Short() {
		t.Skip("fills 90 days of samples")
	}
	ctx := context.Background()
	st := openTest(t)
	now := time.Unix(1_800_000_000, 0)
	tx, err := st.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	stmt, err := tx.Prepare(`INSERT INTO metrics (ts, span, cpu, mem, disk, load1, net_rx, net_tx, disk_rd, disk_wr, disk_rio, disk_wio, iowait, swap_used, swap_total)
		VALUES (?, 60, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		t.Fatal(err)
	}
	start := now.Add(-90 * 24 * time.Hour)
	n := 0
	for ts := start; ts.Before(now); ts = ts.Add(time.Minute) {
		f := float64(ts.Unix() % 997)
		if _, err := stmt.Exec(ts.Unix(), f/10, 40+f/50, 55.5, f/400, f*123.4, f*45.6, f*812.7, f*3001.9, f/7, f/3, f/100, 812e6+f*1000, 2147483648); err != nil {
			t.Fatal(err)
		}
		n++
	}
	stmt.Close()
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	rows, raw, _ := metricsSize(ctx, st)
	t.Logf("90 days of one-minute samples: %d rows, %.1f MB (%.0f bytes a row)", rows, float64(raw)/(1<<20), float64(raw)/float64(rows))
	for _, step := range []struct {
		age  time.Duration
		step time.Duration
	}{{7 * 24 * time.Hour, 5 * time.Minute}, {30 * 24 * time.Hour, time.Hour}} {
		t0 := time.Now()
		removed, err := st.DownsampleMetrics(ctx, now.Add(-step.age), step.step)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("downsample older than %v into %v: %d rows removed in %v", step.age, step.step, removed, time.Since(t0).Round(time.Millisecond))
	}
	if _, err := st.db.Exec(`VACUUM`); err != nil {
		t.Fatal(err)
	}
	rows, size, _ := metricsSize(ctx, st)
	t.Logf("90-day retention: %d rows, %.2f MB", rows, float64(size)/(1<<20))
	for _, days := range []int{7, 30} {
		var r int64
		st.db.QueryRow(`SELECT COUNT(*) FROM metrics WHERE ts >= ?`, now.Add(-time.Duration(days)*24*time.Hour).Unix()).Scan(&r)
		t.Logf("%d-day retention: %d rows, about %.2f MB", days, r, float64(size)*float64(r)/float64(rows)/(1<<20))
	}
	t0 := time.Now()
	pts, err := st.Metrics(ctx, now.Add(-90*24*time.Hour), 90*24*time.Hour/240)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("90-day chart: %d points in %v", len(pts), time.Since(t0).Round(time.Millisecond))
	if len(pts) < 230 || len(pts) > 242 {
		t.Errorf("90-day chart: %d points", len(pts))
	}
	t0 = time.Now()
	if _, err := st.Metrics(ctx, now.Add(-24*time.Hour), 24*time.Hour/240); err != nil {
		t.Fatal(err)
	}
	t.Logf("24-hour chart: %v", time.Since(t0).Round(time.Millisecond))
	_ = n
}

// TestDownsampleCanceled: a compaction cut short (the panel stops) leaves
// the history as it was; the next one does the whole work.
func TestDownsampleCanceled(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	base := time.Unix(1_800_000_000/3600*3600, 0)
	for m := range 120 {
		st.AddMetric(ctx, Metric{Time: base.Add(time.Duration(m) * time.Minute), CPU: 50, Mem: 50, Disk: 50})
	}
	count := func() int {
		var n int
		st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM metrics`).Scan(&n)
		return n
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := st.DownsampleMetrics(stopped, base.Add(2*time.Hour), 5*time.Minute); err == nil {
		t.Error("no error with a stopped context")
	}
	if err := st.PurgeMetricsBefore(stopped, base.Add(time.Hour)); err == nil {
		t.Error("purge: no error with a stopped context")
	}
	if n := count(); n != 120 {
		t.Fatalf("%d rows after a stopped compaction, want the 120", n)
	}
	if removed, err := st.DownsampleMetrics(ctx, base.Add(2*time.Hour), 5*time.Minute); err != nil || removed != 96 || count() != 24 {
		t.Errorf("then: removed %d, %d rows, %v", removed, count(), err)
	}
}

// TestDownsampleByDay: a downsample over several days works one day at a
// time; one stopped after a day (the panel stops between two days) and
// then run again gives the same history as one run straight through.
func TestDownsampleByDay(t *testing.T) {
	ctx := context.Background()
	day := time.Unix(1_800_000_000/86400*86400, 0) // a UTC midnight
	start := day.Add(-2 * time.Hour)               // 22:00 the day before
	fill := func(st *Store) {                      // 3 days of one-minute samples
		tx, err := st.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		for m := range 3 * 24 * 60 {
			ts := start.Add(time.Duration(m) * time.Minute).Unix()
			cpu := float64(ts/60%97) / 2
			if _, err := tx.Exec(`INSERT INTO metrics (ts, span, cpu, mem, disk, load1, net_rx) VALUES (?, 60, ?, 40, 30, 1, ?)`, ts, cpu, cpu*1000); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	dump := func(st *Store) string {
		rows, err := st.db.QueryContext(ctx, `SELECT ts, span, cpu, net_rx FROM metrics ORDER BY ts`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var b []byte
		for rows.Next() {
			var ts, span int64
			var cpu, rx float64
			rows.Scan(&ts, &span, &cpu, &rx)
			b = strconv.AppendInt(b, ts, 10)
			b = append(b, ' ')
			b = strconv.AppendInt(b, span, 10)
			b = append(b, ' ')
			b = strconv.AppendFloat(b, cpu, 'g', 12, 64)
			b = append(b, ' ')
			b = strconv.AppendFloat(b, rx, 'g', 12, 64)
			b = append(b, '\n')
		}
		return string(b)
	}
	before := start.Add(60*time.Hour + 7*time.Minute) // in the third day, not a whole step

	once := openTest(t)
	fill(once)
	removed, err := once.DownsampleMetrics(ctx, before, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	// 60 hours and 5 minutes of whole 5-minute steps, 5 rows each
	if want := (60*12 + 1) * 4; removed != want {
		t.Errorf("removed %d rows, want %d", removed, want)
	}

	twice := openTest(t)
	fill(twice)
	first, err := twice.DownsampleMetrics(ctx, day, 5*time.Minute) // only the 2 hours of the first day
	if err != nil || first != 2*12*4 {
		t.Fatalf("first day: removed %d, %v", first, err)
	}
	rest, err := twice.DownsampleMetrics(ctx, before, 5*time.Minute)
	if err != nil || first+rest != removed {
		t.Errorf("then: removed %d + %d, want %d in all (%v)", first, rest, removed, err)
	}
	if a, b := dump(once), dump(twice); a != b {
		t.Error("the history differs from one run straight through")
	}
	// The hourly step too, from the 5-minute rows: the same both ways.
	for _, st := range []*Store{once, twice} {
		if _, err := st.DownsampleMetrics(ctx, before, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	if a, b := dump(once), dump(twice); a != b || strings.Count(a, " 3600 ") != 60 {
		t.Errorf("hourly: %d hourly rows; same both ways: %v", strings.Count(a, " 3600 "), a == b)
	}
	if _, err := once.DownsampleMetrics(ctx, before, 7*time.Minute); err == nil {
		t.Error("a 7-minute step (not a part of a day): accepted")
	}
}

// metricsSize returns the rows of the monitoring history and the bytes they
// take in the database file (SQLite's dbstat table, or an estimate).
func metricsSize(ctx context.Context, s *Store) (rows int64, bytes int64, err error) {
	if err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM metrics`).Scan(&rows); err != nil {
		return 0, 0, err
	}
	if s.db.QueryRowContext(ctx, `SELECT SUM(pgsize) FROM dbstat WHERE name = 'metrics'`).Scan(&bytes) != nil {
		bytes = rows * 110
	}
	return rows, bytes, nil
}

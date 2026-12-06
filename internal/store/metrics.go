package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Metric is one sample of the server's load, in percent.
type Metric struct {
	Time  time.Time `json:"t"`
	CPU   float64   `json:"cpu"`
	Mem   float64   `json:"mem"`
	Disk  float64   `json:"disk"`
	Load1 float64   `json:"load1"`
	// NetRx and NetTx are the bytes per second received and sent by the
	// server's internet-facing interfaces, averaged over the sample's minute.
	// They are nil when unknown (older samples, or no /proc/net/dev).
	NetRx *float64 `json:"rx,omitempty"`
	NetTx *float64 `json:"tx,omitempty"`
	// DiskRead and DiskWrite are the bytes per second read from and written
	// to the server's disks, DiskRIO and DiskWIO the read and write requests
	// per second (IOPS), IOWait the share of the time the CPUs waited for
	// the disks with nothing else to do (percent), all over the sample's
	// minute. SwapUsed and SwapTotal are in bytes. Each is nil when unknown
	// (samples from before 0.27, a server without /proc/diskstats).
	DiskRead  *float64 `json:"rd,omitempty"`
	DiskWrite *float64 `json:"wr,omitempty"`
	DiskRIO   *float64 `json:"rio,omitempty"`
	DiskWIO   *float64 `json:"wio,omitempty"`
	IOWait    *float64 `json:"iowait,omitempty"`
	SwapUsed  *float64 `json:"swap,omitempty"`
	SwapTotal *float64 `json:"swap_total,omitempty"`
	// Span is the seconds the row covers: 60 for a sample, more for an
	// average that replaced older samples (DownsampleMetrics). 0 means 60.
	Span int `json:"-"`
}

// metricCols are the columns of a Metric after ts and span, in the order
// of scanDest and values.
var metricCols = []string{"cpu", "mem", "disk", "load1", "net_rx", "net_tx",
	"disk_rd", "disk_wr", "disk_rio", "disk_wio", "iowait", "swap_used", "swap_total"}

// nullable reports which of metricCols may be NULL (the first four never are).
func nullable(i int) bool { return i >= 4 }

// scanDest returns where Scan puts the columns of metricCols: the values
// of m, and NullFloat64s for the nullable ones, which the returned func
// copies into m after the Scan.
func (m *Metric) scanDest() ([]any, func()) {
	n := make([]sql.NullFloat64, len(metricCols)-4)
	dest := []any{&m.CPU, &m.Mem, &m.Disk, &m.Load1}
	for i := range n {
		dest = append(dest, &n[i])
	}
	return dest, func() {
		ptrs := []**float64{&m.NetRx, &m.NetTx, &m.DiskRead, &m.DiskWrite, &m.DiskRIO, &m.DiskWIO, &m.IOWait, &m.SwapUsed, &m.SwapTotal}
		for i, p := range ptrs {
			if n[i].Valid {
				v := n[i].Float64
				*p = &v
			}
		}
		// Rx and tx come together, as before.
		if m.NetRx == nil || m.NetTx == nil {
			m.NetRx, m.NetTx = nil, nil
		}
	}
}

func (m *Metric) values() []any {
	return []any{m.CPU, m.Mem, m.Disk, m.Load1, m.NetRx, m.NetTx, m.DiskRead, m.DiskWrite, m.DiskRIO, m.DiskWIO, m.IOWait, m.SwapUsed, m.SwapTotal}
}

// AddMetric stores a sample.
func (s *Store) AddMetric(ctx context.Context, m Metric) error {
	span := m.Span
	if span <= 0 {
		span = 60
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO metrics (ts, span, `+strings.Join(metricCols, ", ")+`) VALUES (?, ?`+
			strings.Repeat(", ?", len(metricCols))+`)`,
		append([]any{m.Time.Unix(), span}, m.values()...)...)
	return err
}

// averages is the SELECT list of the averages of metricCols over a group
// of rows, each row weighing the seconds it covers (span), so that a mix of
// one-minute samples and older 5-minute or hourly averages averages right.
// A nullable column averages its known values only, and is NULL when it
// has none (SQLite divides by zero into NULL).
func averages() string {
	parts := make([]string, len(metricCols))
	for i, c := range metricCols {
		if nullable(i) {
			parts[i] = fmt.Sprintf("SUM(%s * span) / SUM(span * (%s IS NOT NULL))", c, c)
		} else {
			parts[i] = fmt.Sprintf("SUM(%s * span) / SUM(span)", c)
		}
	}
	return strings.Join(parts, ", ")
}

// Metrics returns the samples since t, averaged into buckets of step so a
// chart gets a manageable number of points.
func (s *Store) Metrics(ctx context.Context, since time.Time, step time.Duration) ([]Metric, error) {
	sec := int64(step / time.Second)
	if sec < 60 {
		sec = 60
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT (ts / ?) * ?, `+averages()+` FROM metrics WHERE ts >= ? GROUP BY ts / ? ORDER BY 1`,
		sec, sec, since.Unix(), sec)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Metric{}
	for rows.Next() {
		var m Metric
		var ts int64
		dest, set := m.scanDest()
		if err := rows.Scan(append([]any{&ts}, dest...)...); err != nil {
			return nil, err
		}
		set()
		m.Time = time.Unix(ts, 0)
		out = append(out, m)
	}
	return out, rows.Err()
}

// NetTotals returns the bytes received and sent since t: each row's rate
// times the seconds it covers (about one minute for a sample).
func (s *Store) NetTotals(ctx context.Context, since time.Time) (rx, tx float64, err error) {
	var r, t sql.NullFloat64
	err = s.db.QueryRowContext(ctx,
		`SELECT SUM(net_rx * span), SUM(net_tx * span) FROM metrics WHERE ts >= ?`, since.Unix()).Scan(&r, &t)
	return r.Float64, t.Float64, err
}

// MetricSummary is the average and highest CPU and memory use since a
// time (for the daily report), and how many seconds the rows cover.
type MetricSummary struct {
	CPUAvg, CPUMax, MemAvg, MemMax float64
	Seconds                        int64
}

// MetricSummary sums up the history since t. Rows that average older
// samples hold averages, so their highest values are lower than the real
// ones.
func (s *Store) MetricSummary(ctx context.Context, since time.Time) (MetricSummary, error) {
	var m MetricSummary
	var ca, cm, ma, mm sql.NullFloat64
	var sec sql.NullInt64
	err := s.db.QueryRowContext(ctx,
		`SELECT SUM(cpu * span) / SUM(span), MAX(cpu), SUM(mem * span) / SUM(span), MAX(mem), SUM(span)
		 FROM metrics WHERE ts >= ?`, since.Unix()).Scan(&ca, &cm, &ma, &mm, &sec)
	m.CPUAvg, m.CPUMax, m.MemAvg, m.MemMax, m.Seconds = ca.Float64, cm.Float64, ma.Float64, mm.Float64, sec.Int64
	return m, err
}

// PurgeMetricsBefore removes samples older than t.
func (s *Store) PurgeMetricsBefore(ctx context.Context, t time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM metrics WHERE ts < ?`, t.Unix())
	return err
}

// DownsampleMetrics replaces the rows older than before by one row per
// step (5 minutes, an hour): the average of the rows it replaces, each
// weighing the seconds it covers, at the start of the step, covering the
// sum of their seconds. Steps that already hold a single row are left as
// they are, so running it again changes nothing. before is rounded down to
// a whole step, so no step is cut in two. It returns the rows removed.
//
// It works one day (UTC) at a time, each in its own transaction: the panel
// has a single database connection, so other requests get in between the
// days of a long compaction, and one cut short (the panel stops) leaves
// whole days done and the others as they were, for the next run.
func (s *Store) DownsampleMetrics(ctx context.Context, before time.Time, step time.Duration) (int, error) {
	const day = 86400
	sec := int64(step / time.Second)
	if sec <= 60 || day%sec != 0 {
		return 0, fmt.Errorf("downsample step %s: not a part of a day", step)
	}
	end := before.Unix() / sec * sec
	// The days with a step of more than one row: the only ones to rewrite.
	rows, err := s.db.QueryContext(ctx,
		`SELECT DISTINCT b / ? FROM (SELECT (ts / ?) * ? AS b FROM metrics WHERE ts < ? GROUP BY ts / ? HAVING COUNT(*) > 1) ORDER BY 1`,
		day, sec, sec, end, sec)
	if err != nil {
		return 0, err
	}
	var days []int64
	for rows.Next() {
		var d int64
		if err := rows.Scan(&d); err != nil {
			rows.Close()
			return 0, err
		}
		days = append(days, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	removed := 0
	for _, d := range days {
		n, err := s.downsampleRange(ctx, d*day, min(d*day+day, end), sec)
		removed += n
		if err != nil {
			return removed, err
		}
	}
	return removed, nil
}

// downsampleRange downsamples the rows from from to to (whole steps of sec
// seconds) in one transaction.
func (s *Store) downsampleRange(ctx context.Context, from, to, sec int64) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx,
		`SELECT (ts / ?) * ?, COUNT(*), SUM(span), `+averages()+`
		 FROM metrics WHERE ts >= ? AND ts < ? GROUP BY ts / ? HAVING COUNT(*) > 1`, sec, sec, from, to, sec)
	if err != nil {
		return 0, err
	}
	var buckets []Metric
	removed := 0
	for rows.Next() {
		var m Metric
		var ts int64
		var n int
		dest, set := m.scanDest()
		if err := rows.Scan(append([]any{&ts, &n, &m.Span}, dest...)...); err != nil {
			rows.Close()
			return 0, err
		}
		set()
		m.Time = time.Unix(ts, 0)
		buckets = append(buckets, m)
		removed += n - 1
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	del, err := tx.PrepareContext(ctx, `DELETE FROM metrics WHERE ts >= ? AND ts < ?`)
	if err != nil {
		return 0, err
	}
	defer del.Close()
	ins, err := tx.PrepareContext(ctx, `INSERT INTO metrics (ts, span, `+strings.Join(metricCols, ", ")+`) VALUES (?, ?`+
		strings.Repeat(", ?", len(metricCols))+`)`)
	if err != nil {
		return 0, err
	}
	defer ins.Close()
	for _, m := range buckets {
		ts := m.Time.Unix()
		if _, err := del.ExecContext(ctx, ts, ts+sec); err != nil {
			return 0, err
		}
		if _, err := ins.ExecContext(ctx, append([]any{ts, m.Span}, m.values()...)...); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return removed, nil
}

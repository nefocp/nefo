package monitor

import (
	"context"
	"log/slog"
	"math"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/system"
	"github.com/nefocp/nefo/internal/usererr"
)

// fakeCounters are kernel counters that a test moves forward.
type fakeCounters struct {
	net   map[string]system.NetCounter
	disk  map[string]system.DiskCounter
	cpu   system.CPUTimes
	cpuOK bool
}

func (f *fakeCounters) counters() counters {
	return counters{
		net:  func() map[string]system.NetCounter { return f.net },
		disk: func() map[string]system.DiskCounter { return f.disk },
		cpu:  func() (system.CPUTimes, bool) { return f.cpu, f.cpuOK },
	}
}

func TestSampler(t *testing.T) {
	f := &fakeCounters{
		net:   map[string]system.NetCounter{"eth0": {Rx: 1000, Tx: 1000}},
		disk:  map[string]system.DiskCounter{"vda": {Reads: 10, Writes: 10, ReadBytes: 4096, WriteBytes: 4096}},
		cpu:   system.CPUTimes{Idle: 1000, IOWait: 0, Total: 1000},
		cpuOK: true,
	}
	m := &Monitor{read: f.counters()}
	t0 := time.Unix(1_800_000_000, 0)
	smp := m.newSampler(t0)
	st := system.Stats{Supported: true, CPUPercent: 3, MemTotal: 1000, MemUsed: 250, DiskTotal: 100, DiskUsed: 50, SwapTotal: 2 << 30, SwapUsed: 1 << 20}

	// A minute later: 60 MB written, 600 write requests; the CPUs were busy
	// 25% of the time and waited for the disk 10%.
	f.net = map[string]system.NetCounter{"eth0": {Rx: 1000 + 60*100, Tx: 1000 + 60*50}}
	f.disk = map[string]system.DiskCounter{"vda": {Reads: 10, Writes: 610, ReadBytes: 4096, WriteBytes: 4096 + 60<<20}}
	f.cpu = system.CPUTimes{Idle: 1000 + 3900, IOWait: 600, Total: 1000 + 6000}
	mt := smp.sample(st, t0.Add(time.Minute))
	if mt.Mem != 25 || mt.Disk != 50 || math.Abs(mt.CPU-25) > 1e-9 {
		t.Errorf("sample %+v", mt)
	}
	if mt.IOWait == nil || math.Abs(*mt.IOWait-10) > 1e-9 {
		t.Errorf("iowait %v", mt.IOWait)
	}
	if mt.DiskWrite == nil || *mt.DiskWrite != float64(1<<20) || *mt.DiskWIO != 10 || *mt.DiskRead != 0 || *mt.DiskRIO != 0 {
		t.Errorf("disk %v %v %v %v", *mt.DiskRead, *mt.DiskWrite, *mt.DiskRIO, *mt.DiskWIO)
	}
	if mt.NetRx == nil || *mt.NetRx != 100 || *mt.NetTx != 50 {
		t.Errorf("net %v %v", mt.NetRx, mt.NetTx)
	}
	if mt.SwapUsed == nil || *mt.SwapUsed != 1<<20 || *mt.SwapTotal != 2<<30 {
		t.Errorf("swap %v %v", mt.SwapUsed, mt.SwapTotal)
	}

	// /proc/stat unreadable: Stats' CPU, no I/O wait; no disks: unknown,
	// not zero.
	f.cpuOK = false
	f.disk = map[string]system.DiskCounter{}
	mt = smp.sample(st, t0.Add(2*time.Minute))
	if mt.CPU != 3 || mt.IOWait != nil || mt.DiskRead != nil || mt.DiskWrite != nil {
		t.Errorf("without counters: %+v", mt)
	}
	// They come back: the first reading has nothing to compare with.
	f.cpuOK = true
	f.disk = map[string]system.DiskCounter{"vda": {Reads: 20}}
	mt = smp.sample(st, t0.Add(3*time.Minute))
	if mt.IOWait != nil || mt.DiskRead != nil || mt.CPU != 3 {
		t.Errorf("first reading again: %+v", mt)
	}
}

func TestRetention(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Unix(1_800_000_000/3600*3600, 0)
	m := &Monitor{store: st, log: slog.New(slog.DiscardHandler), now: func() time.Time { return now }}
	if d := m.Retention(ctx); d != 7 {
		t.Fatalf("default %d", d)
	}
	day := 24 * time.Hour
	// Samples: every 10 minutes in the last 7 days, every minute the day
	// before, every 30 minutes before that, for 100 days (fewer than one a
	// minute, to keep the test quick).
	for _, r := range []struct{ from, to, every time.Duration }{
		{100 * day, 8 * day, 30 * time.Minute}, {8 * day, 7 * day, time.Minute}, {7 * day, 0, 10 * time.Minute},
	} {
		for ts := now.Add(-r.from); ts.Before(now.Add(-r.to)); ts = ts.Add(r.every) {
			st.AddMetric(ctx, store.Metric{Time: ts, CPU: 50, Mem: 50, Disk: 50})
		}
	}
	count := func(from, to time.Duration) int {
		pts, _ := st.Metrics(ctx, now.Add(-from), time.Minute)
		c := 0
		for _, p := range pts {
			if !p.Time.Before(now.Add(-from)) && p.Time.Before(now.Add(-to)) {
				c++
			}
		}
		return c
	}
	if err := m.SetRetention(ctx, 90); err != nil {
		t.Fatal(err)
	}
	m.compactor.wg.Wait() // the compaction runs in the background
	if m.Retention(ctx) != 90 {
		t.Fatal("not saved")
	}
	if c := count(7*day, 0); c != 7*24*6 {
		t.Errorf("last 7 days: %d rows, want them all", c)
	}
	if c := count(8*day, 7*day); c != 24*12 {
		t.Errorf("7 to 8 days: %d rows, want one per 5 minutes", c)
	}
	if c := count(30*day, 8*day); c != 22*24*2 {
		// 30-minute samples: each 5-minute step holds one or none.
		t.Errorf("8 to 30 days: %d rows", c)
	}
	if c := count(90*day, 30*day); c != 60*24 {
		t.Errorf("30 to 90 days: %d rows, want one an hour", c)
	}
	if c := count(101*day, 90*day); c != 0 {
		t.Errorf("older than 90 days: %d rows", c)
	}
	// Shorter: the older history goes at once.
	if err := m.SetRetention(ctx, 30); err != nil {
		t.Fatal(err)
	}
	m.compactor.wg.Wait()
	if c := count(91*day, 30*day); c != 0 {
		t.Errorf("after 30: %d rows older than 30 days", c)
	}
	if err := m.SetRetention(ctx, 7); err != nil {
		t.Fatal(err)
	}
	m.compactor.wg.Wait()
	if c, all := count(31*day, 7*day), count(31*day, 0); c != 0 || all != 7*24*6 {
		t.Errorf("after 7: %d older rows, %d in all", c, all)
	}
	for _, bad := range []int{0, 1, 14, 365, -7} {
		var ue *usererr.Error
		if err := m.SetRetention(ctx, bad); err == nil || !asUserErr(err, &ue) || ue.Code != "invalid_retention" {
			t.Errorf("%d days: %v", bad, err)
		}
	}
}

func asUserErr(err error, ue **usererr.Error) bool {
	e, ok := err.(*usererr.Error)
	if ok {
		*ue = e
	}
	return ok
}

// TestCompactBackground: saving the retention answers at once, the
// compaction runs in the background, never two at once; a request while
// one runs makes it run once more, and a stop ends it.
func TestCompactBackground(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m := &Monitor{store: st, log: slog.New(slog.DiscardHandler), now: time.Now}
	var running, most, runs atomic.Int32
	release := make(chan struct{})
	started := make(chan struct{}, 10)
	m.compactor.hook = func(ctx context.Context, now time.Time) error {
		n := running.Add(1)
		defer running.Add(-1)
		if n > most.Load() {
			most.Store(n)
		}
		runs.Add(1)
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil
	}
	if err := m.SetRetention(ctx, 30); err != nil { // must not wait for the blocked compaction
		t.Fatal(err)
	}
	<-started
	if m.Retention(ctx) != 30 {
		t.Fatal("not saved")
	}
	// The hourly compaction and two more choices while it runs: one more run.
	m.requestCompact()
	m.SetRetention(ctx, 90)
	m.SetRetention(ctx, 7)
	release <- struct{}{}
	<-started
	release <- struct{}{}
	m.compactor.wg.Wait()
	if runs.Load() != 2 || most.Load() != 1 {
		t.Errorf("%d runs, %d at once", runs.Load(), most.Load())
	}
	if m.Retention(ctx) != 7 {
		t.Error("the last choice is not saved")
	}
	// The panel stops during a compaction: it ends, and the one asked
	// meanwhile doesn't start.
	stop, cancel := context.WithCancel(ctx)
	m.compactor.ctx = stop
	m.requestCompact()
	<-started
	m.requestCompact()
	cancel()
	m.compactor.wg.Wait()
	if runs.Load() != 3 || running.Load() != 0 {
		t.Errorf("after the stop: %d runs, %d running", runs.Load(), running.Load())
	}
}

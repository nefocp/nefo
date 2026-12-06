package monitor

// The monitoring history: what each one-minute sample holds, and how long
// the samples are kept (the retention setting), with older samples
// averaged into 5-minute and hourly rows so the database stays small.

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/system"
	"github.com/nefocp/nefo/internal/usererr"
)

// counters reads the kernel's cumulative counters; tests replace them.
type counters struct {
	net  func() map[string]system.NetCounter
	disk func() map[string]system.DiskCounter
	cpu  func() (system.CPUTimes, bool)
}

func systemCounters() counters {
	return counters{net: system.NetCounters, disk: system.DiskCounters, cpu: system.ReadCPUTimes}
}

// sampler turns the counters into rates over each minute. It keeps the
// previous reading of each; a reading that failed starts over.
type sampler struct {
	read   counters
	net    map[string]system.NetCounter
	netAt  time.Time
	disk   map[string]system.DiskCounter
	diskAt time.Time
	cpu    system.CPUTimes
	cpuOK  bool
}

func (m *Monitor) newSampler(now time.Time) *sampler {
	s := &sampler{read: m.read}
	s.net, s.netAt = s.read.net(), now
	s.disk, s.diskAt = s.read.disk(), now
	s.cpu, s.cpuOK = s.read.cpu()
	return s
}

// sample makes the minute's sample from the live stats and the counters.
// CPU use is the average over the minute (from /proc/stat), not the last
// few seconds Stats measured: the dashboard's own refreshes then don't
// shorten it. The first sample, with nothing to compare, takes Stats' CPU
// and leaves the rates unknown.
func (s *sampler) sample(st system.Stats, now time.Time) store.Metric {
	mt := store.Metric{Time: now, CPU: st.CPUPercent, Mem: pct(st.MemUsed, st.MemTotal), Disk: pct(st.DiskUsed, st.DiskTotal), Load1: st.Load1}
	if cur, ok := s.read.cpu(); ok {
		if s.cpuOK {
			if busy, wait, ok := system.CPUBusy(s.cpu, cur); ok {
				mt.CPU, mt.IOWait = busy, &wait
			}
		}
		s.cpu, s.cpuOK = cur, true
	} else {
		s.cpuOK = false
	}
	if cur := s.read.net(); cur != nil {
		if s.net != nil {
			rx, tx := system.NetRate(s.net, cur, now.Sub(s.netAt))
			mt.NetRx, mt.NetTx = &rx, &tx
		}
		s.net, s.netAt = cur, now
	}
	// No disk at all (a container that shows none): unknown, not zero.
	if cur := s.read.disk(); len(cur) > 0 {
		if len(s.disk) > 0 {
			rd, wr, rio, wio := system.DiskRate(s.disk, cur, now.Sub(s.diskAt))
			mt.DiskRead, mt.DiskWrite, mt.DiskRIO, mt.DiskWIO = &rd, &wr, &rio, &wio
		}
		s.disk, s.diskAt = cur, now
	} else {
		s.disk = nil
	}
	if st.Supported {
		used, total := float64(st.SwapUsed), float64(st.SwapTotal)
		mt.SwapUsed, mt.SwapTotal = &used, &total
	}
	return mt
}

// ---- retention ----

// The retention choices, in days. Samples are kept as they are for 7 days;
// with 30 or 90 days, older ones are averaged into 5-minute rows, and
// those older than 30 days into hourly rows.
const (
	DefaultRetention = 7
	rawFor           = 7 * 24 * time.Hour
	fiveMinFor       = 30 * 24 * time.Hour
)

// ValidRetention reports whether days is one of the choices.
func ValidRetention(days int) bool { return days == 7 || days == 30 || days == 90 }

const retentionKey = "metrics_retention"

// Retention returns how many days of history are kept.
func (m *Monitor) Retention(ctx context.Context) int {
	var v struct {
		Days int `json:"days"`
	}
	if m.loadJSON(ctx, retentionKey, &v) && ValidRetention(v.Days) {
		return v.Days
	}
	return DefaultRetention
}

// SetRetention saves the retention and starts applying it in the
// background: a shorter one deletes the older history, a longer one keeps
// the history from now on. It doesn't wait for the compaction.
func (m *Monitor) SetRetention(ctx context.Context, days int) error {
	if !ValidRetention(days) {
		return usererr.New("invalid_retention")
	}
	b, _ := json.Marshal(map[string]int{"days": days})
	if err := m.store.SetSetting(ctx, retentionKey, string(b)); err != nil {
		return err
	}
	m.requestCompact()
	return nil
}

// compactor runs the compaction in the background, one at a time: a
// request while one runs makes it run once more when it ends, with the
// retention saved by then. The store averages one day at a time, each in
// its own transaction, and deletes in one, so a compaction cut short by a
// stop leaves the history whole, and the next one finishes the work.
type compactor struct {
	mu      sync.Mutex
	ctx     context.Context // Run's: done when the panel stops
	running bool
	again   bool

	wg   sync.WaitGroup                                 // for tests: waits for the compaction to end
	hook func(ctx context.Context, now time.Time) error // tests replace compact
}

// requestCompact starts the compaction in the background, or asks the
// running one to go again. It never waits.
func (m *Monitor) requestCompact() {
	c := &m.compactor
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running {
		c.again = true
		return
	}
	ctx := c.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	run := c.hook
	if run == nil {
		run = m.compact
	}
	c.running = true
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		for {
			if err := run(ctx, m.now()); err != nil && ctx.Err() == nil {
				m.log.Warn("compact the monitoring history", "err", err)
			}
			c.mu.Lock()
			if !c.again || ctx.Err() != nil {
				c.running, c.again = false, false
				c.mu.Unlock()
				return
			}
			c.again = false
			c.mu.Unlock()
		}
	}()
}

// compact averages and deletes the old history for the retention setting.
// It runs every hour; each run only has the last hour's samples to
// average, as the older ones already are.
func (m *Monitor) compact(ctx context.Context, now time.Time) error {
	days := m.Retention(ctx)
	if days > 7 {
		if _, err := m.store.DownsampleMetrics(ctx, now.Add(-rawFor), 5*time.Minute); err != nil {
			return err
		}
	}
	if days > 30 {
		if _, err := m.store.DownsampleMetrics(ctx, now.Add(-fiveMinFor), time.Hour); err != nil {
			return err
		}
	}
	return m.store.PurgeMetricsBefore(ctx, now.Add(-time.Duration(days)*24*time.Hour))
}

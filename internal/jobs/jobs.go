// Package jobs runs long tasks, such as installing packages or issuing a
// certificate, in the background and keeps their log so the UI can follow
// them. Only one job runs at a time: they all change the same server. A
// job that only reads, at the lowest priorities (measuring the disks), can
// run aside instead: next to the others, one of its kind at a time.
package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/nefocp/nefo/internal/secure"
)

// ErrBusy is returned by Start while another job is running.
var ErrBusy = errors.New("another task is running")

const (
	StatusRunning   = "running"
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"

	maxLines   = 2000
	maxLineLen = 500
	keepJobs   = 20
)

// Job is one background task.
type Job struct {
	mu       sync.Mutex
	id       string
	kind     string
	target   string
	status   string
	lines    []string
	dropped  int
	partial  []byte
	err      string
	started  time.Time
	finished time.Time
	cancel   context.CancelFunc // stops the job (see Manager.Cancel)
	aside    bool               // started with StartAside: holds up no other job
}

// Snapshot is a copy of a job's state, ready to be sent as JSON.
type Snapshot struct {
	ID       string     `json:"id"`
	Kind     string     `json:"kind"`
	Target   string     `json:"target"`
	Status   string     `json:"status"`
	Log      []string   `json:"log"`
	Error    string     `json:"error,omitempty"`
	Started  time.Time  `json:"started"`
	Finished *time.Time `json:"finished,omitempty"`
	Aside    bool       `json:"aside,omitempty"` // runs beside the other jobs
}

// Logf adds a line to the job's log.
func (j *Job) Logf(format string, args ...any) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.flushPartial()
	j.addLine(fmt.Sprintf(format, args...))
}

// Write adds program output to the log, one line at a time. It makes Job an
// io.Writer that can be given to run.Runner.Stream.
func (j *Job) Write(p []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, c := range p {
		switch c {
		case '\n', '\r': // apt redraws progress with \r: treat it as a new line
			if len(j.partial) > 0 {
				j.addLine(string(j.partial))
				j.partial = j.partial[:0]
			}
		default:
			if len(j.partial) < maxLineLen {
				j.partial = append(j.partial, c)
			}
		}
	}
	return len(p), nil
}

func (j *Job) flushPartial() {
	if len(j.partial) > 0 {
		j.addLine(string(j.partial))
		j.partial = j.partial[:0]
	}
}

func (j *Job) addLine(s string) {
	s = strings.TrimRight(s, " \t")
	if s == "" {
		return
	}
	if len(s) > maxLineLen {
		s = s[:maxLineLen]
	}
	j.lines = append(j.lines, s)
	if len(j.lines) > maxLines {
		n := len(j.lines) - maxLines
		j.lines = append(j.lines[:0:0], j.lines[n:]...)
		j.dropped += n
	}
}

// ID returns the job's ID.
func (j *Job) ID() string { return j.id }

// State returns the job's status and, once it failed, its error.
func (j *Job) State() (status, errText string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.status, j.err
}

// LogFrom returns the complete log lines from line n on, counting from the
// job's first line (also those no longer kept), and the n to ask from next
// time. A line still being written is left for later. Something that
// follows a job, such as "nefo setup", asks again until State says it has
// finished: by then every line is complete.
func (j *Job) LogFrom(n int) (lines []string, next int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	total := j.dropped + len(j.lines)
	n = max(n, j.dropped)
	if n >= total {
		return []string{}, total
	}
	return append([]string{}, j.lines[n-j.dropped:]...), total
}

// Snapshot returns a copy of the job's current state.
func (j *Job) Snapshot() Snapshot {
	j.mu.Lock()
	defer j.mu.Unlock()
	s := Snapshot{
		ID:      j.id,
		Kind:    j.kind,
		Target:  j.target,
		Status:  j.status,
		Error:   j.err,
		Started: j.started,
		Aside:   j.aside,
	}
	if j.dropped > 0 {
		s.Log = append(s.Log, fmt.Sprintf("… %d earlier lines not shown", j.dropped))
	}
	s.Log = append(s.Log, j.lines...)
	if len(j.partial) > 0 {
		s.Log = append(s.Log, string(j.partial))
	}
	if s.Log == nil {
		s.Log = []string{}
	}
	if !j.finished.IsZero() {
		f := j.finished
		s.Finished = &f
	}
	return s
}

func (j *Job) finish(err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.flushPartial()
	j.finished = time.Now()
	if err != nil {
		j.status = StatusFailed
		j.err = err.Error()
		return
	}
	j.status = StatusSucceeded
}

// Func is the work a job does. It reports progress through j.
type Func func(ctx context.Context, j *Job) error

// Manager starts jobs and remembers the most recent ones.
type Manager struct {
	log     *slog.Logger
	mu      sync.Mutex
	jobs    []*Job // oldest first
	running *Job
	aside   map[string]*Job // jobs started with StartAside, by kind
	wg      sync.WaitGroup
}

// NewManager returns a Manager.
func NewManager(log *slog.Logger) *Manager {
	return &Manager{log: log}
}

// Start runs fn in the background with the given timeout. It returns ErrBusy
// if another job is still running.
func (m *Manager) Start(kind, target string, timeout time.Duration, fn Func) (*Job, error) {
	m.mu.Lock()
	if m.running != nil {
		m.mu.Unlock()
		return nil, ErrBusy
	}
	j, ctx := m.add(kind, target, timeout, func(j *Job) { m.running = j })
	m.mu.Unlock()
	m.launch(ctx, j, fn, func() { m.running = nil })
	return j, nil
}

// StartAside runs fn like Start, but beside the other jobs: it neither
// waits for them nor holds them up, and Busy does not count it. It is only
// for work that changes nothing on the server and runs at the lowest
// priorities, such as measuring the disks. One job of each kind runs aside
// at a time: another one gets ErrBusy.
func (m *Manager) StartAside(kind, target string, timeout time.Duration, fn Func) (*Job, error) {
	m.mu.Lock()
	if m.aside[kind] != nil {
		m.mu.Unlock()
		return nil, ErrBusy
	}
	if m.aside == nil {
		m.aside = map[string]*Job{}
	}
	j, ctx := m.add(kind, target, timeout, func(j *Job) { j.aside = true; m.aside[kind] = j })
	m.mu.Unlock()
	m.launch(ctx, j, fn, func() { delete(m.aside, kind) })
	return j, nil
}

// Busy reports whether a job started with Start is running: one that may
// change the server, so other changes wait for it.
func (m *Manager) Busy() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running != nil
}

// add makes a job, registers it (as running or aside) and remembers it.
// m.mu is held.
func (m *Manager) add(kind, target string, timeout time.Duration, register func(*Job)) (*Job, context.Context) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	j := &Job{
		id:      secure.String(16, secure.LowerAlnum),
		kind:    kind,
		target:  target,
		status:  StatusRunning,
		started: time.Now(),
		cancel:  cancel,
	}
	register(j)
	m.jobs = append(m.jobs, j)
	if len(m.jobs) > keepJobs {
		// The oldest go, but never a job that still runs (one aside can be
		// older than the newest ones).
		cut := len(m.jobs) - keepJobs
		kept := make([]*Job, 0, keepJobs+len(m.aside)+1)
		for i, x := range m.jobs {
			if i >= cut || x == m.running || m.aside[x.kind] == x {
				kept = append(kept, x)
			}
		}
		m.jobs = kept
	}
	m.wg.Add(1)
	return j, ctx
}

// launch runs the job in the background; done (with m.mu held) frees its
// place once it has finished.
func (m *Manager) launch(ctx context.Context, j *Job, fn Func, done func()) {
	go func() {
		defer m.wg.Done()
		defer j.cancel()
		err := runSafely(ctx, j, fn, m.log)
		// The job ends and leaves the manager in one step: whoever sees it
		// finished can start the next one at once.
		m.mu.Lock()
		j.finish(err)
		done()
		m.mu.Unlock()
		if err != nil {
			m.log.Warn("job failed", "kind", j.kind, "target", j.target, "err", err)
		} else {
			m.log.Info("job finished", "kind", j.kind, "target", j.target)
		}
		// Jobs such as downloads grow the heap; give the memory back to the
		// system at once, which matters on small servers.
		debug.FreeOSMemory()
	}()
}

func runSafely(ctx context.Context, j *Job, fn Func, log *slog.Logger) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("internal error: %v", r)
			// The stack goes to the panel's own log, for a bug report.
			if log != nil {
				log.Error("job panicked", "kind", j.kind, "err", r, "stack", string(debug.Stack()))
			}
		}
	}()
	return fn(ctx, j)
}

// Get returns the job with the given ID.
func (m *Manager) Get(id string) (*Job, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		if j.id == id {
			return j, true
		}
	}
	return nil, false
}

// Cancel asks a running job to stop: its context is cancelled, and the job
// cleans up and finishes as failed. It reports whether the job was running.
// Only jobs written to stop on cancellation should offer it.
func (m *Manager) Cancel(id string) bool {
	m.mu.Lock()
	j := m.running
	if j == nil || j.id != id {
		j = nil
		for _, a := range m.aside {
			if a.id == id {
				j = a
			}
		}
	}
	m.mu.Unlock()
	if j == nil || j.cancel == nil {
		return false
	}
	// The job may have finished since m.mu was released: it is no longer
	// something to cancel.
	j.mu.Lock()
	done := j.status != StatusRunning
	j.mu.Unlock()
	if done {
		return false
	}
	j.cancel()
	return true
}

// Recent returns the remembered jobs, newest first.
func (m *Manager) Recent() []Snapshot {
	m.mu.Lock()
	jobs := append([]*Job(nil), m.jobs...)
	m.mu.Unlock()
	out := make([]Snapshot, 0, len(jobs))
	for i := len(jobs) - 1; i >= 0; i-- {
		out = append(out, jobs[i].Snapshot())
	}
	return out
}

// Wait blocks until running jobs have finished or ctx is done. Jobs aside
// only read: they are stopped at once rather than waited for (a scan of the
// disks would otherwise hold up a restart of the panel).
func (m *Manager) Wait(ctx context.Context) {
	m.mu.Lock()
	for _, j := range m.aside {
		j.cancel()
	}
	m.mu.Unlock()
	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

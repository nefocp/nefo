// Package cron manages scheduled commands. The panel writes them to
// /etc/cron.d/panel, so the system's cron runs them even when the panel is
// stopped. Each job writes its output to its own log file. Jobs that run
// every few seconds ("@every 10s") get a systemd timer instead
// (seconds.go).
//
// A cron job's command is a shell command written by the administrator, who
// is root on this server: it is run by /bin/sh like a line typed over SSH.
// The panel only makes sure it fits on one cron line.
package cron

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nefocp/nefo/internal/bindfilter"
	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/run"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
	"github.com/nefocp/nefo/internal/validate"
)

// Manager manages cron jobs.
type Manager struct {
	store     *store.Store
	run       run.Runner
	log       *slog.Logger
	file      string // /etc/cron.d/panel
	logDir    string // /var/log/panel-cron
	unitDir   string // /etc/systemd/system: the timers of jobs every few seconds
	scriptDir string // /usr/local/lib/panel-cron: their commands
	mu        sync.Mutex
	chown     func(path string, uid, gid int) error
	users     func(ctx context.Context) (map[string][2]int, error) // allowed users -> uid, gid
	systemd   func() bool                                          // timers can be used
	attached  func(controlGroup string) (bool, error)              // the bind filter is on a control group
}

// New returns a Manager. users lists the accounts jobs may run as, with
// their numeric IDs.
func New(st *store.Store, r run.Runner, log *slog.Logger, users func(ctx context.Context) (map[string][2]int, error)) *Manager {
	return &Manager{store: st, run: r, log: log, file: "/etc/cron.d/panel", logDir: "/var/log/panel-cron",
		unitDir: "/etc/systemd/system", scriptDir: "/usr/local/lib/panel-cron",
		chown: os.Chown, users: users, attached: bindfilter.Attached,
		systemd: func() bool {
			_, err := exec.LookPath("systemctl")
			return runtime.GOOS == "linux" && err == nil
		}}
}

var (
	fieldRe  = regexp.MustCompile(`^[0-9A-Za-z*/,\-]{1,64}$`)
	presets  = map[string]bool{"@reboot": true, "@yearly": true, "@annually": true, "@monthly": true, "@weekly": true, "@daily": true, "@midnight": true, "@hourly": true}
	nameRe   = regexp.MustCompile(`^[^\x00-\x1f]{1,100}$`)
	unitsMax = []int{59, 23, 31, 12, 7}
)

// ValidSchedule checks a cron schedule: a preset such as @daily, or five
// fields (minute hour day month weekday) of digits, names, * / , and -.
func ValidSchedule(s string) bool {
	s = strings.TrimSpace(s)
	if presets[s] {
		return true
	}
	f := strings.Fields(s)
	if len(f) != 5 {
		return false
	}
	for i, x := range f {
		if !fieldRe.MatchString(x) {
			return false
		}
		// Plain numbers must be in range, to catch typos such as 60 minutes.
		for _, part := range strings.FieldsFunc(x, func(r rune) bool { return r == ',' || r == '-' || r == '/' }) {
			if n, err := strconv.Atoi(part); err == nil && n > unitsMax[i] && !strings.Contains(x, "/"+part) {
				return false
			}
		}
	}
	return true
}

func validCommand(c string) bool {
	return c != "" && len(c) <= 2000 && !strings.ContainsAny(c, "\n\r\x00")
}

// validJobSchedule: a cron schedule, or "@every <n>s" (EverySeconds).
func validJobSchedule(s string) bool { return ValidSchedule(s) || EverySeconds(s) > 0 }

// Check validates a job before it is saved.
func (m *Manager) Check(ctx context.Context, c *store.CronJob) error {
	c.Name, c.Schedule, c.Command = strings.TrimSpace(c.Name), strings.Join(strings.Fields(c.Schedule), " "), strings.TrimSpace(c.Command)
	if !nameRe.MatchString(c.Name) {
		return usererr.New("invalid_cron_name")
	}
	if !validJobSchedule(c.Schedule) {
		if isEvery(c.Schedule) {
			return usererr.New("invalid_cron_every", c.Schedule)
		}
		return usererr.New("invalid_cron_schedule", c.Schedule)
	}
	if !validCommand(c.Command) {
		return usererr.New("invalid_cron_command")
	}
	users, err := m.users(ctx)
	if err != nil {
		return err
	}
	if _, ok := users[c.RunAs]; !ok || validate.SystemUsername(c.RunAs) != nil {
		return usererr.New("invalid_cron_user", c.RunAs)
	}
	return nil
}

// Save stores a job and rewrites the cron file.
func (m *Manager) Save(ctx context.Context, c *store.CronJob) error {
	if err := m.Check(ctx, c); err != nil {
		return err
	}
	if err := m.store.SaveCronJob(ctx, c); err != nil {
		return err
	}
	return m.Sync(ctx)
}

// Delete removes a job, its log and its cron line or timer.
func (m *Manager) Delete(ctx context.Context, id int64) error {
	if err := m.store.DeleteCronJob(ctx, id); err != nil {
		return err
	}
	os.Remove(m.logFile(id))
	return m.Sync(ctx)
}

func (m *Manager) logFile(id int64) string {
	return filepath.Join(m.logDir, strconv.FormatInt(id, 10)+".log")
}

// Sync writes /etc/cron.d/panel and the timers of the jobs that run every
// few seconds from the stored jobs. Jobs of users that no longer exist are
// left out.
func (m *Manager) Sync(ctx context.Context) error {
	_, err := m.sync(ctx, false)
	return err
}

// Refresh brings the cron file and the timers up to date at the panel's
// start: with the bind filter as the start found it, and without the jobs
// of users deleted meanwhile. A file that is up to date is not written, so
// after an update the cron file of the minute jobs stays as it was, byte
// for byte; a server without cron jobs gets no file.
func (m *Manager) Refresh(ctx context.Context) {
	changed, err := m.sync(ctx, true)
	if err != nil {
		m.log.Warn("cron jobs", "err", err)
	} else if changed {
		m.log.Info("updated the cron jobs' files")
	}
}

// touchLog makes a job's log file, which belongs to the job's user, so a
// site's job can write it.
func (m *Manager) touchLog(id int64, ids [2]int) {
	lf := m.logFile(id)
	if f, err := os.OpenFile(lf, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600); err == nil {
		f.Close()
		m.chown(lf, ids[0], ids[1])
	}
}

// cronFileMode: only root reads the cron file, since it holds the commands
// of every job, root's and every website's (cron accepts it: Debian's cron
// wants mode & 07533 == 0400).
const cronFileMode = 0o600

// fileMode gives a cron file that is up to date (one of an older version,
// 0644) the mode and owner it gets when written, without writing it: its
// bytes, and its time, stay.
func (m *Manager) fileMode() error {
	fi, err := os.Stat(m.file)
	if err != nil {
		return err
	}
	if uid, gid := fsutil.Owner(fi); uid > 0 || gid > 0 {
		if err := m.chown(m.file, 0, 0); err != nil {
			return err
		}
	}
	if fi.Mode().Perm() == cronFileMode || runtime.GOOS == "windows" {
		return nil
	}
	if err := os.Chmod(m.file, cronFileMode); err != nil {
		return err
	}
	m.log.Info("the cron file is now readable by root only", "file", m.file)
	return nil
}

func (m *Manager) sync(ctx context.Context, start bool) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	jobs, err := m.store.ListCronJobs(ctx)
	if err != nil {
		return false, err
	}
	users, err := m.users(ctx)
	if err != nil {
		return false, err
	}
	if start && len(jobs) == 0 && !fsutil.Exists(m.file) && len(m.installedIDs()) == 0 && !fsutil.Exists(m.filterPath()) {
		return false, nil // never had any
	}
	if err := os.MkdirAll(m.logDir, 0o755); err != nil {
		return false, err
	}
	os.Chmod(m.logDir, 0o755)
	var b strings.Builder
	b.WriteString("# Managed by the panel. Do not edit: the panel rewrites this file.\n")
	b.WriteString("SHELL=/bin/sh\nPATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin\n")
	for _, j := range jobs {
		ids, ok := users[j.RunAs]
		// Jobs every few seconds ("@every 10s") are not cron's: syncTimers.
		if !ok || !ValidSchedule(j.Schedule) || !validCommand(j.Command) || validate.SystemUsername(j.RunAs) != nil {
			continue
		}
		lf := m.logFile(j.ID)
		m.touchLog(j.ID, ids)
		fmt.Fprintf(&b, "\n# %d: %s\n", j.ID, strings.ReplaceAll(j.Name, "\n", " "))
		prefix := ""
		if !j.Enabled {
			prefix = "# (disabled) "
		}
		// In a crontab, % means newline unless escaped.
		cmd := strings.ReplaceAll(j.Command, "%", `\%`)
		fmt.Fprintf(&b, "%s%s %s ( %s ) >> %s 2>&1\n", prefix, j.Schedule, j.RunAs, cmd, lf)
	}
	changed := false
	var errs []error
	if old, err := os.ReadFile(m.file); err != nil || string(old) != b.String() {
		if err := fsutil.WriteFileAtomic(m.file, []byte(b.String()), cronFileMode); err != nil {
			errs = append(errs, err)
		}
		changed = true
	} else if err := m.fileMode(); err != nil {
		errs = append(errs, err)
	}
	tc, err := m.syncTimers(ctx, jobs, users)
	return changed || tc, errors.Join(append(errs, err)...)
}

// RunNow runs a job at once and copies its output to w.
func (m *Manager) RunNow(ctx context.Context, id int64, w io.Writer) error {
	j, err := m.store.CronJobByID(ctx, id)
	if err != nil {
		return err
	}
	if err := m.Check(ctx, j); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Hour)
	defer cancel()
	if EverySeconds(j.Schedule) > 0 && j.Enabled && m.systemd() && fsutil.Exists(m.servicePath(j.ID)) {
		// Through its service: never at the same time as a run of the timer.
		return m.runUnit(ctx, j, w)
	}
	if j.RunAs == "root" {
		return m.run.Stream(ctx, w, "/bin/sh", "-c", j.Command)
	}
	// Like cron itself (its drop-in), the job may not listen on other
	// programs' ports (internal/bindfilter).
	name, args := bindfilter.UserCommand(j.RunAs, "/bin/sh", "-c", j.Command)
	return m.run.Stream(ctx, w, name, args...)
}

// Log returns the end of a job's log.
func (m *Manager) Log(ctx context.Context, id int64) (string, error) {
	f, err := os.Open(m.logFile(id))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	start := fi.Size() - 64<<10
	if start < 0 {
		start = 0
	}
	b := make([]byte, fi.Size()-start)
	if _, err := f.ReadAt(b, start); err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return string(b), nil
}

// TrimLogs cuts job logs larger than 5 MB down to their last 1 MB.
func (m *Manager) TrimLogs() {
	entries, _ := os.ReadDir(m.logDir)
	for _, e := range entries {
		p := filepath.Join(m.logDir, e.Name())
		fi, err := e.Info()
		if err != nil || !fi.Mode().IsRegular() || fi.Size() < 5<<20 {
			continue
		}
		f, err := os.OpenFile(p, os.O_RDWR, 0)
		if err != nil {
			continue
		}
		keep := make([]byte, 1<<20)
		n, _ := f.ReadAt(keep, fi.Size()-int64(len(keep)))
		f.Truncate(0)
		f.WriteAt(keep[:n], 0)
		f.Close()
	}
}

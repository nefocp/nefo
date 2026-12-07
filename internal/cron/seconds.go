package cron

// Jobs that run every few seconds ("@every 10s"). Cron's smallest step is a
// minute, so such a job is not a line of /etc/cron.d/panel: it gets a
// systemd timer and a oneshot service of its own, which systemd runs
// whether the panel runs or not, and again after a reboot:
//
//	/etc/systemd/system/panel-cron-<id>.timer    OnCalendar=*-*-* *:*:00/<n>
//	/etc/systemd/system/panel-cron-<id>.service  Type=oneshot, User=<user>
//	/usr/local/lib/panel-cron/<id>.sh            ( <command> ) >> <log> 2>&1
//
// A timer rather than a cron line that loops for a minute:
//   - nothing runs between two runs (a loop keeps a shell and a sleep
//     running for every job, all the time);
//   - systemd never starts a unit that is still running, so two runs of a
//     job never overlap, without a lock file that a website's user could
//     hold; a run that takes longer than the interval delays the next one,
//     which starts when it ends;
//   - the calendar is the clock's (seconds 0, 10, 20… of every minute), so
//     the interval does not drift, whatever a run takes; AccuracySec=1s.
//
// The command runs as in a cron line: /bin/sh reads it from the script,
// which holds it as typed (no quoting layer: cron's "%" and "\\" do not
// apply), between "( )" with its output added to the job's log, as the
// job's user, in that user's home folder, with cron's SHELL and PATH. A job
// of a website's user runs in a slice that has the bind filter, as cron's
// jobs run in cron's unit, which has it. Unit names and paths come from the
// job's ID only.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/bindfilter"
	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/validate"
)

// Intervals are the seconds a job may run every ("@every 10s"). Each
// divides a minute, so the runs fall on the same seconds of every minute,
// and a run starts at most every 5 seconds: each run costs systemd a new
// process and control group (10 to 25 ms of PID 1's CPU time on a small
// VPS), and a program that must run more often belongs in Background
// programs, with a loop.
var Intervals = []int{5, 10, 15, 20, 30}

var everyRe = regexp.MustCompile(`^@every ([1-9][0-9]{0,2})s$`)

// EverySeconds returns n of a schedule "@every <n>s" whose n is one of
// Intervals, and 0 for any other schedule.
func EverySeconds(s string) int {
	m := everyRe.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || !slices.Contains(Intervals, n) {
		return 0
	}
	return n
}

// isEvery: a schedule meant as "@every", valid or not.
func isEvery(s string) bool { return strings.HasPrefix(s, "@every") }

// cronPath is the PATH of the cron file, which the jobs get too.
const cronPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

const managed = "# Managed by the panel. Do not edit: the panel rewrites this file.\n"

// UnitName is the name of a job's timer and service, without the suffix.
func UnitName(id int64) string { return "panel-cron-" + strconv.FormatInt(id, 10) }

var unitFileRe = regexp.MustCompile(`^panel-cron-([1-9][0-9]{0,18})\.(timer|service)$`)
var scriptFileRe = regexp.MustCompile(`^([1-9][0-9]{0,18})\.sh$`)

func (m *Manager) timerPath(id int64) string {
	return filepath.Join(m.unitDir, UnitName(id)+".timer")
}
func (m *Manager) servicePath(id int64) string {
	return filepath.Join(m.unitDir, UnitName(id)+".service")
}
func (m *Manager) wantsPath(id int64) string {
	return filepath.Join(m.unitDir, "timers.target.wants", UnitName(id)+".timer")
}
func (m *Manager) scriptPath(id int64) string {
	return filepath.Join(m.scriptDir, strconv.FormatInt(id, 10)+".sh")
}

// script is what /bin/sh runs: the command exactly as stored, as in the
// cron line of a minute job, without cron's "%" escaping.
func (m *Manager) script(j *store.CronJob) string {
	return fmt.Sprintf("%s# Cron job %d (%s.service).\n( %s ) >> %s 2>&1\n",
		managed, j.ID, UnitName(j.ID), j.Command, filepath.ToSlash(m.logFile(j.ID)))
}

// The runs of website users' jobs go into a slice of their own, which has
// the bind filter: filterUnit attaches it once, when the slice starts
// (bindfilter.AttachParent), and stays active, so the slice stays too. A
// run then starts filtered without a step of its own, as cron's jobs do
// in cron's unit: no start of the panel's binary every few seconds.
const (
	cronSlice   = "system-panelcron.slice"
	sliceCgroup = "/system.slice/" + cronSlice
	filterUnit  = "panel-cron-filter.service"
)

func (m *Manager) filterPath() string { return filepath.Join(m.unitDir, filterUnit) }

// filtered: a job whose runs go into the filtered slice.
func filtered(j *store.CronJob) bool { return j.RunAs != "root" && bindfilter.Enabled() }

// filterService is filterUnit's text.
func filterService() string {
	return managed + "[Unit]\nDescription=Bind filter of the panel's cron jobs that run every few seconds\n\n" +
		"[Service]\n# Website code may not listen on other programs' ports (Nefo's bind filter):\n" +
		"# attached to " + cronSlice + ", where the jobs of websites' users run.\n" +
		"Type=oneshot\nRemainAfterExit=yes\nSlice=" + cronSlice + "\nExecStart=" + bindfilter.SliceAttachCommand() + "\n"
}

// service is the oneshot unit of one run.
func (m *Manager) service(j *store.CronJob) string {
	var b strings.Builder
	b.WriteString(managed)
	fmt.Fprintf(&b, "[Unit]\nDescription=Cron job %d of the panel\n", j.ID)
	// The timer starts it up to 12 times a minute: systemd's default
	// limit (5 starts in 10 s) must not stop it.
	b.WriteString("StartLimitIntervalSec=0\n")
	if filtered(j) {
		// The filter is on the slice before the run starts. Wants, not
		// Requires: restarting filterUnit leaves a run alone.
		fmt.Fprintf(&b, "Wants=%s\nAfter=%s\n", filterUnit, filterUnit)
	}
	b.WriteString("\n[Service]\nType=oneshot\n")
	// As cron runs a job: as its user, in the user's home folder, with
	// the cron file's SHELL and PATH.
	fmt.Fprintf(&b, "User=%s\nWorkingDirectory=-~\nEnvironment=SHELL=/bin/sh PATH=%s\n", j.RunAs, cronPath)
	if filtered(j) {
		// Like cron's own unit (its drop-in): website code may not listen
		// on other programs' ports. The filter lets root through anyway.
		fmt.Fprintf(&b, "# Website code may not listen on other programs' ports (Nefo's bind filter).\nSlice=%s\n", cronSlice)
	}
	// "-": the command's exit status is its own business, as in cron;
	// the log has its output. Only warnings and errors go to the
	// journal, not two lines for every run.
	fmt.Fprintf(&b, "ExecStart=-/bin/sh %s\nTimeoutStopSec=15\nLogLevelMax=notice\n", filepath.ToSlash(m.scriptPath(j.ID)))
	return b.String()
}

// timer starts the service on seconds 0, n, 2n… of every minute.
func timer(id int64, n int) string {
	return fmt.Sprintf("%s[Unit]\nDescription=Cron job %d of the panel, every %d seconds\n\n"+
		"[Timer]\nOnCalendar=*-*-* *:*:00/%d\nAccuracySec=1s\n\n[Install]\nWantedBy=timers.target\n", managed, id, n, n)
}

// installedIDs lists the jobs that have a timer, a service, a script or an
// enabled timer on disk.
func (m *Manager) installedIDs() []int64 {
	seen := map[int64]bool{}
	add := func(dir string, re *regexp.Regexp) {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if s := re.FindStringSubmatch(e.Name()); s != nil {
				if id, err := strconv.ParseInt(s[1], 10, 64); err == nil {
					seen[id] = true
				}
			}
		}
	}
	add(m.unitDir, unitFileRe)
	add(filepath.Join(m.unitDir, "timers.target.wants"), unitFileRe)
	add(m.scriptDir, scriptFileRe)
	out := make([]int64, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

// writeOwned writes a file atomically with its mode and owner set before it
// takes the place of the old one, so a run never sees it half-written or
// unreadable.
func (m *Manager) writeOwned(path string, data []byte, perm os.FileMode, uid, gid int) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // no-op once renamed
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := m.chown(tmp, uid, gid); err != nil {
		return err
	}
	if err := os.Chmod(tmp, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// writeUnit writes a unit file unless it has the text already, and reports
// whether it wrote.
func writeUnit(path, text string) (bool, error) {
	if old, err := os.ReadFile(path); err == nil && string(old) == text {
		return false, nil
	}
	return true, fsutil.WriteFileAtomic(path, []byte(text), 0o644)
}

// syncTimers gives every enabled job that runs every few seconds, of a user
// that exists, its script, service and timer, enabled and started, and
// removes those of every other job. Nothing that is up to date is written
// or restarted. It reports whether it changed anything.
func (m *Manager) syncTimers(ctx context.Context, jobs []*store.CronJob, users map[string][2]int) (bool, error) {
	if !m.systemd() {
		return false, nil
	}
	var errs []error
	want := map[int64]bool{}
	reload, changed, slice := false, false, false
	var restart, start, enable []string
	for _, j := range jobs {
		n := EverySeconds(j.Schedule)
		ids, ok := users[j.RunAs]
		if n == 0 || !j.Enabled || !ok || !validCommand(j.Command) || validate.SystemUsername(j.RunAs) != nil {
			continue
		}
		want[j.ID] = true
		slice = slice || filtered(j)
		m.touchLog(j.ID, ids)
		// The job's user reads the script (group), root writes it.
		if err := fsutil.MkdirAll(m.scriptDir, 0o755); err != nil {
			errs = append(errs, err)
			continue
		}
		os.Chmod(m.scriptDir, 0o755)
		sp := m.scriptPath(j.ID)
		if old, err := os.ReadFile(sp); err != nil || string(old) != m.script(j) {
			if err := m.writeOwned(sp, []byte(m.script(j)), 0o640, 0, ids[1]); err != nil {
				errs = append(errs, err)
				continue
			}
			changed = true
		} else {
			// A job that changed user keeps the same text: its group follows.
			m.chown(sp, 0, ids[1])
			os.Chmod(sp, 0o640)
		}
		sc, err := writeUnit(m.servicePath(j.ID), m.service(j))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		tc, err := writeUnit(m.timerPath(j.ID), timer(j.ID, n))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		reload = reload || sc || tc
		t := UnitName(j.ID) + ".timer"
		if tc {
			restart = append(restart, t) // a new interval takes effect now
		} else {
			start = append(start, t)
		}
		if _, err := os.Lstat(m.wantsPath(j.ID)); err != nil {
			enable = append(enable, t)
		}
	}
	// Jobs deleted, turned off, changed to a cron schedule, or whose user
	// is gone: their timer stops (a run in progress ends on its own, as in
	// cron) and their files go.
	var stale []int64
	for _, id := range m.installedIDs() {
		if !want[id] {
			stale = append(stale, id)
		}
	}
	if len(stale) > 0 {
		var timers []string
		for _, id := range stale {
			timers = append(timers, UnitName(id)+".timer")
		}
		m.systemctl(ctx, append([]string{"stop"}, timers...)...) // fine if not loaded
		for _, id := range stale {
			for _, p := range []string{m.wantsPath(id), m.timerPath(id), m.servicePath(id), m.scriptPath(id)} {
				if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
					errs = append(errs, err)
				}
			}
		}
		reload, changed = true, true
	}
	// The unit that gives the slice its filter, while a website's job needs it.
	restartFilter := "" // the systemctl verb, if any
	if slice {
		wrote, err := writeUnit(m.filterPath(), filterService())
		if err != nil {
			errs = append(errs, err)
		}
		reload = reload || wrote
		// Already active with an older text (the panel's binary moved), or
		// its attach failed (no BPF file system when it started): again.
		// A slice that is not active has no control group: the next run
		// starts it, and the unit with it.
		if a, err := m.attached(sliceCgroup); err == nil && !a {
			restartFilter = "restart" // the slice runs without it: active or not, the unit attaches it
		} else if wrote {
			restartFilter = "try-restart" // a new text: only if it is active
		}
	} else if fsutil.Exists(m.filterPath()) {
		m.systemctl(ctx, "stop", filterUnit) // a run in progress keeps the slice's filter
		if err := os.Remove(m.filterPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
		reload, changed = true, true
	}
	if reload {
		if err := m.systemctl(ctx, "daemon-reload"); err != nil {
			return true, errors.Join(append(errs, err)...)
		}
		changed = true
	}
	if len(enable) > 0 {
		// The link that starts the timer at boot (timers.target.wants).
		if err := m.systemctl(ctx, append([]string{"enable", "--no-reload"}, enable...)...); err != nil {
			errs = append(errs, err)
		}
		changed = true
	}
	if len(stale) > 0 {
		var services []string
		for _, id := range stale {
			services = append(services, UnitName(id)+".service")
		}
		m.systemctl(ctx, append([]string{"reset-failed"}, services...)...) // forget them; fine if unknown
	}
	if restartFilter != "" {
		// An inactive unit whose slice is not active either starts with the
		// next run of a website's job.
		if err := m.systemctl(ctx, restartFilter, filterUnit); err != nil {
			errs = append(errs, err)
		}
	}
	if len(restart) > 0 {
		if err := m.systemctl(ctx, append([]string{"restart"}, restart...)...); err != nil {
			errs = append(errs, err)
		}
	}
	if len(start) > 0 {
		// Already running: nothing happens. Stopped by hand or by StopUser:
		// it runs again.
		if err := m.systemctl(ctx, append([]string{"start"}, start...)...); err != nil {
			errs = append(errs, err)
		}
	}
	return changed, errors.Join(errs...)
}

func (m *Manager) systemctl(ctx context.Context, args ...string) error {
	_, err := m.run.Output(ctx, "systemctl", args...)
	return err
}

// StopUser stops the timers of user's jobs that run every few seconds, and
// their runs in progress: before the user is deleted (userdel refuses
// while a process of the user runs). Their files stay until Sync: it
// removes them once the jobs are gone, or starts the timers again.
func (m *Manager) StopUser(ctx context.Context, user string) error {
	if !m.systemd() {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	jobs, err := m.store.ListCronJobs(ctx)
	if err != nil {
		return err
	}
	var units []string
	for _, j := range jobs {
		if j.RunAs == user && EverySeconds(j.Schedule) > 0 {
			units = append(units, UnitName(j.ID)+".timer", UnitName(j.ID)+".service")
		}
	}
	if len(units) == 0 {
		return nil
	}
	return m.systemctl(ctx, append([]string{"stop"}, units...)...)
}

// SliceUnfiltered is the security check's part of the bind filter: jobs
// reports whether at least one enabled job every few seconds of a
// website's user exists (website code that runs even without PHP or an
// app), and unfiltered is cronSlice when the slice they run in runs
// without the filter. A slice that is not active (no control group) runs
// nothing: the next run of a website's job starts filterUnit first. An
// answer that cannot be read counts as without, as for the other units
// (bindfilter.Unfiltered).
func (m *Manager) SliceUnfiltered(ctx context.Context) (jobs bool, unfiltered []string) {
	if !m.systemd() || !bindfilter.Enabled() {
		return false, nil
	}
	list, err := m.store.ListCronJobs(ctx)
	if err != nil || !slices.ContainsFunc(list, func(j *store.CronJob) bool {
		return j.Enabled && j.RunAs != "root" && EverySeconds(j.Schedule) > 0
	}) {
		return false, nil
	}
	if ok, err := m.attached(sliceCgroup); ok || errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	return true, []string{cronSlice}
}

// pollEvery is how often a run started with "Run now" copies the new end
// of the log to the live output.
var pollEvery = 300 * time.Millisecond

// runUnit runs a job that runs every few seconds through its service, so
// that it never overlaps a run of the timer: when one is in progress,
// systemd waits for it and does not start another. The output is the new
// end of the job's log while the service runs.
func (m *Manager) runUnit(ctx context.Context, j *store.CronJob, w io.Writer) error {
	lf := m.logFile(j.ID)
	var off int64
	if fi, err := os.Stat(lf); err == nil {
		off = fi.Size()
	}
	copyNew := func() {
		f, err := os.Open(lf)
		if err != nil {
			return
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil || !fi.Mode().IsRegular() {
			return
		}
		if fi.Size() < off { // cut by TrimLogs meanwhile
			off = fi.Size()
			return
		}
		n, _ := io.Copy(w, io.NewSectionReader(f, off, fi.Size()-off))
		off += n
	}
	service := UnitName(j.ID) + ".service"
	done := make(chan error, 1)
	go func() { done <- m.systemctl(ctx, "start", service) }()
	t := time.NewTicker(pollEvery)
	defer t.Stop()
	for {
		select {
		case err := <-done:
			copyNew()
			if err != nil {
				return err
			}
			return m.unitResult(ctx, service)
		case <-t.C:
			copyNew()
		}
	}
}

// unitResult turns the exit status of the run that just ended into an
// error, as "Run now" of a minute job reports it.
func (m *Manager) unitResult(ctx context.Context, service string) error {
	out, err := m.run.Output(ctx, "systemctl", "show", "--no-pager", "--property=ExecMainCode,ExecMainStatus", service)
	if err != nil {
		return nil // the run ended; its state is unknown
	}
	props := map[string]string{}
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			props[k] = v
		}
	}
	status, _ := strconv.Atoi(props["ExecMainStatus"])
	switch props["ExecMainCode"] {
	case "1": // CLD_EXITED
		if status != 0 {
			return fmt.Errorf("the command ended with exit status %d", status)
		}
	case "2", "3": // CLD_KILLED, CLD_DUMPED
		return fmt.Errorf("the command was stopped by signal %d", status)
	}
	return nil
}

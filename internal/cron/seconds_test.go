package cron

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/bindfilter"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

// fakeRunner records the commands; "systemctl enable" makes the link it
// would make, "systemctl start <service>" calls onStart.
type fakeRunner struct {
	mu      sync.Mutex
	calls   []string
	wants   string // the timers.target.wants folder
	onStart func(unit string)
	show    string
	fail    map[string]error
}

func (f *fakeRunner) Output(_ context.Context, name string, args ...string) (string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, strings.TrimSpace(name+" "+strings.Join(args, " ")))
	f.mu.Unlock()
	if name == "systemctl" && len(args) > 0 {
		switch args[0] {
		case "enable":
			os.MkdirAll(f.wants, 0o755)
			for _, u := range args[1:] {
				if !strings.HasPrefix(u, "-") {
					os.WriteFile(filepath.Join(f.wants, u), nil, 0o644)
				}
			}
		case "start":
			if f.onStart != nil && strings.HasSuffix(args[len(args)-1], ".service") {
				f.onStart(args[len(args)-1])
			}
		case "show":
			return f.show, nil
		}
		return "", f.fail[args[0]]
	}
	return "", nil
}

func (f *fakeRunner) Input(ctx context.Context, _ []byte, name string, args ...string) (string, error) {
	return f.Output(ctx, name, args...)
}

func (f *fakeRunner) Stream(ctx context.Context, w io.Writer, name string, args ...string) error {
	_, err := f.Output(ctx, name, args...)
	io.WriteString(w, "streamed\n")
	return err
}

func (f *fakeRunner) Pipe(ctx context.Context, _ io.Reader, _ io.Writer, name string, args ...string) error {
	_, err := f.Output(ctx, name, args...)
	return err
}

func (f *fakeRunner) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.calls
	f.calls = nil
	return c
}

type chownCall struct {
	path     string
	uid, gid int
}

// newTimerTest is newTest with systemd, a fake runner and the files under
// one temporary folder.
func newTimerTest(t *testing.T) (*Manager, *fakeRunner, *[]chownCall) {
	t.Helper()
	m := newTest(t)
	dir := t.TempDir()
	m.unitDir, m.scriptDir = filepath.Join(dir, "units"), filepath.Join(dir, "lib", "panel-cron")
	os.MkdirAll(m.unitDir, 0o755)
	f := &fakeRunner{wants: filepath.Join(m.unitDir, "timers.target.wants")}
	m.run = f
	m.systemd = func() bool { return true }
	// The slice is not active (no control group) unless a test says so.
	m.attached = func(string) (bool, error) { return false, os.ErrNotExist }
	var mu sync.Mutex
	chowns := &[]chownCall{}
	m.chown = func(p string, uid, gid int) error {
		mu.Lock()
		*chowns = append(*chowns, chownCall{filepath.Base(p), uid, gid})
		mu.Unlock()
		return nil
	}
	bindfilter.Set(bindfilter.Status{})
	t.Cleanup(func() { bindfilter.Set(bindfilter.Status{}) })
	return m, f, chowns
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func TestEverySeconds(t *testing.T) {
	for s, want := range map[string]int{
		"@every 5s": 5, "@every 10s": 10, "@every 15s": 15, "@every 20s": 20, "@every 30s": 30,
		"@every 1s": 0, "@every 4s": 0, "@every 7s": 0, "@every 60s": 0, "@every 0s": 0, "@every 05s": 0,
		"@every 10": 0, "@every 10 s": 0, "@every  10s": 0, "@every 10s ": 0, "@every 10m": 0, "@every -5s": 0,
		"@every 10s\n* * * * * root x": 0, "@EVERY 10s": 0, "*/5 * * * *": 0, "@daily": 0, "": 0,
	} {
		if got := EverySeconds(s); got != want {
			t.Errorf("EverySeconds(%q) = %d, want %d", s, got, want)
		}
	}
	// Not a cron schedule: the cron file's writer and the import of
	// crontabs (ValidSchedule) never take it.
	for _, n := range Intervals {
		if s := "@every " + strconv.Itoa(n) + "s"; ValidSchedule(s) {
			t.Errorf("ValidSchedule(%q) = true", s)
		}
	}
}

func TestCheckEverySchedules(t *testing.T) {
	m := newTest(t)
	ctx := context.Background()
	ok := &store.CronJob{Name: "queue", Schedule: " @every   10s ", Command: "php artisan queue:work --once", RunAs: "shop_com"}
	if err := m.Check(ctx, ok); err != nil {
		t.Fatal(err)
	}
	if ok.Schedule != "@every 10s" {
		t.Fatalf("schedule stored as %q", ok.Schedule)
	}
	for _, s := range []string{"@every 7s", "@every 1s", "@every 05s", "@every 10", "@every10s", "@every 10s; rm -rf /", "@every 10s %"} {
		var ue *usererr.Error
		err := m.Check(ctx, &store.CronJob{Name: "x", Schedule: s, Command: "true", RunAs: "root"})
		if !errors.As(err, &ue) || ue.Code != "invalid_cron_every" {
			t.Errorf("%q: err = %v", s, err)
		}
	}
	// The other rules hold as for any job.
	var ue *usererr.Error
	if err := m.Check(ctx, &store.CronJob{Name: "x", Schedule: "@every 5s", Command: "true", RunAs: "www-data"}); !errors.As(err, &ue) || ue.Code != "invalid_cron_user" {
		t.Errorf("www-data: err = %v", err)
	}
	if err := m.Check(ctx, &store.CronJob{Name: "x", Schedule: "@every 5s", Command: "a\nb", RunAs: "root"}); !errors.As(err, &ue) || ue.Code != "invalid_cron_command" {
		t.Errorf("newline: err = %v", err)
	}
}

// The cron file of 0.27.0, for the jobs of TestCronFileUnchanged: the
// writer must still produce it byte for byte, with jobs every few seconds
// next to them left out.
const cronFile027 = `# Managed by the panel. Do not edit: the panel rewrites this file.
SHELL=/bin/sh
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

# 1: WordPress cron
*/5 * * * * shop_com ( php8.3 /var/www/shop.com/public/wp-cron.php ) >> LOG/1.log 2>&1

# 2: Dated dump
@daily root ( date +\%Y-\%m-\%d > /root/d.txt ) >> LOG/2.log 2>&1

# 4: Off
# (disabled) 0 1 * * * root ( echo off ) >> LOG/4.log 2>&1

# 6: Quotes 'and' "more" $HOME \n
15,45 8-18 * jan-jun mon shop_com ( printf '\%s|\%\%|"q"|$HOME|\\n' "a b" | tr a b ) >> LOG/6.log 2>&1
`

func TestCronFileUnchanged(t *testing.T) {
	m, _, _ := newTimerTest(t)
	ctx := context.Background()
	for _, j := range []*store.CronJob{
		{Name: "WordPress cron", Schedule: "*/5  *  * * *", Command: "php8.3 /var/www/shop.com/public/wp-cron.php", RunAs: "shop_com", Enabled: true},
		{Name: "Dated dump", Schedule: "@daily", Command: "date +%Y-%m-%d > /root/d.txt", RunAs: "root", Enabled: true},
		{Name: "Queue", Schedule: "@every 10s", Command: "php artisan queue:work --once", RunAs: "shop_com", Enabled: true},
		{Name: "Off", Schedule: "0 1 * * *", Command: "echo off", RunAs: "root", Enabled: false},
		{Name: "Seconds off", Schedule: "@every 5s", Command: "echo off", RunAs: "root", Enabled: false},
		{Name: `Quotes 'and' "more" $HOME \n`, Schedule: "15,45 8-18 * jan-jun mon", Command: `printf '%s|%%|"q"|$HOME|\\n' "a b" | tr a b`, RunAs: "shop_com", Enabled: true},
		{Name: "Root seconds", Schedule: "@every 30s", Command: "true", RunAs: "root", Enabled: true},
	} {
		if err := m.Save(ctx, j); err != nil {
			t.Fatal(err)
		}
	}
	want := cronFile027
	for id := range 7 {
		want = strings.ReplaceAll(want, "LOG/"+strconv.Itoa(id+1)+".log", m.logFile(int64(id+1)))
	}
	if got := read(t, m.file); got != want {
		t.Errorf("cron file:\n%s\nwant:\n%s", got, want)
	}
	// Written again (the panel's start): not touched.
	old := time.Now().Add(-time.Hour)
	os.Chtimes(m.file, old, old)
	if changed, err := m.sync(ctx, true); err != nil || changed {
		t.Fatalf("second sync: changed %v, err %v", changed, err)
	}
	if fi, _ := os.Stat(m.file); !fi.ModTime().Equal(old) {
		t.Error("the cron file was written again")
	}
}

// The cron file is root's only (0600): written so, and an older one with
// the same text (0.27.0's 0644) gets the mode, not a rewrite.
func TestCronFileMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes")
	}
	m, _, _ := newTimerTest(t)
	ctx := context.Background()
	if err := m.Save(ctx, &store.CronJob{Name: "dump", Schedule: "@daily", Command: "date", RunAs: "root", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(m.file)
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("written with %v", fi.Mode())
	}
	text := read(t, m.file)
	old := time.Now().Add(-time.Hour)
	os.Chmod(m.file, 0o644)
	os.Chtimes(m.file, old, old)
	if changed, err := m.sync(ctx, true); err != nil || changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	fi, _ = os.Stat(m.file)
	if fi.Mode().Perm() != 0o600 || !fi.ModTime().Equal(old) || read(t, m.file) != text {
		t.Errorf("after the start: %v %v (want 0600, not written)", fi.Mode(), fi.ModTime())
	}
	// Again: nothing to do.
	os.Chtimes(m.file, old, old)
	if changed, err := m.sync(ctx, true); err != nil || changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if fi, _ = os.Stat(m.file); fi.Mode().Perm() != 0o600 || !fi.ModTime().Equal(old) {
		t.Errorf("second start: %v %v", fi.Mode(), fi.ModTime())
	}
}

func TestTimerFiles(t *testing.T) {
	m, f, chowns := newTimerTest(t)
	ctx := context.Background()
	bindfilter.Set(bindfilter.Status{Working: true})
	site := &store.CronJob{Name: "Queue\x7f %n %i ]", Schedule: "@every 10s", Command: `php8.3 artisan schedule:run >/dev/null; echo "100%" '$HOME' \$x \\`, RunAs: "shop_com", Enabled: true}
	root := &store.CronJob{Name: "Root", Schedule: "@every 5s", Command: "date +%s", RunAs: "root", Enabled: true}
	for _, j := range []*store.CronJob{site, root} {
		if err := m.Save(ctx, j); err != nil {
			t.Fatal(err)
		}
	}
	lib, log := filepath.ToSlash(m.scriptDir), filepath.ToSlash(m.logDir)
	if got, want := read(t, m.scriptPath(1)), "# Managed by the panel. Do not edit: the panel rewrites this file.\n# Cron job 1 (panel-cron-1.service).\n"+
		`( php8.3 artisan schedule:run >/dev/null; echo "100%" '$HOME' \$x \\ ) >> `+log+"/1.log 2>&1\n"; got != want {
		t.Errorf("script:\n%s\nwant:\n%s", got, want)
	}
	if got, want := read(t, m.servicePath(1)), `# Managed by the panel. Do not edit: the panel rewrites this file.
[Unit]
Description=Cron job 1 of the panel
StartLimitIntervalSec=0
Wants=panel-cron-filter.service
After=panel-cron-filter.service

[Service]
Type=oneshot
User=shop_com
WorkingDirectory=-~
Environment=SHELL=/bin/sh PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
# Website code may not listen on other programs' ports (Nefo's bind filter).
Slice=system-panelcron.slice
ExecStart=-/bin/sh `+lib+`/1.sh
TimeoutStopSec=15
LogLevelMax=notice
`; got != want {
		t.Errorf("service:\n%s\nwant:\n%s", got, want)
	}
	if got := read(t, m.servicePath(2)); strings.Contains(got, "bind filter") || strings.Contains(got, "Slice=") || strings.Contains(got, "Wants=") || !strings.Contains(got, "\nUser=root\n") {
		t.Errorf("root's service:\n%s", got)
	}
	// The slice's filter: attached once, by a unit that stays active.
	if got, want := read(t, m.filterPath()), `# Managed by the panel. Do not edit: the panel rewrites this file.
[Unit]
Description=Bind filter of the panel's cron jobs that run every few seconds

[Service]
# Website code may not listen on other programs' ports (Nefo's bind filter):
# attached to system-panelcron.slice, where the jobs of websites' users run.
Type=oneshot
RemainAfterExit=yes
Slice=system-panelcron.slice
ExecStart=`+bindfilter.SliceAttachCommand()+`
`; got != want {
		t.Errorf("filter unit:\n%s\nwant:\n%s", got, want)
	}
	if c := bindfilter.SliceAttachCommand(); !strings.HasSuffix(c, " bindfilter attach-slice") || !strings.HasPrefix(c, "-+/") {
		t.Errorf("attach command %q", c)
	}
	if got, want := read(t, m.timerPath(1)), `# Managed by the panel. Do not edit: the panel rewrites this file.
[Unit]
Description=Cron job 1 of the panel, every 10 seconds

[Timer]
OnCalendar=*-*-* *:*:00/10
AccuracySec=1s

[Install]
WantedBy=timers.target
`; got != want {
		t.Errorf("timer:\n%s\nwant:\n%s", got, want)
	}
	if !strings.Contains(read(t, m.timerPath(2)), "OnCalendar=*-*-* *:*:00/5\n") {
		t.Error("root's timer")
	}
	// Nothing of the name or the command in the units; names from the ID.
	for _, p := range []string{m.servicePath(1), m.timerPath(1)} {
		if s := read(t, p); strings.Contains(s, "Queue") || strings.Contains(s, "artisan") {
			t.Errorf("%s has the name or command:\n%s", p, s)
		}
	}
	// The script: root's, readable by the job's group; the log: the user's.
	if !slices.Contains(*chowns, chownCall{"1.sh", 0, 999}) && !slices.ContainsFunc(*chowns, func(c chownCall) bool {
		return strings.HasPrefix(c.path, ".tmp-") && c.uid == 0 && c.gid == 999
	}) {
		t.Errorf("script owner: %v", *chowns)
	}
	if !slices.Contains(*chowns, chownCall{"1.log", 999, 999}) {
		t.Errorf("log owner: %v", *chowns)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(m.scriptPath(1)); fi.Mode().Perm() != 0o640 {
			t.Errorf("script mode %v", fi.Mode())
		}
		if fi, _ := os.Stat(m.scriptDir); fi.Mode().Perm() != 0o755 {
			t.Errorf("script folder mode %v", fi.Mode())
		}
	}
	calls := strings.Join(f.take(), "\n")
	for _, want := range []string{"systemctl daemon-reload", "systemctl enable --no-reload panel-cron-1.timer", "systemctl restart panel-cron-1.timer",
		"systemctl enable --no-reload panel-cron-2.timer", "systemctl restart panel-cron-2.timer", "systemctl try-restart panel-cron-filter.service"} {
		if !strings.Contains(calls, want) {
			t.Errorf("missing %q in:\n%s", want, calls)
		}
	}
	// Again: nothing to write, reload or restart; the timers are started
	// (a no-op when they run).
	if changed, err := m.sync(ctx, true); err != nil || changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if calls := f.take(); !slices.Equal(calls, []string{"systemctl start panel-cron-1.timer panel-cron-2.timer"}) {
		t.Errorf("second sync: %q", calls)
	}
	// The slice is active but has no filter (its unit started before the
	// BPF file system was there): the unit attaches it again.
	var asked []string
	m.attached = func(cg string) (bool, error) { asked = append(asked, cg); return false, nil }
	if changed, err := m.sync(ctx, true); err != nil || changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	if calls := f.take(); !slices.Equal(calls, []string{"systemctl restart panel-cron-filter.service", "systemctl start panel-cron-1.timer panel-cron-2.timer"}) {
		t.Errorf("slice without the filter: %q", calls)
	}
	if !slices.Equal(asked, []string{"/system.slice/system-panelcron.slice"}) {
		t.Errorf("asked %q", asked)
	}
	m.attached = func(string) (bool, error) { return true, nil }
	m.sync(ctx, true)
	if calls := f.take(); !slices.Equal(calls, []string{"systemctl start panel-cron-1.timer panel-cron-2.timer"}) {
		t.Errorf("slice with the filter: %q", calls)
	}
	// Without the filter (the start found it does not work): rewritten.
	bindfilter.Set(bindfilter.Status{})
	if err := m.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if s := read(t, m.servicePath(1)); strings.Contains(s, "Slice=") || strings.Contains(s, "Wants=") {
		t.Error("the filter's lines stayed")
	}
	if exists(m.filterPath()) {
		t.Error("the filter's unit stayed")
	}
	if calls := f.take(); !slices.Equal(calls, []string{"systemctl stop panel-cron-filter.service", "systemctl daemon-reload", "systemctl start panel-cron-1.timer panel-cron-2.timer"}) {
		t.Errorf("filter off: %q", calls)
	}
}

func TestTimersFollowChanges(t *testing.T) {
	m, f, _ := newTimerTest(t)
	ctx := context.Background()
	j := &store.CronJob{Name: "q", Schedule: "@every 10s", Command: "echo 1", RunAs: "shop_com", Enabled: true}
	if err := m.Save(ctx, j); err != nil {
		t.Fatal(err)
	}
	f.take()
	// A new interval: the timer restarts; a new command: only the script.
	j.Schedule = "@every 20s"
	m.Save(ctx, j)
	if calls := f.take(); !slices.Equal(calls, []string{"systemctl daemon-reload", "systemctl restart panel-cron-1.timer"}) {
		t.Errorf("interval: %q", calls)
	}
	j.Command = "echo 2"
	m.Save(ctx, j)
	if calls := f.take(); !slices.Equal(calls, []string{"systemctl start panel-cron-1.timer"}) || !strings.Contains(read(t, m.scriptPath(1)), "( echo 2 )") {
		t.Errorf("command: %q", calls)
	}
	files := []string{m.timerPath(1), m.servicePath(1), m.scriptPath(1), m.wantsPath(1)}
	gone := func(what string) {
		t.Helper()
		for _, p := range files {
			if exists(p) {
				t.Errorf("%s: %s is left", what, p)
			}
		}
		if calls := f.take(); !slices.Equal(calls, []string{"systemctl stop panel-cron-1.timer", "systemctl daemon-reload", "systemctl reset-failed panel-cron-1.service"}) {
			t.Errorf("%s: %q", what, calls)
		}
	}
	// Off: the files go; on again: back.
	j.Enabled = false
	m.Save(ctx, j)
	gone("off")
	if !exists(m.logFile(1)) {
		t.Error("the log of a job that is off went")
	}
	j.Enabled = true
	m.Save(ctx, j)
	for _, p := range files {
		if !exists(p) {
			t.Errorf("on again: %s is missing", p)
		}
	}
	f.take()
	// A cron schedule: a line in the cron file instead.
	j.Schedule = "* * * * *"
	m.Save(ctx, j)
	gone("to a cron schedule")
	if !strings.Contains(read(t, m.file), "* * * * * shop_com ( echo 2 )") {
		t.Error("no cron line")
	}
	// Back to seconds, then the user is gone (the website was deleted).
	j.Schedule = "@every 5s"
	m.Save(ctx, j)
	if strings.Contains(read(t, m.file), "echo 2") {
		t.Error("the cron line stayed")
	}
	f.take()
	m.users = func(context.Context) (map[string][2]int, error) { return map[string][2]int{"root": {0, 0}}, nil }
	m.Sync(ctx)
	gone("user gone")
	// Deleted: the log goes too.
	m.users = func(context.Context) (map[string][2]int, error) {
		return map[string][2]int{"root": {0, 0}, "shop_com": {999, 999}}, nil
	}
	m.Sync(ctx)
	f.take()
	if err := m.Delete(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	gone("deleted")
	if exists(m.logFile(1)) {
		t.Error("the log stayed")
	}
}

func TestInstalledIDs(t *testing.T) {
	m, f, _ := newTimerTest(t)
	os.MkdirAll(m.scriptDir, 0o755)
	os.MkdirAll(filepath.Join(m.unitDir, "timers.target.wants"), 0o755)
	for _, p := range []string{
		filepath.Join(m.unitDir, "panel-cron-7.timer"), filepath.Join(m.unitDir, "panel-cron-8.service"),
		filepath.Join(m.unitDir, "timers.target.wants", "panel-cron-9.timer"), filepath.Join(m.scriptDir, "10.sh"),
		// not the panel's
		filepath.Join(m.unitDir, "panel-cron-0.timer"), filepath.Join(m.unitDir, "panel-cron-x.timer"),
		filepath.Join(m.unitDir, "panel-cron-07.timer"), filepath.Join(m.unitDir, "panel-cron-11.timer.bak"),
		filepath.Join(m.unitDir, "panel-daemon-3.service"), filepath.Join(m.scriptDir, "notes.sh"),
	} {
		os.WriteFile(p, nil, 0o644)
	}
	if got := m.installedIDs(); !slices.Equal(got, []int64{7, 8, 9, 10}) {
		t.Fatalf("installedIDs = %v", got)
	}
	// No such jobs: removed; the files that are not the panel's stay.
	m.Sync(context.Background())
	if got := m.installedIDs(); len(got) != 0 {
		t.Errorf("left: %v", got)
	}
	for _, n := range []string{"panel-cron-0.timer", "panel-cron-x.timer", "panel-cron-07.timer", "panel-daemon-3.service"} {
		if !exists(filepath.Join(m.unitDir, n)) {
			t.Errorf("%s was removed", n)
		}
	}
	if !slices.Contains(f.take(), "systemctl stop panel-cron-7.timer panel-cron-8.timer panel-cron-9.timer panel-cron-10.timer") {
		t.Error("the timers were not stopped")
	}
}

func TestRefreshWithoutJobs(t *testing.T) {
	m, f, _ := newTimerTest(t)
	m.Refresh(context.Background())
	if exists(m.file) || exists(m.logDir) || exists(m.scriptDir) {
		t.Error("a server without cron jobs got files")
	}
	if calls := f.take(); len(calls) != 0 {
		t.Errorf("calls: %q", calls)
	}
}

func TestNoSystemd(t *testing.T) {
	m, f, _ := newTimerTest(t)
	m.systemd = func() bool { return false }
	if err := m.Save(context.Background(), &store.CronJob{Name: "q", Schedule: "@every 10s", Command: "true", RunAs: "root", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if exists(m.timerPath(1)) || len(f.take()) != 0 {
		t.Error("timer written without systemd")
	}
}

func TestStopUser(t *testing.T) {
	m, f, _ := newTimerTest(t)
	ctx := context.Background()
	for _, j := range []*store.CronJob{
		{Name: "a", Schedule: "@every 10s", Command: "true", RunAs: "shop_com", Enabled: true},
		{Name: "b", Schedule: "* * * * *", Command: "true", RunAs: "shop_com", Enabled: true},
		{Name: "c", Schedule: "@every 5s", Command: "true", RunAs: "root", Enabled: true},
		{Name: "d", Schedule: "@every 5s", Command: "true", RunAs: "shop_com", Enabled: false},
	} {
		m.Save(ctx, j)
	}
	f.take()
	if err := m.StopUser(ctx, "shop_com"); err != nil {
		t.Fatal(err)
	}
	if calls := f.take(); !slices.Equal(calls, []string{"systemctl stop panel-cron-1.timer panel-cron-1.service panel-cron-4.timer panel-cron-4.service"}) {
		t.Errorf("calls: %q", calls)
	}
	if m.StopUser(ctx, "nobody_here"); len(f.take()) != 0 {
		t.Error("calls for a user without jobs")
	}
}

func TestRunNowThroughTheService(t *testing.T) {
	m, f, _ := newTimerTest(t)
	ctx := context.Background()
	old := pollEvery
	pollEvery = 5 * time.Millisecond
	t.Cleanup(func() { pollEvery = old })
	j := &store.CronJob{Name: "q", Schedule: "@every 10s", Command: "echo hi", RunAs: "shop_com", Enabled: true}
	m.Save(ctx, j)
	os.WriteFile(m.logFile(1), []byte("an earlier run\n"), 0o600)
	f.onStart = func(unit string) {
		lf, _ := os.OpenFile(m.logFile(1), os.O_WRONLY|os.O_APPEND, 0)
		lf.WriteString("hi\n")
		time.Sleep(20 * time.Millisecond)
		lf.WriteString("bye\n")
		lf.Close()
	}
	f.show = "ExecMainCode=1\nExecMainStatus=0\n"
	f.take()
	var out bytes.Buffer
	if err := m.RunNow(ctx, 1, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "hi\nbye\n" {
		t.Errorf("output %q", out.String())
	}
	if calls := f.take(); !slices.Equal(calls, []string{"systemctl start panel-cron-1.service", "systemctl show --no-pager --property=ExecMainCode,ExecMainStatus panel-cron-1.service"}) {
		t.Errorf("calls: %q", calls)
	}
	f.show = "ExecMainCode=1\nExecMainStatus=3\n"
	if err := m.RunNow(ctx, 1, io.Discard); err == nil || !strings.Contains(err.Error(), "exit status 3") {
		t.Errorf("exit 3: %v", err)
	}
	f.show = "ExecMainCode=2\nExecMainStatus=9\n"
	if err := m.RunNow(ctx, 1, io.Discard); err == nil || !strings.Contains(err.Error(), "signal 9") {
		t.Errorf("killed: %v", err)
	}
	// Off: no service, so it runs at once, as a minute job does.
	j.Enabled = false
	m.Save(ctx, j)
	f.take()
	out.Reset()
	if err := m.RunNow(ctx, 1, &out); err != nil || out.String() != "streamed\n" {
		t.Fatalf("off: %v %q", err, out.String())
	}
	if calls := f.take(); len(calls) != 1 || !strings.HasPrefix(calls[0], "runuser -u shop_com -- /bin/sh -c echo hi") {
		t.Errorf("off: %q", calls)
	}
}

// The script runs the command as cron runs the line of a minute job:
// "/bin/sh script" prints what "/bin/sh -c '( command ) >> log 2>&1'" does,
// for %, quotes, $, backslashes and globs (no newlines: refused).
func TestScriptRunsLikeACronLine(t *testing.T) {
	sh, err := exec.LookPath("/bin/sh")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("no /bin/sh")
	}
	m, _, _ := newTimerTest(t)
	m.logDir = t.TempDir()
	cmds := []string{
		`printf '%s|%%|%d\n' "a b" 5`,
		`echo "100%" '50%' \%  %% %Y`,
		`echo 'single "double"' "double 'single'" "es\"caped" 'it'\''s'`,
		`echo $HOME "$HOME" '$HOME' \$HOME ${HOME:-x} $(echo sub) ` + "`echo back`",
		`echo a\\b "a\\b" 'a\\b' a\b "\n" '\t' \\\\`,
		`echo * | wc -w; echo "*" '?'`,
		`x=1; [ "$x" = 1 ] && echo yes || echo no; false; echo $?`,
		`echo out; echo err >&2; exit 3`,
		`echo "#not a comment" # but this is`,
		`date +%s >/dev/null && echo date-ok`,
	}
	for i, c := range cmds {
		j := &store.CronJob{ID: int64(100 + i), Command: c}
		want := filepath.Join(t.TempDir(), "want.log")
		exec.Command(sh, "-c", "( "+c+" ) >> "+want+" 2>&1").Run()
		os.MkdirAll(m.scriptDir, 0o755)
		os.WriteFile(m.scriptPath(j.ID), []byte(m.script(j)), 0o644)
		exec.Command(sh, m.scriptPath(j.ID)).Run()
		got, _ := os.ReadFile(m.logFile(j.ID))
		w, _ := os.ReadFile(want)
		if string(got) != string(w) {
			t.Errorf("%s:\n script: %q\n sh -c:  %q", c, got, w)
		}
	}
}

// The security check: the slice of website users' jobs every few seconds,
// when it runs without the filter.
func TestSliceUnfiltered(t *testing.T) {
	m, _, _ := newTimerTest(t)
	ctx := context.Background()
	bindfilter.Set(bindfilter.Status{Working: true})
	state := struct {
		ok  bool
		err error
	}{}
	var asked []string
	m.attached = func(cg string) (bool, error) { asked = append(asked, cg); return state.ok, state.err }
	wantJobs := false
	check := func(what string, want bool) {
		t.Helper()
		jobs, got := m.SliceUnfiltered(ctx)
		if want != slices.Equal(got, []string{"system-panelcron.slice"}) || (!want && got != nil) || jobs != wantJobs {
			t.Errorf("%s: %v %q", what, jobs, got)
		}
	}
	// No job of a website's user every few seconds: not looked at.
	for _, j := range []*store.CronJob{
		{Name: "root", Schedule: "@every 5s", Command: "date", RunAs: "root", Enabled: true},
		{Name: "minute", Schedule: "* * * * *", Command: "date", RunAs: "shop_com", Enabled: true},
		{Name: "off", Schedule: "@every 10s", Command: "date", RunAs: "shop_com", Enabled: false},
	} {
		if err := m.Save(ctx, j); err != nil {
			t.Fatal(err)
		}
	}
	check("no such job", false)
	if len(asked) != 0 {
		t.Errorf("asked %q", asked)
	}
	if err := m.Save(ctx, &store.CronJob{Name: "queue", Schedule: "@every 10s", Command: "date", RunAs: "shop_com", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	wantJobs = true
	state.ok, state.err = true, nil
	asked = nil // the save's sync asked too
	check("filtered", false)
	if !slices.Equal(asked, []string{"/system.slice/system-panelcron.slice"}) {
		t.Errorf("asked %q", asked)
	}
	state.ok, state.err = false, nil
	check("active without the filter", true)
	state.ok, state.err = false, &os.PathError{Op: "open", Path: "/sys/fs/cgroup/system.slice/system-panelcron.slice", Err: os.ErrNotExist}
	check("not active (runs nothing)", false)
	state.ok, state.err = false, errors.New("bpf: operation not permitted")
	check("cannot be read", true)
	// The filter does not work on this server: its own finding, not this.
	wantJobs = false
	bindfilter.Set(bindfilter.Status{})
	state.ok, state.err = false, nil
	check("filter off", false)
	bindfilter.Set(bindfilter.Status{Working: true})
	m.systemd = func() bool { return false }
	check("no systemd", false)
}

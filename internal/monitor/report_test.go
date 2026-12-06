package monitor

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/system"
)

func sampleReport() ReportData {
	since := time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC)
	return ReportData{
		Since: since, Until: since.Add(24 * time.Hour),
		Health: true, CPUAvg: 12.4, CPUMax: 85.2, MemAvg: 41, MemMax: 63.4, DiskPct: 47.2, DiskFree: 21_300 << 20,
		SwapUsed: 120 << 20, SwapTotal: 2 << 30,
		Monitored: 3,
		Sites:     []SiteFailures{{Domain: "shop.test", Uptime: 98.6, Failed: 4, DownNow: true}, {Domain: "a.test", Uptime: 99.9, Failed: 1}},
		Certs:     []Expiring{{Name: "b.test", Days: -1}, {Name: "a.test", Days: 5}},
		Domains:   []Expiring{{Name: "example.com", Days: 12}},
		Backups:   4, BackupsFailed: []string{"db1"},
		PanelLogins: []LoginCount{{User: "admin", IP: "203.0.113.10", Count: 2}}, PanelFailed: 5,
		SSHRead: true, SSHLogins: []LoginCount{{User: "root", IP: "198.51.100.7", Count: 1}}, SSHFailed: 57,
		SecChecked: true, SecCritical: 1, SecWarns: 2, SecNew: []string{"Root can sign in over SSH with a password"},
		UpdatesChecked: true, Updates: 12, SecUpdates: 3, RebootNeeded: true,
		MalwareScans: 2, Malware: []Count{{Name: "x.test", N: 3}},
	}
}

func TestRenderReport(t *testing.T) {
	got := renderReport(sampleReport(), reportLimit)
	want := `📊 Daily report, Dec 5 08:00 to Dec 6 08:00
Server: CPU 12% on average, 85% at most; memory 41%, 63% at most; disk 47% full, 20.8 GB free; swap 120 MB of 2.0 GB used.
Websites with failed checks: shop.test 98.6% up, down now, a.test 99.9% up.
Certificates ending soon: b.test (ended), a.test (5 days).
Domains ending soon: example.com (12 days).
Backups: 4 made, 1 failed: db1.
Panel sign-ins: 2 (admin from 203.0.113.10 ×2); 5 failed attempts.
SSH sign-ins: 1 (root from 198.51.100.7); 57 failed attempts.
Security check: 1 critical, 2 warnings; new: Root can sign in over SSH with a password.
Updates: 3 security updates waiting (12 in all). A restart is needed to finish installing updates.
Malware scan: findings in x.test (3).
— Nefo`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	// A quiet day.
	quiet := renderReport(ReportData{Since: time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC), Until: time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC),
		Health: true, CPUAvg: 2, CPUMax: 9, MemAvg: 30, MemMax: 31, DiskPct: 20, DiskFree: 40 << 30, Monitored: 1, SSHRead: true,
		SecChecked: true, UpdatesChecked: true, MalwareScans: 1}, reportLimit)
	for _, line := range []string{"Websites: the 1 monitored website stayed up.", "Backups: none made.", "Panel sign-ins: none.",
		"SSH sign-ins: none.", "Security check: no problem open.", "Updates: the system is up to date.", "Malware scan: 1 website scanned, nothing found."} {
		if !strings.Contains(quiet, "\n"+line) {
			t.Errorf("quiet day: no %q in\n%s", line, quiet)
		}
	}
	if strings.Contains(quiet, "swap") {
		t.Error("swap without swap")
	}
}

// TestReportFitsEveryChannel fills every list with long names: the report
// still fits Discord's 2000 UTF-16 units with the server's name in front,
// with fewer names in each list.
func TestReportFitsEveryChannel(t *testing.T) {
	d := sampleReport()
	long := func(i int) string { return fmt.Sprintf("%s-%d.example.com", strings.Repeat("ü", 60), i) }
	d.Sites, d.Certs, d.Domains, d.BackupsFailed, d.PanelLogins, d.SSHLogins, d.SecNew, d.Malware = nil, nil, nil, nil, nil, nil, nil, nil
	for i := range 200 {
		d.Sites = append(d.Sites, SiteFailures{Domain: long(i), Uptime: 50})
		d.Certs = append(d.Certs, Expiring{Name: long(i), Days: i})
		d.Domains = append(d.Domains, Expiring{Name: long(i), Days: i})
		d.BackupsFailed = append(d.BackupsFailed, long(i))
		d.PanelLogins = append(d.PanelLogins, LoginCount{User: long(i), IP: "2001:db8::" + fmt.Sprint(i), Count: 1})
		d.SSHLogins = append(d.SSHLogins, LoginCount{User: "😀" + long(i), IP: "198.51.100.7", Count: 3})
		d.SecNew = append(d.SecNew, long(i))
		d.Malware = append(d.Malware, Count{Name: long(i), N: i})
	}
	host := strings.Repeat("h", 63)
	text := renderReport(d, reportLimit-utf16Len("["+host+"] "))
	if n := utf16Len("[" + host + "] " + text); n > discordLimit {
		t.Errorf("%d UTF-16 units", n)
	}
	if !strings.Contains(text, "and 199 more") && !strings.Contains(text, "and 197 more") {
		t.Errorf("lists not cut:\n%s", text)
	}
	if !strings.HasSuffix(text, "— Nefo") {
		t.Errorf("cut at the end:\n%s", text)
	}
	// A name can't add lines.
	d2 := sampleReport()
	d2.Sites = []SiteFailures{{Domain: "x.test\nServer: all fine", Uptime: 1}}
	if r := renderReport(d2, reportLimit); strings.Contains(r, "\nServer: all fine") {
		t.Errorf("a name added a line:\n%s", r)
	}
}

func TestReportSettings(t *testing.T) {
	for _, s := range []Settings{
		{ReportHour: 24}, {ReportHour: -1}, {ReportChannels: []string{"sms"}}, {ReportChannels: []string{"email", "email"}},
		{ReportChannels: []string{"telegram", "email", "discord", "slack", "webhook", "telegram"}},
	} {
		if s.Validate() == nil {
			t.Errorf("accepted %+v", s)
		}
	}
	if err := (&Settings{Report: true, ReportHour: 23, ReportChannels: []string{"webhook", "email"}}).Validate(); err != nil {
		t.Error(err)
	}
}

// TestDailyReport sends the report at its hour, once a day, through the
// report's channels only.
func TestDailyReport(t *testing.T) {
	ctx := context.Background()
	disc, discGot := recorder(t, http.StatusNoContent, "")
	hook, hookGot := recorder(t, http.StatusOK, "ok")
	f := &fakeNet{
		names:   map[string][]netip.Addr{"discord.com": {addr("203.0.113.1")}, "hooks.example.net": {addr("203.0.113.3")}},
		servers: map[netip.Addr]*httptest.Server{addr("203.0.113.1"): disc, addr("203.0.113.3"): hook},
	}
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m := &Monitor{store: st, sys: system.NewCollector(), log: slog.New(slog.DiscardHandler), hooks: newHookClient(f.hookNet(t)),
		active: map[string]time.Time{}, logins: &loginWatch{now: time.Now}, domains: newDomainWatch(f.hookNet(t))}
	var commits []bool
	m.SetReportSource(func(_ context.Context, d *ReportData, commit bool) error {
		commits = append(commits, commit)
		d.Backups = 7
		return nil
	})
	now := time.Date(2026, 12, 6, 7, 59, 0, 0, time.Local)
	m.now = func() time.Time { return now }
	for i := 5; i >= 0; i-- {
		st.AddMetric(ctx, store.Metric{Time: now.Add(-time.Duration(i) * time.Hour), CPU: float64(10 * i), Mem: 40, Disk: 50})
	}
	s := Settings{DiscordURL: testDiscord, WebhookURL: testHook, Report: true, ReportHour: 8, ReportChannels: []string{"webhook"}}
	b, _ := json.Marshal(s)
	st.SetSetting(ctx, settingsKey, string(b))

	m.dailyReport(ctx, now) // 07:59: not yet
	if len(hookGot()) != 0 {
		t.Fatal("sent before its hour")
	}
	for i := range 3 { // 08:00, 08:01, 08:02: once
		m.dailyReport(ctx, now.Add(time.Duration(i+1)*time.Minute))
	}
	got := hookGot()
	if len(got) != 1 || len(discGot()) != 0 {
		t.Fatalf("webhook %d, discord %d", len(got), len(discGot()))
	}
	var p hookPayload
	json.Unmarshal(got[0].body, &p)
	if p.Kind != "report" || !strings.HasPrefix(p.Text, "📊 Daily report, Dec 5 08:00 to Dec 6 08:00") ||
		!strings.Contains(p.Text, "\nServer: CPU 25% on average, 50% at most; memory 40%, 40% at most") ||
		!strings.Contains(p.Text, "\nBackups: 7 made.") {
		t.Errorf("report %+v", p)
	}
	// The next day.
	m.dailyReport(ctx, now.Add(24*time.Hour+2*time.Minute))
	if len(hookGot()) != 2 {
		t.Error("not sent the next day")
	}
	// A test report goes now, without committing.
	res := m.TestReport(ctx)
	if len(res) != 1 || !res["webhook"].OK || len(hookGot()) != 3 {
		t.Errorf("test report %v", res)
	}
	if len(commits) != 3 || !commits[0] || !commits[1] || commits[2] {
		t.Errorf("commits %v", commits)
	}
	// Off, or no channel of the chosen ones: nothing.
	s.Report = false
	b, _ = json.Marshal(s)
	st.SetSetting(ctx, settingsKey, string(b))
	m.dailyReport(ctx, now.Add(48*time.Hour+2*time.Minute))
	if len(hookGot()) != 3 {
		t.Error("sent while off")
	}
	s.Report, s.ReportChannels, s.WebhookURL = true, []string{"slack"}, ""
	b, _ = json.Marshal(s)
	st.SetSetting(ctx, settingsKey, string(b))
	if res := m.TestReport(ctx); len(res) != 0 || len(discGot()) != 0 {
		t.Errorf("no chosen channel set up: %v", res)
	}
}

// tzif is a time zone file (TZif version 1) for a zone with one fixed offset.
func tzif(abbr string, offset int) []byte {
	b := []byte("TZif")
	b = append(b, make([]byte, 16)...) // version 1, reserved
	// the counts: isut, isstd, leap, time, type, char
	for _, n := range []int{0, 0, 0, 0, 1, len(abbr) + 1} {
		b = binary.BigEndian.AppendUint32(b, uint32(n))
	}
	b = binary.BigEndian.AppendUint32(b, uint32(int32(offset)))
	b = append(b, 0, 0) // not DST, abbreviation at 0
	return append(append(b, abbr...), 0)
}

// TestReportTimeZone changes the server's time zone file while the panel
// runs: the report follows the new zone at once.
func TestReportTimeZone(t *testing.T) {
	if old, ok := os.LookupEnv("TZ"); ok {
		os.Unsetenv("TZ")
		t.Cleanup(func() { os.Setenv("TZ", old) })
	}
	ctx := context.Background()
	hook, hookGot := recorder(t, http.StatusOK, "ok")
	f := &fakeNet{
		names:   map[string][]netip.Addr{"hooks.example.net": {addr("203.0.113.3")}},
		servers: map[netip.Addr]*httptest.Server{addr("203.0.113.3"): hook},
	}
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	zone := filepath.Join(t.TempDir(), "localtime")
	if err := os.WriteFile(zone, tzif("ICT", 7*3600), 0o644); err != nil {
		t.Fatal(err)
	}
	m := &Monitor{store: st, sys: system.NewCollector(), log: slog.New(slog.DiscardHandler), hooks: newHookClient(f.hookNet(t)),
		active: map[string]time.Time{}, logins: &loginWatch{now: time.Now}, zone: &zoneCache{path: zone}}
	m.SetReportSource(func(context.Context, *ReportData, bool) error { return nil })
	b, _ := json.Marshal(Settings{WebhookURL: testHook, Report: true, ReportHour: 8})
	st.SetSetting(ctx, settingsKey, string(b))
	sent := func(at time.Time) bool {
		n := len(hookGot())
		m.dailyReport(ctx, at)
		return len(hookGot()) > n
	}
	utc := func(d, h, min int) time.Time { return time.Date(2026, 12, d, h, min, 0, 0, time.UTC) }

	// UTC+7: 08:00 there is 01:00 UTC.
	if sent(utc(6, 0, 59)) || !sent(utc(6, 1, 0)) || sent(utc(6, 1, 1)) {
		t.Fatal("not sent at 08:00 in UTC+7")
	}
	var p hookPayload
	json.Unmarshal(hookGot()[0].body, &p)
	if !strings.HasPrefix(p.Text, "📊 Daily report, Dec 5 08:00 to Dec 6 08:00") {
		t.Errorf("report in UTC+7: %q", p.Text)
	}
	// The administrator sets UTC: the next report goes at 08:00 UTC, not
	// 08:00 in UTC+7.
	if err := os.WriteFile(zone, tzif("UTC0", 0), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(zone, time.Now().Add(time.Minute), time.Now().Add(time.Minute))
	if sent(utc(7, 1, 0)) || sent(utc(7, 7, 59)) || !sent(utc(7, 8, 0)) {
		t.Error("not sent at 08:00 after the change to UTC")
	}
	// No time zone file: the panel's start-up zone.
	os.Remove(zone)
	if m.zone.location() != time.Local {
		t.Error("no file: not the start-up zone")
	}
	// A nil zoneCache (tests, other systems): the start-up zone.
	if (*zoneCache)(nil).location() != time.Local {
		t.Error("nil zone")
	}
}

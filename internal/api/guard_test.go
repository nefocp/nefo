package api

import (
	"strings"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/seccheck"
	"github.com/nefocp/nefo/internal/security"
)

func TestMalwareSlotAndNext(t *testing.T) {
	loc := time.FixedZone("ICT", 7*3600)
	at := func(s string) time.Time {
		t.Helper()
		v, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	weekly := malwareSchedule{On: true, Frequency: "weekly", Weekday: 0, Hour: 3} // Sunday 03:00
	daily := malwareSchedule{On: true, Frequency: "daily", Hour: 23}
	for _, tc := range []struct {
		ms              malwareSchedule
		now, slot, next string
	}{
		{weekly, "2026-12-09 10:00", "2026-12-06 03:00", "2026-12-13 03:00"}, // Wednesday
		{weekly, "2026-12-06 02:59", "2026-11-29 03:00", "2026-12-06 03:00"}, // Sunday, just before
		{weekly, "2026-12-06 03:00", "2026-12-06 03:00", "2026-12-13 03:00"},
		{weekly, "2026-12-12 23:59", "2026-12-06 03:00", "2026-12-13 03:00"}, // Saturday
		{malwareSchedule{Frequency: "weekly", Weekday: 6, Hour: 0}, "2026-12-12 00:30", "2026-12-12 00:00", "2026-12-19 00:00"},
		{daily, "2026-12-09 22:00", "2026-12-08 23:00", "2026-12-09 23:00"},
		{daily, "2026-12-09 23:10", "2026-12-09 23:00", "2026-12-10 23:00"},
		{daily, "2027-01-01 00:10", "2026-12-31 23:00", "2027-01-01 23:00"},
	} {
		now := at(tc.now)
		if got := malwareSlot(tc.ms, now); !got.Equal(at(tc.slot)) {
			t.Errorf("%+v at %s: slot %s, want %s", tc.ms, tc.now, got, tc.slot)
		}
		if got := malwareNext(tc.ms, now); !got.Equal(at(tc.next)) {
			t.Errorf("%+v at %s: next %s, want %s", tc.ms, tc.now, got, tc.next)
		}
	}
}

func TestMalwareDue(t *testing.T) {
	ms := malwareSchedule{On: true, Frequency: "weekly", Weekday: 0, Hour: 3}
	sun := time.Date(2026, 12, 6, 3, 0, 0, 0, time.Local)
	slot := malwareSlot(ms, sun)
	// Turned on after this week's time: the state holds the slot just past
	// (handleSetMalwareSchedule), so nothing runs before next Sunday.
	done := malwareState{Slot: slot, Started: sun.Add(time.Minute), Finished: sun.Add(time.Hour)}
	for _, tc := range []struct {
		name string
		ms   malwareSchedule
		st   malwareState
		now  time.Time
		due  bool
		new  bool
		stop bool
	}{
		{"never ran", ms, malwareState{}, sun.Add(5 * time.Minute), true, true, false},
		{"off", malwareSchedule{Frequency: "weekly"}, malwareState{}, sun.Add(5 * time.Minute), false, false, false},
		{"done this week", ms, done, sun.Add(48 * time.Hour), false, false, false},
		{"next week", ms, done, sun.AddDate(0, 0, 7), true, true, false},
		{"cut by a restart", ms, malwareState{Slot: slot, Started: sun}, sun.Add(2 * time.Hour), true, false, false},
		{"cut a day ago", ms, malwareState{Slot: slot, Started: sun}, sun.Add(25 * time.Hour), false, false, false},
		{"cut, past midnight", ms, malwareState{Slot: slot, Started: sun}, sun.Add(21 * time.Hour), false, false, false},
		{"paused just now", ms, malwareState{Slot: slot, Started: sun, Paused: "load 3.10 on 2 CPU", PausedAt: sun.Add(20 * time.Minute)}, sun.Add(30 * time.Minute), false, false, false},
		{"paused an hour ago", ms, malwareState{Slot: slot, Started: sun, Paused: "load 3.10 on 2 CPU", PausedAt: sun.Add(20 * time.Minute)}, sun.Add(80 * time.Minute), true, false, false},
		// Busy all day: it goes on every hour on the day it started (Sunday).
		{"paused again in the evening", ms, malwareState{Slot: slot, Started: sun, Paused: "load 3.10 on 2 CPU", PausedAt: sun.Add(18 * time.Hour)}, sun.Add(19*time.Hour + time.Minute), true, false, false},
		{"paused, not an hour yet", ms, malwareState{Slot: slot, Started: sun, Paused: "load 3.10 on 2 CPU", PausedAt: sun.Add(18 * time.Hour)}, sun.Add(18*time.Hour + 59*time.Minute), false, false, false},
		{"last try of the day", ms, malwareState{Slot: slot, Started: sun, Paused: "load 3.10 on 2 CPU", PausedAt: sun.Add(19*time.Hour + 50*time.Minute)}, sun.Add(20*time.Hour + 50*time.Minute), true, false, false},
		// Paused at 23:10: no hour left on Sunday, it stops.
		{"no hour left", ms, malwareState{Slot: slot, Started: sun, Paused: "load 3.10 on 2 CPU", PausedAt: sun.Add(20*time.Hour + 10*time.Minute)}, sun.Add(20*time.Hour + 11*time.Minute), false, false, true},
		// The panel was down past midnight: it stops too.
		{"the day ended", ms, malwareState{Slot: slot, Started: sun, Paused: "load 3.10 on 2 CPU", PausedAt: sun.Add(17 * time.Hour)}, sun.Add(22 * time.Hour), false, false, true},
		{"stopped", ms, malwareState{Slot: slot, Started: sun, Paused: "load 3.10 on 2 CPU", PausedAt: sun.Add(20 * time.Hour), Stopped: true}, sun.Add(20*time.Hour + 30*time.Minute), false, false, true},
		{"next week after a stop", ms, malwareState{Slot: slot, Started: sun, Paused: "load 3.10 on 2 CPU", PausedAt: sun.Add(20 * time.Hour), Stopped: true}, sun.AddDate(0, 0, 7), true, true, false},
		// A round started by hand late in the evening: the same rule.
		{"run by hand at 23:30", ms, malwareState{Slot: slot, Started: sun.Add(20*time.Hour + 30*time.Minute), Paused: "low memory", PausedAt: sun.Add(20*time.Hour + 45*time.Minute)}, sun.Add(20*time.Hour + 46*time.Minute), false, false, true},
	} {
		st, due := malwareDue(tc.ms, tc.st, tc.now)
		if due != tc.due || st.Stopped != tc.stop {
			t.Errorf("%s: due %v, stopped %v", tc.name, due, st.Stopped)
			continue
		}
		if due && tc.new != (st.Started == tc.now && st.Finished.IsZero() && st.New == 0) {
			t.Errorf("%s: state %+v", tc.name, st)
		}
		if due && tc.new && !st.Slot.Equal(malwareSlot(tc.ms, tc.now)) {
			t.Errorf("%s: slot %s", tc.name, st.Slot)
		}
	}
}

func TestMalwareAlert(t *testing.T) {
	st := malwareState{New: 32, Found: []malwareFound{
		{Domain: "a.example", Path: "wp-content/uploads/x.php", Rule: "php-in-uploads", Name: "PHP file in uploads", Severity: "high"},
		{Domain: "b.example", Path: "index.php", Rule: "obfuscated", Name: "Obfuscated code", Severity: "medium"},
	}}
	got := malwareAlert(st)
	for _, want := range []string{
		"found 32 new suspicious file(s):",
		"\n- [high] a.example: wp-content/uploads/x.php (PHP file in uploads)",
		"\n- [check] b.example: index.php (Obfuscated code)",
		"\n… and 30 more",
		"Nothing was quarantined.",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("alert lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "stayed busy") {
		t.Fatalf("finished round:\n%s", got)
	}
	st.Stopped, st.Scanned, st.Sites = true, 3, 9
	if got := malwareAlert(st); !strings.Contains(got, "\nThe server stayed busy: 3 of 9 websites were scanned, the others wait for the next scheduled time.") {
		t.Fatalf("stopped round:\n%s", got)
	}
}

// The new routes: their answers without fail2ban, nft, ufw or a stack.
func TestGuardRoutes(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	res, out := e.do(t, "GET", "/api/security/fail2ban/web", nil, nil)
	if res.StatusCode != 200 || out["settings"].(map[string]any)["wordpress"].(map[string]any)["maxretry"].(float64) != 10 {
		t.Fatalf("website jails: %d %v", res.StatusCode, out)
	}
	for _, tc := range []struct {
		method, path string
		body         any
		status       int
		code         string
	}{
		{"PUT", "/api/security/fail2ban/web", map[string]any{"wordpress": map[string]any{"on": true, "maxretry": 0, "findtime": 10, "bantime": 60}}, 400, "invalid_jail_limits"},
		{"PUT", "/api/security/fail2ban/web", map[string]any{"wordpress": map[string]any{"on": true, "maxretry": 5, "findtime": 10, "bantime": 60},
			"scan": map[string]any{"maxretry": 5, "findtime": 10, "bantime": 60}, "auth": map[string]any{"maxretry": 5, "findtime": 10, "bantime": 60},
			"ignore": []string{"0.0.0.0/0"}}, 400, "invalid_ip"},
		{"PUT", "/api/security/country", map[string]any{"mode": "block", "countries": []string{"CN"}}, 400, "country_no_ports"},
		{"PUT", "/api/security/country", map[string]any{"mode": "deny", "countries": []string{"CN"}, "ssh": true}, 400, "invalid_geo_mode"},
		{"POST", "/api/security/country/preview", map[string]any{"mode": "block", "countries": []string{"Q1"}, "ssh": true}, 400, "invalid_country"},
		{"DELETE", "/api/security/forwards/9", nil, 404, "not_found"},
		{"PUT", "/api/malware/schedule", map[string]any{"on": true, "frequency": "weekly", "weekday": 0, "hour": 24}, 400, "invalid_scan_schedule"},
		{"PUT", "/api/malware/schedule", map[string]any{"on": true, "frequency": "monthly", "weekday": 0, "hour": 3}, 400, "invalid_scan_schedule"},
	} {
		res, out := e.do(t, tc.method, tc.path, tc.body, nil)
		if res.StatusCode != tc.status || out["error"] != tc.code {
			t.Errorf("%s %s: %d %v, want %d %s", tc.method, tc.path, res.StatusCode, out, tc.status, tc.code)
		}
	}
	// Off: nothing to load, saved.
	if res, out := e.do(t, "PUT", "/api/security/country", map[string]any{"mode": "", "ssh": true}, nil); res.StatusCode != 200 {
		t.Fatalf("country off: %d %v", res.StatusCode, out)
	}
	if res, out := e.do(t, "POST", "/api/security/country/preview", map[string]any{"mode": ""}, nil); res.StatusCode != 200 || out["ranges"].(float64) != 0 {
		t.Fatalf("preview off: %d %v", res.StatusCode, out)
	}
	res, out = e.do(t, "GET", "/api/security/country", nil, nil)
	if res.StatusCode != 200 || out["settings"].(map[string]any)["mode"] != "" || out["settings"].(map[string]any)["ssh"] != true || out["loaded"] != false {
		t.Fatalf("country: %d %v", res.StatusCode, out)
	}
	if res, out := e.do(t, "GET", "/api/security/forwards", nil, nil); res.StatusCode != 200 || len(out["forwards"].([]any)) != 0 {
		t.Fatalf("forwards: %d %v", res.StatusCode, out)
	}
	// The schedule: on, and the round of the time just past is not due.
	res, out = e.do(t, "GET", "/api/malware/schedule", nil, nil)
	if res.StatusCode != 200 || out["settings"].(map[string]any)["frequency"] != "weekly" || out["settings"].(map[string]any)["hour"].(float64) != 3 || out["next"] != nil {
		t.Fatalf("schedule: %d %v", res.StatusCode, out)
	}
	if res, out := e.do(t, "PUT", "/api/malware/schedule", map[string]any{"on": true, "frequency": "daily", "weekday": 0, "hour": 0, "alert": true}, nil); res.StatusCode != 200 {
		t.Fatalf("set schedule: %d %v", res.StatusCode, out)
	}
	res, out = e.do(t, "GET", "/api/malware/schedule", nil, nil)
	if res.StatusCode != 200 || out["settings"].(map[string]any)["on"] != true || out["next"] == nil {
		t.Fatalf("schedule: %d %v", res.StatusCode, out)
	}
	ctx := t.Context()
	var st malwareState
	e.srv.jsonSetting(ctx, malwareStateKey, &st)
	if _, due := malwareDue(e.srv.malwareSchedule(ctx), st, time.Now()); due {
		t.Fatalf("due right after it was turned on: %+v", st)
	}
	entries, _ := e.store.RecentAudit(ctx, 50)
	var actions []string
	for _, a := range entries {
		actions = append(actions, a.Action)
	}
	if !strings.Contains(strings.Join(actions, " "), "malware_schedule_changed") || !strings.Contains(strings.Join(actions, " "), "country_block_changed") {
		t.Fatalf("audit %v", actions)
	}
	// The security check's facts: country blocking off (its table is not
	// looked for), the forwards as stored.
	if err := e.srv.setJSONSetting(ctx, forwardsKey, []security.Forward{{ID: 1, Proto: "tcp", Port: 13306, ToPort: 3306}}); err != nil {
		t.Fatal(err)
	}
	var f seccheck.Facts
	e.srv.guardFacts(ctx)(&f)
	if g := f.Guard; g == nil || g.CountryOn || g.CountryLoaded || len(g.Forwards) != 1 || g.Forwards[0].ToPort != 3306 {
		t.Fatalf("facts %+v", f.Guard)
	}
}

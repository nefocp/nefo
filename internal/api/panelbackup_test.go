package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/backup"
	"github.com/nefocp/nefo/internal/daemons"
	"github.com/nefocp/nefo/internal/dbtrash"
	"github.com/nefocp/nefo/internal/security"
	"github.com/nefocp/nefo/internal/store"
)

func TestParseAddedRule(t *testing.T) {
	for in, want := range map[string]string{
		"allow 22/tcp comment 'SSH'": "allow 22/tcp comment 'SSH'",
		"allow 80":                   "allow 80",
		"deny 8000:8100/udp":         "deny 8000:8100/udp",
		"allow from 203.0.113.4 to any port 3306 proto tcp":      "allow 3306/tcp from 203.0.113.4",
		"allow from 2001:db8::/32 to any port 22":                "allow 22 from 2001:db8::/32",
		"deny from any to any port 25":                           "deny 25",
		"limit 22/tcp":                                           "",
		"allow OpenSSH":                                          "",
		"allow out 53":                                           "",
		"allow from 1.2.3.4":                                     "",
		"allow from 1.2.3.4 to 10.0.0.1 port 22":                 "",
		"allow from 1.2.3.4 to any port 22 proto tcp extra":      "",
		"allow 22/tcp; rm -rf /":                                 "",
		"allow from 1.2.3.4 to any port 22;reboot proto tcp":     "",
		"allow from 1.2.3.4 to any port 22 proto tcp comment 'x": "allow 22/tcp from 1.2.3.4 comment 'x'",
	} {
		r, ok := parseAddedRule(in)
		got := ""
		if ok {
			got = r.String()
		}
		if got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestPanelFirewall(t *testing.T) {
	fw := security.Firewall{Installed: true, Active: true, PanelPort: 8443, Rules: []security.Rule{
		{To: "8443/tcp", Action: "ALLOW", From: "Anywhere", Comment: "Nefo"}, // the panel's port: this server's own
		{To: "8443/tcp (v6)", Action: "ALLOW", From: "Anywhere (v6)", Comment: "Nefo"},
		{To: "8443", Action: "ALLOW", From: "198.51.100.1"},
		{To: "22/tcp", Action: "ALLOW", From: "Anywhere", Comment: "SSH"},
		{To: "22/tcp (v6)", Action: "ALLOW", From: "Anywhere (v6)", Comment: "SSH"},
		{To: "3306", Action: "ALLOW", From: "203.0.113.4"},
		{To: "8899/tcp", Action: "ALLOW", From: "Anywhere", Comment: security.ToolsComment},
		{To: "22/tcp", Action: "LIMIT", From: "Anywhere"},
		{To: "Nginx Full", Action: "ALLOW", From: "Anywhere"},
		{To: "6000:6010/udp", Action: "DENY", From: "Anywhere"},
	}}
	got := panelFirewall(fw)
	var rules []string
	for _, r := range got.Rules {
		rules = append(rules, r.String())
	}
	want := []string{"allow 22/tcp comment 'SSH'", "allow 3306 from 203.0.113.4", "deny 6000:6010/udp"}
	if !got.Active || !slices.Equal(rules, want) || len(got.Other) != 2 {
		t.Fatalf("rules %q other %q", rules, got.Other)
	}
	// ufw off: its rules come from "ufw show added".
	off := panelFirewall(security.Firewall{Installed: true, PanelPort: 8443, Added: []string{"allow 22/tcp comment 'SSH'", "allow 8443/tcp comment 'Nefo'",
		"allow 8899/tcp comment '" + security.ToolsComment + "'", "limit 22"}})
	if off.Active || len(off.Rules) != 1 || len(off.Other) != 1 {
		t.Fatalf("off: %+v", off)
	}
}

// A program's fields, saved as Go names, come back into the request with
// the API's names, also those added later.
func TestSnakeKeys(t *testing.T) {
	for in, want := range map[string]string{"SiteID": "site_id", "CreatedAt": "created_at", "MemoryMB": "memory_mb",
		"AppID": "app_id", "Dir": "dir", "HTTPPort": "http_port", "Env2": "env2"} {
		if got := snakeCase(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
	d := store.Daemon{ID: 3, Name: "worker", SiteID: 9, Command: "node q.js", Dir: "app", Env: []string{"A=1"}, Enabled: false, CreatedAt: time.Now()}
	raw, _ := json.Marshal(d)
	var req daemons.Request
	if err := json.Unmarshal(snakeKeys(raw), &req); err != nil {
		t.Fatal(err)
	}
	if req.Name != "worker" || req.SiteID != 9 || req.Command != "node q.js" || req.Dir != "app" || !slices.Equal(req.Env, []string{"A=1"}) ||
		req.Enabled == nil || *req.Enabled {
		t.Fatalf("%+v", req)
	}
	if got := string(snakeKeys(json.RawMessage(`[1]`))); got != "[1]" {
		t.Fatal(got)
	}
}

// localOnly is http.DefaultClient's transport in a test that must not
// reach the internet: a request to another host fails the test.
type localOnly struct{ t *testing.T }

func (l localOnly) RoundTrip(r *http.Request) (*http.Response, error) {
	if h := r.URL.Hostname(); h == "127.0.0.1" || h == "::1" || h == "localhost" {
		return http.DefaultTransport.RoundTrip(r)
	}
	l.t.Errorf("a request left this server: %s %s", r.Method, r.URL)
	return nil, errors.New("no internet in this test")
}

// Schedules take "all", every few hours, exclude patterns and skips;
// a panel backup is made, listed and previewed, and its restore needs the
// server's name typed and the items with their digests.
func TestPanelBackupAndScheduleEndpoints(t *testing.T) {
	// The backup and its preview read this server only (the installed
	// Node.js versions too, see panelState): no request leaves it.
	old := http.DefaultClient.Transport
	http.DefaultClient.Transport = localOnly{t}
	t.Cleanup(func() { http.DefaultClient.Transport = old })
	e := newEnv(t)
	// Backups go to a folder of the test, not /var/backups/panel.
	s := e.srv
	s.backup = backup.New(e.store, s.db, s.hosting, t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.backup.SetPostgres(s.pg)
	e.login(t)
	res, out := e.do(t, "POST", "/api/backups/schedules", map[string]any{"kind": "site", "target": "*", "frequency": "hourly",
		"every_hours": 6, "hour": 13, "keep": 3, "exclude": []string{"wp-content/cache/", "*.log"}, "skip": []string{"old.test"}}, nil)
	if res.StatusCode != 201 {
		t.Fatalf("create: %d %v", res.StatusCode, out)
	}
	for body, code := range map[string]map[string]any{
		"backup_invalid_exclude":    {"kind": "site", "target": "*", "frequency": "daily", "keep": 3, "exclude": []string{"../etc"}},
		"backup_exclude_sites_only": {"kind": "database", "target": "*", "frequency": "daily", "keep": 3, "exclude": []string{"*.log"}},
		"invalid_schedule":          {"kind": "site", "target": "*", "frequency": "hourly", "every_hours": 5, "keep": 3},
	} {
		res, out := e.do(t, "POST", "/api/backups/schedules", code, nil)
		if res.StatusCode != 400 || out["error"] != body {
			t.Errorf("%v: %d %v", code, res.StatusCode, out)
		}
	}
	res, out = e.do(t, "GET", "/api/backups", nil, nil)
	if res.StatusCode != 200 {
		t.Fatal(res.StatusCode)
	}
	scheds, _ := out["schedules"].([]any)
	if len(scheds) != 1 {
		t.Fatalf("schedules %v", out["schedules"])
	}
	sc := scheds[0].(map[string]any)
	if sc["target"] != "*" || sc["every_hours"] != float64(6) || sc["hour"] != float64(1) || fmt.Sprint(sc["exclude"]) != "[wp-content/cache/ *.log]" ||
		fmt.Sprint(sc["skip"]) != "[old.test]" || sc["minute"].(float64) < 5 {
		t.Fatalf("schedule %v", sc)
	}
	if fmt.Sprint(out["every_hours"]) != "[1 2 3 4 6 8 12]" {
		t.Fatalf("every_hours %v", out["every_hours"])
	}
	targets := out["targets"].(map[string]any)
	if p, _ := targets["panel"].([]any); len(p) != 1 || p[0] != backup.ServerName() {
		t.Fatalf("panel target %v", targets["panel"])
	}

	// A panel backup now.
	res, out = e.do(t, "POST", "/api/backups", map[string]any{"kind": "panel"}, nil)
	if res.StatusCode != 202 {
		t.Fatalf("panel backup: %d %v", res.StatusCode, out)
	}
	if st, errText := waitJob(t, e.srv, out["id"].(string)); st != "succeeded" {
		t.Fatalf("panel backup job: %s %s", st, errText)
	}
	list, _ := e.store.ListBackups(t.Context())
	if len(list) != 1 || list[0].Kind != backup.KindPanel || list[0].Target != backup.ServerName() {
		t.Fatalf("list %+v", list)
	}
	id := list[0].ID
	res, out = e.do(t, "POST", fmt.Sprintf("/api/backups/%d/panel-preview", id), map[string]any{}, nil)
	if res.StatusCode != 200 || out["server"] != backup.ServerName() || out["found"] != false {
		t.Fatalf("preview: %d %v", res.StatusCode, out)
	}
	items, _ := out["items"].([]any)
	var schedItem map[string]any
	for _, it := range items {
		m := it.(map[string]any)
		if m["id"] == "schedule:0" {
			schedItem = m
		}
	}
	// This server has the schedule already.
	if schedItem == nil || schedItem["status"] != backup.ItemExists || schedItem["digest"] == "" {
		t.Fatalf("schedule item %v in %v", schedItem, items)
	}
	path := fmt.Sprintf("/api/backups/%d/panel-restore", id)
	if res, out := e.do(t, "POST", path, map[string]any{"confirm": "wrong", "items": map[string]string{"schedule:0": "x"}}, nil); res.StatusCode != 400 || out["error"] != "confirm_mismatch" {
		t.Fatalf("wrong confirmation: %d %v", res.StatusCode, out)
	}
	if res, _ := e.do(t, "POST", path, map[string]any{"confirm": backup.ServerName(), "items": map[string]string{}}, nil); res.StatusCode != 400 {
		t.Fatalf("no items: %d", res.StatusCode)
	}
	// A digest that is not the plan's is skipped, not applied.
	res, out = e.do(t, "POST", path, map[string]any{"confirm": backup.ServerName(), "items": map[string]string{"schedule:0": "0000"}}, nil)
	if res.StatusCode != 202 {
		t.Fatalf("restore: %d %v", res.StatusCode, out)
	}
	if st, errText := waitJob(t, e.srv, out["id"].(string)); st != "succeeded" {
		t.Fatalf("restore job: %s %s", st, errText)
	}
	if scs, _ := e.store.ListSchedules(t.Context()); len(scs) != 1 {
		t.Fatalf("%d schedules", len(scs))
	}
	// Not a panel backup; not a site restore of a panel backup.
	if res, out := e.do(t, "POST", fmt.Sprintf("/api/backups/%d/restore", id), map[string]any{}, nil); res.StatusCode != 400 || out["error"] != "backup_is_panel" {
		t.Fatalf("site restore of a panel backup: %d %v", res.StatusCode, out)
	}
	if res, _ := e.do(t, "POST", "/api/backups/999/panel-preview", map[string]any{}, nil); res.StatusCode != 404 {
		t.Fatalf("missing backup: %d", res.StatusCode)
	}
}

// The panel backup carries the DNS provider accounts, how long the
// monitoring history and deleted databases are kept, and each website's
// PHP slow log, time limit and domain expiry check; a restore puts the
// panel's settings back, and an account that is here already is skipped.
func TestPanelBackupCarriesSettings(t *testing.T) {
	e := newEnv(t)
	s := e.srv
	s.backup = backup.New(e.store, s.db, s.hosting, t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.backup.SetPostgres(s.pg)
	e.login(t)
	ctx := t.Context()
	site := &store.Site{Domain: "shop.test", SysUser: "shop_test", PHPVersion: "8.3"}
	if err := e.store.CreateSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	other := &store.Site{Domain: "blog.test", SysUser: "blog_test", PHPVersion: "8.3"}
	if err := e.store.CreateSite(ctx, other); err != nil {
		t.Fatal(err)
	}
	if err := e.store.SetSitePHP(ctx, &store.SitePHP{SiteID: site.ID, SlowLog: 5, Terminate: 120}); err != nil {
		t.Fatal(err)
	}
	if err := e.store.SetDomainIgnored(ctx, site.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := e.store.CreateDNSAccount(ctx, &store.DNSAccount{Provider: "digitalocean", Label: "Shop",
		Credentials: map[string]string{"token": "dop_v1_0123456789"}}); err != nil {
		t.Fatal(err)
	}
	if err := e.store.SetSetting(ctx, "metrics_retention", `{"days":30}`); err != nil {
		t.Fatal(err)
	}
	if err := dbtrash.SetDays(ctx, e.store, 14); err != nil {
		t.Fatal(err)
	}
	// The guard's settings (guard.go).
	jails := security.DefaultWebJails()
	jails.Scan.On, jails.Ignore = true, []string{"198.51.100.4"}
	sched := malwareSchedule{On: true, Frequency: "weekly", Weekday: 2, Hour: 5, Alert: true}
	for key, v := range map[string]any{webJailsKey: jails, malwareSchedKey: sched,
		countryBlockKey: security.CountryBlock{Mode: "block", Countries: []string{"CN"}, Web: true},
		forwardsKey:     []security.Forward{{ID: 3, Proto: "tcp", Port: 2222, ToAddr: "10.0.0.5", ToPort: 22}}} {
		if err := s.setJSONSetting(ctx, key, v); err != nil {
			t.Fatal(err)
		}
	}
	st, err := s.panelState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.DNSAccounts) != 1 || st.DNSAccounts[0].Provider != "digitalocean" || st.DNSAccounts[0].Label != "Shop" ||
		st.DNSAccounts[0].Credentials["token"] != "dop_v1_0123456789" || st.CloudflareToken != "" {
		t.Fatalf("DNS accounts %+v", st.DNSAccounts)
	}
	if st.MetricsRetention != 30 || st.DBTrashDays != 14 {
		t.Fatalf("retention %d, trash days %d", st.MetricsRetention, st.DBTrashDays)
	}
	if st.WebJails == nil || !st.WebJails.Scan.On || len(st.WebJails.Ignore) != 1 || st.CountryBlock == nil || st.CountryBlock.Countries[0] != "CN" ||
		len(st.Forwards) != 1 || st.Forwards[0].ToAddr != "10.0.0.5" || st.MalwareSchedule == nil || st.MalwareSchedule.Hour != 5 {
		t.Fatalf("guard settings %+v %+v %+v %+v", st.WebJails, st.CountryBlock, st.Forwards, st.MalwareSchedule)
	}
	for _, ps := range st.Sites {
		set := ps.Settings
		switch ps.Domain {
		case "shop.test":
			if set.PHPSlowLog != 5 || set.PHPTerminate != 120 || !set.DomainCheckOff {
				t.Errorf("shop.test settings %+v", set)
			}
		case "blog.test":
			if set.PHPSlowLog != 0 || set.PHPTerminate != 0 || set.DomainCheckOff {
				t.Errorf("blog.test settings %+v", set)
			}
		}
	}

	// A backup; then this server goes back to the defaults.
	res, out := e.do(t, "POST", "/api/backups", map[string]any{"kind": "panel"}, nil)
	if res.StatusCode != 202 {
		t.Fatalf("panel backup: %d %v", res.StatusCode, out)
	}
	if st, errText := waitJob(t, e.srv, out["id"].(string)); st != "succeeded" {
		t.Fatalf("panel backup job: %s %s", st, errText)
	}
	list, _ := e.store.ListBackups(ctx)
	if len(list) != 1 {
		t.Fatalf("list %+v", list)
	}
	id := list[0].ID
	e.store.SetSetting(ctx, "metrics_retention", "")
	e.store.SetSetting(ctx, dbtrash.SettingDays, "")
	for _, key := range []string{webJailsKey, malwareSchedKey, countryBlockKey, forwardsKey} {
		e.store.SetSetting(ctx, key, "")
	}
	res, out = e.do(t, "POST", fmt.Sprintf("/api/backups/%d/panel-preview", id), map[string]any{}, nil)
	if res.StatusCode != 200 {
		t.Fatalf("preview: %d %v", res.StatusCode, out)
	}
	byID := map[string]map[string]any{}
	for _, it := range out["items"].([]any) {
		m := it.(map[string]any)
		byID[m["id"].(string)] = m
	}
	for id, want := range map[string]string{"dns:0": backup.ItemExists, "history_retention": backup.ItemNew, "db_trash_days": backup.ItemNew,
		"fail2ban_web": backup.ItemNew, "country_block": backup.ItemNew, "forward:0": backup.ItemNew, "malware_schedule": backup.ItemNew} {
		if it := byID[id]; it == nil || it["status"] != want {
			t.Errorf("%s: %v", id, it)
		}
	}
	if d, _ := byID["dns:0"]["detail"].(string); d != "token ••••6789" {
		t.Errorf("DNS detail %q", d)
	}
	items := map[string]string{}
	for _, k := range []string{"history_retention", "db_trash_days", "malware_schedule"} {
		items[k], _ = byID[k]["digest"].(string)
	}
	res, out = e.do(t, "POST", fmt.Sprintf("/api/backups/%d/panel-restore", id), map[string]any{"confirm": backup.ServerName(), "items": items}, nil)
	if res.StatusCode != 202 {
		t.Fatalf("restore: %d %v", res.StatusCode, out)
	}
	if st, errText := waitJob(t, e.srv, out["id"].(string)); st != "succeeded" {
		t.Fatalf("restore job: %s %s", st, errText)
	}
	if d := s.monitor.Retention(ctx); d != 30 {
		t.Errorf("retention after the restore: %d", d)
	}
	if d := dbtrash.Days(ctx, e.store); d != 14 {
		t.Errorf("trash days after the restore: %d", d)
	}
	if accts, _ := e.store.DNSAccounts(ctx); len(accts) != 1 {
		t.Errorf("%d DNS accounts", len(accts))
	}
	if ms := s.malwareSchedule(ctx); ms != sched {
		t.Errorf("malware schedule after the restore: %+v", ms)
	}
	// A forward is checked on this server first, as the Firewall page
	// does: here without ufw, it is refused and nothing is stored. (Never
	// on a machine where this test could reach a real ufw.)
	if s.security.Firewall(ctx).Installed {
		return
	}
	digest, _ := byID["forward:0"]["digest"].(string)
	res, out = e.do(t, "POST", fmt.Sprintf("/api/backups/%d/panel-restore", id), map[string]any{"confirm": backup.ServerName(),
		"items": map[string]string{"forward:0": digest}}, nil)
	if res.StatusCode != 202 {
		t.Fatalf("restore: %d %v", res.StatusCode, out)
	}
	if st, errText := waitJob(t, e.srv, out["id"].(string)); st != "failed" || !strings.Contains(errText, "forward:0") {
		t.Errorf("forward without ufw: %s %s", st, errText)
	}
	if fs := s.forwards(ctx); len(fs) != 0 {
		t.Errorf("forwards %+v", fs)
	}
}

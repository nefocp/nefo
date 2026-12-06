package monitor

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/store"
)

func TestRegistrable(t *testing.T) {
	for name, want := range map[string]string{
		"www.example.com":    "example.com",
		"example.com":        "example.com",
		"EXAMPLE.COM.":       "example.com",
		"*.example.com":      "example.com",
		"shop.example.co.uk": "example.co.uk",
		"a.b.c.example.vn":   "example.vn",
		"example.com.vn":     "example.com.vn",
		"xn--bcher-kva.de":   "xn--bcher-kva.de",
		"blog.wikipedia.org": "wikipedia.org",
		// The website's owner doesn't register these.
		"user.github.io":   "",
		"foo.blogspot.com": "",
		"site.test":        "",
		"a.localhost":      "",
		"printer.local":    "",
		"x.internal":       "",
		"x.home.arpa":      "",
		"shop.example":     "",
		"foo.unknowntld":   "",
		"com":              "",
		"co.uk":            "",
		"localhost":        "",
		"127.0.0.1":        "",
		"::1":              "",
		"":                 "",
	} {
		got, ok := Registrable(name)
		if got != want || ok != (want != "") {
			t.Errorf("Registrable(%q) = %q, %v; want %q", name, got, ok, want)
		}
	}
}

func TestExpiryLevels(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		in          time.Duration
		days, level int
	}{
		{40 * 24 * time.Hour, 40, 0}, {30 * 24 * time.Hour, 30, 30}, {29*24*time.Hour + time.Hour, 30, 30},
		{15 * 24 * time.Hour, 15, 30}, {14 * 24 * time.Hour, 14, 14}, {8 * 24 * time.Hour, 8, 14},
		{7 * 24 * time.Hour, 7, 7}, {2 * 24 * time.Hour, 2, 7}, {time.Hour, 1, 1}, {0, 0, expiredLevel}, {-time.Hour, 0, expiredLevel},
		{-3 * 24 * time.Hour, -3, expiredLevel},
	} {
		d := daysLeft(now, now.Add(c.in))
		if d != c.days || expiryLevel(d) != c.level {
			t.Errorf("%v: %d days (want %d), level %d (want %d)", c.in, d, c.days, expiryLevel(d), c.level)
		}
	}
	exp := time.Date(2027, 1, 20, 4, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		days  int
		sites []string
		want  string
	}{
		{14, []string{"example.com"}, "📅 The domain example.com expires in 14 days, on 2027-01-20. Renew it at your registrar."},
		{1, nil, "📅 The domain example.com expires in 1 day, on 2027-01-20. Renew it at your registrar."},
		{-2, []string{"shop.example.com", "example.com", "a.example.com", "b.example.com", "c.example.com"},
			"📅 The domain example.com expired on 2027-01-20. Websites: a.example.com, b.example.com, c.example.com, 1 more. Renew it at your registrar."},
	} {
		if got := domainText("example.com", exp, c.days, c.sites); got != c.want {
			t.Errorf("%d days:\n%s\nwant\n%s", c.days, got, c.want)
		}
	}
}

func TestDueDomain(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	watched := map[string][]string{"a.com": nil, "b.com": nil, "c.com": nil, "d.com": nil}
	rows := map[string]*store.DomainExpiry{
		"a.com": {Domain: "a.com", Status: "ok", CheckedAt: now.Add(-time.Hour)},
		"b.com": {Domain: "b.com", Status: "error", CheckedAt: now.Add(-7 * time.Hour)},
		"c.com": {Domain: "c.com", Status: "ok", CheckedAt: now.Add(-26 * time.Hour)},
	}
	// Never looked up comes first, then the one waiting longest.
	if d := dueDomain(watched, rows, now); d != "d.com" {
		t.Errorf("first: %s", d)
	}
	rows["d.com"] = &store.DomainExpiry{Domain: "d.com", Status: "no_rdap", CheckedAt: now}
	if d := dueDomain(watched, rows, now); d != "b.com" && d != "c.com" {
		t.Errorf("second: %s", d)
	}
	rows["b.com"].CheckedAt = now.Add(-time.Hour)
	rows["c.com"].CheckedAt = now.Add(-23 * time.Hour)
	if d := dueDomain(watched, rows, now); d != "" {
		t.Errorf("nothing due: %s", d)
	}
}

// registry is a fake IANA and RDAP servers behind the fake network: the
// bootstrap file of the rdap package's fixtures, and the answers about
// example.com and wikipedia.org from its fixtures, with an expiry a test
// can change.
type registry struct {
	mu        sync.Mutex
	boots     int
	lookups   []string
	comExpiry string // replaces example.com's expiry when set
}

func (r *registry) handler(t *testing.T) http.Handler {
	read := func(name string) string {
		b, err := os.ReadFile("../rdap/testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	boot, com, org := read("dns.json"), read("rdap-com.json"), read("rdap-org.json")
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		switch req.Host + req.URL.Path {
		case "data.iana.org/rdap/dns.json":
			r.boots++
			w.Write([]byte(boot))
		case "rdap.verisign.com/com/v1/domain/example.com":
			r.lookups = append(r.lookups, "example.com")
			body := com
			if r.comExpiry != "" {
				body = strings.Replace(body, "2027-08-13T04:00:00Z", r.comExpiry, 1)
			}
			w.Write([]byte(body))
		case "rdap.publicinterestregistry.org/rdap/domain/wikipedia.org":
			r.lookups = append(r.lookups, "wikipedia.org")
			w.Write([]byte(org))
		default:
			r.lookups = append(r.lookups, req.Host+req.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func TestDomainExpiry(t *testing.T) {
	ctx := context.Background()
	reg := &registry{}
	srv := httptest.NewTLSServer(reg.handler(t))
	defer srv.Close()
	hook, hookGot := recorder(t, http.StatusOK, "ok")
	f := &fakeNet{
		names: map[string][]netip.Addr{
			"data.iana.org": {addr("192.0.2.1")}, "rdap.verisign.com": {addr("192.0.2.1")},
			"rdap.publicinterestregistry.org": {addr("192.0.2.1")}, "hooks.example.net": {addr("203.0.113.3")},
		},
		servers: map[netip.Addr]*httptest.Server{addr("192.0.2.1"): srv, addr("203.0.113.3"): hook},
	}
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sites := map[string]*store.Site{}
	for _, s := range []*store.Site{
		{Domain: "shop.example.com", Aliases: []string{"www.shop.example.com", "example.com"}},
		{Domain: "blog.wikipedia.org"},
		{Domain: "unknown.com"},
		{Domain: "nefo.io"},
		{Domain: "app.test"},
		{Domain: "me.github.io"},
	} {
		s.SysUser = strings.ReplaceAll(s.Domain, ".", "_")
		if err := st.CreateSite(ctx, s); err != nil {
			t.Fatal(err)
		}
		sites[s.Domain] = s
	}
	hn := f.hookNet(t)
	m := &Monitor{store: st, log: slog.New(slog.DiscardHandler), hooks: newHookClient(hn), active: map[string]time.Time{},
		logins: &loginWatch{now: time.Now}, domains: newDomainWatch(hn)}
	save := func(s Settings) {
		b, _ := json.Marshal(s)
		st.SetSetting(ctx, settingsKey, string(b))
	}
	texts := func(from int) []string {
		var out []string
		for _, r := range hookGot()[from:] {
			var p hookPayload
			json.Unmarshal(r.body, &p)
			out = append(out, p.Text)
		}
		return out
	}

	// Off: nothing is looked up.
	now := time.Date(2027, 7, 30, 0, 0, 0, 0, time.UTC)
	save(Settings{WebhookURL: testHook})
	m.watchDomains(ctx, now)
	if reg.boots != 0 || len(reg.lookups) != 0 {
		t.Fatalf("off: %d bootstrap downloads, lookups %v", reg.boots, reg.lookups)
	}

	// On: one domain a minute; app.test and me.github.io are never looked up.
	save(Settings{WebhookURL: testHook, DomainExpiry: true})
	for i := range 6 {
		m.watchDomains(ctx, now.Add(time.Duration(i)*time.Minute))
	}
	if reg.boots != 1 {
		t.Errorf("bootstrap downloaded %d times", reg.boots)
	}
	rows, _ := st.DomainExpiries(ctx)
	got := map[string]string{}
	for _, r := range rows {
		got[r.Domain] = r.Status
		if r.Domain == "example.com" && !r.Expires.Equal(time.Date(2027, 8, 13, 4, 0, 0, 0, time.UTC)) {
			t.Errorf("example.com expires %v", r.Expires)
		}
	}
	want := map[string]string{"example.com": "ok", "wikipedia.org": "ok", "unknown.com": "not_found", "nefo.io": "no_rdap"}
	if len(got) != len(want) {
		t.Errorf("rows %v", got)
	}
	for d, s := range want {
		if got[d] != s {
			t.Errorf("%s: %q, want %q", d, got[d], s)
		}
	}
	// Each lookup asked the registry for the registrable domain only.
	for _, l := range reg.lookups {
		if strings.Contains(l, "shop.") || strings.Contains(l, "blog.") {
			t.Errorf("asked for %s", l)
		}
	}
	// Alerts: example.com in 15 days (the 30-day alert), wikipedia.org
	// expired in January.
	alerts := texts(0)
	if len(alerts) != 2 {
		t.Fatalf("alerts %q", alerts)
	}
	joined := strings.Join(alerts, "\n")
	if !strings.Contains(joined, "📅 The domain example.com expires in 15 days, on 2027-08-13. Websites: shop.example.com.") ||
		!strings.Contains(joined, "📅 The domain wikipedia.org expired on 2027-01-13. Websites: blog.wikipedia.org.") {
		t.Errorf("alerts:\n%s", joined)
	}
	// The same level is not sent again; the next one is.
	m.watchDomains(ctx, now.Add(2*time.Hour))
	if a := texts(2); len(a) != 0 {
		t.Errorf("again: %q", a)
	}
	later := now.Add(2 * 24 * time.Hour)
	m.watchDomains(ctx, later)
	if a := texts(2); len(a) != 1 || !strings.Contains(a[0], "example.com expires in 13 days") {
		t.Errorf("14-day alert: %q", a)
	}
	// Renewed: the new date is far, no alert, and the levels start over.
	reg.mu.Lock()
	reg.comExpiry = "2028-08-13T04:00:00Z"
	reg.mu.Unlock()
	for i := range 8 {
		m.watchDomains(ctx, later.Add(26*time.Hour+time.Duration(i)*time.Minute))
	}
	rows, _ = st.DomainExpiries(ctx)
	for _, r := range rows {
		if r.Domain == "example.com" && (r.Expires.Year() != 2028 || r.WarnedLevel != 14) {
			t.Errorf("renewed: %+v", r)
		}
	}
	if a := texts(3); len(a) != 0 {
		t.Errorf("after renewal: %q", a)
	}

	// The website's overview.
	sd, err := m.SiteDomains(ctx, sites["shop.example.com"])
	if err != nil || !sd.Enabled || sd.Ignored || len(sd.Domains) != 1 || sd.Domains[0].Domain != "example.com" ||
		sd.Domains[0].Status != "ok" || sd.Domains[0].Expires == nil || sd.Domains[0].Expires.Year() != 2028 {
		t.Errorf("overview %+v %v", sd, err)
	}
	if sd, _ := m.SiteDomains(ctx, sites["app.test"]); len(sd.Domains) != 0 {
		t.Errorf("app.test: %+v", sd)
	}
	// Ignored: its domain is forgotten at the next pass.
	if err := m.SetSiteDomainIgnored(ctx, sites["blog.wikipedia.org"].ID, true); err != nil {
		t.Fatal(err)
	}
	m.watchDomains(ctx, later.Add(30*time.Hour))
	rows, _ = st.DomainExpiries(ctx)
	for _, r := range rows {
		if r.Domain == "wikipedia.org" {
			t.Error("ignored domain still kept")
		}
	}
	if sd, _ := m.SiteDomains(ctx, sites["blog.wikipedia.org"]); !sd.Ignored {
		t.Errorf("ignored: %+v", sd)
	}
	// The report's list.
	if exp, err := m.ExpiringDomains(ctx, time.Date(2028, 8, 1, 0, 0, 0, 0, time.UTC), 30); err != nil || len(exp) != 1 || exp[0].Name != "example.com" || exp[0].Days != 13 {
		t.Errorf("expiring %+v %v", exp, err)
	}

	// A new monitor (the panel restarted) uses the saved bootstrap file.
	m2 := &Monitor{store: st, log: slog.New(slog.DiscardHandler), hooks: newHookClient(hn), active: map[string]time.Time{},
		logins: &loginWatch{now: time.Now}, domains: newDomainWatch(hn)}
	reg.mu.Lock()
	boots := reg.boots
	reg.mu.Unlock()
	m2.watchDomains(ctx, later.Add(60*time.Hour))
	if reg.boots != boots {
		t.Errorf("bootstrap downloaded again after a restart")
	}
}

// TestDomainAlertLevels follows one domain from 40 days before its expiry
// to 3 days after, every 6 hours: one alert at 30, 14, 7 and 1 day, one on
// the day it expires, none twice; after a renewal they start over.
func TestDomainAlertLevels(t *testing.T) {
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
	m := &Monitor{store: st, log: slog.New(slog.DiscardHandler), hooks: newHookClient(f.hookNet(t)), active: map[string]time.Time{}}
	s := Settings{WebhookURL: testHook, DomainExpiry: true}
	texts := func() []string {
		var out []string
		for _, r := range hookGot() {
			var p hookPayload
			json.Unmarshal(r.body, &p)
			out = append(out, p.Text)
		}
		return out
	}
	expires := time.Date(2027, 3, 10, 4, 0, 0, 0, time.UTC)
	r := &store.DomainExpiry{Domain: "example.com", Expires: expires, Status: "ok", CheckedAt: expires.Add(-40 * 24 * time.Hour)}
	walk := func(from, to time.Time) {
		for now := from; !now.After(to); now = now.Add(6 * time.Hour) {
			m.domainAlert(ctx, s, r, []string{"example.com"}, now)
		}
	}
	walk(expires.Add(-40*24*time.Hour), expires.Add(3*24*time.Hour))
	got := texts()
	want := []string{"expires in 30 days", "expires in 14 days", "expires in 7 days", "expires in 1 day,", "expired on 2027-03-10"}
	if len(got) != len(want) {
		t.Fatalf("%d alerts:\n%s", len(got), strings.Join(got, "\n"))
	}
	for i, w := range want {
		if !strings.Contains(got[i], w) {
			t.Errorf("alert %d: %q, want %q", i, got[i], w)
		}
	}
	if r.WarnedLevel != expiredLevel {
		t.Errorf("warned level %d", r.WarnedLevel)
	}
	// Saved: a restart doesn't send them again.
	rows, _ := st.DomainExpiries(ctx)
	if len(rows) != 1 || rows[0].WarnedLevel != expiredLevel || !rows[0].WarnedExpires.Equal(expires) {
		t.Fatalf("saved %+v", rows)
	}
	saved := rows[0]
	m.domainAlert(ctx, s, saved, nil, expires.Add(4*24*time.Hour))
	if n := len(texts()); n != 5 {
		t.Errorf("%d alerts after a restart", n)
	}
	// Renewed for a year: nothing now, then the same five for the new date.
	r.Expires = expires.AddDate(1, 0, 0)
	walk(expires.Add(4*24*time.Hour), r.Expires.Add(24*time.Hour))
	if got := texts(); len(got) != 10 || !strings.Contains(got[9], "expired on 2028-03-10") {
		t.Errorf("after renewal: %d alerts, last %q", len(got), got[len(got)-1])
	}
	// First seen already expired: one alert.
	late := &store.DomainExpiry{Domain: "late.example", Expires: expires, Status: "ok"}
	for i := range 3 {
		m.domainAlert(ctx, s, late, nil, expires.Add(time.Duration(i+1)*24*time.Hour))
	}
	if got := texts(); len(got) != 11 || !strings.Contains(got[10], "late.example expired on") {
		t.Errorf("first seen expired: %d alerts", len(got))
	}
}

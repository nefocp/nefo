package security

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// dateCut removes the time from a log line the way fail2ban does with the
// filters' datepattern, ^[^\[]*\[({DATE}): the group is cut, the
// brackets stay.
var dateCut = regexp.MustCompile(`^([^\[]*\[)[^\]]*`)

// goFilter turns a filter line into a Go regexp: <ADDR> becomes an address
// group (fail2ban's own expansion uses a look-behind Go lacks).
func goFilter(t *testing.T, re string) *regexp.Regexp {
	t.Helper()
	return regexp.MustCompile(strings.Replace(re, "<ADDR>", `([0-9a-fA-F:.]+)`, 1))
}

// matchJail returns the website jail whose filter matches a log line, and
// the address it would ban.
func matchJail(t *testing.T, line string) (string, string) {
	t.Helper()
	// As fail2ban does: the time the datepattern found is cut out of the
	// line before failregex applies.
	line = dateCut.ReplaceAllString(line, "$1")
	for _, name := range WebJailNames {
		for _, re := range webFilters(name, DefaultWebJails()) {
			if m := goFilter(t, re).FindStringSubmatch(line); m != nil {
				return name, m[1]
			}
		}
	}
	return "", ""
}

func TestWebFiltersOnEachServersLog(t *testing.T) {
	const ts = "[06/Dec/2026:10:00:00 +0000]"
	ua := `"https://example.com/" "Mozilla/5.0 (X11; Linux x86_64)"`
	cases := []struct {
		server, line, jail string
	}{
		// Nginx: combined, $body_bytes_sent is 0 for an empty body.
		{"nginx", `203.0.113.9 - - ` + ts + ` "POST /wp-login.php HTTP/1.1" 200 4512 ` + ua, JailWordPress},
		{"nginx", `203.0.113.9 - - ` + ts + ` "POST /wp-login.php HTTP/1.1" 302 0 ` + ua, ""}, // signed in
		{"nginx", `203.0.113.9 - - ` + ts + ` "POST /blog/wp-login.php?redirect_to=%2Fwp-admin%2F HTTP/2.0" 200 4512 ` + ua, JailWordPress},
		{"nginx", `203.0.113.9 - - ` + ts + ` "POST /xmlrpc.php HTTP/1.1" 200 403 "-" "-"`, JailWordPress},
		{"nginx", `203.0.113.9 - - ` + ts + ` "GET /wp-login.php HTTP/1.1" 200 4512 ` + ua, ""},
		{"nginx", `203.0.113.9 - - ` + ts + ` "GET /xmlrpc.php HTTP/1.1" 405 42 ` + ua, ""},
		{"nginx", `203.0.113.9 - - ` + ts + ` "POST /wp-admin/admin-ajax.php HTTP/1.1" 200 12 ` + ua, ""},
		{"nginx", `2001:db8::5 - - ` + ts + ` "POST /wp-login.php HTTP/1.1" 200 4512 ` + ua, JailWordPress},
		{"nginx", `203.0.113.9 - - ` + ts + ` "GET /.env HTTP/1.1" 404 153 "-" "curl/8.5.0"`, JailScan},
		{"nginx", `203.0.113.9 - - ` + ts + ` "GET /app/.env.production HTTP/1.1" 403 153 "-" "-"`, JailScan},
		{"nginx", `203.0.113.9 - - ` + ts + ` "GET /.git/config HTTP/1.1" 403 153 "-" "-"`, JailScan},
		{"nginx", `203.0.113.9 - - ` + ts + ` "GET /wp-config.php.bak HTTP/1.1" 404 153 "-" "-"`, JailScan},
		{"nginx", `203.0.113.9 - - ` + ts + ` "GET /wp-config.php~ HTTP/1.1" 404 153 "-" "-"`, JailScan},
		{"nginx", `203.0.113.9 - - ` + ts + ` "GET /backup.sql.gz HTTP/1.1" 404 153 "-" "-"`, JailScan},
		{"nginx", `203.0.113.9 - - ` + ts + ` "GET /vendor/phpunit/phpunit/src/Util/PHP/eval-stdin.php HTTP/1.1" 404 153 "-" "-"`, JailScan},
		{"nginx", `203.0.113.9 - - ` + ts + ` "GET /shell.php HTTP/1.1" 404 153 "-" "-"`, JailScan},
		{"nginx", `203.0.113.9 - - ` + ts + ` "GET /index.php?p=1 HTTP/1.1" 200 9000 ` + ua, ""},
		{"nginx", `203.0.113.9 - - ` + ts + ` "GET /old-page.html HTTP/1.1" 404 153 ` + ua, ""},
		{"nginx", `203.0.113.9 - - ` + ts + ` "GET /environment HTTP/1.1" 200 153 ` + ua, ""},
		{"nginx", `203.0.113.9 - - ` + ts + ` "GET /?s=.env HTTP/1.1" 200 153 ` + ua, ""},
		{"nginx", `203.0.113.9 - - ` + ts + ` "GET /backup.sql.html HTTP/1.1" 404 153 ` + ua, ""},
		{"nginx", `203.0.113.9 - admin ` + ts + ` "GET /private/ HTTP/1.1" 401 179 ` + ua, JailAuth},
		{"nginx", `203.0.113.9 - - ` + ts + ` "GET /private/ HTTP/1.1" 401 179 ` + ua, ""}, // no credentials yet
		{"nginx", `203.0.113.9 - admin ` + ts + ` "GET /private/ HTTP/1.1" 200 179 ` + ua, ""},
		// A request line with quotes in it (Nginx writes \x22) does not
		// make another address match.
		{"nginx", `203.0.113.9 - - ` + ts + ` "GET /x\x22 198.51.100.1 - - [x] \x22POST /wp-login.php HTTP/1.1\x22 200 HTTP/1.1" 404 153 "-" "-"`, ""},
		// Apache: panel_combined (%a), %b is "-" for an empty body.
		{"apache", `203.0.113.9 - - ` + ts + ` "POST /wp-login.php HTTP/1.1" 200 4512 ` + ua, JailWordPress},
		{"apache", `203.0.113.9 - - ` + ts + ` "POST /wp-login.php HTTP/1.1" 302 - ` + ua, ""},
		{"apache", `2001:db8::5 - - ` + ts + ` "GET /.git/HEAD HTTP/1.1" 403 199 "-" "-"`, JailScan},
		{"apache", `203.0.113.9 - bob ` + ts + ` "GET /private/ HTTP/1.1" 401 381 ` + ua, JailAuth},
		{"apache", `203.0.113.9 - - ` + ts + ` "GET /x.php HTTP/1.1" 404 196 "-" "-"`, JailScan},
		// OpenLiteSpeed: %h %l %u %t "%r" %>s %b with referer and agent.
		{"ols", `203.0.113.9 - - ` + ts + ` "POST /wp-login.php HTTP/1.1" 200 4512 ` + ua, JailWordPress},
		{"ols", `203.0.113.9 - - ` + ts + ` "POST /xmlrpc.php HTTP/2" 200 403 "-" "-"`, JailWordPress},
		{"ols", `203.0.113.9 - - ` + ts + ` "GET /.aws/credentials HTTP/1.1" 404 1209 "-" "-"`, JailScan},
		{"ols", `203.0.113.9 - carol ` + ts + ` "GET /private/ HTTP/1.1" 401 1214 ` + ua, JailAuth},
	}
	for _, c := range cases {
		jail, addr := matchJail(t, c.line)
		if jail != c.jail {
			t.Errorf("%s: %s\nmatched %q, want %q", c.server, c.line, jail, c.jail)
			continue
		}
		if jail != "" && !strings.HasPrefix(c.line, addr+" ") {
			t.Errorf("%s: %s\nbans %q", c.server, c.line, addr)
		}
	}
}

func TestWebFilterConf(t *testing.T) {
	conf := webFilterConf(JailScan, DefaultWebJails())
	for _, want := range []string{
		"[Definition]\nfailregex = " + scanProbe + "\n            " + scanPHP404 + "\n",
		"ignoreregex =\n",
		`datepattern = ^[^\[]*\[({DATE})` + "\n",
	} {
		if !strings.Contains(conf, want) {
			t.Fatalf("filter lacks %q:\n%s", want, conf)
		}
	}
	// fail2ban interpolates %(name)s in its files.
	for _, name := range WebJailNames {
		if strings.Contains(webFilterConf(name, DefaultWebJails()), "%") {
			t.Fatalf("%s filter has a %%", name)
		}
	}
}

func TestWebJailConf(t *testing.T) {
	cfg := DefaultWebJails()
	logs := []string{"/var/log/nginx/a.example.access.log", "/var/log/nginx/b.example.access.log"}
	cf := []string{"173.245.48.0/20", "2400:cb00::/32"}
	if conf := webJailConf(cfg, logs, cf); conf != "" {
		t.Fatalf("all off:\n%s", conf)
	}
	cfg.WordPress.On = true
	cfg.Auth = JailSettings{On: true, MaxRetry: 3, FindTime: 5, BanTime: 1440}
	cfg.Ignore = []string{"203.0.113.5", "198.51.100.0/24"}
	if conf := webJailConf(cfg, nil, cf); conf != "" {
		t.Fatalf("no logs:\n%s", conf)
	}
	conf := webJailConf(cfg, logs, cf)
	want := `
[nefo-wordpress]
enabled = true
filter = nefo-wordpress
backend = polling
banaction = nftables-multiport
port = 80,443
protocol = tcp,udp
maxretry = 10
findtime = 10m
bantime = 60m
ignoreip = 127.0.0.1/8 ::1 203.0.113.5 198.51.100.0/24 173.245.48.0/20 2400:cb00::/32
logpath = /var/log/nginx/a.example.access.log
          /var/log/nginx/b.example.access.log

[nefo-auth]
enabled = true
filter = nefo-auth
backend = polling
banaction = nftables-multiport
port = 80,443
protocol = tcp,udp
maxretry = 3
findtime = 5m
bantime = 1440m
ignoreip = 127.0.0.1/8 ::1 203.0.113.5 198.51.100.0/24 173.245.48.0/20 2400:cb00::/32
logpath = /var/log/nginx/a.example.access.log
          /var/log/nginx/b.example.access.log
`
	if !strings.HasSuffix(conf, want) || strings.Contains(conf, "[nefo-scan]") {
		t.Fatalf("jails:\n%s", conf)
	}
}

func TestWebJailsXMLRPC(t *testing.T) {
	// Settings saved before the switch existed: on.
	cfg := DefaultWebJails()
	if err := json.Unmarshal([]byte(`{"wordpress":{"on":true,"maxretry":5,"findtime":10,"bantime":60},"ignore":[]}`), &cfg); err != nil {
		t.Fatal(err)
	}
	if out, err := cfg.Check(); err != nil || !out.XMLRPCOn() || out.XMLRPC == nil {
		t.Fatalf("old settings: %+v %v", out, err)
	}
	// A request without it (an older page, the API): on.
	var req WebJails
	json.Unmarshal([]byte(`{"wordpress":{"on":true,"maxretry":5,"findtime":10,"bantime":60},"scan":{"maxretry":8,"findtime":10,"bantime":60},"auth":{"maxretry":8,"findtime":10,"bantime":60}}`), &req)
	if out, err := req.Check(); err != nil || !out.XMLRPCOn() {
		t.Fatalf("request without xmlrpc: %+v %v", out, err)
	}
	xmlrpc := `198.51.100.7 - - [] "POST /xmlrpc.php HTTP/1.1" 200 403 "-" "-"`
	login := `198.51.100.7 - - [] "POST /blog/wp-login.php HTTP/1.1" 200 4512 "-" "-"`
	matches := func(cfg WebJails, line string) bool {
		for _, re := range webFilters(JailWordPress, cfg) {
			if goFilter(t, re).MatchString(line) {
				return true
			}
		}
		return false
	}
	if !matches(DefaultWebJails(), xmlrpc) || !matches(DefaultWebJails(), login) {
		t.Fatal("on: xmlrpc.php and wp-login.php are counted")
	}
	off := DefaultWebJails()
	off.XMLRPC = boolPtr(false)
	if out, _ := off.Check(); out.XMLRPCOn() {
		t.Fatal("off is kept")
	}
	if matches(off, xmlrpc) || !matches(off, login) {
		t.Fatal("off: only wp-login.php is counted")
	}
	if conf := webFilterConf(JailWordPress, off); strings.Contains(conf, "xmlrpc") || !strings.Contains(conf, "wp-login") {
		t.Fatalf("filter:\n%s", conf)
	}
	if b, _ := json.Marshal(off); !strings.Contains(string(b), `"xmlrpc":false`) {
		t.Fatalf("json %s", b)
	}
}

func TestWebJailsCheck(t *testing.T) {
	cfg := DefaultWebJails()
	cfg.Ignore = []string{" 203.0.113.5 ", "203.0.113.5/32", "::ffff:198.51.100.7", "2001:db8::/48", "10.1.2.3/8", ""}
	out, err := cfg.Check()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(out.Ignore, " "); got != "203.0.113.5 198.51.100.7 2001:db8::/48 10.0.0.0/8" {
		t.Fatalf("ignore %q", got)
	}
	for _, bad := range []string{"10.0.0.0/7", "2001::/15", "example.com", "fe80::1%eth0", "::ffff:1.2.3.0/120"} {
		cfg.Ignore = []string{bad}
		if _, err := cfg.Check(); code(err) != "invalid_ip" {
			t.Errorf("%s: %v", bad, err)
		}
	}
	cfg.Ignore = nil
	for i := 0; i <= maxIgnore; i++ {
		cfg.Ignore = append(cfg.Ignore, "203.0.113."+strconv.Itoa(i))
	}
	if _, err := cfg.Check(); code(err) != "too_many_addresses" {
		t.Fatalf("too many: %v", err)
	}
	cfg = DefaultWebJails()
	for _, j := range []JailSettings{{MaxRetry: 0, FindTime: 10, BanTime: 60}, {MaxRetry: 5, FindTime: 1441, BanTime: 60}, {MaxRetry: 5, FindTime: 10, BanTime: 43201}} {
		cfg.Scan = j
		if _, err := cfg.Check(); code(err) != "invalid_jail_limits" {
			t.Errorf("%+v: %v", j, err)
		}
	}
	w := WebJails{Ignore: []string{"203.0.113.0/24", "2001:db8::1"}}
	for addr, want := range map[string]bool{"203.0.113.77": true, "::ffff:203.0.113.77": true, "2001:db8::1": true,
		"127.0.0.1": true, "::1": true, "198.51.100.1": false, "2001:db8::2": false, "": false} {
		if w.Ignored(addr) != want {
			t.Errorf("Ignored(%q) = %v", addr, !want)
		}
	}
}

func TestApplyFail2banWritesWebJails(t *testing.T) {
	m, f := newTest(t)
	ctx := context.Background()
	if err := m.ApplyFail2ban(ctx); code(err) != "fail2ban_not_installed" {
		t.Fatalf("not set up: %v", err)
	}
	os.MkdirAll(filepath.Dir(m.f2bJail), 0o755)
	os.WriteFile(m.f2bJail, []byte("# old"+nl), 0o644)
	cfg := DefaultWebJails()
	logs := []string{"/var/log/nginx/b.example.access.log", "/var/log/nginx/a.example.access.log", "/var/log/nginx/bad name.access.log", "/var/log/nginx/%(x)s.access.log", "relative.access.log"}
	m.SetWebJailSource(func(context.Context) (WebJails, []string, []string) {
		return cfg, logs, []string{"173.245.48.0/20"}
	})
	// Every jail off: the sshd and panel jails only, as before.
	if err := m.ApplyFail2ban(ctx); err != nil {
		t.Fatal(err)
	}
	jail, _ := os.ReadFile(m.f2bJail)
	if strings.Contains(string(jail), "ignoreip") || !strings.Contains(string(jail), "backend = systemd\n\n[sshd]") {
		t.Fatalf("jail:\n%s", jail)
	}
	webConf := filepath.Join(filepath.Dir(m.f2bJail), "nefo-web.conf")
	if _, err := os.Stat(webConf); err == nil {
		t.Fatal("website jails written while off")
	}
	cfg.WordPress.On = true
	cfg.Ignore = []string{"203.0.113.5"}
	n := len(f.calls)
	if err := m.ApplyFail2ban(ctx); err != nil {
		t.Fatal(err)
	}
	if last := f.calls[len(f.calls)-1]; len(f.calls) == n || last != "systemctl try-reload-or-restart fail2ban" {
		t.Fatalf("ran %q", f.calls[n:])
	}
	jail, _ = os.ReadFile(m.f2bJail)
	if !strings.Contains(string(jail), "backend = systemd\nignoreip = 127.0.0.1/8 ::1 203.0.113.5\n\n[sshd]") {
		t.Fatalf("jail:\n%s", jail)
	}
	web, _ := os.ReadFile(webConf)
	if !strings.Contains(string(web), "logpath = /var/log/nginx/a.example.access.log\n          /var/log/nginx/b.example.access.log\n") ||
		strings.Contains(string(web), "bad name") || strings.Contains(string(web), "%(x)s") || strings.Contains(string(web), "relative") {
		t.Fatalf("web jails:\n%s", web)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(m.f2bFilter), "nefo-wordpress.conf")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(m.f2bFilter), "nefo-scan.conf")); err == nil {
		t.Fatal("filter of a jail that is off")
	}
	// Unchanged: no reload.
	n = len(f.calls)
	if err := m.ApplyFail2ban(ctx); err != nil || slices.ContainsFunc(f.calls[n:], func(c string) bool { return strings.Contains(c, "fail2ban") }) {
		t.Fatalf("unchanged: %v %q", err, f.calls[n:])
	}
	// Off again: the files go, panel.conf is as before.
	cfg = DefaultWebJails()
	if err := m.ApplyFail2ban(ctx); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{webConf, filepath.Join(filepath.Dir(m.f2bFilter), "nefo-wordpress.conf")} {
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("%s left", p)
		}
	}
	jail, _ = os.ReadFile(m.f2bJail)
	if strings.Contains(string(jail), "ignoreip") {
		t.Fatalf("jail:\n%s", jail)
	}
}

func TestRefreshWebJails(t *testing.T) {
	m, f := newTest(t)
	ctx := context.Background()
	cfg := DefaultWebJails()
	cfg.Scan.On = true
	logs := []string{"/var/log/nginx/a.example.access.log"}
	m.SetWebJailSource(func(context.Context) (WebJails, []string, []string) { return cfg, logs, nil })
	// fail2ban not set up by the panel: nothing.
	if changed, err := m.RefreshWebJails(ctx); changed || err != nil || len(f.calls) != 0 {
		t.Fatalf("not set up: %v %v %q", changed, err, f.calls)
	}
	os.MkdirAll(filepath.Dir(m.f2bJail), 0o755)
	os.WriteFile(m.f2bJail, []byte("# old"+nl), 0o644)
	if err := m.ApplyFail2ban(ctx); err != nil {
		t.Fatal(err)
	}
	// Nothing new: the files are only read, no command runs.
	n := len(f.calls)
	if changed, err := m.RefreshWebJails(ctx); changed || err != nil || len(f.calls) != n {
		t.Fatalf("unchanged: %v %v %q", changed, err, f.calls[n:])
	}
	// A new website: its log is added and fail2ban reloaded.
	logs = append(logs, "/var/log/nginx/b.example.access.log")
	if changed, err := m.RefreshWebJails(ctx); !changed || err != nil || f.calls[len(f.calls)-1] != "systemctl try-reload-or-restart fail2ban" {
		t.Fatalf("new site: %v %v %q", changed, err, f.calls[n:])
	}
	web, _ := os.ReadFile(m.webJailFile())
	if !strings.Contains(string(web), "b.example.access.log") {
		t.Fatalf("web jails:\n%s", web)
	}
	// Every website deleted: the jail file goes.
	logs = nil
	if changed, err := m.RefreshWebJails(ctx); !changed || err != nil {
		t.Fatalf("no site: %v %v", changed, err)
	}
	if _, err := os.Stat(m.webJailFile()); err == nil {
		t.Fatal("website jails left without a log")
	}
}

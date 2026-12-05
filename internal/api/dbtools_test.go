package api

import (
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/hosting"
)

// newToolsEnv is newEnv with the tools port served next to the panel's,
// on the same host: the client's cookie jar, like a browser, does not tell
// the two ports apart.
func newToolsEnv(t *testing.T) (*testEnv, *httptest.Server, int) {
	t.Helper()
	e := newEnv(t)
	ts := httptest.NewServer(e.srv.ToolsHandler())
	t.Cleanup(ts.Close)
	port := ts.Listener.Addr().(*net.TCPAddr).Port
	e.srv.SetToolsPort(port, true)
	return e, ts, port
}

func (e *testEnv) ticket(t *testing.T, tool string) string {
	t.Helper()
	res, out := e.do(t, "POST", "/api/dbtools/ticket", map[string]string{"tool": tool}, nil)
	if res.StatusCode != 200 {
		t.Fatalf("ticket: %d %v", res.StatusCode, out)
	}
	return out["ticket"].(string)
}

func toolsDo(t *testing.T, c *http.Client, method, u string, headers map[string]string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, u, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

// The ticket: a browser session only, for a known tool, while the panel
// listens on the tools port.
func TestDBToolTicket(t *testing.T) {
	e, _, port := newToolsEnv(t)
	if res, _ := e.do(t, "POST", "/api/dbtools/ticket", map[string]string{"tool": "phpmyadmin"}, nil); res.StatusCode != 401 {
		t.Fatalf("signed out: %d", res.StatusCode)
	}
	e.login(t)
	res, out := e.do(t, "POST", "/api/dbtools/ticket", map[string]string{"tool": "phpmyadmin"}, nil)
	if res.StatusCode != 200 || out["port"] != float64(port) || out["path"] != "/dbtools/phpmyadmin/" ||
		out["param"] != "nefo_ticket" || out["expires_in"] != float64(30) || len(out["ticket"].(string)) != 43 {
		t.Fatalf("ticket: %d %v", res.StatusCode, out)
	}
	if res, out := e.do(t, "POST", "/api/dbtools/ticket", map[string]string{"tool": "adminer"}, nil); res.StatusCode != 200 || out["path"] != "/dbtools/adminer/" {
		t.Fatalf("adminer: %d %v", res.StatusCode, out)
	}
	if res, _ := e.do(t, "POST", "/api/dbtools/ticket", map[string]string{"tool": "../api"}, nil); res.StatusCode != 400 {
		t.Errorf("another tool: %d", res.StatusCode)
	}
	// The panel's CSRF header is required, and an API key never gets one.
	if res, _ := e.do(t, "POST", "/api/dbtools/ticket", map[string]string{"tool": "adminer"}, map[string]string{"X-Requested-With": ""}); res.StatusCode != 403 {
		t.Errorf("without X-Requested-With: %d", res.StatusCode)
	}
	full, _ := e.createKey(t, map[string]any{"name": "full", "access": "full"})
	if res, out := e.keyDo(t, "POST", "/api/dbtools/ticket", full, map[string]string{"tool": "adminer"}, nil); res.StatusCode != 403 || out["error"] != "api_key_forbidden" {
		t.Errorf("API key: %d %v", res.StatusCode, out)
	}
	// The port could not be opened: the UI says which one.
	e.srv.SetToolsPort(port, false)
	if res, out := e.do(t, "POST", "/api/dbtools/ticket", map[string]string{"tool": "adminer"}, nil); res.StatusCode != 400 ||
		out["error"] != "dbtools_port_closed" || out["detail"] != strconv.Itoa(port) {
		t.Errorf("port closed: %d %v", res.StatusCode, out)
	}
}

// A ticket works once, within 30 seconds, for a panel session that is still
// valid; it sets the tools port's own cookie and leaves the address.
func TestDBToolTicketRedeem(t *testing.T) {
	e, ts, _ := newToolsEnv(t)
	c := e.client // one cookie jar for both ports, like a browser

	res, body := toolsDo(t, c, "GET", ts.URL+"/dbtools/phpmyadmin/", nil)
	if res.StatusCode != 401 || !strings.Contains(body, "Open phpMyAdmin or Adminer from the panel") {
		t.Fatalf("no cookie: %d %q", res.StatusCode, body)
	}
	if !strings.Contains(res.Header.Get("Content-Security-Policy"), "default-src 'none'") {
		t.Errorf("the tools port's own page: CSP %q", res.Header.Get("Content-Security-Policy"))
	}

	e.login(t)
	tk := e.ticket(t, "phpmyadmin")
	res, _ = toolsDo(t, c, "GET", ts.URL+"/dbtools/phpmyadmin/index.php?route=/sql&nefo_ticket="+tk+"&db=a%20b", nil)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/dbtools/phpmyadmin/index.php?route=/sql&db=a%20b" {
		t.Fatalf("redeem: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	var tc *http.Cookie
	for _, ck := range res.Cookies() {
		if ck.Name == "nefo_tools" {
			tc = ck
		}
	}
	if tc == nil || tc.Path != "/dbtools/" || !tc.HttpOnly || tc.SameSite != http.SameSiteStrictMode || tc.Secure || tc.MaxAge != 0 || tc.Domain != "" {
		t.Fatalf("tools cookie: %+v", tc)
	}
	if res.Header.Get("Cache-Control") != "no-store" {
		t.Error("the redirect may be cached")
	}
	// Once only.
	if res, _ := toolsDo(t, c, "GET", ts.URL+"/dbtools/phpmyadmin/?nefo_ticket="+tk, nil); res.StatusCode != 403 {
		t.Errorf("used twice: %d", res.StatusCode)
	}
	// The cookie lets the requests through to the tool (not installed: 404).
	for _, p := range []string{"/dbtools/phpmyadmin/", "/dbtools/phpmyadmin/index.php?route=/", "/dbtools/adminer/"} {
		if res, _ := toolsDo(t, c, "GET", ts.URL+p, nil); res.StatusCode != 404 {
			t.Errorf("%s with the cookie: %d", p, res.StatusCode)
		}
	}
	// Each cookie stays on its own port's paths.
	tu, _ := url.Parse(ts.URL + "/dbtools/phpmyadmin/index.php")
	for _, ck := range c.Jar.Cookies(tu) {
		if strings.HasPrefix(ck.Name, "panel_") {
			t.Errorf("the panel's cookie %s is sent to the tools port", ck.Name)
		}
	}
	pu, _ := url.Parse(e.base + "/api/auth/me")
	for _, ck := range c.Jar.Cookies(pu) {
		if ck.Name == "nefo_tools" {
			t.Error("the tools cookie is sent to the panel")
		}
	}

	// Unknown, doubled, or by POST: refused.
	for _, q := range []string{"nefo_ticket=nope", "nefo_ticket=" + e.ticket(t, "adminer") + "&nefo_ticket=x"} {
		if res, _ := toolsDo(t, c, "GET", ts.URL+"/dbtools/adminer/?"+q, nil); res.StatusCode != 403 && res.StatusCode != 400 {
			t.Errorf("%s: %d", q, res.StatusCode)
		}
	}
	if res, _ := toolsDo(t, c, "POST", ts.URL+"/dbtools/adminer/?nefo_ticket="+e.ticket(t, "adminer"), nil); res.StatusCode != 400 {
		t.Errorf("POST: %d", res.StatusCode)
	}

	// Expired after 30 seconds.
	tk = e.ticket(t, "adminer")
	e.srv.now = func() time.Time { return time.Now().Add(31 * time.Second) }
	if res, _ := toolsDo(t, c, "GET", ts.URL+"/dbtools/adminer/?nefo_ticket="+tk, nil); res.StatusCode != 403 {
		t.Errorf("expired: %d", res.StatusCode)
	}
	e.srv.now = time.Now

	// Signing out of the panel ends the tools' session, and a ticket asked
	// for before cannot be used after.
	tk = e.ticket(t, "adminer")
	if res, _ := e.do(t, "POST", "/api/auth/logout", nil, nil); res.StatusCode != 200 {
		t.Fatalf("logout: %d", res.StatusCode)
	}
	res, _ = toolsDo(t, c, "GET", ts.URL+"/dbtools/phpmyadmin/", nil)
	if res.StatusCode != 401 {
		t.Errorf("after sign-out: %d", res.StatusCode)
	}
	cleared := false
	for _, ck := range res.Cookies() {
		cleared = cleared || (ck.Name == "nefo_tools" && ck.MaxAge < 0)
	}
	if !cleared {
		t.Error("the tools cookie is not cleared")
	}
	if res, _ := toolsDo(t, c, "GET", ts.URL+"/dbtools/adminer/?nefo_ticket="+tk, nil); res.StatusCode != 403 {
		t.Errorf("ticket of an ended session: %d", res.StatusCode)
	}
}

// With TLS the tools cookie is Secure.
func TestToolsCookieSecure(t *testing.T) {
	e := newEnv(t)
	e.srv.cfg.TLS.Enabled = true
	if c := e.srv.toolsCookie("x", 0); !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/dbtools/" {
		t.Errorf("%+v", c)
	}
}

// The tools port serves the tools and nothing of the panel; neither the
// panel's cookie nor an API key opens them.
func TestToolsPortServesOnlyTools(t *testing.T) {
	e, ts, _ := newToolsEnv(t)
	c := e.client
	e.login(t)
	for _, p := range []string{"/", "/secretpath/", "/secretpath/api/auth/me", "/api/auth/me", "/db/", "/dbtools/", "/dbtools/other/", "/index.html"} {
		if res, _ := toolsDo(t, c, "GET", ts.URL+p, nil); res.StatusCode != 404 {
			t.Errorf("%s: %d", p, res.StatusCode)
		}
	}
	var session string
	pu, _ := url.Parse(e.base + "/")
	for _, ck := range c.Jar.Cookies(pu) {
		if ck.Name == "panel_session" {
			session = ck.Value
		}
	}
	if session == "" {
		t.Fatal("no panel session")
	}
	full, _ := e.createKey(t, map[string]any{"name": "full", "access": "full"})
	plain := &http.Client{CheckRedirect: c.CheckRedirect}
	for name, h := range map[string]map[string]string{
		"the panel's cookie": {"Cookie": "panel_session=" + session},
		"an API key":         {"Authorization": "Bearer " + full},
	} {
		if res, _ := toolsDo(t, plain, "GET", ts.URL+"/dbtools/adminer/", h); res.StatusCode != 401 {
			t.Errorf("%s: %d", name, res.StatusCode)
		}
	}

	res, _ := toolsDo(t, plain, "GET", ts.URL+"/dbtools/ping", nil)
	if res.StatusCode != 204 || res.Header.Get("Cross-Origin-Resource-Policy") != "" {
		t.Errorf("ping: %d %q", res.StatusCode, res.Header)
	}
	res, _ = toolsDo(t, plain, "GET", ts.URL+"/dbtools/adminer/", nil)
	for k, v := range map[string]string{"X-Frame-Options": "DENY", "Cross-Origin-Opener-Policy": "same-origin",
		"Cross-Origin-Resource-Policy": "same-origin", "Referrer-Policy": "no-referrer", "X-Content-Type-Options": "nosniff"} {
		if res.Header.Get(k) != v {
			t.Errorf("%s: %q", k, res.Header.Get(k))
		}
	}
	// Cross-origin posts to the tools are refused before they get there.
	for _, site := range []string{"same-site", "cross-site"} {
		if res, _ := toolsDo(t, plain, "POST", ts.URL+"/dbtools/adminer/", map[string]string{"Sec-Fetch-Site": site}); res.StatusCode != 403 {
			t.Errorf("POST from %s: %d", site, res.StatusCode)
		}
	}
}

// A page on the tools port (same site, another origin) cannot use the
// panel's API: CrossOriginProtection refuses its posts, the panel's CSRF
// header needs a preflight the panel never answers, and the terminal checks
// the Origin's port.
func TestCSRFFromToolsOrigin(t *testing.T) {
	e, _, port := newToolsEnv(t)
	e.login(t)
	tools := "http://127.0.0.1:" + strconv.Itoa(port)
	for name, h := range map[string]map[string]string{
		"fetch with the header": {"Origin": tools, "Sec-Fetch-Site": "same-site"},
		"an old browser":        {"Origin": tools},
		"a form":                {"Origin": tools, "Sec-Fetch-Site": "same-site", "X-Requested-With": "", "Content-Type": "application/x-www-form-urlencoded"},
	} {
		res, _ := e.do(t, "POST", "/api/databases", map[string]string{"name": "x"}, h)
		if res.StatusCode != 403 {
			t.Errorf("%s: %d", name, res.StatusCode)
		}
		res, _ = e.do(t, "POST", "/api/dbtools/ticket", map[string]string{"tool": "adminer"}, h)
		if res.StatusCode != 403 {
			t.Errorf("%s, ticket: %d", name, res.StatusCode)
		}
	}
	// The preflight a cross-origin X-Requested-With needs gets no CORS.
	res, _ := e.do(t, "OPTIONS", "/api/databases", nil, map[string]string{"Origin": tools,
		"Access-Control-Request-Method": "POST", "Access-Control-Request-Headers": "x-requested-with"})
	if res.Header.Get("Access-Control-Allow-Origin") != "" || res.Header.Get("Access-Control-Allow-Headers") != "" {
		t.Errorf("preflight answered: %q", res.Header)
	}
	// The terminal's WebSocket.
	r := httptest.NewRequest("GET", e.base+"/api/terminal", nil)
	r.Header.Set("Origin", tools)
	if sameOrigin(r) {
		t.Error("the terminal takes the tools port's origin")
	}
}

// Cookies do not tell ports apart: a script on the tools port could set a
// panel_session cookie with a narrower path, which the browser sends first.
// It neither hides the real session nor opens one.
func TestPanelSessionShadowed(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	var session string
	pu, _ := url.Parse(e.base + "/")
	for _, ck := range e.client.Jar.Cookies(pu) {
		if ck.Name == "panel_session" {
			session = ck.Value
		}
	}
	plain := &http.Client{}
	for cookie, want := range map[string]int{
		"panel_session=planted; panel_session=" + session:                            200,
		"panel_session=; panel_session=a; panel_session=b; panel_session=" + session: 200,
		"panel_session=planted": 401,
		"panel_session=a; panel_session=b; panel_session=c; panel_session=d; panel_session=" + session: 401, // four at most
	} {
		if res, _ := toolsDo(t, plain, "GET", e.base+"/api/auth/me", map[string]string{"Cookie": cookie}); res.StatusCode != want {
			t.Errorf("%q: %d, want %d", cookie, res.StatusCode, want)
		}
	}
}

// The proxy never forwards the panel's or the tools port's cookies, nor an
// Authorization header, and drops the cookies a tool sets outside its path.
func TestDBToolCookies(t *testing.T) {
	e := newEnv(t)
	var got *http.Request
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Clone(r.Context())
		for _, c := range []string{
			"pmaUser-1=a; Path=/dbtools/phpmyadmin/; HttpOnly",
			"pma_lang=en; Path=/dbtools/phpmyadmin/index.php",
			"nopath=1",
			"root=1; Path=/",
			"entrance=1; Path=/secretpath/",
			"other=1; Path=/dbtools/adminer/",
			"panel_session=x; Path=/dbtools/phpmyadmin/",
			"nefo_tools=x; Path=/dbtools/phpmyadmin/",
			"domain=1; Path=/dbtools/phpmyadmin/; Domain=127.0.0.1",
		} {
			w.Header().Add("Set-Cookie", c)
		}
		w.Header().Set("Cross-Origin-Opener-Policy", "unsafe-none")
	}))
	defer backend.Close()
	req := httptest.NewRequest("GET", "/phpmyadmin/index.php", nil)
	req.Header.Set("Cookie", "panel_session=s; nefo_tools=t; Nefo_x=1; pmaUser-1=enc; pma_lang=en")
	req.Header.Set("Authorization", "Bearer nefo_x")
	rec := httptest.NewRecorder()
	e.srv.proxyDBTool(rec, req, toolPhpMyAdmin, strings.TrimPrefix(backend.URL, "http://"), hosting.PhpMyAdminTokenHeader, "t")
	if got == nil {
		t.Fatal("not forwarded")
	}
	if c := got.Header.Get("Cookie"); c != "pmaUser-1=enc; pma_lang=en" {
		t.Errorf("forwarded cookies %q", c)
	}
	if got.Header.Get("Authorization") != "" {
		t.Error("Authorization forwarded")
	}
	var names []string
	for _, c := range rec.Result().Cookies() {
		names = append(names, c.Name)
	}
	if strings.Join(names, ",") != "pmaUser-1,pma_lang,nopath" {
		t.Errorf("cookies set: %v", names)
	}
	if rec.Header().Get("Cross-Origin-Opener-Policy") != "" {
		t.Error("the tool's COOP passed on")
	}
}

// The panel's CSP lets its page check the tools port, and nothing else.
func TestToolsConnectSrc(t *testing.T) {
	e := newEnv(t)
	r := httptest.NewRequest("GET", "/secretpath/", nil)
	r.Host = "panel.example:8443"
	if got := e.srv.toolsConnectSrc(r); got != "" {
		t.Errorf("no tools port: %q", got)
	}
	e.srv.SetToolsPort(8444, true)
	for host, want := range map[string]string{
		"panel.example:8443": "http://panel.example:8444",
		"203.0.113.7:8443":   "http://203.0.113.7:8444",
		"[2001:db8::1]:8443": "http://*:8444",
		"panel.example":      "http://panel.example:8444",
		"a;b:1":              "http://*:8444",
	} {
		r.Host = host
		if got := e.srv.toolsConnectSrc(r); got != want {
			t.Errorf("%s: %q, want %q", host, got, want)
		}
	}
	r.Host, r.TLS = "panel.example:8443", &tls.ConnectionState{}
	if got := e.srv.toolsConnectSrc(r); got != "https://panel.example:8444" {
		t.Errorf("TLS: %q", got)
	}

	res, _ := e.do(t, "GET", "/", nil, nil)
	if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "connect-src 'self' http://127.0.0.1:8444;") {
		t.Errorf("CSP %q", csp)
	}
}

func TestTicketQuery(t *testing.T) {
	for raw, want := range map[string]string{
		"nefo_ticket=x":                    "",
		"a=1&nefo_ticket=x&b=2":            "a=1&b=2",
		"a=1&nefo%5Fticket=x":              "a=1",
		"route=/sql&db=a%20b&nefo_ticket=": "route=/sql&db=a%20b",
		"nefo_tickets=1&b":                 "nefo_tickets=1&b",
	} {
		if got := withoutTicket(raw); got != want {
			t.Errorf("withoutTicket(%q) = %q, want %q", raw, got, want)
		}
		if hasTicket(raw) != (raw != "nefo_tickets=1&b") {
			t.Errorf("hasTicket(%q)", raw)
		}
	}
}

// TestToolsPrefix ties toolsPrefix to the tools' internal servers: the
// path they get is toolsPrefix + /phpmyadmin/… (or /adminer/…), and
// phpMyAdmin's config.inc.php takes its base (links, redirects, cookie
// path) from it only when its own pattern matches; otherwise it uses "/"
// and its redirects leave the tool.
func TestToolsPrefix(t *testing.T) {
	src, err := os.ReadFile("../hosting/phpmyadmin.go")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`preg_match\('~([^~]+)~'`).FindSubmatch(src)
	if m == nil {
		t.Fatal("phpMyAdmin's base pattern not found in hosting/phpmyadmin.go")
	}
	base := regexp.MustCompile(string(m[1]))
	if p := toolsPrefix + "/phpmyadmin/index.php"; base.FindString(p) != toolsPrefix+"/phpmyadmin/" {
		t.Errorf("phpMyAdmin's pattern %s does not take %s", m[1], p)
	}
	// The internal servers' locations take one segment of a-z and 0-9.
	if !regexp.MustCompile(`^/[a-z0-9]+$`).MatchString(toolsPrefix) {
		t.Errorf("toolsPrefix %q", toolsPrefix)
	}
}

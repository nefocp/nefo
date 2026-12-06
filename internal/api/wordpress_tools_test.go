package api

import (
	"context"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/wptoolkit"
)

// The page the browser posts a WordPress sign-in from: it may send forms
// to the WordPress sites only, runs no script, sends no Referer and is
// never cached. Only a browser session opens it or gets a sign-in.
func TestWPSigninPage(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	blog := &store.Site{Domain: "blog.example.com", Aliases: []string{"www.blog.example.com"}, SysUser: "blog", PHPVersion: "8.3", App: "wordpress"}
	shop := &store.Site{Domain: "shop.example.com", SysUser: "shop", PHPVersion: "8.3"}
	for _, s := range []*store.Site{blog, shop} {
		app := s.App
		if err := e.store.CreateSite(ctx, s); err != nil {
			t.Fatal(err)
		}
		s.App = app
		if err := e.store.UpdateSite(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	res, err := e.client.Get(e.base + "/api/wordpress/signin")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 401 {
		t.Fatalf("without a session: %d", res.StatusCode)
	}

	e.login(t)
	res, err = e.client.Get(e.base + "/api/wordpress/signin?site=" + strconv.FormatInt(blog.ID, 10))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	csp := res.Header.Get("Content-Security-Policy")
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("page: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	for _, want := range []string{"default-src 'none'", "frame-ancestors 'none'", "base-uri 'none'",
		"form-action http://blog.example.com:* https://blog.example.com:* http://www.blog.example.com:* https://www.blog.example.com:*"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP %q lacks %q", csp, want)
		}
	}
	if strings.Contains(csp, "shop.example.com") || strings.Contains(csp, "script-src") || strings.Contains(csp, "'self'") {
		t.Errorf("CSP too wide: %q", csp)
	}
	if res.Header.Get("Referrer-Policy") != "no-referrer" || res.Header.Get("Cache-Control") != "no-store" || res.Header.Get("X-Frame-Options") != "DENY" {
		t.Errorf("headers %v", res.Header)
	}
	if strings.Contains(string(body), "<script") || !strings.Contains(string(body), `<meta name="referrer" content="no-referrer">`) {
		t.Errorf("body %s", body)
	}
	// A site that is not WordPress, an unknown one or none: forms go nowhere.
	for _, q := range []string{"?site=" + strconv.FormatInt(shop.ID, 10), "?site=999", "?site=x", ""} {
		res, err := e.client.Get(e.base + "/api/wordpress/signin" + q)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if csp := res.Header.Get("Content-Security-Policy"); res.StatusCode != 200 || !strings.HasSuffix(csp, "form-action 'none'") {
			t.Errorf("signin%s: %d %q", q, res.StatusCode, csp)
		}
	}

	// A full API key gets neither the page nor a sign-in.
	full, _ := e.createKey(t, map[string]any{"name": "full", "access": "full"})
	for _, rq := range []struct{ method, path string }{{"GET", "/api/wordpress/signin"}, {"POST", "/api/wordpress/1/login"}} {
		res, out := e.keyDo(t, rq.method, rq.path, full, map[string]any{"user_id": 1}, nil)
		if res.StatusCode != 403 || out["error"] != "api_key_forbidden" {
			t.Errorf("key %s %s: %d %v", rq.method, rq.path, res.StatusCode, out)
		}
	}
	// A read-only key does not read the list of changed files.
	ro, _ := e.createKey(t, map[string]any{"name": "ro", "access": "read"})
	for _, p := range []string{"/api/wordpress/1/integrity", "/api/wordpress/signin"} {
		if res, out := e.keyDo(t, "GET", p, ro, nil, nil); res.StatusCode != 403 {
			t.Errorf("read-only GET %s: %d %v", p, res.StatusCode, out)
		}
	}
}

func TestIntegrityRecord(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	site := &store.Site{Domain: "blog.example.com", SysUser: "blog", PHPVersion: "8.3", App: "wordpress", CreatedAt: at}
	if err := e.store.CreateSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	if got := e.srv.loadIntegrity(ctx, site); got != nil {
		t.Fatalf("before a check: %+v", got)
	}
	res := &wptoolkit.Integrity{Version: "6.8.3", Core: []wptoolkit.FileIssue{{Path: "wp-includes/x.php", Problem: "added"}}}
	e.srv.saveIntegrity(ctx, site, res)
	got := e.srv.loadIntegrity(ctx, site)
	if got == nil || got.Version != "6.8.3" || len(got.Core) != 1 {
		t.Fatalf("got %+v", got)
	}
	// A later site with the same ID is not shown the old result.
	later := *site
	later.CreatedAt = at.Add(time.Hour)
	if got := e.srv.loadIntegrity(ctx, &later); got != nil {
		t.Fatalf("a new site got the old check: %+v", got)
	}
	// Deleting the site removes its setting (sitedelete.go).
	e.srv.forgetIntegrity(ctx, site.ID)
	if v, err := e.store.Setting(ctx, integrityKey(site.ID)); err != nil || v != "" {
		t.Fatalf("after delete: %q %v", v, err)
	}
}

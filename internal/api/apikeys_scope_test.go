package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/nefocp/nefo/internal/store"
)

// examplePath turns a route's path into one the route matches.
func examplePath(path string) string {
	return pathWildcard.ReplaceAllStringFunc(path, func(w string) string {
		switch w {
		case "{id}", "{qid}", "{pid}", "{major}":
			return "1"
		}
		return "x"
	})
}

// TestReadOnlyScopeCoversEveryRoute walks every route the package
// registers (each mux.Handle and mux.HandleFunc call) and checks it on the
// real mux: every GET route reachable with an API key must be classified in
// readOnlyScope (apikeys_readonly.go), so a new route cannot open to
// read-only keys by accident (it is refused until classified, and this test
// fails until then); the session-only routes, and only they, are classed
// readSession; the table names no route that does not exist.
func TestReadOnlyScopeCoversEveryRoute(t *testing.T) {
	routes := collectRoutes(t, parseAPIPackage(t))
	e := newEnv(t)
	mux := e.srv.routes()
	gets, seen := 0, map[string]bool{}
	for _, rt := range routes {
		method, path := splitPattern(rt.pattern)
		if rt.wrapper == "" {
			// The sign-in, the /api/ 404 and the UI on this mux, and the
			// routes of ServeLocal's own mux (local.go): no API key reaches
			// them. Anything else under /api/ must check the sign-in.
			if strings.HasPrefix(path, "/api/") && rt.pattern != "POST /api/auth/login" && rt.pattern != "/api/" {
				t.Errorf("%s has neither s.requireAuth nor s.sessionOnly", rt.pattern)
			}
			continue
		}
		// The real mux serves the route under exactly this pattern.
		req := httptest.NewRequest(method, examplePath(path), nil)
		if _, got := mux.Handler(req); got != rt.pattern {
			t.Errorf("%s: the mux matches %s to %q", rt.pattern, req.URL.Path, got)
		}
		if method != http.MethodGet {
			continue // refused to read-only keys whatever the table says
		}
		gets++
		seen[rt.pattern] = true
		scope, ok := readOnlyScope[rt.pattern]
		session := rt.wrapper == "sessionOnly" || sessionOnlyPath(path)
		switch {
		case !ok:
			t.Errorf("%s (%s) is not in readOnlyScope: classify it in apikeys_readonly.go (readMonitor only for status, lists, statistics, health or versions)", rt.pattern, rt.handler)
		case session && scope != readSession:
			t.Errorf("%s is session-only: class it readSession", rt.pattern)
		case !session && scope == readSession:
			t.Errorf("%s is classed readSession but an API key reaches it", rt.pattern)
		}
	}
	for p := range readOnlyScope {
		if !seen[p] {
			t.Errorf("readOnlyScope has %q, which is not a GET route", p)
		}
	}
	if gets < 100 {
		t.Fatalf("found %d GET routes: the test no longer understands how routes are registered", gets)
	}
}

// Every GET route that readOnlyScope does not mark readMonitor answers a
// read-only key with 403 before its handler runs, and a GET route missing
// from the table is refused too.
func TestReadOnlyKeyRefusedOutsideMonitoring(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ro, _ := e.createKey(t, map[string]any{"name": "monitor", "access": "read"})
	n := 0
	for pattern, scope := range readOnlyScope {
		if scope == readMonitor || scope == readSession {
			continue
		}
		_, path := splitPattern(pattern)
		res, out := e.keyDo(t, "GET", examplePath(path), ro, nil, nil)
		if res.StatusCode != 403 || out["error"] != "api_key_read_only" {
			t.Errorf("read-only %s: %d %v", pattern, res.StatusCode, out)
		}
		n++
	}
	if n < 30 {
		t.Fatalf("only %d refused reads", n)
	}
	// A route nobody classified: refused by default.
	if readOnlyAllows("GET /api/some/new/route") {
		t.Error("an unclassified route is open to read-only keys")
	}
	// Monitoring still works.
	for _, p := range []string{"/api/sites", "/api/backups", "/api/uptime", "/api/alerts", "/api/settings/cloudflare"} {
		if res, out := e.keyDo(t, "GET", p, ro, nil, nil); res.StatusCode != 200 {
			t.Errorf("read-only GET %s: %d %v", p, res.StatusCode, out)
		}
	}
}

// The secrets the security review found open to read-only keys (AUTH-1,
// EXEC-3): PostgreSQL passwords and exports, daemon environments, Redis key
// names, Compose files, cron commands and logs. A full key still reads them.
func TestReadOnlyKeySecrets(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ro, _ := e.createKey(t, map[string]any{"name": "monitor", "access": "read"})
	full, _ := e.createKey(t, map[string]any{"name": "full", "access": "full"})
	ctx := context.Background()
	pg := &store.Database{Name: "pgdb", Username: "pguser", Password: "PgSecretPw456", Engine: store.EnginePostgres}
	if err := e.store.CreateDatabase(ctx, pg); err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(pg.ID, 10)
	for _, path := range []string{
		"/api/postgres/databases/" + id + "/credentials", "/api/postgres/databases/" + id + "/export",
		"/api/databases/1/credentials", "/api/databases/1/export",
		"/api/daemons", "/api/daemons/1/logs", "/api/redis/keys?db=0", "/api/redis/key?db=0&key=x",
		"/api/docker/compose/app", "/api/docker/compose/app/logs", "/api/cron", "/api/cron/1/log",
		"/api/services/nefo/logs", "/api/jobs", "/api/jobs/x", "/api/jobs/summary", "/api/db/slowlog",
		"/api/sites/1/logs", "/api/sites/1/app/logs", "/api/sites/1/git", "/api/sites/1/nginx", "/api/sites/1/scan",
		"/api/apps/installed/x/credentials", "/api/apps/installed/x/logs", "/api/docker/containers/x/logs",
		"/api/files?path=/etc", "/api/files/content?path=/etc/shadow", "/api/files/download?path=/etc/shadow",
		"/api/files/search?path=/etc&q=x", "/api/files/trash", "/api/backups/1/download", "/api/backups/gdrive/connect",
		"/api/audit", "/api/system/processes", "/api/system/ssh-logins", "/api/import", "/api/import/x",
		"/api/wordpress/1/admins",
	} {
		res, out := e.keyDo(t, "GET", path, ro, nil, nil)
		if res.StatusCode != 403 || out["error"] != "api_key_read_only" {
			t.Errorf("read-only GET %s: %d %v", path, res.StatusCode, out)
		}
		if out["password"] != nil {
			t.Errorf("read-only GET %s answered a password", path)
		}
	}
	// A full key reads what a full key may: the credentials of a database,
	// and an export or a download is not refused for its scope.
	res, out := e.keyDo(t, "GET", "/api/postgres/databases/"+id+"/credentials", full, nil, nil)
	if res.StatusCode != 200 || out["password"] != "PgSecretPw456" {
		t.Errorf("full key, PostgreSQL credentials: %d %v", res.StatusCode, out)
	}
	for _, path := range []string{"/api/databases/999/credentials", "/api/databases/999/export", "/api/postgres/databases/999/export",
		"/api/backups/999/download", "/api/apps/installed/nothing/credentials"} {
		if res, out := e.keyDo(t, "GET", path, full, nil, nil); res.StatusCode == 403 {
			t.Errorf("full GET %s: %d %v", path, res.StatusCode, out)
		}
	}
	// Each refusal is in the audit log.
	entries, _ := e.store.RecentAudit(ctx, 100)
	refused := 0
	for _, a := range entries {
		if a.Action == "api_key_refused" && a.Username == "admin (key monitor)" {
			refused++
		}
	}
	if refused < 30 {
		t.Errorf("%d refusals audited", refused)
	}
}

package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/dbtrash"
)

// The deleted databases' list never shows a password, the setting is
// checked, Delete now removes the copy, and a read-only key can list them
// but neither restore nor delete one.
func TestDBTrashRoutes(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	tr := &dbtrash.Trash{Dir: filepath.Join(t.TempDir(), "db-deleted"), FreeBytes: func(string) (uint64, error) { return 1 << 40, nil }}
	e.srv.dbTrash = tr
	dir, id, err := tr.Create(dbtrash.EngineMySQL, "shop", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, dbtrash.DataFile), []byte("gz"), 0o600)
	if err := tr.Commit(dir, &dbtrash.Manifest{Engine: dbtrash.EngineMySQL, Name: "shop", User: "shop", Password: "Very-Secret-Pw#1", Deleted: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}

	res, out := e.do(t, "GET", "/api/db/deleted", nil, nil)
	items, _ := out["items"].([]any)
	if res.StatusCode != 200 || len(items) != 1 || out["days"] != float64(dbtrash.DefaultDays) || items[0].(map[string]any)["id"] != id {
		t.Fatalf("list: %d %v", res.StatusCode, out)
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "manifest.json")); !strings.Contains(string(raw), "Very-Secret") {
		t.Fatal("the manifest lost the password")
	}
	for k := range items[0].(map[string]any) {
		if strings.Contains(k, "pass") {
			t.Fatalf("listed %q", k)
		}
	}

	if res, out := e.do(t, "PUT", "/api/db/deleted/settings", map[string]int{"days": 0}, nil); res.StatusCode != 400 || out["error"] != "db_trash_days" {
		t.Fatalf("days 0: %d %v", res.StatusCode, out)
	}
	if res, out := e.do(t, "PUT", "/api/db/deleted/settings", map[string]int{"days": 30}, nil); res.StatusCode != 200 || out["days"] != float64(30) {
		t.Fatalf("days 30: %d %v", res.StatusCode, out)
	}

	key, _ := e.createKey(t, map[string]any{"name": "ro", "access": "read"})
	if res, _ := e.keyDo(t, "GET", "/api/db/deleted", key, nil, nil); res.StatusCode != 200 {
		t.Fatalf("read-only list: %d", res.StatusCode)
	}
	for _, c := range []struct{ method, path string }{
		{"POST", "/api/db/deleted/" + id + "/restore"},
		{"DELETE", "/api/db/deleted/" + id},
		{"PUT", "/api/db/deleted/settings"},
		{"POST", "/api/databases/1/tables"},
		{"POST", "/api/postgres/databases/1/vacuum"},
		{"PUT", "/api/sites/1/php-slowlog"},
	} {
		if res, _ := e.keyDo(t, c.method, c.path, key, map[string]any{}, nil); res.StatusCode != http.StatusForbidden {
			t.Errorf("read-only %s %s: %d", c.method, c.path, res.StatusCode)
		}
	}

	for _, bad := range []string{"a..b", "x", "20261206-100000-oracle-shop"} {
		if res, _ := e.do(t, "DELETE", "/api/db/deleted/"+bad, nil, nil); res.StatusCode != 404 {
			t.Errorf("delete %q: %d", bad, res.StatusCode)
		}
	}
	if res, out := e.do(t, "DELETE", "/api/db/deleted/"+id, nil, nil); res.StatusCode != 200 {
		t.Fatalf("delete: %d %v", res.StatusCode, out)
	}
	if res, _ := e.do(t, "DELETE", "/api/db/deleted/"+id, nil, nil); res.StatusCode != 404 {
		t.Fatalf("delete twice: %d", res.StatusCode)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("the copy is still there")
	}

	// The maintenance pass prunes old copies.
	old, _, _ := tr.Create(dbtrash.EngineMySQL, "old", time.Now().AddDate(0, 0, -40))
	os.WriteFile(filepath.Join(old, dbtrash.DataFile), []byte("gz"), 0o600)
	tr.Commit(old, &dbtrash.Manifest{Engine: dbtrash.EngineMySQL, Name: "old", User: "old", Deleted: time.Now().AddDate(0, 0, -40).UTC()})
	e.srv.pruneDBTrash(context.Background())
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("not pruned")
	}
}

package dbtrash

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

func newTrash(t *testing.T, free uint64) *Trash {
	t.Helper()
	return &Trash{Dir: filepath.Join(t.TempDir(), "db-deleted"), FreeBytes: func(string) (uint64, error) { return free, nil }}
}

// keep makes a complete entry of a database deleted at when.
func keep(t *testing.T, tr *Trash, engine, name string, when time.Time) string {
	t.Helper()
	dir, id, err := tr.Create(engine, name, when)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, DataFile), []byte("gz"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := tr.Commit(dir, &Manifest{Engine: engine, Name: name, User: name, Password: "secret-pw", Deleted: when.UTC(), DataSize: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	return id
}

func code(err error) string {
	var ue *usererr.Error
	if errors.As(err, &ue) {
		return ue.Code
	}
	return ""
}

func TestCreateListGetRemove(t *testing.T) {
	tr := newTrash(t, 1<<40)
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.Local)
	a := keep(t, tr, EngineMySQL, "shop", now)
	b := keep(t, tr, EngineMySQL, "shop", now) // the same second: a second folder
	c := keep(t, tr, EnginePostgres, "app", now.Add(time.Minute))
	if a != "20261206-100000-mysql-shop" || b != a+"-2" || c != "20261206-100100-postgresql-app" {
		t.Fatalf("ids %q %q %q", a, b, c)
	}
	if fi, err := os.Stat(filepath.Join(tr.Dir, a)); err != nil || (fi.Mode().Perm() != 0o700 && os.PathSeparator == '/') {
		t.Fatalf("folder %v %v", fi, err)
	}
	// An export that never finished is not listed.
	if _, _, err := tr.Create(EngineMySQL, "half", now); err != nil {
		t.Fatal(err)
	}
	list, err := tr.List(7)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0].ID != c || list[0].Engine != EnginePostgres || !list[0].Expires.Equal(now.Add(time.Minute).AddDate(0, 0, 7)) ||
		list[1].ID != b || list[1].Size != 2 || list[1].DataSize != 1<<20 {
		t.Fatalf("list %+v", list)
	}
	engine, name, ok := ParseID(b)
	if !ok || engine != EngineMySQL || name != "shop" {
		t.Fatalf("ParseID %q %q %v", engine, name, ok)
	}

	mf, data, release, err := tr.Get(a)
	if err != nil || mf.Password != "secret-pw" || data != filepath.Join(tr.Dir, a, DataFile) {
		t.Fatalf("get %+v %q %v", mf, data, err)
	}
	// In use: a second restore and a removal wait.
	if _, _, _, err := tr.Get(a); code(err) != "busy" {
		t.Fatalf("second get: %v", err)
	}
	if err := tr.Remove(a); code(err) != "busy" {
		t.Fatalf("remove while restoring: %v", err)
	}
	if err := tr.Removed(a); err != nil {
		t.Fatal(err)
	}
	release()
	if err := tr.Remove(b); err != nil {
		t.Fatal(err)
	}
	if err := tr.Remove(b); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("remove twice: %v", err)
	}
	if list, _ := tr.List(7); len(list) != 1 || list[0].ID != c {
		t.Fatalf("left %+v", list)
	}
}

func TestIDsAreChecked(t *testing.T) {
	tr := newTrash(t, 1<<40)
	now := time.Now()
	for _, id := range []string{"", "..", "../etc", "20261206-100000-mysql-shop/../x", "20261206-100000-oracle-shop", "20261206-100000-mysql-Shop"} {
		if _, _, _, err := tr.Get(id); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("get %q: %v", id, err)
		}
		if err := tr.Remove(id); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("remove %q: %v", id, err)
		}
	}
	if _, _, err := tr.Create("oracle", "shop", now); err == nil {
		t.Error("unknown engine")
	}
	if _, _, err := tr.Create(EngineMySQL, "../x", now); err == nil {
		t.Error("bad name")
	}
	// A manifest that names another database than its folder is refused:
	// its names go into SQL.
	id := keep(t, tr, EngineMySQL, "shop", now)
	mf := filepath.Join(tr.Dir, id, "manifest.json")
	b, _ := os.ReadFile(mf)
	os.WriteFile(mf, []byte(strings.Replace(string(b), `"name": "shop"`, `"name": "mysql"`, 1)), 0o600)
	if _, _, _, err := tr.Get(id); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("mismatch: %v", err)
	}
	if list, _ := tr.List(7); len(list) != 0 {
		t.Fatalf("listed %+v", list)
	}
	// A link in place of the export is not followed.
	id2 := keep(t, tr, EngineMySQL, "blog", now)
	data := filepath.Join(tr.Dir, id2, DataFile)
	os.Remove(data)
	if err := os.Symlink("/etc/shadow", data); err == nil {
		if _, _, _, err := tr.Get(id2); err == nil {
			t.Fatal("a link was accepted as the export")
		}
	}
}

func TestPrune(t *testing.T) {
	tr := newTrash(t, 1<<40)
	now := time.Now()
	old := keep(t, tr, EngineMySQL, "old", now.AddDate(0, 0, -8))
	fresh := keep(t, tr, EngineMySQL, "fresh", now.AddDate(0, 0, -6))
	_, half, _ := tr.Create(EngineMySQL, "half", now.Add(-72*time.Hour))
	_, running, _ := tr.Create(EngineMySQL, "running", now.Add(-time.Hour))
	os.MkdirAll(filepath.Join(tr.Dir, "not-ours"), 0o700)
	gone, err := tr.Prune(7, now)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(gone, ",") != "half,old" && strings.Join(gone, ",") != "old,half" {
		t.Fatalf("pruned %q", gone)
	}
	for id, want := range map[string]bool{old: false, fresh: true, half: false, running: true, "not-ours": true} {
		if _, err := os.Stat(filepath.Join(tr.Dir, id)); (err == nil) != want {
			t.Errorf("%s: exists %v, want %v", id, err == nil, want)
		}
	}
	// A shorter setting prunes more; an entry being restored stays.
	_, _, release, err := tr.Get(fresh)
	if err != nil {
		t.Fatal(err)
	}
	if gone, _ := tr.Prune(1, now); len(gone) != 0 {
		t.Fatalf("pruned one in use: %q", gone)
	}
	release()
	if gone, _ := tr.Prune(1, now); len(gone) != 1 || gone[0] != "fresh" {
		t.Fatalf("pruned %q", gone)
	}
	// No folder yet: nothing to do.
	empty := newTrash(t, 1<<40)
	if gone, err := empty.Prune(7, now); err != nil || len(gone) != 0 {
		t.Fatalf("%q %v", gone, err)
	}
	if list, err := empty.List(7); err != nil || len(list) != 0 {
		t.Fatalf("%v %v", list, err)
	}
}

func TestCheckSpace(t *testing.T) {
	tr := newTrash(t, 300<<20)
	if err := tr.CheckSpace(150 << 20); err != nil {
		t.Fatal(err)
	}
	err := tr.CheckSpace(250 << 20)
	var ue *usererr.Error
	if !errors.As(err, &ue) || ue.Code != "db_trash_space" || ue.Detail != "350 MB, 300 MB" {
		t.Fatalf("err = %v", err)
	}
	tr.FreeBytes = func(string) (uint64, error) { return 0, errors.New("unknown") }
	if err := tr.CheckSpace(1 << 40); err != nil {
		t.Fatalf("unknown free space: %v", err)
	}
}

func TestDays(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if Days(ctx, st) != DefaultDays {
		t.Fatal("default")
	}
	for _, bad := range []int{0, -1, 91} {
		if err := SetDays(ctx, st, bad); code(err) != "db_trash_days" {
			t.Errorf("%d: %v", bad, err)
		}
	}
	if err := SetDays(ctx, st, 30); err != nil || Days(ctx, st) != 30 {
		t.Fatalf("set: %v %d", err, Days(ctx, st))
	}
	st.SetSetting(ctx, SettingDays, "999")
	if Days(ctx, st) != DefaultDays {
		t.Fatal("an invalid setting is not the default")
	}
}

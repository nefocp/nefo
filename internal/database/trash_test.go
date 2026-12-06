package database

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nefocp/nefo/internal/dbtrash"
	"github.com/nefocp/nefo/internal/store"
)

// testLog collects a job's log.
type testLog struct{ bytes.Buffer }

func (l *testLog) Logf(format string, args ...any) { fmt.Fprintf(&l.Buffer, format+"\n", args...) }

// newTrashTest is newTest with the trash in a temporary folder, plenty of
// free space, a dump program that writes nothing (the tests write the
// export) and an import that records what it got.
func newTrashTest(t *testing.T) (*Manager, *fakeRunner, *importCall) {
	t.Helper()
	m, f := newTest(t)
	m.trash = &dbtrash.Trash{Dir: filepath.Join(t.TempDir(), "db-deleted"), FreeBytes: func(string) (uint64, error) { return 1 << 40, nil }}
	m.free = func(string) int64 { return 1 << 20 }
	call := fakeImport(f, "")
	importer := f.onPipe
	f.onPipe = func(ctx context.Context, stdin io.Reader, name string, args []string) error {
		if name == "mariadb-dump" || name == "mysqldump" {
			return nil // the fake runner can't write to stdout: see below
		}
		return importer(ctx, stdin, name, args)
	}
	f.answer["SUM(t.DATA_LENGTH"] = "1\t5242880\n"
	f.answer["SHOW GRANTS FOR"] = "GRANT USAGE ON *.* TO `shop`@`localhost` IDENTIFIED BY PASSWORD '*0123'\n" +
		"GRANT ALL PRIVILEGES ON `shop`.* TO `shop`@`localhost`\n" +
		"GRANT SELECT ON `other`.* TO `shop`@`localhost`\n"
	return m, f, call
}

func TestDeleteKeptAndRestore(t *testing.T) {
	ctx := context.Background()
	m, f, call := newTrashTest(t)
	site := &store.Site{Domain: "shop.example.com", SysUser: "web1", PHPVersion: "8.3"}
	if err := m.store.CreateSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	d, err := m.Create(ctx, "shop", "Old-Password-1234", site.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.store.SetDBRemoteHosts(ctx, d.ID, []string{"203.0.113.7"}); err != nil {
		t.Fatal(err)
	}
	if err := m.CheckKeep(ctx, d.ID, "wrong"); !isCode(err, "confirm_mismatch") {
		t.Fatalf("wrong confirm: %v", err)
	}
	var lg testLog
	tid, err := m.DeleteKept(ctx, d.ID, " shop ", nil, &lg)
	if err != nil {
		t.Fatalf("%v\n%s", err, lg.String())
	}
	if _, err := m.store.DatabaseByID(ctx, d.ID); err == nil {
		t.Fatal("the record was kept")
	}
	if !strings.Contains(strings.Join(f.sql, "\n"), "DROP DATABASE IF EXISTS `shop`") {
		t.Fatal("not dropped")
	}
	entries, err := m.trash.List(7)
	if err != nil || len(entries) != 1 || entries[0].ID != tid || entries[0].Name != "shop" ||
		entries[0].SiteDomain != "shop.example.com" || entries[0].RemoteHosts != 1 || entries[0].DataSize != 5<<20 {
		t.Fatalf("listed %+v, %v", entries, err)
	}
	mf, data, release, err := m.trash.Get(tid)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if mf.Password != "Old-Password-1234" || mf.User != "shop" || len(mf.Grants) != 6 || // localhost and the remote twin (the fake answers both alike)
		!strings.HasPrefix(mf.Server, "MariaDB 10.11") {
		t.Fatalf("manifest %+v", mf)
	}
	if fi, err := os.Stat(data); err != nil || fi.Mode().Perm() != 0o600 && !isWindows() {
		t.Fatalf("export %v %v", fi, err)
	}
	// What the export holds, for the import to find.
	writeGz(t, data, "CREATE TABLE t (id int);\nINSERT INTO t VALUES (1);\n")

	lg.Reset()
	restored, err := m.RestoreDeleted(ctx, tid, &lg)
	if err != nil {
		t.Fatalf("%v\n%s", err, lg.String())
	}
	if restored.Name != "shop" || restored.Username != "shop" || restored.Password != "Old-Password-1234" || restored.SiteID != site.ID {
		t.Fatalf("restored %+v", restored)
	}
	all := strings.Join(f.sql, "\n")
	for _, want := range []string{
		"CREATE DATABASE `shop` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;",
		"CREATE USER 'shop'@'localhost' IDENTIFIED BY 'Old-Password-1234';\nGRANT ALL PRIVILEGES ON `shop`.* TO 'shop'@'localhost';",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q", want)
		}
	}
	if !strings.Contains(call.dump, "INSERT INTO t VALUES (1);") {
		t.Errorf("imported %q", call.dump)
	}
	log := lg.String()
	for _, want := range []string{"old password again", "belongs to shop.example.com again", "203.0.113.7", "GRANT SELECT ON `other`.* TO `shop`@`localhost`"} {
		if !strings.Contains(log, want) {
			t.Errorf("log lacks %q:\n%s", want, log)
		}
	}
	if strings.Contains(log, "USAGE") || strings.Contains(log, "ALL PRIVILEGES") {
		t.Errorf("log lists the user's own grants:\n%s", log)
	}
	if entries, _ := m.trash.List(7); len(entries) != 0 {
		t.Fatalf("the entry stayed: %+v", entries)
	}
}

func TestRestoreRefusedWhenNameTaken(t *testing.T) {
	ctx := context.Background()
	m, f, _ := newTrashTest(t)
	d, err := m.Create(ctx, "shop", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	tid, err := m.DeleteKept(ctx, d.ID, "shop", nil, &testLog{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(ctx, "shop", "", 0); err != nil {
		t.Fatal(err)
	}
	if err := m.CheckRestore(ctx, tid); !isCode(err, "db_trash_taken") {
		t.Fatalf("taken by the panel: %v", err)
	}
	// Taken on the server only (a database made by hand).
	m2, f2, _ := newTrashTest(t)
	m2.trash = m.trash
	delete(f2.answer, "information_schema.SCHEMATA WHERE")
	f2.answer["mysql.user WHERE User"] = "1\n"
	if err := m2.CheckRestore(ctx, tid); !isCode(err, "db_trash_taken") {
		t.Fatalf("taken on the server: %v", err)
	}
	if last := f2.sql[len(f2.sql)-1]; !strings.Contains(last, "User = 'shop'") {
		t.Fatalf("asked %q", last)
	}
	_ = f
}

func TestRestoreUndoesOnImportFailure(t *testing.T) {
	ctx := context.Background()
	m, f, _ := newTrashTest(t)
	d, err := m.Create(ctx, "shop", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	tid, err := m.DeleteKept(ctx, d.ID, "shop", nil, &testLog{})
	if err != nil {
		t.Fatal(err)
	}
	fakeImport(f, "ERROR 1064 (42000) at line 1: syntax error")
	if _, err := m.RestoreDeleted(ctx, tid, &testLog{}); err == nil {
		t.Fatal("no error")
	}
	if list, _ := m.store.ListDatabases(ctx); len(list) != 0 {
		t.Fatalf("records left: %+v", list)
	}
	if !strings.Contains(f.sql[len(f.sql)-1], "DROP DATABASE IF EXISTS `shop`") {
		t.Fatalf("not dropped again: %q", f.sql[len(f.sql)-1])
	}
	if entries, _ := m.trash.List(7); len(entries) != 1 {
		t.Fatal("the copy was not kept")
	}
}

func TestDeleteKeptRefusedWithoutSpace(t *testing.T) {
	ctx := context.Background()
	m, f, _ := newTrashTest(t)
	m.trash.FreeBytes = func(string) (uint64, error) { return 50 << 20, nil }
	d, err := m.Create(ctx, "shop", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	n := len(f.sql)
	if _, err := m.DeleteKept(ctx, d.ID, "shop", nil, &testLog{}); !isCode(err, "db_trash_space") {
		t.Fatalf("err = %v", err)
	}
	if _, err := m.store.DatabaseByID(ctx, d.ID); err != nil {
		t.Fatal("deleted all the same")
	}
	for _, q := range f.sql[n:] {
		if strings.Contains(q, "DROP") {
			t.Fatalf("dropped: %q", q)
		}
	}
	if entries, _ := os.ReadDir(m.trash.Dir); len(entries) != 0 {
		t.Fatalf("left %v", entries)
	}
}

func TestDeleteKeptKeepsDatabaseWhenExportFails(t *testing.T) {
	ctx := context.Background()
	m, f, _ := newTrashTest(t)
	d, err := m.Create(ctx, "shop", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	f.onPipe = func(ctx context.Context, stdin io.Reader, name string, args []string) error {
		return fmt.Errorf("mariadb-dump: Got error: 2013: Lost connection")
	}
	if _, err := m.DeleteKept(ctx, d.ID, "shop", nil, &testLog{}); err == nil || !strings.Contains(err.Error(), "not deleted") {
		t.Fatalf("err = %v", err)
	}
	if _, err := m.store.DatabaseByID(ctx, d.ID); err != nil {
		t.Fatal("deleted all the same")
	}
	if entries, _ := os.ReadDir(m.trash.Dir); len(entries) != 0 {
		t.Fatalf("an unfinished copy stayed: %v", entries)
	}
}

func TestExtraGrants(t *testing.T) {
	mf := &dbtrash.Manifest{Name: "wp_shop", User: "wp_shop", Grants: []string{
		"GRANT USAGE ON *.* TO 'wp_shop'@'localhost'",
		"GRANT ALL PRIVILEGES ON `wp\\_shop`.* TO 'wp_shop'@'localhost'",
		"GRANT ALL PRIVILEGES ON `wp\\_shop`.* TO 'wp_shop'@'203.0.113.7'",
		"GRANT SELECT, INSERT ON `other`.* TO 'wp_shop'@'localhost' WITH GRANT OPTION",
		"GRANT PROCESS ON *.* TO `wp_shop`@`localhost`",
	}}
	got := extraGrants(mf)
	want := []string{"GRANT SELECT, INSERT ON `other`.* TO 'wp_shop'@'localhost' WITH GRANT OPTION", "GRANT PROCESS ON *.* TO `wp_shop`@`localhost`"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got %q", got)
	}
}

func writeGz(t *testing.T, path, text string) {
	t.Helper()
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	zw.Write([]byte(text))
	zw.Close()
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func isWindows() bool { return os.PathSeparator == '\\' }

// Deleting a website with its databases: the website's record (and so the
// database's link to it) is gone when the database is exported, so the
// caller names the website.
func TestDeleteKeptOfADeletedWebsite(t *testing.T) {
	ctx := context.Background()
	m, _, _ := newTrashTest(t)
	site := &store.Site{Domain: "gone.example.com", SysUser: "web7", PHPVersion: "8.3"}
	if err := m.store.CreateSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	d, err := m.Create(ctx, "shop", "Old-Password-1234", site.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.store.DeleteSite(ctx, site.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DeleteKept(ctx, d.ID, "shop", site, &testLog{}); err != nil {
		t.Fatal(err)
	}
	list, _ := m.trash.List(7)
	if len(list) != 1 || list[0].SiteDomain != "gone.example.com" {
		t.Fatalf("listed %+v", list)
	}
}

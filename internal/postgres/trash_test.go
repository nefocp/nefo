package postgres

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/dbtrash"
	"github.com/nefocp/nefo/internal/store"
)

// bufLog collects a job's log.
type bufLog struct{ bytes.Buffer }

func (l *bufLog) Logf(format string, args ...any) { fmt.Fprintf(&l.Buffer, format+"\n", args...) }

// trashTest is newTestManager with the trash in a temporary folder, a
// cluster that answers the size and name queries, a pg_dump that writes
// "-- dump" and a psql (as the role) that records what it imports.
func trashTest(t *testing.T) (*Manager, *fakeRunner, *store.Store, *string) {
	t.Helper()
	m, f, st := newTestManager(t)
	m.trash = &dbtrash.Trash{Dir: filepath.Join(t.TempDir(), "db-deleted"), FreeBytes: func(string) (uint64, error) { return 1 << 40, nil }}
	taken := "0"
	f.sql = func(stdin string) (string, error) {
		switch {
		case strings.HasPrefix(stdin, "SELECT pg_database_size"):
			return "8388608\n", nil
		case strings.HasPrefix(stdin, "SELECT (SELECT count(*) FROM pg_database"):
			return taken + "\n", nil
		}
		return "", nil
	}
	imported := new(string)
	f.pipe = func(c call, stdout io.Writer) error {
		switch {
		case strings.HasSuffix(filepath.ToSlash(c.name), "/pg_dump"):
			io.WriteString(stdout, "-- dump of "+connParam(c.args, "dbname")+"\nCREATE TABLE t (a int);\n")
		case strings.HasSuffix(filepath.ToSlash(c.name), "/psql"):
			*imported = c.stdin
		}
		return nil
	}
	return m, f, st, imported
}

func TestPGDeleteKeptAndRestore(t *testing.T) {
	ctx := context.Background()
	m, f, st, imported := trashTest(t)
	site := &store.Site{Domain: "app.example.com", SysUser: "web2", PHPVersion: "8.3"}
	if err := st.CreateSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	d := &store.Database{Name: "app", Username: "app", Password: "Old-Password-1", Engine: store.EnginePostgres, SiteID: site.ID}
	if err := st.CreateDatabase(ctx, d); err != nil {
		t.Fatal(err)
	}
	var lg bufLog
	tid, err := m.DeleteKept(ctx, d.ID, "app", nil, &lg)
	if err != nil {
		t.Fatalf("%v\n%s", err, lg.String())
	}
	calls := f.all()
	if last := calls[len(calls)-1]; !strings.Contains(last.stdin, `DROP DATABASE IF EXISTS "app" WITH (FORCE);`) {
		t.Fatalf("not dropped: %q", last.stdin)
	}
	if _, err := st.PGDatabaseByID(ctx, d.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("record kept")
	}
	list, _ := m.trash.List(7)
	if len(list) != 1 || list[0].ID != tid || list[0].Engine != store.EnginePostgres || list[0].DataSize != 8<<20 || list[0].SiteDomain != "app.example.com" {
		t.Fatalf("listed %+v", list)
	}

	lg.Reset()
	got, err := m.RestoreDeleted(ctx, tid, &lg)
	if err != nil {
		t.Fatalf("%v\n%s", err, lg.String())
	}
	if got.Password != "Old-Password-1" || got.SiteID != site.ID || got.Engine != store.EnginePostgres {
		t.Fatalf("restored %+v", got)
	}
	if !strings.Contains(*imported, "-- dump of app") || !strings.Contains(*imported, "CREATE TABLE t (a int);") {
		t.Fatalf("imported %q", *imported)
	}
	var created bool
	for _, c := range f.all() {
		if strings.Contains(c.stdin, "Old-Password-1") || strings.Contains(c.String(), "Old-Password-1") {
			t.Fatalf("the password reached psql: %s", c)
		}
		if c.asPostgres() && strings.Contains(c.stdin, `CREATE ROLE "app"`) && strings.Contains(c.stdin, `CREATE DATABASE "app" OWNER "app"`) {
			created = true
		}
	}
	if !created {
		t.Fatal("no CREATE ROLE and DATABASE")
	}
	if !strings.Contains(lg.String(), "old password again") || !strings.Contains(lg.String(), "belongs to app.example.com again") {
		t.Fatalf("log:\n%s", lg.String())
	}
	if list, _ := m.trash.List(7); len(list) != 0 {
		t.Fatalf("the entry stayed: %+v", list)
	}
}

func TestPGRestoreChecks(t *testing.T) {
	ctx := context.Background()
	m, _, st, _ := trashTest(t)
	d := addPGDatabase(t, st, "app", "Old-Password-1")
	tid, err := m.DeleteKept(ctx, d.ID, "app", nil, &bufLog{})
	if err != nil {
		t.Fatal(err)
	}
	// The cluster has the name again (made by hand).
	m2, f2, _, _ := trashTest(t)
	m2.trash = m.trash
	inner := f2.sql
	f2.sql = func(stdin string) (string, error) {
		if strings.HasPrefix(stdin, "SELECT (SELECT count(*) FROM pg_database") {
			return "1\n", nil
		}
		return inner(stdin)
	}
	if err := m2.CheckRestore(ctx, tid); userCode(err) != "db_trash_taken" {
		t.Fatalf("taken: %v", err)
	}
	// Not enough room for the data.
	m.freeBytes = func(string) (uint64, error) { return 50 << 20, nil }
	if err := m.CheckRestore(ctx, tid); userCode(err) != "db_disk_space" {
		t.Fatalf("disk: %v", err)
	}
	// A MariaDB entry is not PostgreSQL's.
	mdir, mid, _ := m.trash.Create(store.EngineMySQL, "wp", time.Now())
	os.WriteFile(filepath.Join(mdir, dbtrash.DataFile), []byte("x"), 0o600)
	m.trash.Commit(mdir, &dbtrash.Manifest{Engine: store.EngineMySQL, Name: "wp", User: "wp"})
	if err := m.CheckRestore(ctx, mid); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("MariaDB entry: %v", err)
	}
}

func TestPGDeleteKeptRefusedWithoutSpace(t *testing.T) {
	ctx := context.Background()
	m, _, st, _ := trashTest(t)
	m.trash.FreeBytes = func(string) (uint64, error) { return 10 << 20, nil }
	d := addPGDatabase(t, st, "app", "Old-Password-1")
	if _, err := m.DeleteKept(ctx, d.ID, "app", nil, &bufLog{}); userCode(err) != "db_trash_space" {
		t.Fatalf("err = %v", err)
	}
	if _, err := st.PGDatabaseByID(ctx, d.ID); err != nil {
		t.Fatal("deleted all the same")
	}
}

func TestParseTablesAndVacuumSQL(t *testing.T) {
	h := func(s string) string { return hex.EncodeToString([]byte(s)) }
	out := h("public") + "\t" + h("posts") + "\t1048576\t1200\t300\t1764950400\n" +
		h("my schema") + "\t" + h("we\"ird\ttable") + "\t8192\t0\t0\t0\n"
	tables, err := parseTables(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) != 2 || tables[0].Name != "posts" || tables[0].Size != 1<<20 || tables[0].DeadRows != 300 || tables[0].LastVacuum == nil ||
		tables[1].Name != "we\"ird\ttable" || tables[1].LastVacuum != nil {
		t.Fatalf("%+v", tables)
	}
	stmts, err := vacuumSQL(tables, false)
	if err != nil || stmts[0] != `VACUUM (ANALYZE) "public"."posts";` || stmts[1] != `VACUUM (ANALYZE) "my schema"."we""ird`+"\t"+`table";` {
		t.Fatalf("%q %v", stmts, err)
	}
	if stmts, _ := vacuumSQL(tables[:1], true); stmts[0] != `VACUUM (FULL, ANALYZE) "public"."posts";` {
		t.Fatalf("%q", stmts)
	}
	if _, err := parseTables("zz\tyy\n"); err == nil {
		t.Fatal("bad answer accepted")
	}
}

func TestVacuumRunsAsTheRole(t *testing.T) {
	ctx := context.Background()
	m, f, st := newTestManager(t)
	d := addPGDatabase(t, st, "app", "Secret-Pass_123")
	h := func(s string) string { return hex.EncodeToString([]byte(s)) }
	f.pipe = func(c call, stdout io.Writer) error {
		if strings.Contains(c.stdin, "pg_total_relation_size") {
			if connParam(c.args, "user") != "app" {
				t.Errorf("tables listed as %q", connParam(c.args, "user"))
			}
			io.WriteString(stdout, h("public")+"\t"+h("posts")+"\t"+fmt.Sprint(200<<20)+"\t10\t5\t0\n")
		}
		return nil
	}
	var streamed []call
	f.stream = func(name string, args []string) error {
		streamed = append(streamed, call{name: name, args: args})
		return nil
	}
	if err := m.Vacuum(ctx, d.ID, false, &bufLog{}); err != nil {
		t.Fatal(err)
	}
	if len(streamed) != 1 {
		t.Fatalf("ran %v", streamed)
	}
	args := strings.Join(streamed[0].args, " ")
	if !strings.HasSuffix(filepath.ToSlash(streamed[0].name), "/psql") || connParam(streamed[0].args, "user") != "app" ||
		!strings.Contains(args, `-c VACUUM (ANALYZE) "public"."posts";`) || !strings.Contains(args, "--echo-queries") || strings.Contains(args, "Secret") {
		t.Fatalf("%s", streamed[0])
	}
	for _, c := range f.all() {
		if c.asPostgres() {
			t.Fatalf("ran as postgres: %s", c)
		}
	}
	// VACUUM FULL needs room for the largest table (200 MB) plus 100 MB.
	m.freeBytes = func(string) (uint64, error) { return 250 << 20, nil }
	if err := m.CheckVacuum(ctx, d.ID, true); userCode(err) != "db_disk_space" {
		t.Fatalf("full without room: %v", err)
	}
	if err := m.CheckVacuum(ctx, d.ID, false); err != nil {
		t.Fatalf("plain VACUUM needs no room: %v", err)
	}
	d.Password = ""
	if err := st.UpdateDatabase(ctx, d); err != nil {
		t.Fatal(err)
	}
	if err := m.CheckVacuum(ctx, d.ID, false); userCode(err) != "db_table_no_password" {
		t.Fatalf("no password: %v", err)
	}
}

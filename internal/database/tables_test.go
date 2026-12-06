package database

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
)

// tablesAnswer is the server's answer to tables' query (hexRow: grants_test.go).
func tablesAnswer() string {
	return hexRow("wp_posts", "InnoDB", "120", "1048576", "65536", "0", "utf8mb4_unicode_ci") +
		hexRow("wp_old", "MyISAM", "10", "4096", "2048", "512", "latin1_swedish_ci") +
		hexRow("-x", "Aria", "1", "16", "16", "0", "utf8mb4_general_ci")
}

func TestTables(t *testing.T) {
	m, f := newTest(t)
	ctx := context.Background()
	d, err := m.Create(ctx, "shop", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	f.answer["information_schema.TABLES WHERE TABLE_SCHEMA"] = tablesAnswer()
	tables, err := m.Tables(ctx, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) != 3 || tables[0].Name != "wp_posts" || tables[0].Rows != 120 || tables[0].DataSize != 1<<20 ||
		tables[0].Convertible || !tables[1].Convertible || !tables[2].Convertible || tables[1].Free != 512 {
		t.Fatalf("tables %+v", tables)
	}
}

func TestParseCheckOutput(t *testing.T) {
	out := `shop.wp_posts                                      OK
shop.wp_old
warning  : Table is marked as crashed
error    : Corrupt
shop.wp_users
note     : Table does not support optimize, doing recreate + analyze instead
status   : OK
shop.wp_meta                                       Table is already up to date
shop.my table
note     : The storage engine for the table doesn't support repair
`
	got := parseCheckOutput("shop", out)
	want := []TableResult{
		{Table: "wp_posts", Status: "ok"},
		{Table: "wp_old", Status: "error", Messages: []string{"Table is marked as crashed", "Corrupt"}},
		{Table: "wp_users", Status: "note", Messages: []string{"Table does not support optimize, doing recreate + analyze instead"}},
		{Table: "wp_meta", Status: "ok"},
		{Table: "my table", Status: "note", Messages: []string{"The storage engine for the table doesn't support repair"}},
	}
	if fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestPickTables(t *testing.T) {
	all := []TableInfo{{Name: "a", Engine: "InnoDB"}, {Name: "b", Engine: "MyISAM", Convertible: true}, {Name: "-c", Engine: "Aria", Convertible: true}}
	if got, err := pickTables(all, nil, nil); err != nil || len(got) != 3 {
		t.Fatalf("all: %v %v", got, err)
	}
	if got, err := pickTables(all, []string{"b", "a", "b"}, nil); err != nil || len(got) != 2 || got[0].Name != "b" {
		t.Fatalf("picked: %v %v", got, err)
	}
	for _, names := range [][]string{{"zz"}, {"-c"}, {"--all-databases"}} {
		if _, err := pickTables(all, names, nil); !isCode(err, "db_table_unknown") {
			t.Errorf("%q: err = %v", names, err)
		}
	}
	keep := func(t TableInfo) bool { return t.Convertible }
	if _, err := pickTables(all, []string{"a"}, keep); !isCode(err, "db_table_unknown") {
		t.Errorf("an InnoDB table to convert: err = %v", err)
	}
	if got, _ := pickTables(all, nil, keep); len(got) != 2 {
		t.Errorf("convertible: %v", got)
	}
}

func TestMaintainTablesRunsAsTheUser(t *testing.T) {
	m, f := newTest(t)
	ctx := context.Background()
	d, err := m.Create(ctx, "shop", "Shop-Password-123", 0)
	if err != nil {
		t.Fatal(err)
	}
	m.free = func(string) int64 { return 1 << 20 }
	f.answer["information_schema.TABLES WHERE TABLE_SCHEMA"] = tablesAnswer()
	f.answer["SELECT @@socket"] = "/run/mysqld/mysqld.sock\n"
	var conf string
	var args []string
	f.stream = func(w io.Writer, name string, a []string) error {
		args = a
		b, err := os.ReadFile(strings.TrimPrefix(a[0], "--defaults-file="))
		if err != nil {
			return err
		}
		conf = string(b)
		io.WriteString(w, "shop.wp_posts                                      OK\nshop.wp_old\nerror    : Corrupt\n")
		if !slices.Contains(a, "--all-in-1") { // every table
			io.WriteString(w, "shop.-x                                            OK\n")
		}
		return nil
	}
	var lg testLog
	res, err := m.MaintainTables(ctx, d.ID, OpCheck, []string{"wp_posts", "wp_old"}, &lg)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(args[1:], []string{"--check", "--all-in-1", "shop", "wp_posts", "wp_old"}) || !strings.HasPrefix(args[0], "--defaults-file=") {
		t.Fatalf("args %q", args)
	}
	// The password goes in the option file, never on the command line.
	if !strings.Contains(conf, "user=shop") || !strings.Contains(conf, "Shop-Password-123") || !strings.Contains(conf, "/run/mysqld/mysqld.sock") {
		t.Fatalf("option file:\n%s", conf)
	}
	for _, c := range f.cmds {
		if strings.Contains(c, "Shop-Password-123") {
			t.Fatalf("password in the arguments: %s", c)
		}
	}
	if _, err := os.Stat(strings.TrimPrefix(args[0], "--defaults-file=")); !os.IsNotExist(err) {
		t.Fatal("the option file was left behind")
	}
	if len(res) != 2 || res[1].Status != "error" || !strings.Contains(lg.String(), "1 OK") {
		t.Fatalf("results %+v\n%s", res, lg.String())
	}
	// Every table: none listed.
	if _, err := m.MaintainTables(ctx, d.ID, OpAnalyze, nil, &lg); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(args[1:], []string{"--analyze", "shop"}) {
		t.Fatalf("args %q", args)
	}
	if _, err := m.MaintainTables(ctx, d.ID, "drop", nil, &lg); !isCode(err, "invalid_request") {
		t.Fatalf("unknown op: %v", err)
	}
	// A table the program skipped (it printed why, not "shop.wp_old"):
	// the job fails and names it.
	f.stream = func(w io.Writer, name string, a []string) error {
		io.WriteString(w, "shop.wp_posts                                      OK\n"+
			"Failed to SHOW CREATE TABLE `wp_old`\nError: Table './shop/wp_old' is marked as crashed\n")
		return nil
	}
	if _, err := m.MaintainTables(ctx, d.ID, OpRepair, []string{"wp_posts", "wp_old"}, &lg); err == nil || !strings.Contains(err.Error(), "no result for wp_old") {
		t.Fatalf("skipped table: %v", err)
	}
}

func TestMaintainTablesChecks(t *testing.T) {
	m, f := newTest(t)
	ctx := context.Background()
	d, err := m.Create(ctx, "shop", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	f.answer["information_schema.TABLES WHERE TABLE_SCHEMA"] = tablesAnswer()
	// OPTIMIZE needs room for the largest table (1 MB) plus 100 MB.
	m.free = func(string) int64 { return 100 }
	if err := m.CheckTables(ctx, d.ID, OpOptimize, nil); !isCode(err, "db_disk_space") {
		t.Fatalf("optimize without room: %v", err)
	}
	if err := m.CheckTables(ctx, d.ID, OpCheck, nil); err != nil {
		t.Fatalf("check needs no room: %v", err)
	}
	m.free = func(string) int64 { return 102 }
	if err := m.CheckTables(ctx, d.ID, OpOptimize, nil); err != nil {
		t.Fatalf("optimize with room: %v", err)
	}
	// A database whose password Nefo does not know (moved from another server).
	d.Password = ""
	if err := m.store.UpdateDatabase(ctx, d); err != nil {
		t.Fatal(err)
	}
	if err := m.CheckTables(ctx, d.ID, OpCheck, nil); !isCode(err, "db_table_no_password") {
		t.Fatalf("no password: %v", err)
	}
}

func TestConvertTables(t *testing.T) {
	m, f := newTest(t)
	ctx := context.Background()
	d, err := m.Create(ctx, "shop", "Shop-Password-123", 0)
	if err != nil {
		t.Fatal(err)
	}
	m.free = func(string) int64 { return 1 << 20 }
	f.answer["information_schema.TABLES WHERE TABLE_SCHEMA"] = tablesAnswer()
	f.answer["SELECT @@socket"] = "/run/mysqld/mysqld.sock\n"
	f.failOn = "ALTER TABLE `-x`"
	var lg testLog
	n, err := m.ConvertTables(ctx, d.ID, nil, &lg)
	if n != 1 || err == nil || !strings.Contains(err.Error(), "-x") {
		t.Fatalf("converted %d, %v", n, err)
	}
	var alters []string
	for _, q := range f.sql {
		if strings.HasPrefix(q, "ALTER TABLE") {
			alters = append(alters, q)
		}
	}
	if !slices.Equal(alters, []string{"ALTER TABLE `wp_old` ENGINE=InnoDB ROW_FORMAT=DEFAULT;", "ALTER TABLE `-x` ENGINE=InnoDB ROW_FORMAT=DEFAULT;"}) {
		t.Fatalf("ran %q", alters)
	}
	if _, err := m.ConvertTables(ctx, d.ID, []string{"wp_posts"}, &lg); !isCode(err, "db_table_unknown") {
		t.Fatalf("an InnoDB table: %v", err)
	}
}

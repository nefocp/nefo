package database

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nefocp/nefo/internal/store"
)

func TestSplitDefiner(t *testing.T) {
	for _, c := range []struct{ in, user, host string }{
		{"root@localhost", "root", "localhost"},
		{"shop@%", "shop", "%"},
		{"a@b@localhost", "a@b", "localhost"}, // a user name may hold an @
		{"shop@::1", "shop", "::1"},
		{"admin_role", "admin_role", ""}, // a MariaDB role
		{"shop@", "shop", ""},
	} {
		if u, h := splitDefiner(c.in); u != c.user || h != c.host {
			t.Errorf("%q: %q %q", c.in, u, h)
		}
	}
}

func TestOwnAccounts(t *testing.T) {
	m, _ := newTest(t)
	m.detect = func() Engine { return MariaDB }
	own := m.ownAccounts(&store.Database{Name: "shop", Username: "shop_user"})
	for definer, want := range map[string]bool{
		"shop_user@localhost":          true,
		"shop_user@%":                  true, // its remote twins
		"shop_user@203.0.113.5":        true,
		"nefo-import-shop@localhost":   true,
		"nefo-import-shop@%":           false, // not the panel's
		"nefo-import-shop@LOCALHOST":   true,
		"nefo-import-other@localhost":  false, // another database's
		"root@localhost":               false,
		"mariadb.sys@localhost":        false,
		"shop_user":                    false, // a role of that name
		"shop_user2@localhost":         false,
		"@localhost":                   false,
		"shop_user@localhost@evil.com": false,
	} {
		if got := own.owns(definer); got != want {
			t.Errorf("%s: owns = %v", definer, got)
		}
	}
	// MySQL's import account of a long name is shortened (importUser).
	m.detect = func() Engine { return MySQL }
	long := "a_rather_long_database_name"
	own = m.ownAccounts(&store.Database{Name: long, Username: "u"})
	if !own.owns(m.importUser(long)+"@localhost") || !own.owns(importUserPrefix+long+"@localhost") {
		t.Errorf("import accounts of %s: %v", long, own.imports)
	}
}

func TestWithDefiner(t *testing.T) {
	acct := localAccount("nefo-import-shop")
	for _, c := range []struct {
		in, want string
		replace  bool
	}{
		{"CREATE DEFINER=`root`@`localhost` PROCEDURE `grab`()\nBEGIN SELECT 'DEFINER=`root`@`localhost`'; END",
			"CREATE OR REPLACE DEFINER=`nefo-import-shop`@`localhost` PROCEDURE `grab`()\nBEGIN SELECT 'DEFINER=`root`@`localhost`'; END", true},
		{"CREATE ALGORITHM=UNDEFINED DEFINER=`root`@`localhost` SQL SECURITY DEFINER VIEW `v` AS select 1 AS `1`",
			"CREATE OR REPLACE ALGORITHM=UNDEFINED DEFINER=`nefo-import-shop`@`localhost` SQL SECURITY DEFINER VIEW `v` AS select 1 AS `1`", true},
		{"CREATE DEFINER=`root`@`localhost` TRIGGER `t1` BEFORE INSERT ON `orders` FOR EACH ROW SET NEW.n = 1",
			"CREATE DEFINER=`nefo-import-shop`@`localhost` TRIGGER `t1` BEFORE INSERT ON `orders` FOR EACH ROW SET NEW.n = 1", false},
		{"CREATE DEFINER=`root`@`localhost` EVENT `e` ON SCHEDULE EVERY 1 MINUTE STARTS '2026-12-05 10:00:00' ON COMPLETION NOT PRESERVE ENABLE DO DELETE FROM t",
			"CREATE DEFINER=`nefo-import-shop`@`localhost` EVENT `e` ON SCHEDULE EVERY 1 MINUTE STARTS '2026-12-05 10:00:00' ON COMPLETION NOT PRESERVE ENABLE DO DELETE FROM t", false},
		{"CREATE DEFINER=`we``ird@x`@`%` FUNCTION `f`() RETURNS int(11)\nRETURN 1",
			"CREATE DEFINER=`nefo-import-shop`@`localhost` FUNCTION `f`() RETURNS int(11)\nRETURN 1", false},
		{"create definer = root@localhost procedure p() select 1", "CREATE DEFINER=`nefo-import-shop`@`localhost` procedure p() select 1", false},
		{"CREATE DEFINER='root'@'localhost' PROCEDURE p() SELECT 1", "CREATE DEFINER=`nefo-import-shop`@`localhost` PROCEDURE p() SELECT 1", false},
		{`CREATE DEFINER="root"@"localhost" PROCEDURE p() SELECT 1`, "CREATE DEFINER=`nefo-import-shop`@`localhost` PROCEDURE p() SELECT 1", false},
		{"CREATE DEFINER=CURRENT_USER PROCEDURE p() SELECT 1", "CREATE DEFINER=`nefo-import-shop`@`localhost` PROCEDURE p() SELECT 1", false},
		{"CREATE DEFINER=CURRENT_USER() PROCEDURE p() SELECT 1", "CREATE DEFINER=`nefo-import-shop`@`localhost` PROCEDURE p() SELECT 1", false},
		{"CREATE DEFINER=`admin_role` PROCEDURE p() SELECT 1", "CREATE DEFINER=`nefo-import-shop`@`localhost` PROCEDURE p() SELECT 1", false},
		{"CREATE OR REPLACE DEFINER=`root`@`localhost` PROCEDURE p() SELECT 1", "CREATE OR REPLACE DEFINER=`nefo-import-shop`@`localhost` PROCEDURE p() SELECT 1", true},
	} {
		got, err := withDefiner(c.in, acct, c.replace)
		if err != nil || got != c.want {
			t.Errorf("%q:\n got %q, %v\nwant %q", c.in, got, err, c.want)
		}
	}
	for _, bad := range []string{
		"CREATE PROCEDURE p() SELECT 1", // no DEFINER clause
		"CREATE TABLE t (DEFINER int)",
		"SELECT 'CREATE DEFINER=`root`@`localhost` PROCEDURE p'",
		"CREATE DEFINER=`root`@`localhost` PACKAGE p",
	} {
		if got, err := withDefiner(bad, acct, true); err == nil {
			t.Errorf("%q: rewritten to %q", bad, got)
		}
	}
	if d := definerOf("CREATE DEFINER=`root`@`localhost` PROCEDURE p() SELECT 1"); d != "`root`@`localhost`" {
		t.Errorf("definerOf: %q", d)
	}
}

func TestUnescapeBatch(t *testing.T) {
	for in, want := range map[string]string{
		`plain`:                   "plain",
		`a\nb\tc\\d\0e`:           "a\nb\tc\\d\x00e",
		`SELECT 'x\\n'`:           `SELECT 'x\n'`,
		`end\`:                    `end\`,
		`BEGIN\n  RETURN 1;\nEND`: "BEGIN\n  RETURN 1;\nEND",
	} {
		if got := unescapeBatch(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestFirstLine(t *testing.T) {
	fail := errors.New("exit status 1")
	for out, want := range map[string]string{
		// MariaDB 10.11.14's client prints the statement first.
		"--------------\nALTER DEFINER=x EVENT e\n--------------\n\nERROR 1227 (42000) at line 4: Access denied\n": "ERROR 1227 (42000) at line 4: Access denied",
		"ERROR 1142 (42000) at line 1: SELECT command denied\n":                                                    "ERROR 1142 (42000) at line 1: SELECT command denied",
		"\n  something else\n": "something else",
		"--------------\n\n":   "exit status 1",
		"":                     "exit status 1",
	} {
		if got := firstLine(out, fail); got != want {
			t.Errorf("%q: %q", out, got)
		}
	}
}

// definerTest is a panel with the databases shop (user shop) and blog
// (user blog_u); the server answers the list query with rows.
func definerTest(t *testing.T, e Engine, rows string) (*Manager, *fakeRunner) {
	t.Helper()
	m, f := newTest(t)
	m.detect = func() Engine { return e }
	ctx := context.Background()
	for _, d := range []*store.Database{{Name: "shop", Username: "shop", Password: "Secret-password1"},
		{Name: "blog", Username: "blog_u", Password: "Secret-password1"}} {
		if err := m.store.CreateDatabase(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	f.answer["information_schema.ROUTINES WHERE SECURITY_TYPE"] = rows
	return m, f
}

const binlogOff = "binlog:0:0"

func TestForeignDefiners(t *testing.T) {
	rows := hexRow("shop", "procedure", "grab", "root@localhost", "", "NO", "CONTAINS SQL") +
		hexRow("shop", "procedure", "own", "shop@localhost", "", "NO", "CONTAINS SQL") +
		hexRow("shop", "procedure", "imported", "nefo-import-shop@localhost", "", "NO", "CONTAINS SQL") +
		hexRow("shop", "function", "f_mod", "root@localhost", "", "NO", "MODIFIES SQL DATA") +
		hexRow("shop", "function", "f_det", "root@localhost", "", "YES", "MODIFIES SQL DATA") +
		hexRow("shop", "trigger", "t_alone", "root@localhost", "orders", "BEFORE", "INSERT") +
		hexRow("shop", "trigger", "t_first", "root@localhost", "items", "AFTER", "UPDATE") +
		hexRow("shop", "trigger", "t_second", "shop@localhost", "items", "AFTER", "UPDATE") +
		hexRow("shop", "event", "cleanup", "nefo-import-blog@localhost", "", "ENABLED", "") +
		hexRow("blog", "view", "v_users", "shop@localhost", "", "", "") + // another database's user
		hexRow("blog", "view", "v_own", "blog_u@%", "", "", "") +
		hexRow("blog", "package body", "pk", "root@localhost", "", "", "") +
		hexRow(binlogOff, "", "", "", "", "", "")
	m, f := definerTest(t, MariaDB, rows)
	got, err := m.ForeignDefiners(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, o := range got {
		lines = append(lines, o.DB+" "+o.Kind+" "+o.Name+" "+o.Definer+" "+o.Table+" ["+o.Manual+"]")
	}
	want := []string{
		"blog package body pk root@localhost  [kind]",
		"blog view v_users shop@localhost  []",
		"shop event cleanup nefo-import-blog@localhost  []",
		"shop function f_det root@localhost  []",
		"shop function f_mod root@localhost  []", // the binary log is off
		"shop procedure grab root@localhost  []",
		"shop trigger t_alone root@localhost orders []",
		"shop trigger t_first root@localhost items [trigger_order]",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	q := f.sql[len(f.sql)-1]
	for _, w := range []string{"ROUTINE_SCHEMA IN ('blog','shop')", "SECURITY_TYPE = 'DEFINER' AND TABLE_SCHEMA IN", "information_schema.TRIGGERS", "information_schema.EVENTS", "@@log_bin_trust_function_creators"} {
		if !strings.Contains(q, w) {
			t.Errorf("query without %q:\n%s", w, q)
		}
	}

	// With the binary log on, the function that modifies data and says
	// nothing is left to the administrator.
	f.answer["information_schema.ROUTINES WHERE SECURITY_TYPE"] = strings.Replace(rows, hexRow(binlogOff, "", "", "", "", "", ""), hexRow("binlog:1:0", "", "", "", "", "", ""), 1)
	got, _ = m.ForeignDefiners(context.Background())
	for _, o := range got {
		if (o.Name == "f_mod") != (o.Manual == "function_binlog") {
			t.Errorf("%s: manual %q", o.Name, o.Manual)
		}
	}
}

func TestForeignDefinersNoDatabases(t *testing.T) {
	m, f := newTest(t)
	m.detect = func() Engine { return MariaDB }
	got, err := m.ForeignDefiners(context.Background())
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("%v %v", got, err)
	}
	for _, s := range f.sql {
		if strings.Contains(s, "information_schema.ROUTINES") {
			t.Errorf("asked the server: %s", s)
		}
	}
}

func showCreateRow(fields ...string) string {
	for i, s := range fields {
		fields[i] = strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\t", `\t`).Replace(s)
	}
	return strings.Join(fields, "\t") + "\n"
}

type logLines []string

func (l *logLines) Write(p []byte) (int, error)     { *l = append(*l, string(p)); return len(p), nil }
func (l *logLines) Logf(format string, args ...any) { *l = append(*l, fmt.Sprintf(format, args...)) }

const grabBody = "CREATE DEFINER=`root`@`localhost` PROCEDURE `grab`()\nBEGIN\n  SELECT * FROM other.secrets; -- 'quoted'\nEND"

func TestFixDefinersMariaDB(t *testing.T) {
	rows := hexRow("shop", "procedure", "grab", "root@localhost", "", "NO", "CONTAINS SQL") +
		hexRow("shop", "event", "cleanup", "root@localhost", "", "DISABLED", "") +
		hexRow("shop", "trigger", "t_first", "root@localhost", "items", "AFTER", "UPDATE") +
		hexRow("shop", "trigger", "t_second", "root@localhost", "items", "AFTER", "UPDATE") +
		hexRow(binlogOff, "", "", "", "", "", "")
	m, f := definerTest(t, MariaDB, rows)
	f.answer["SHOW CREATE PROCEDURE `shop`.`grab`"] = showCreateRow("grab", "STRICT_TRANS_TABLES,NO_ENGINE_SUBSTITUTION", grabBody, "utf8mb4", "utf8mb4_unicode_ci", "utf8mb4_general_ci")
	f.answer["SHOW CREATE EVENT `shop`.`cleanup`"] = showCreateRow("cleanup", "", "SYSTEM",
		"CREATE DEFINER=`root`@`localhost` EVENT `cleanup` ON SCHEDULE EVERY 1 HOUR STARTS '2026-01-01 00:00:00' ON COMPLETION NOT PRESERVE DISABLE DO DELETE FROM log",
		"utf8mb4", "utf8mb4_general_ci", "utf8mb4_general_ci")
	var lg logLines
	fixed, left, err := m.FixDefiners(context.Background(), &lg)
	if err != nil || fixed != 2 || left != 2 {
		t.Fatalf("fixed %d, left %d, %v\n%s", fixed, left, err, strings.Join(lg, "\n"))
	}
	all := strings.Join(f.sql, "\n----\n")
	for _, w := range []string{
		// The import account, with privileges on its database only.
		"CREATE USER IF NOT EXISTS 'nefo-import-shop'@'localhost'",
		"GRANT ALL PRIVILEGES ON `shop`.* TO 'nefo-import-shop'@'localhost';",
		// The procedure, with its settings and body as they were.
		"SET NAMES utf8mb4;\nSET SESSION collation_connection = 'utf8mb4_unicode_ci';\nSET SESSION sql_mode = 'STRICT_TRANS_TABLES,NO_ENGINE_SUBSTITUTION';\nUSE `shop`;\nDELIMITER $$nefo",
		"CREATE OR REPLACE DEFINER=`nefo-import-shop`@`localhost` PROCEDURE `grab`()\nBEGIN\n  SELECT * FROM other.secrets; -- 'quoted'\nEND$$nefo",
		// The event: only its definer.
		"SET SESSION time_zone = 'SYSTEM';",
		"ALTER DEFINER=`nefo-import-shop`@`localhost` EVENT `cleanup` DISABLE$$nefo",
	} {
		if !strings.Contains(all, w) {
			t.Errorf("missing %q in:\n%s", w, all)
		}
	}
	for _, s := range f.sql {
		if strings.Contains(s, "t_first") || strings.Contains(s, "t_second") || strings.Contains(s, "DROP PROCEDURE") {
			t.Errorf("ran %s", s)
		}
		checkDelimiter(t, s)
	}
	// The originals, for the administrator, readable by root only.
	files, _ := filepath.Glob(filepath.Join(m.dumpsPath(), "definers-*.sql"))
	if len(files) != 1 {
		t.Fatalf("saved files: %v", files)
	}
	b, _ := os.ReadFile(files[0])
	if !strings.Contains(string(b), grabBody+"$$nefo") || !strings.Contains(string(b), "DELIMITER ;") {
		t.Errorf("saved:\n%s", b)
	}
	if fi, _ := os.Stat(files[0]); fi != nil && fi.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("saved file mode %v", fi.Mode())
	}
}

// checkDelimiter fails when a script's DELIMITER is longer than the
// clients keep (15 characters): they would cut it and send the rest of it
// as a statement of its own (seen on MariaDB 10.11: "syntax error near
// 'h$$'"), after running the change.
func checkDelimiter(t *testing.T, script string) {
	t.Helper()
	for _, l := range strings.Split(script, "\n") {
		if d, ok := strings.CutPrefix(l, "DELIMITER "); ok && d != ";" {
			if len(d) > 15 {
				t.Errorf("DELIMITER %s: %d characters", d, len(d))
			}
			if body := strings.TrimSuffix(script, "\n"); !strings.HasSuffix(body, d) {
				t.Errorf("the script does not end with its delimiter %s", d)
			}
		}
	}
}

// Only objects the panel leaves to the administrator: nothing runs, no
// import account, no saved file.
func TestFixDefinersOnlyManual(t *testing.T) {
	rows := hexRow("shop", "trigger", "t_first", "root@localhost", "items", "AFTER", "UPDATE") +
		hexRow("shop", "trigger", "t_second", "root@localhost", "items", "AFTER", "UPDATE") +
		hexRow(binlogOff, "", "", "", "", "", "")
	m, f := definerTest(t, MariaDB, rows)
	var lg logLines
	fixed, left, err := m.FixDefiners(context.Background(), &lg)
	if err != nil || fixed != 0 || left != 2 {
		t.Fatalf("fixed %d, left %d, %v\n%s", fixed, left, err, strings.Join(lg, "\n"))
	}
	for _, s := range f.sql {
		if strings.Contains(s, "nefo-import") || strings.Contains(s, "SHOW CREATE") {
			t.Errorf("ran %s", s)
		}
	}
	if files, _ := filepath.Glob(filepath.Join(m.dumpsPath(), "definers-*.sql")); len(files) != 0 {
		t.Errorf("saved files: %v", files)
	}
	if !strings.Contains(strings.Join(lg, "\n"), "t_first (root@localhost): left as it is") {
		t.Errorf("log:\n%s", strings.Join(lg, "\n"))
	}
}

// MySQL has no CREATE OR REPLACE for routines and triggers: DROP, then
// CREATE; when the server refuses the new one, the original comes back.
func TestFixDefinersMySQL(t *testing.T) {
	rows := hexRow("shop", "procedure", "grab", "root@localhost", "", "NO", "CONTAINS SQL") +
		hexRow("shop", "trigger", "t_alone", "root@localhost", "orders", "BEFORE", "INSERT") +
		hexRow("shop", "view", "v", "root@localhost", "", "", "") +
		hexRow(binlogOff, "", "", "", "", "", "")
	m, f := definerTest(t, MySQL, rows)
	f.answer["SHOW CREATE PROCEDURE `shop`.`grab`"] = showCreateRow("grab", "", grabBody, "utf8mb4", "utf8mb4_0900_ai_ci", "utf8mb4_0900_ai_ci")
	f.answer["SHOW CREATE TRIGGER `shop`.`t_alone`"] = showCreateRow("t_alone", "ONLY_FULL_GROUP_BY",
		"CREATE DEFINER=`root`@`localhost` TRIGGER `t_alone` BEFORE INSERT ON `orders` FOR EACH ROW SET NEW.n = 1",
		"utf8mb4", "utf8mb4_0900_ai_ci", "utf8mb4_0900_ai_ci", "2026-01-01 00:00:00.00")
	f.answer["SHOW CREATE VIEW `shop`.`v`"] = showCreateRow("v",
		"CREATE ALGORITHM=UNDEFINED DEFINER=`root`@`localhost` SQL SECURITY DEFINER VIEW `v` AS select 1 AS `1`", "utf8mb4", "utf8mb4_0900_ai_ci")
	var lg logLines
	fixed, left, err := m.FixDefiners(context.Background(), &lg)
	if err != nil || fixed != 3 || left != 0 {
		t.Fatalf("fixed %d, left %d, %v\n%s", fixed, left, err, strings.Join(lg, "\n"))
	}
	all := strings.Join(f.sql, "\n----\n")
	for _, w := range []string{
		"DROP PROCEDURE `grab`$$nefo",
		"CREATE DEFINER=`nefo-import-shop`@`localhost` PROCEDURE `grab`()",
		"LOCK TABLES `orders` WRITE$$nefo",
		"DROP TRIGGER `t_alone`$$nefo",
		"CREATE DEFINER=`nefo-import-shop`@`localhost` TRIGGER `t_alone` BEFORE INSERT ON `orders`",
		"UNLOCK TABLES$$nefo",
		"CREATE OR REPLACE ALGORITHM=UNDEFINED DEFINER=`nefo-import-shop`@`localhost` SQL SECURITY DEFINER VIEW `v`",
	} {
		if !strings.Contains(all, w) {
			t.Errorf("missing %q in:\n%s", w, all)
		}
	}
	for _, s := range f.sql {
		checkDelimiter(t, s)
	}

	// The server refuses the new procedure after the DROP: the original
	// is created again, and the job says which one failed.
	f.sql = nil
	f.failOn = "CREATE DEFINER=`nefo-import-shop`@`localhost` PROCEDURE"
	delete(f.answer, "SHOW CREATE TRIGGER `shop`.`t_alone`")
	delete(f.answer, "SHOW CREATE VIEW `shop`.`v`")
	f.answer["information_schema.ROUTINES WHERE SECURITY_TYPE"] = hexRow("shop", "procedure", "grab", "root@localhost", "", "NO", "CONTAINS SQL") + hexRow(binlogOff, "", "", "", "", "", "")
	gone := 0
	// After the failed script, SHOW CREATE finds nothing (the DROP ran).
	orig := f.answer["SHOW CREATE PROCEDURE `shop`.`grab`"]
	calls := 0
	m.run = &countingRunner{fakeRunner: f, onInput: func(s string) (string, bool) {
		if strings.Contains(s, "SHOW CREATE PROCEDURE") {
			calls++
			if calls == 3 { // saved file, fix, after the failure
				gone++
				return "ERROR 1305 (42000): PROCEDURE grab does not exist", true
			}
			return orig, false
		}
		return "", false
	}}
	lg = nil
	fixed, left, err = m.FixDefiners(context.Background(), &lg)
	if err == nil || fixed != 0 || left != 1 || gone != 1 {
		t.Fatalf("fixed %d, left %d, gone %d, %v", fixed, left, gone, err)
	}
	// After the refused script, the next one in the database is the
	// original as it was.
	restored := false
	for i, s := range f.sql {
		if !strings.Contains(s, "DROP PROCEDURE `grab`") {
			continue
		}
		for _, next := range f.sql[i+1:] {
			if strings.Contains(next, "USE `shop`;") {
				restored = strings.Contains(next, grabBody+"$$nefo") && !strings.Contains(next, "DROP PROCEDURE")
				break
			}
		}
	}
	if !restored {
		t.Errorf("original not created again, scripts:\n%s", strings.Join(f.sql, "\n----\n"))
	}
}

// countingRunner lets a test answer some inputs itself.
type countingRunner struct {
	*fakeRunner
	onInput func(stdin string) (string, bool) // true: fail with that output
}

func (c *countingRunner) Input(ctx context.Context, stdin []byte, name string, args ...string) (string, error) {
	if out, fail := c.onInput(string(stdin)); fail {
		c.sql = append(c.sql, string(stdin))
		return out, os.ErrNotExist
	}
	return c.fakeRunner.Input(ctx, stdin, name, args...)
}

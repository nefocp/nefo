package database

import (
	"context"
	"encoding/hex"
	"slices"
	"strings"
	"testing"

	"github.com/nefocp/nefo/internal/store"
)

// In GRANT … ON `db`.*, _ matches any character: every grant the panel
// makes on a database escapes it, so site_a's user can't use sitexa.
func TestGrantsEscapeDatabaseName(t *testing.T) {
	ctx := context.Background()
	m, f := newTest(t)
	if _, err := m.Create(ctx, "site_a", "", 0); err != nil {
		t.Fatal(err)
	}
	if last := f.sql[len(f.sql)-1]; !strings.Contains(last, "GRANT ALL PRIVILEGES ON `site\\_a`.* TO 'site_a'@'localhost';") {
		t.Errorf("create:\n%s", last)
	}

	// Reset runs before every restore of a database backup.
	if err := m.Reset(ctx, "site_a"); err != nil {
		t.Fatal(err)
	}
	if last := f.sql[len(f.sql)-1]; !strings.Contains(last, "GRANT ALL PRIVILEGES ON `site\\_a`.* TO 'site_a'@'localhost';") ||
		strings.Contains(last, "ON `site_a`.*") {
		t.Errorf("reset:\n%s", last)
	}

	// The remote twins.
	q, err := remoteUserSQL("site_a", "site_a", "Secret-password1", []string{"203.0.113.5"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(q, "GRANT ALL PRIVILEGES ON `site\\_a`.* TO 'site_a'@'203.0.113.5';") || strings.Contains(q, "ON `site_a`.*") {
		t.Errorf("remote twin:\n%s", q)
	}
	if err := m.store.SetDBRemoteHosts(ctx, 1, []string{"203.0.113.5"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetPassword(ctx, 1, ""); err != nil {
		t.Fatal(err)
	}
	if last := f.sql[len(f.sql)-1]; !strings.Contains(last, "GRANT ALL PRIVILEGES ON `site\\_a`.* TO 'site_a'@'203.0.113.5';") {
		t.Errorf("new password:\n%s", last)
	}
}

func hexRow(fields ...string) string {
	for i, s := range fields {
		fields[i] = strings.ToUpper(hex.EncodeToString([]byte(s)))
	}
	return strings.Join(fields, "\t") + "\n"
}

// A server updated from a version that granted on the name as written: the
// grants of the panel's users and their remote twins move to the escaped
// name, once; an import account that kept a global privilege loses it.
func TestRepairGrants(t *testing.T) {
	ctx := context.Background()
	m, f := newTest(t)
	for _, d := range []*store.Database{
		{Name: "site_a", Username: "site_a", Password: "Secret-password1"},
		{Name: "shop", Username: "shop", Password: "Secret-password1"},         // nothing to escape
		{Name: "bob_wp", Username: "bob_wpuser", Password: "Secret-password1"}, // imported (CreateWithUser)
	} {
		if err := m.store.CreateDatabase(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	f.answer["FROM mysql.db"] = hexRow("site_a", "localhost", "site_a") +
		hexRow("site_a", "203.0.113.5", "site_a") +
		hexRow("bob_wpuser", "localhost", "bob_wp") +
		hexRow("bob_wpuser", "localhost", `bob\_wp`) + // already escaped
		hexRow("someone", "localhost", "site_a") // not the panel's
	f.answer["information_schema.USER_PRIVILEGES"] = hexRow("'nefo-import-site_a'@'localhost'", "SET USER") +
		hexRow("'nefo-import-a_rather_long_databa-1a2b3c4d'@'localhost'", "SET_ANY_DEFINER") +
		hexRow("'nefo-import-x'@'%'", "SUPER") + // not an import account
		hexRow("'nefo-import-y'@'localhost'", "SUPER; DROP USER x") // not a privilege
	if err := m.RepairGrants(ctx); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"SELECT HEX(User), HEX(Host), HEX(Db) FROM mysql.db WHERE User IN ('bob_wpuser','site_a') AND Db IN ('bob_wp','site_a');",
		"GRANT ALL PRIVILEGES ON `site\\_a`.* TO 'site_a'@'localhost';\nREVOKE ALL PRIVILEGES ON `site_a`.* FROM 'site_a'@'localhost';",
		"GRANT ALL PRIVILEGES ON `site\\_a`.* TO 'site_a'@'203.0.113.5';\nREVOKE ALL PRIVILEGES ON `site_a`.* FROM 'site_a'@'203.0.113.5';",
		"GRANT ALL PRIVILEGES ON `bob\\_wp`.* TO 'bob_wpuser'@'localhost';\nREVOKE ALL PRIVILEGES ON `bob_wp`.* FROM 'bob_wpuser'@'localhost';",
		"SELECT HEX(GRANTEE), HEX(PRIVILEGE_TYPE) FROM information_schema.USER_PRIVILEGES WHERE GRANTEE LIKE '''nefo-import-%' AND PRIVILEGE_TYPE <> 'USAGE';",
		"REVOKE SET USER ON *.* FROM 'nefo-import-site_a'@'localhost';",
		"REVOKE SET_ANY_DEFINER ON *.* FROM 'nefo-import-a_rather_long_databa-1a2b3c4d'@'localhost';",
	}
	if !slices.Equal(f.sql, want) {
		t.Fatalf("SQL run:\n%s\nwant:\n%s", strings.Join(f.sql, "\n"), strings.Join(want, "\n"))
	}

	// Once is enough.
	f.sql = nil
	if err := m.RepairGrants(ctx); err != nil || len(f.sql) != 0 {
		t.Fatalf("again: %v %q", err, f.sql)
	}
}

func TestRepairGrantsWaitsForServer(t *testing.T) {
	ctx := context.Background()
	m, f := newTest(t)
	if err := m.store.CreateDatabase(ctx, &store.Database{Name: "site_a", Username: "site_a", Password: "Secret-password1"}); err != nil {
		t.Fatal(err)
	}
	running := false
	f.output = func(name string, args []string) (string, bool) {
		if name == "systemctl" && !running {
			return "inactive\n", true
		}
		return "", false
	}
	if err := m.RepairGrants(ctx); err != nil || len(f.sql) != 0 {
		t.Fatalf("while stopped: %v %q", err, f.sql)
	}
	// A failure is tried again later, too.
	running = true
	f.failOn = "FROM mysql.db"
	if err := m.RepairGrants(ctx); err == nil {
		t.Fatal("no error")
	}
	f.failOn = ""
	if err := m.RepairGrants(ctx); err != nil || len(f.sql) != 3 {
		t.Fatalf("then: %v %q", err, f.sql)
	}

	// Without a database server there is nothing to repair, also once one
	// is installed: its grants are new.
	m, f = newTest(t)
	if err := m.store.CreateDatabase(ctx, &store.Database{Name: "site_a", Username: "site_a", Password: "Secret-password1"}); err != nil {
		t.Fatal(err)
	}
	f.failCmd = "mariadbd --version"
	if err := m.RepairGrants(ctx); err != nil || len(f.sql) != 0 {
		t.Fatalf("not installed: %v %q", err, f.sql)
	}
	f.failCmd = ""
	if err := m.RepairGrants(ctx); err != nil || len(f.sql) != 0 {
		t.Fatalf("installed afterwards: %v %q", err, f.sql)
	}
}

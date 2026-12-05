package database

import (
	"context"
	"fmt"
	"regexp"

	"github.com/nefocp/nefo/internal/validate"
)

// RepairGrants brings privileges that older versions of the panel gave in
// line with this one, once per start of the panel (RunMaintenance calls it
// every hour; it does nothing once it has succeeded):
//
//   - Nefo 0.24.1 and older granted a database's user, and its remote
//     twins, their privileges on the database's name as written, where _
//     matches any character: the user of site_a could also create tables in
//     a database sitexa. Each such grant is replaced with one on the escaped
//     name (see grantPattern): first the new grant, then the old one goes,
//     so the website never loses access.
//   - An import account left by an import that never finished (the panel
//     stopped during it) may still have SET USER, SUPER, SET_ANY_DEFINER or
//     ALLOW_NONEXISTENT_DEFINER, which Nefo 0.24.1 and older gave it for the
//     import and imports no longer use: they are revoked.
//
// Both are idempotent, and cost one query each when there is nothing to
// do. While the server is installed but not running, nothing happens and
// the next call tries again.
func (m *Manager) RepairGrants(ctx context.Context) error {
	if m.grantsRepaired.Load() || m.busy.Load() {
		return nil
	}
	st := m.Status(ctx)
	if !st.Installed {
		m.grantsRepaired.Store(true) // nothing granted yet
		return nil
	}
	if !st.Running {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.repairGrants(ctx, st.Engine); err != nil {
		return err
	}
	m.grantsRepaired.Store(true)
	return nil
}

var (
	// An import account as information_schema names it (see importUser).
	importGranteeRe = regexp.MustCompile(`^'` + importUserPrefix + `[a-z0-9_-]{1,80}'@'localhost'$`)
	privilegeRe     = regexp.MustCompile(`^[A-Z][A-Z_ ]{0,63}$`)
)

func (m *Manager) repairGrants(ctx context.Context, e Engine) error {
	dbs, err := m.store.ListDatabases(ctx)
	if err != nil {
		return err
	}
	type grant struct{ user, db string }
	wildcard := map[grant]bool{}
	var users, names []string
	for _, d := range dbs {
		if validate.DBName(d.Name) != nil || validate.DBName(d.Username) != nil || grantPattern(d.Name) == d.Name {
			continue
		}
		wildcard[grant{d.Username, d.Name}] = true
		users, names = append(users, d.Username), append(names, d.Name)
	}
	var first error
	if len(wildcard) > 0 {
		// mysql.db holds each database-level grant with its name as written
		// (and compares names as bytes): site_a, not site\_a.
		rows, err := m.hexRows(ctx, e, "SELECT HEX(User), HEX(Host), HEX(Db) FROM mysql.db WHERE User IN ("+
			sqlList(users)+") AND Db IN ("+sqlList(names)+");")
		if err != nil {
			return err
		}
		for _, r := range rows {
			if len(r) != 3 || !wildcard[grant{r[0], r[2]}] {
				continue
			}
			who := sqlString(r[0]) + "@" + sqlString(r[1])
			if _, err := m.sqlWith(ctx, e, escapedGrantSQL(r[2], who)); err != nil {
				m.log.Warn("escape the database name in a grant", "user", r[0], "host", r[1], "db", r[2], "err", err)
				if first == nil {
					first = err
				}
				continue
			}
			m.log.Info("the grant of a database user now covers its own database only", "user", r[0], "host", r[1], "db", r[2])
		}
	}
	rows, err := m.hexRows(ctx, e, "SELECT HEX(GRANTEE), HEX(PRIVILEGE_TYPE) FROM information_schema.USER_PRIVILEGES "+
		"WHERE GRANTEE LIKE '''"+importUserPrefix+"%' AND PRIVILEGE_TYPE <> 'USAGE';")
	if err != nil {
		return err
	}
	for _, r := range rows {
		if len(r) != 2 || !importGranteeRe.MatchString(r[0]) || !privilegeRe.MatchString(r[1]) {
			continue
		}
		if _, err := m.sqlWith(ctx, e, "REVOKE "+r[1]+" ON *.* FROM "+r[0]+";"); err != nil {
			m.log.Warn("revoke a global privilege of an import account", "account", r[0], "privilege", r[1], "err", err)
			if first == nil {
				first = err
			}
			continue
		}
		m.log.Info("revoked a global privilege an unfinished import left", "account", r[0], "privilege", r[1])
	}
	return first
}

// escapedGrantSQL moves the privileges that the account who has on the
// database name as written (a pattern) to its escaped name (grantPattern).
func escapedGrantSQL(name, who string) string {
	return fmt.Sprintf("GRANT ALL PRIVILEGES ON `%s`.* TO %s;\nREVOKE ALL PRIVILEGES ON `%s`.* FROM %s;",
		grantPattern(name), who, name, who)
}

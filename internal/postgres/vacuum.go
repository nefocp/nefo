package postgres

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

// VACUUM on the Databases page, per database. It runs as the database's own
// role, never as postgres: the tables belong to a website, and their index
// expressions are its code. The role vacuums the tables it owns (every
// table a website or an import made); PostgreSQL's own catalogs are left to
// autovacuum.

// Table is a table of a PostgreSQL database, for the maintenance dialog.
type Table struct {
	Schema   string `json:"schema"`
	Name     string `json:"name"`
	Size     int64  `json:"size"` // with its indexes and TOAST
	LiveRows int64  `json:"live_rows"`
	DeadRows int64  `json:"dead_rows"`
	// LastVacuum is the last VACUUM, by hand or by autovacuum (nil: never).
	LastVacuum *time.Time `json:"last_vacuum"`
}

const maxPGTables = 5000

// tablesSQL lists the tables and materialized views the role owns, outside
// PostgreSQL's own schemas, with their names hex-encoded (a name may hold
// a tab or a newline).
var tablesSQL = `SELECT encode(convert_to(n.nspname, 'UTF8'), 'hex'), encode(convert_to(c.relname, 'UTF8'), 'hex'),
 pg_total_relation_size(c.oid), coalesce(s.n_live_tup, 0), coalesce(s.n_dead_tup, 0),
 coalesce(extract(epoch FROM greatest(s.last_vacuum, s.last_autovacuum))::bigint, 0)
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_stat_user_tables s ON s.relid = c.oid
WHERE c.relkind IN ('r', 'm') AND c.relowner = (SELECT oid FROM pg_roles WHERE rolname = current_user)
 AND n.nspname <> 'information_schema' AND n.nspname NOT LIKE 'pg\_%'
ORDER BY n.nspname, c.relname LIMIT ` + strconv.Itoa(maxPGTables) + ";\n"

// Tables returns the tables of a database that its role owns.
func (m *Manager) Tables(ctx context.Context, id int64) ([]Table, error) {
	c, err := m.ready(ctx)
	if err != nil {
		return nil, err
	}
	d, err := m.store.PGDatabaseByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return m.tables(ctx, c, d)
}

func (m *Manager) tables(ctx context.Context, c cluster, d *store.Database) ([]Table, error) {
	var out bytes.Buffer
	if err := m.asRole(ctx, c, d, tablesSQL, &out, "-q", "-A", "-t", "-F", "\t", "-v", "ON_ERROR_STOP=1"); err != nil {
		return nil, err
	}
	return parseTables(out.String())
}

// parseTables reads tablesSQL's rows.
func parseTables(out string) ([]Table, error) {
	tables := []Table{}
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimRight(line, "\r"); line == "" {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 6 {
			return nil, fmt.Errorf("unexpected answer from PostgreSQL: %q", line)
		}
		schema, err1 := hex.DecodeString(f[0])
		name, err2 := hex.DecodeString(f[1])
		if err1 != nil || err2 != nil {
			return nil, fmt.Errorf("unexpected answer from PostgreSQL: %q", line)
		}
		num := func(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }
		t := Table{Schema: string(schema), Name: string(name), Size: num(f[2]), LiveRows: num(f[3]), DeadRows: num(f[4])}
		if at := num(f[5]); at > 0 {
			v := time.Unix(at, 0).UTC()
			t.LastVacuum = &v
		}
		tables = append(tables, t)
	}
	return tables, nil
}

// quoteIdent quotes a name for SQL: "name", with its quotes doubled.
func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// vacuumSQL returns one VACUUM statement per table.
func vacuumSQL(tables []Table, full bool) ([]string, error) {
	opts := "ANALYZE"
	if full {
		opts = "FULL, ANALYZE"
	}
	var out []string
	for _, t := range tables {
		if strings.ContainsRune(t.Schema+t.Name, 0) {
			return nil, fmt.Errorf("a table name with a NUL byte")
		}
		out = append(out, fmt.Sprintf("VACUUM (%s) %s.%s;", opts, quoteIdent(t.Schema), quoteIdent(t.Name)))
	}
	return out, nil
}

// vacuumBatch is how many statements one psql runs (each is an argument).
const vacuumBatch = 100

// Vacuum runs VACUUM (ANALYZE) on every table of a database that its role
// owns, or VACUUM (FULL, ANALYZE) with full: that rewrites each table and
// locks it meanwhile (websites wait for it), and needs room for a copy of
// the largest table, so it is refused when the disk has less than that
// plus 100 MB free. psql's output goes to lg; a table that fails (a lock
// that waited too long) is reported and the others go on.
func (m *Manager) Vacuum(ctx context.Context, id int64, full bool, lg Logger) error {
	c, d, tables, err := m.planVacuum(ctx, id, full)
	if err != nil {
		return err
	}
	if len(tables) == 0 {
		lg.Logf("%s has no tables of its own.", d.Name)
		return nil
	}
	stmts, err := vacuumSQL(tables, full)
	if err != nil {
		return err
	}
	what := "VACUUM (ANALYZE)"
	if full {
		what = "VACUUM (FULL, ANALYZE)"
	}
	lg.Logf("%s on %d tables of %s, as the role %s", what, len(tables), d.Name, d.Username)
	pf, err := m.passFile(d.Name, d.Username, d.Password)
	if err != nil {
		return err
	}
	defer os.Remove(pf)
	start := time.Now()
	failed := 0
	for i := 0; i < len(stmts); i += vacuumBatch {
		// One -c per statement: VACUUM can't run in a transaction, and an
		// error of one table does not stop the others. --echo-queries puts
		// each statement in the log before it runs.
		args := []string{"-X", "--no-password", "--echo-queries", "-v", "ON_ERROR_STOP=0", "-d", m.connString(c, d.Name, d.Username, pf)}
		for _, q := range stmts[i:min(i+vacuumBatch, len(stmts))] {
			args = append(args, "-c", q)
		}
		var out bytes.Buffer
		err := m.run.Stream(ctx, io.MultiWriter(lg, &out), m.bin(c, "psql"), args...)
		n := strings.Count(out.String(), "ERROR:")
		if err != nil && n == 0 {
			return err // not a table's error: the connection, psql itself
		}
		failed += n
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d tables could not be vacuumed: see the log above", failed, len(tables))
	}
	lg.Logf("Done in %s", time.Since(start).Round(time.Second))
	return nil
}

// CheckVacuum returns why Vacuum can't run now (a usererr), or nil:
// PostgreSQL must run, the panel must know the role's password, and VACUUM
// FULL needs room for a copy of the largest table.
func (m *Manager) CheckVacuum(ctx context.Context, id int64, full bool) error {
	_, _, _, err := m.planVacuum(ctx, id, full)
	return err
}

func (m *Manager) planVacuum(ctx context.Context, id int64, full bool) (cluster, *store.Database, []Table, error) {
	c, err := m.ready(ctx)
	if err != nil {
		return c, nil, nil, err
	}
	d, err := m.store.PGDatabaseByID(ctx, id)
	if err != nil {
		return c, nil, nil, err
	}
	if checkName(d.Name) != nil || checkName(d.Username) != nil {
		return c, nil, nil, fmt.Errorf("invalid database name %q", d.Name)
	}
	if d.Password == "" {
		return c, nil, nil, usererr.New("db_table_no_password", d.Name)
	}
	tables, err := m.tables(ctx, c, d)
	if err != nil {
		return c, nil, nil, err
	}
	if full {
		var largest int64
		for _, t := range tables {
			largest = max(largest, t.Size)
		}
		need := largest + 100<<20
		if free, ferr := m.freeBytes(existingDir(m.dataDir)); ferr == nil && int64(free) < need {
			return c, nil, nil, usererr.New("db_disk_space", fmt.Sprintf("%d MB, %d MB", (need+(1<<20)-1)>>20, free>>20))
		}
	}
	return c, d, tables, nil
}

// asRole runs psql as the database's own role on statements (as Import
// does: a password file only root can read), with its output to w.
func (m *Manager) asRole(ctx context.Context, c cluster, d *store.Database, statements string, w io.Writer, opts ...string) error {
	pf, err := m.passFile(d.Name, d.Username, d.Password)
	if err != nil {
		return err
	}
	defer os.Remove(pf)
	args := append([]string{"-X", "--no-password"}, opts...)
	args = append(args, "-f", "-", "-d", m.connString(c, d.Name, d.Username, pf))
	return m.run.Pipe(ctx, strings.NewReader(statements), w, m.bin(c, "psql"), args...)
}

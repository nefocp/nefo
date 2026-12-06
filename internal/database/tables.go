package database

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
	"github.com/nefocp/nefo/internal/validate"
)

// Table maintenance on the Databases page: the tables of a database with
// their engines, sizes and row counts, and the server's own CHECK, REPAIR,
// OPTIMIZE and ANALYZE TABLE through its check program (mariadb-check or
// mysqlcheck), and the conversion of MyISAM and Aria tables to InnoDB.
//
// Both run as the database's own user, signed in through a client option
// file only root can read (the password is never in the arguments): the
// tables belong to a website, which chooses their names, and the user can
// reach nothing but its own database whatever a name says. (The check
// program turns a dot in a table's name into a database separator.)

// TableInfo is a table of a database, from information_schema.
type TableInfo struct {
	Name      string `json:"name"`
	Engine    string `json:"engine"`
	Rows      int64  `json:"rows"` // InnoDB's is an estimate
	DataSize  int64  `json:"data_size"`
	IndexSize int64  `json:"index_size"`
	Free      int64  `json:"free"` // allocated but unused (DATA_FREE)
	Collation string `json:"collation"`
	// Convertible says whether ConvertTables can make it InnoDB: MyISAM
	// and Aria tables.
	Convertible bool `json:"convertible"`
}

// maxTables is how many tables Tables returns.
const maxTables = 5000

// Tables returns the tables of a database of the panel, by name.
func (m *Manager) Tables(ctx context.Context, id int64) ([]TableInfo, error) {
	if err := m.ready(ctx); err != nil {
		return nil, err
	}
	d, err := m.store.DatabaseByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return m.tables(ctx, d.Name)
}

func (m *Manager) tables(ctx context.Context, name string) ([]TableInfo, error) {
	if validate.DBName(name) != nil {
		return nil, fmt.Errorf("invalid database name %q", name)
	}
	if !m.Status(ctx).Running {
		return nil, ErrNotRunning
	}
	e := m.engine()
	fresh := ""
	if e == MySQL {
		fresh = "SET SESSION information_schema_stats_expiry = 0;\n"
	}
	rows, err := m.hexRows(ctx, e, fresh+"SELECT HEX(TABLE_NAME), HEX(IFNULL(ENGINE, '')), HEX(CONCAT(IFNULL(TABLE_ROWS, 0))), "+
		"HEX(CONCAT(IFNULL(DATA_LENGTH, 0))), HEX(CONCAT(IFNULL(INDEX_LENGTH, 0))), HEX(CONCAT(IFNULL(DATA_FREE, 0))), "+
		"HEX(IFNULL(TABLE_COLLATION, '')) FROM information_schema.TABLES WHERE TABLE_SCHEMA = "+sqlString(name)+
		" AND TABLE_TYPE = 'BASE TABLE' ORDER BY TABLE_NAME LIMIT "+strconv.Itoa(maxTables)+";")
	if err != nil {
		return nil, err
	}
	out := []TableInfo{}
	for _, r := range rows {
		if len(r) != 7 {
			continue
		}
		num := func(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }
		t := TableInfo{Name: r[0], Engine: r[1], Rows: num(r[2]), DataSize: num(r[3]), IndexSize: num(r[4]), Free: num(r[5]), Collation: r[6]}
		t.Convertible = convertible(t.Engine)
		out = append(out, t)
	}
	return out, nil
}

// convertible reports whether ConvertTables converts tables of engine.
func convertible(engine string) bool {
	return strings.EqualFold(engine, "MyISAM") || strings.EqualFold(engine, "Aria")
}

// Table operations of the check program.
const (
	OpCheck    = "check"
	OpRepair   = "repair"
	OpOptimize = "optimize"
	OpAnalyze  = "analyze"
)

// TableResult is what the check program said about one table.
type TableResult struct {
	Table string `json:"table"`
	// Status is the worst of what it said: "ok", "note", "warning" or
	// "error".
	Status   string   `json:"status"`
	Messages []string `json:"messages,omitempty"`
}

// checker is the engine's check program.
func (e Engine) checker() string {
	if e == MySQL {
		return "mysqlcheck"
	}
	return "mariadb-check"
}

// pickTables returns the tables names asks for, checked against the
// database's tables (all of them for an empty list). A name that starts
// with a dash is refused: the check program would read it as an option.
func pickTables(all []TableInfo, names []string, keep func(TableInfo) bool) ([]TableInfo, error) {
	var out []TableInfo
	if len(names) == 0 {
		for _, t := range all {
			if keep == nil || keep(t) {
				out = append(out, t)
			}
		}
		return out, nil
	}
	for _, n := range names {
		i := slices.IndexFunc(all, func(t TableInfo) bool { return t.Name == n })
		if i < 0 || strings.HasPrefix(n, "-") || (keep != nil && !keep(all[i])) {
			return nil, usererr.New("db_table_unknown", n)
		}
		if !slices.ContainsFunc(out, func(t TableInfo) bool { return t.Name == n }) {
			out = append(out, all[i])
		}
	}
	return out, nil
}

// OpConvert is ConvertTables, for CheckTables.
const OpConvert = "convert"

// tablePlan is what CheckTables found: the database, the tables to work on
// and whether that is all of them.
type tablePlan struct {
	db     *store.Database
	tables []TableInfo
	all    bool
	// unreadable are the tables the server can't open (a crashed MyISAM
	// table has no engine in information_schema until it is repaired).
	unreadable []string
}

// CheckTables returns why op (OpCheck, OpRepair, OpOptimize, OpAnalyze or
// OpConvert) can't run on the tables names of a database (every table for
// an empty list) now, as a usererr, or nil: the server must run, the panel
// must know the user's password, the tables must exist (MyISAM or Aria for
// OpConvert), and OPTIMIZE and the conversion need free disk space.
func (m *Manager) CheckTables(ctx context.Context, id int64, op string, names []string) error {
	_, err := m.planTables(ctx, id, op, names)
	return err
}

func (m *Manager) planTables(ctx context.Context, id int64, op string, names []string) (*tablePlan, error) {
	if !slices.Contains([]string{OpCheck, OpRepair, OpOptimize, OpAnalyze, OpConvert}, op) {
		return nil, usererr.New("invalid_request")
	}
	if err := m.ready(ctx); err != nil {
		return nil, err
	}
	d, err := m.store.DatabaseByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if validate.DBName(d.Username) != nil || d.Password == "" {
		return nil, usererr.New("db_table_no_password", d.Name)
	}
	all, err := m.tables(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	var keep func(TableInfo) bool
	if op == OpConvert {
		keep = func(t TableInfo) bool { return t.Convertible }
	}
	picked, err := pickTables(all, names, keep)
	if err != nil {
		return nil, err
	}
	var largest, total int64
	for _, t := range picked {
		largest = max(largest, t.DataSize+t.IndexSize)
		total += t.DataSize + t.IndexSize
	}
	switch op {
	case OpOptimize:
		err = m.diskFor(largest)
	case OpConvert:
		err = m.diskFor(2 * total)
	}
	if err != nil {
		return nil, err
	}
	p := &tablePlan{db: d, tables: picked, all: len(names) == 0}
	for _, t := range all {
		if t.Engine == "" {
			p.unreadable = append(p.unreadable, t.Name)
		}
	}
	return p, nil
}

// MaintainTables runs CHECK, REPAIR, OPTIMIZE or ANALYZE TABLE (op) on the
// tables of a database (every table for an empty list), as the database's
// own user, and returns what the server said about each. The program's
// output goes to lg as it comes. OPTIMIZE rebuilds an InnoDB table (it
// says "doing recreate + analyze instead"), which takes about the table's
// size on the disk: it is refused when the disk has less than the largest
// table plus 100 MB free (see CheckTables).
func (m *Manager) MaintainTables(ctx context.Context, id int64, op string, names []string, lg Logger) ([]TableResult, error) {
	if op == OpConvert {
		return nil, usererr.New("invalid_request")
	}
	p, err := m.planTables(ctx, id, op, names)
	if err != nil {
		return nil, err
	}
	d, picked := p.db, p.tables
	if len(picked) == 0 {
		lg.Logf("%s has no tables.", d.Name)
		return []TableResult{}, nil
	}
	e := m.engine()
	cnf, err := m.userConf(ctx, d)
	if err != nil {
		return nil, err
	}
	defer os.Remove(cnf)
	args := []string{"--defaults-file=" + cnf, "--" + op}
	if !p.all {
		// --all-in-1: one statement for the tables named. Without it the
		// program first asks SHOW CREATE TABLE of each one (is it a view?),
		// which fails on a crashed table, and it skips that table: the
		// one Repair is for.
		args = append(args, "--all-in-1")
	}
	args = append(args, d.Name)
	if !p.all {
		for _, t := range picked {
			args = append(args, t.Name)
		}
	}
	what := "every table"
	if !p.all {
		what = strconv.Itoa(len(picked)) + " tables"
	}
	lg.Logf("%s %s of %s with %s", strings.ToUpper(op[:1])+op[1:], what, d.Name, e.checker())
	var out bytes.Buffer
	start := time.Now()
	err = m.run.Stream(ctx, io.MultiWriter(lg, &out), e.checker(), args...)
	res := parseCheckOutput(d.Name, out.String())
	if err != nil {
		return res, fmt.Errorf("%s failed: %w", e.checker(), err)
	}
	n := map[string]int{}
	seen := map[string]bool{}
	for _, r := range res {
		n[r.Status]++
		seen[r.Table] = true
	}
	lg.Logf("Done in %s: %d OK, %d with notes, %d with warnings, %d with errors", time.Since(start).Round(time.Second), n["ok"], n["note"], n["warning"], n["error"])
	// A table the program said nothing about was skipped (it printed why
	// above): that is not done.
	var missing []string
	for _, t := range picked {
		if !seen[t.Name] {
			missing = append(missing, t.Name)
		}
	}
	if len(missing) > 0 {
		return res, fmt.Errorf("%s gave no result for %s: see the log above", e.checker(), strings.Join(missing, ", "))
	}
	return res, nil
}

// diskFor returns db_disk_space when the data directory's disk has less
// than size plus 100 MB free.
func (m *Manager) diskFor(size int64) error {
	need := (size + 100<<20 + (1 << 20) - 1) >> 20
	if free := m.free(existingParent(m.dataDirPath())); free >= 0 && free < need {
		return usererr.New("db_disk_space", fmt.Sprintf("%d MB, %d MB", need, free))
	}
	return nil
}

// userConf writes a client option file for the database's own user (see
// writeClientConf) and returns its path.
func (m *Manager) userConf(ctx context.Context, d *store.Database) (string, error) {
	socket, err := m.sql(ctx, "SELECT @@socket;")
	if err != nil {
		return "", err
	}
	return writeClientConf(d.Username, d.Password, strings.TrimSpace(socket))
}

var (
	// "shop.wp_posts                                      OK"
	checkTableRe = regexp.MustCompile(`^(\S.*?)(?:\s+(OK|Table is already up to date))?$`)
	// "note     : The storage engine for the table doesn't support repair"
	checkMsgRe = regexp.MustCompile(`^(note|info|warning|error|status|Error)\s*: ?(.*)$`)
)

// statusRank orders the statuses of TableResult.
var statusRank = map[string]int{"ok": 0, "note": 1, "warning": 2, "error": 3}

// parseCheckOutput reads what mariadb-check or mysqlcheck printed for the
// database db: a line with the table ("db.table", then OK when that is all)
// and the server's messages under it ("note     : …", "status   : OK").
func parseCheckOutput(db, out string) []TableResult {
	res := []TableResult{}
	prefix := db + "."
	var cur *TableResult
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.HasPrefix(line, prefix) {
			mm := checkTableRe.FindStringSubmatch(line)
			res = append(res, TableResult{Table: strings.TrimPrefix(mm[1], prefix), Status: "ok"})
			cur = &res[len(res)-1]
			continue
		}
		mm := checkMsgRe.FindStringSubmatch(line)
		if mm == nil || cur == nil {
			continue
		}
		kind := strings.ToLower(mm[1])
		text := strings.TrimSpace(mm[2])
		switch kind {
		case "status":
			if !strings.EqualFold(text, "OK") && !strings.EqualFold(text, "Table is already up to date") {
				kind = "error"
			} else {
				kind = "ok"
			}
		case "info":
			kind = "note"
		}
		if kind != "ok" || !strings.EqualFold(text, "OK") {
			cur.Messages = append(cur.Messages, text)
		}
		if statusRank[kind] > statusRank[cur.Status] {
			cur.Status = kind
		}
	}
	return res
}

// ConvertTables changes the engine of MyISAM and Aria tables of a database
// to InnoDB (every such table for an empty list), one at a time, as the
// database's own user: ALTER TABLE … ENGINE=InnoDB, which copies the table
// and holds a lock on it meanwhile. A table that fails is reported and the
// others go on. It is refused when the disk has less than twice the tables'
// size plus 100 MB free (InnoDB takes more room than MyISAM).
func (m *Manager) ConvertTables(ctx context.Context, id int64, names []string, lg Logger) (converted int, err error) {
	p, err := m.planTables(ctx, id, OpConvert, names)
	if err != nil {
		return 0, err
	}
	d, picked := p.db, p.tables
	if len(p.unreadable) > 0 {
		lg.Logf("Skipped, as %s can't open them (run Repair on them first): %s", m.engine().Name(), strings.Join(p.unreadable, ", "))
	}
	if len(picked) == 0 {
		lg.Logf("%s has no MyISAM or Aria tables.", d.Name)
		return 0, nil
	}
	e := m.engine()
	cnf, err := m.userConf(ctx, d)
	if err != nil {
		return 0, err
	}
	defer os.Remove(cnf)
	var failed []string
	for _, t := range picked {
		if err := ctx.Err(); err != nil {
			return converted, err
		}
		lg.Logf("Converting %s (%s, %s) to InnoDB", t.Name, t.Engine, mbText(t.DataSize+t.IndexSize))
		start := time.Now()
		// ROW_FORMAT=DEFAULT: a MyISAM row format such as FIXED is not one
		// InnoDB has, and strict mode refuses it.
		stmt := "ALTER TABLE " + sqlIdent(t.Name) + " ENGINE=InnoDB ROW_FORMAT=DEFAULT;"
		out, err := m.run.Input(ctx, []byte(stmt), e.client(), "--defaults-file="+cnf, "--batch", "--skip-column-names",
			"--default-character-set=utf8mb4", d.Name)
		if err != nil {
			failed = append(failed, t.Name)
			lg.Logf("  failed: %s", strings.TrimSpace(lastLines(out, 3)))
			continue
		}
		converted++
		lg.Logf("  done in %s", time.Since(start).Round(time.Second))
	}
	if len(failed) > 0 {
		return converted, fmt.Errorf("%d of %d tables could not be converted: %s", len(failed), len(picked), strings.Join(failed, ", "))
	}
	lg.Logf("Converted %d tables to InnoDB", converted)
	return converted, nil
}

// lastLines returns the last n lines of s.
func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

package database

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/secure"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
	"github.com/nefocp/nefo/internal/validate"
)

// Stored procedures and functions, triggers, events and views run with the
// privileges of their DEFINER (routines and views unless they say SQL
// SECURITY INVOKER). Since 0.25.0 an import makes every such object of a
// dump run as the database's import account (see definerRewriter), which
// may only use its own database. Objects imported with 0.24.1 or older
// kept the dump's definer, often root@localhost: a website that can call
// them (its user has every privilege on its database) reaches every other
// database through them.
//
// ForeignDefiners lists, for the panel's databases, the objects whose
// definer is not one of the database's own accounts (its user, on any
// host, and its import account); the security check shows them.
// FixDefiners gives them the import account as definer, one at a time:
//
//   - views: CREATE OR REPLACE with the new definer (both servers);
//   - events: ALTER DEFINER=… EVENT, which changes nothing else;
//   - procedures, functions and triggers on MariaDB: CREATE OR REPLACE,
//     which leaves the object as it was when the server refuses the new one;
//   - on MySQL, which has no CREATE OR REPLACE for them: DROP and CREATE in
//     one session (a trigger with its table locked meanwhile), and the
//     original created again if the new one is refused.
//
// Everything else stays as it is, from the server's own SHOW CREATE: its
// SQL mode, character set and collation, time zone (events), body and
// characteristics. The original statements are saved first, in a file
// next to the database server's dumps, readable by root only.
//
// Not changed, and listed with the reason (the administrator decides,
// see the security check's help): triggers that share their table, time
// and event with another trigger (re-creating one changes their order),
// and, with the binary log on, functions that are not declared
// DETERMINISTIC, NO SQL or READS SQL DATA (the server would refuse to
// create them again).
//
// An object that uses another database stops working once it runs as the
// import account: that is the point, the same as importing its dump again.

// DefinerObject is an object whose definer is not one of its database's
// own accounts.
type DefinerObject struct {
	DB   string `json:"db"`
	Kind string `json:"kind"` // procedure, function, trigger, event, view (or the server's word for another kind)
	Name string `json:"name"`
	// Definer is user@host, as the server shows it.
	Definer string `json:"definer"`
	Table   string `json:"table,omitempty"` // a trigger's table
	// Manual is why the panel does not change it itself: "trigger_order",
	// "function_binlog" or "kind" (see above); "" when it can.
	Manual string `json:"manual,omitempty"`

	timing, event string // a trigger's
	status        string // an event's: ENABLED, DISABLED, SLAVESIDE_DISABLED
	deterministic bool   // a function's
	dataAccess    string // a function's: CONTAINS SQL, NO SQL, READS SQL DATA, MODIFIES SQL DATA
}

// Label is how the job's log names the object.
func (o DefinerObject) Label() string {
	return fmt.Sprintf("%s: %s %s (%s)", o.DB, o.Kind, o.Name, o.Definer)
}

// splitDefiner splits a DEFINER as information_schema shows it, user@host.
// A user name may hold an @, a host name never does.
func splitDefiner(definer string) (user, host string) {
	i := strings.LastIndexByte(definer, '@')
	if i < 0 {
		return definer, "" // a role
	}
	return definer[:i], definer[i+1:]
}

// ownAccounts are the accounts that may be the definer of the objects of a
// database: its user on any host, and its import account on localhost.
type ownAccounts struct {
	user    string
	imports []string
}

func (m *Manager) ownAccounts(d *store.Database) ownAccounts {
	own := ownAccounts{user: d.Username, imports: []string{importUserPrefix + d.Name}}
	if u := m.importUser(d.Name); u != own.imports[0] {
		own.imports = append(own.imports, u) // MySQL's shortened name
	}
	return own
}

// owns reports whether definer is one of the accounts.
func (a ownAccounts) owns(definer string) bool {
	user, host := splitDefiner(definer)
	if host == "" {
		return false
	}
	if user == a.user && user != "" {
		return true
	}
	for _, u := range a.imports {
		if user == u && strings.EqualFold(host, "localhost") {
			return true
		}
	}
	return false
}

// definerQuery lists every trigger, every event, and the routines and views
// that run as their definer, of the databases dbs: database, kind, name,
// definer, then a trigger's table, timing and event, an event's status, a
// function's IS_DETERMINISTIC and SQL_DATA_ACCESS.
func definerQuery(dbs []string) string {
	list := sqlList(dbs)
	return "SELECT HEX(ROUTINE_SCHEMA), HEX(LOWER(ROUTINE_TYPE)), HEX(ROUTINE_NAME), HEX(DEFINER), HEX(''), HEX(IS_DETERMINISTIC), HEX(SQL_DATA_ACCESS) " +
		"FROM information_schema.ROUTINES WHERE SECURITY_TYPE = 'DEFINER' AND ROUTINE_SCHEMA IN (" + list + ");\n" +
		"SELECT HEX(TRIGGER_SCHEMA), HEX('trigger'), HEX(TRIGGER_NAME), HEX(DEFINER), HEX(EVENT_OBJECT_TABLE), HEX(ACTION_TIMING), HEX(EVENT_MANIPULATION) " +
		"FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA IN (" + list + ");\n" +
		"SELECT HEX(EVENT_SCHEMA), HEX('event'), HEX(EVENT_NAME), HEX(DEFINER), HEX(''), HEX(STATUS), HEX('') " +
		"FROM information_schema.EVENTS WHERE EVENT_SCHEMA IN (" + list + ");\n" +
		"SELECT HEX(TABLE_SCHEMA), HEX('view'), HEX(TABLE_NAME), HEX(DEFINER), HEX(''), HEX(''), HEX('') " +
		"FROM information_schema.VIEWS WHERE SECURITY_TYPE = 'DEFINER' AND TABLE_SCHEMA IN (" + list + ");\n" +
		"SELECT HEX(CONCAT('binlog:', @@log_bin, ':', @@log_bin_trust_function_creators)), HEX(''), HEX(''), HEX(''), HEX(''), HEX(''), HEX('');"
}

// foreignDefiners picks the objects of rows whose definer is foreign.
func foreignDefiners(rows [][]string, own map[string]ownAccounts) []DefinerObject {
	binlog := false
	type trig struct{ db, table, timing, event string }
	triggers := map[trig]int{}
	var all []DefinerObject
	for _, r := range rows {
		if len(r) != 7 {
			continue
		}
		if rest, ok := strings.CutPrefix(r[0], "binlog:"); ok {
			on, trust, _ := strings.Cut(rest, ":")
			binlog = on == "1" && trust != "1"
			continue
		}
		o := DefinerObject{DB: r[0], Kind: r[1], Name: r[2], Definer: r[3]}
		switch o.Kind {
		case "trigger":
			o.Table, o.timing, o.event = r[4], r[5], r[6]
			triggers[trig{o.DB, o.Table, o.timing, o.event}]++
		case "event":
			o.status = r[5]
		case "function", "procedure":
			o.deterministic, o.dataAccess = r[5] == "YES", r[6]
		}
		all = append(all, o)
	}
	var out []DefinerObject
	for _, o := range all {
		a, ok := own[o.DB]
		if !ok || a.owns(o.Definer) {
			continue
		}
		switch o.Kind {
		case "procedure", "view", "event":
		case "function":
			if binlog && !o.deterministic && o.dataAccess != "NO SQL" && o.dataAccess != "READS SQL DATA" {
				o.Manual = "function_binlog"
			}
		case "trigger":
			if triggers[trig{o.DB, o.Table, o.timing, o.event}] > 1 {
				o.Manual = "trigger_order"
			}
		default:
			o.Manual = "kind" // a MariaDB package
		}
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.DB != b.DB {
			return a.DB < b.DB
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Name < b.Name
	})
	return out
}

// ErrNotRunning means the database server is installed but not running.
var ErrNotRunning = usererr.New("db_not_running")

// ForeignDefiners lists the objects of the panel's MariaDB/MySQL databases
// whose definer is not one of the database's own accounts. It returns
// ErrNotInstalled or ErrNotRunning when it cannot ask the server.
func (m *Manager) ForeignDefiners(ctx context.Context) ([]DefinerObject, error) {
	if m.busy.Load() {
		return nil, usererr.New("db_busy")
	}
	st := m.Status(ctx)
	if !st.Installed {
		return nil, ErrNotInstalled
	}
	if !st.Running {
		return nil, ErrNotRunning
	}
	_, own, err := m.definerScope(ctx)
	if err != nil || len(own) == 0 {
		return []DefinerObject{}, err
	}
	return m.listForeign(ctx, st.Engine, own)
}

func (m *Manager) definerScope(ctx context.Context) ([]string, map[string]ownAccounts, error) {
	dbs, err := m.store.ListDatabases(ctx)
	if err != nil {
		return nil, nil, err
	}
	var names []string
	own := map[string]ownAccounts{}
	for _, d := range dbs {
		if validate.DBName(d.Name) != nil {
			continue
		}
		names = append(names, d.Name)
		own[d.Name] = m.ownAccounts(d)
	}
	return names, own, nil
}

func (m *Manager) listForeign(ctx context.Context, e Engine, own map[string]ownAccounts) ([]DefinerObject, error) {
	names := make([]string, 0, len(own))
	for n := range own {
		names = append(names, n)
	}
	sort.Strings(names)
	rows, err := m.hexRows(ctx, e, definerQuery(names))
	if err != nil {
		return nil, err
	}
	out := foreignDefiners(rows, own)
	if out == nil {
		out = []DefinerObject{}
	}
	return out, nil
}

// showCreate is what SHOW CREATE says of an object.
type showCreate struct {
	stmt      string // the CREATE statement
	sqlMode   string
	timeZone  string // events
	collation string // collation_connection
}

// readShowCreate runs SHOW CREATE for o. The client's batch mode escapes
// the answer's newlines, tabs, NULs and backslashes.
func (m *Manager) readShowCreate(ctx context.Context, e Engine, o DefinerObject) (*showCreate, error) {
	what := map[string]string{"procedure": "PROCEDURE", "function": "FUNCTION", "trigger": "TRIGGER", "event": "EVENT", "view": "VIEW"}[o.Kind]
	if what == "" {
		return nil, fmt.Errorf("%s: unknown kind", o.Kind)
	}
	out, err := m.run.Input(ctx, []byte("SHOW CREATE "+what+" "+sqlIdent(o.DB)+"."+sqlIdent(o.Name)+";\n"),
		e.client(), "--batch", "--skip-column-names", "--default-character-set=utf8mb4")
	if err != nil {
		return nil, fmt.Errorf("SHOW CREATE %s: %s", what, strings.TrimSpace(out))
	}
	f := strings.Split(strings.TrimRight(out, "\r\n"), "\t")
	for i := range f {
		f[i] = unescapeBatch(f[i])
	}
	var sc showCreate
	switch {
	case o.Kind == "view" && len(f) >= 4:
		sc = showCreate{stmt: f[1], collation: f[3]}
	case o.Kind == "event" && len(f) >= 6:
		sc = showCreate{stmt: f[3], sqlMode: f[1], timeZone: f[2], collation: f[5]}
	case o.Kind != "view" && o.Kind != "event" && len(f) >= 5:
		sc = showCreate{stmt: f[2], sqlMode: f[1], collation: f[4]}
	default:
		return nil, fmt.Errorf("unexpected answer to SHOW CREATE %s", what)
	}
	if sc.stmt == "" || sc.stmt == "NULL" {
		return nil, fmt.Errorf("SHOW CREATE %s gave no statement", what)
	}
	return &sc, nil
}

// unescapeBatch undoes the client's batch-mode escaping of a field.
func unescapeBatch(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' || i+1 == len(s) {
			b.WriteByte(c)
			continue
		}
		i++
		switch s[i] {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case '0':
			b.WriteByte(0)
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// An account in a DEFINER clause: CURRENT_USER, or user@host with each
// part quoted (`…`, '…', "…") or not.
const (
	sqlNamePart  = "`(?:[^`]|``)*`|'(?:[^'\\\\]|\\\\.|'')*'|\"(?:[^\"\\\\]|\\\\.|\"\")*\"|[^\\s@'\"`]+"
	sqlAccountRe = `CURRENT_USER(?:\s*\(\s*\))?|(?:` + sqlNamePart + `)(?:\s*@\s*(?:` + sqlNamePart + `))?`
)

// createHeadRe is the start of a statement of SHOW CREATE: CREATE, a
// view's ALGORITHM, the DEFINER clause, a view's SQL SECURITY and the kind.
var createHeadRe = regexp.MustCompile(`(?is)^\s*CREATE\s+(?:OR\s+REPLACE\s+)?((?:ALGORITHM\s*=\s*\w+\s+)?)DEFINER\s*=\s*(` +
	sqlAccountRe + `)\s+((?:SQL\s+SECURITY\s+\w+\s+)?)(PROCEDURE|FUNCTION|TRIGGER|EVENT|VIEW)\s`)

// withDefiner returns stmt, a statement of SHOW CREATE, with the definer
// account (already quoted) and, if replace, CREATE OR REPLACE.
func withDefiner(stmt, account string, replace bool) (string, error) {
	mm := createHeadRe.FindStringSubmatchIndex(stmt)
	if mm == nil {
		return "", errors.New("the statement does not start the way SHOW CREATE writes it")
	}
	head := "CREATE "
	if replace {
		head += "OR REPLACE "
	}
	head += stmt[mm[2]:mm[3]] + "DEFINER=" + account + " " + stmt[mm[6]:mm[7]]
	return head + stmt[mm[8]:], nil
}

// definerOf returns the DEFINER clause's account of stmt, as written.
func definerOf(stmt string) string {
	mm := createHeadRe.FindStringSubmatch(stmt)
	if mm == nil {
		return ""
	}
	return mm[2]
}

// localAccount quotes user@localhost for a DEFINER clause.
func localAccount(user string) string { return sqlIdent(user) + "@`localhost`" }

// maxDelimiter is the longest DELIMITER the mariadb and mysql clients
// keep (char delimiter[16] in their source).
const maxDelimiter = 15

var sessionValueRe = regexp.MustCompile(`^[A-Za-z0-9_,:+./ -]{0,512}$`)

// fixScript is the client's input that runs stmts (each ended by the
// delimiter) in the object's database, with the object's session settings.
func fixScript(o DefinerObject, sc *showCreate, stmts []string) (string, error) {
	var b strings.Builder
	b.WriteString("SET NAMES utf8mb4;\n")
	for _, v := range []struct{ name, value string }{
		{"collation_connection", sc.collation}, {"sql_mode", sc.sqlMode}, {"time_zone", sc.timeZone},
	} {
		if v.value == "" || (v.name == "sql_mode" && o.Kind == "view") || (v.name == "time_zone" && o.Kind != "event") {
			continue
		}
		if !sessionValueRe.MatchString(v.value) {
			return "", fmt.Errorf("unexpected %s %q", v.name, v.value)
		}
		fmt.Fprintf(&b, "SET SESSION %s = %s;\n", v.name, sqlString(v.value))
	}
	fmt.Fprintf(&b, "USE %s;\n", sqlIdent(o.DB))
	// The clients keep at most maxDelimiter characters of a DELIMITER and
	// would send the rest as a statement of its own.
	var delim string
	for {
		delim = "$$nefo" + secure.String(maxDelimiter-8, "abcdefghijklmnopqrstuvwxyz0123456789") + "$$"
		if !strings.Contains(sc.stmt, delim) && !strings.Contains(strings.Join(stmts, "\n"), delim) {
			break
		}
	}
	fmt.Fprintf(&b, "DELIMITER %s\n", delim)
	for _, s := range stmts {
		b.WriteString(s)
		b.WriteString(delim + "\n")
	}
	return b.String(), nil
}

// fixStatements returns the statements that give o the definer account
// (quoted), and those that bring the original back if they fail halfway
// (nil when they cannot: one statement, which the server runs whole or
// not at all).
func fixStatements(e Engine, o DefinerObject, sc *showCreate, account string) (fix, undo []string, err error) {
	kind := strings.ToUpper(o.Kind)
	switch {
	case o.Kind == "event":
		status := map[string]string{"ENABLED": "ENABLE", "DISABLED": "DISABLE", "SLAVESIDE_DISABLED": "DISABLE ON SLAVE"}[strings.ToUpper(o.status)]
		if status == "" {
			return nil, nil, fmt.Errorf("unknown event status %q", o.status)
		}
		return []string{"ALTER DEFINER=" + account + " EVENT " + sqlIdent(o.Name) + " " + status}, nil, nil
	case o.Kind == "view" || e != MySQL:
		s, err := withDefiner(sc.stmt, account, true)
		return []string{s}, nil, err
	}
	// MySQL: procedures, functions and triggers.
	s, err := withDefiner(sc.stmt, account, false)
	if err != nil {
		return nil, nil, err
	}
	if definerOf(sc.stmt) == "" {
		return nil, nil, errors.New("no DEFINER clause")
	}
	drop := "DROP " + kind + " " + sqlIdent(o.Name)
	if o.Kind == "trigger" {
		return []string{"LOCK TABLES " + sqlIdent(o.Table) + " WRITE", drop, s, "UNLOCK TABLES"},
			[]string{sc.stmt}, nil
	}
	return []string{drop, s}, []string{sc.stmt}, nil
}

// FixDefiners gives the objects ForeignDefiners lists the import account
// of their database as definer, those it can (see the top of this file).
// It returns how many it changed and how many it left; an error when one
// it tried could not be changed (the original is still there).
func (m *Manager) FixDefiners(ctx context.Context, lg Logger) (fixed, left int, err error) {
	if err := m.ready(ctx); err != nil {
		return 0, 0, err
	}
	st := m.Status(ctx)
	if !st.Running {
		return 0, 0, ErrNotRunning
	}
	e := st.Engine
	_, own, err := m.definerScope(ctx)
	if err != nil || len(own) == 0 {
		return 0, 0, err
	}
	objs, err := m.listForeign(ctx, e, own)
	if err != nil {
		return 0, 0, err
	}
	if len(objs) == 0 {
		lg.Logf("Every stored program and view of the panel's databases runs as an account of its own database.")
		return 0, 0, nil
	}

	byDB := map[string][]DefinerObject{}
	var order []string
	for _, o := range objs {
		if o.Manual != "" {
			left++
			lg.Logf("%s: left as it is (%s), see the security check's help", o.Label(), manualReason[o.Manual])
			continue
		}
		if byDB[o.DB] == nil {
			order = append(order, o.DB)
		}
		byDB[o.DB] = append(byDB[o.DB], o)
	}
	if len(order) == 0 {
		return 0, left, nil
	}

	// The original statements first, for the administrator.
	saved, err := m.saveDefinerOriginals(ctx, e, objs)
	if err != nil {
		return 0, left, err
	}
	lg.Logf("Saved the original statements in %s", saved)

	var failed []string
	for _, db := range order {
		n, bad := m.fixDB(ctx, e, db, byDB[db], lg)
		fixed += n
		left += len(bad)
		failed = append(failed, bad...)
	}
	if len(failed) > 0 {
		return fixed, left, fmt.Errorf("%d of them could not be changed and are as they were: %s", len(failed), strings.Join(failed, ", "))
	}
	return fixed, left, nil
}

var manualReason = map[string]string{
	"trigger_order":   "another trigger of its table runs at the same time and event, and creating it again would change their order",
	"function_binlog": "the binary log is on and the function is not declared DETERMINISTIC, NO SQL or READS SQL DATA, so the server would not create it again",
	"kind":            "the panel does not change objects of this kind",
}

// fixDB changes the objects of one database, as its import account: the
// account is created (or unlocked) with every privilege on the database
// and nothing else, then locked again, as after an import.
func (m *Manager) fixDB(ctx context.Context, e Engine, db string, objs []DefinerObject, lg Logger) (fixed int, failed []string) {
	lock := m.importLock(db)
	lock.Lock()
	defer lock.Unlock()
	user := m.importUser(db)
	if _, err := m.createImportUser(ctx, db, user, secure.String(32, secure.PasswordChars)); err != nil {
		lg.Logf("%s: could not create the import account %s: %v", db, user, err)
		for _, o := range objs {
			failed = append(failed, o.DB+"."+o.Name)
		}
		return 0, failed
	}
	defer func() {
		dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		m.dropImportUser(dctx, db, user) // locked, as objects now run as it
	}()
	account := localAccount(user)
	for _, o := range objs {
		if err := m.fixOne(ctx, e, o, account); err != nil {
			lg.Logf("%s: not changed: %v", o.Label(), err)
			failed = append(failed, o.DB+"."+o.Name)
			continue
		}
		fixed++
		lg.Logf("%s: now runs as %s@localhost", o.Label(), user)
	}
	return fixed, failed
}

func (m *Manager) fixOne(ctx context.Context, e Engine, o DefinerObject, account string) error {
	sc, err := m.readShowCreate(ctx, e, o)
	if err != nil {
		return err
	}
	fix, undo, err := fixStatements(e, o, sc, account)
	if err != nil {
		return err
	}
	script, err := fixScript(o, sc, fix)
	if err != nil {
		return err
	}
	out, err := m.clientScript(ctx, e, script)
	if err == nil {
		return nil
	}
	err = fmt.Errorf("%s", firstLine(out, err))
	if undo == nil {
		return err
	}
	// The DROP may have run: put the original back if it is gone.
	if again, gerr := m.readShowCreate(ctx, e, o); gerr == nil && definerOf(again.stmt) != "" {
		return err
	}
	back, serr := fixScript(o, sc, undo)
	if serr == nil {
		if out, rerr := m.clientScript(ctx, e, back); rerr != nil {
			return fmt.Errorf("%v; creating the original again failed too (%s): it is in the saved file", err, firstLine(out, rerr))
		}
	}
	return err
}

// clientScript runs a script as root. Binary mode reads it the way imports
// are read (no client commands but DELIMITER), and comments stay in the
// bodies.
func (m *Manager) clientScript(ctx context.Context, e Engine, script string) (string, error) {
	return m.run.Input(ctx, []byte(script), e.client(), "--batch", "--skip-column-names", "--binary-mode", "--comments", "--default-character-set=utf8mb4")
}

// firstLine returns the client's error message: its ERROR line (recent
// MariaDB clients print the failed statement between lines of dashes
// first), else its first line that says something.
func firstLine(out string, err error) string {
	first := ""
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "ERROR") {
			return l
		}
		if first == "" && strings.Trim(l, "-") != "" {
			first = l
		}
	}
	if first != "" {
		return first
	}
	return err.Error()
}

// saveDefinerOriginals writes the objects' statements of SHOW CREATE to a
// file of root's next to the database server's dumps, and returns its path.
func (m *Manager) saveDefinerOriginals(ctx context.Context, e Engine, objs []DefinerObject) (string, error) {
	base := m.dumpsPath()
	if err := fsutil.MkdirAll(base, 0o700); err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "-- Stored programs and views as they were before Nefo changed their definer, %s.\n", time.Now().UTC().Format(time.RFC3339))
	b.WriteString("-- To create one again: run its part as root in the mariadb or mysql client.\n")
	for _, o := range objs {
		if o.Manual != "" {
			continue
		}
		sc, err := m.readShowCreate(ctx, e, o)
		if err != nil {
			return "", fmt.Errorf("%s: %w", o.Label(), err)
		}
		script, err := fixScript(o, sc, []string{sc.stmt})
		if err != nil {
			return "", fmt.Errorf("%s: %w", o.Label(), err)
		}
		fmt.Fprintf(&b, "\n-- %s\n%sDELIMITER ;\n", o.Label(), script)
	}
	name := "definers-" + time.Now().Format("20060102-150405")
	path := filepath.Join(base, name+".sql")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	for i := 2; errors.Is(err, fs.ErrExist) && i < 10; i++ {
		path = filepath.Join(base, fmt.Sprintf("%s-%d.sql", name, i))
		f, err = os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	}
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(b.String())
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

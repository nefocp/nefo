// Package database installs MariaDB or MySQL (see Engine) and manages
// databases and their users.
//
// The panel runs as root and talks to the server with its command-line
// client (mariadb or mysql) over the local socket, where root logs in
// without a password (unix_socket on MariaDB, auth_socket on MySQL). SQL is
// sent on stdin so passwords never appear in the process list. Names and
// passwords pass strict allow-lists first (see package validate), so no
// value can break out of its quotes.
package database

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nefocp/nefo/internal/dbtrash"
	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/meminfo"
	"github.com/nefocp/nefo/internal/run"
	"github.com/nefocp/nefo/internal/secure"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
	"github.com/nefocp/nefo/internal/validate"
)

// ErrNotInstalled is returned while no database server (MariaDB or MySQL)
// is installed.
var ErrNotInstalled = errors.New("the database server (MariaDB or MySQL) is not installed")

// panelConfName holds the panel's tuning, in the engine's drop-in folder.
const panelConfName = "90-panel.cnf"

// Logger receives progress messages for a job log.
type Logger interface {
	io.Writer
	Logf(format string, args ...any)
}

// Manager manages the database server, MariaDB or MySQL.
type Manager struct {
	run   run.Runner
	store *store.Store
	log   *slog.Logger
	mu    sync.Mutex

	fw          Firewall // for remote access, see SetFirewall
	listenDirty bool     // the listen setting changed and the server has not restarted since

	importMu sync.Mutex             // guards imports
	imports  map[string]*sync.Mutex // one lock per database name, see Import

	// replaceable in tests; "" means the engine's own path
	supported  func() bool
	detect     func() Engine // nil: InstalledEngine
	remoteConf string
	slowConf   string
	slowLog    string
	dataDir    string // "" for /var/lib/mysql (see remove.go)
	etcDir     string // "" for /etc/mysql
	repo       mysqlRepo

	// MariaDB's repository (mariadbrepo.go): its key's download addresses
	// and the panel's files for it; dumpsDir keeps the dumps an upgrade or
	// a switch of the server makes (dumps.go).
	mariaKeyURLs []string
	mariaKeyring string
	mariaList    string
	dumpsDir     string

	fix DumpFixer // adapts imports from the other engine, see SetDumpFixer

	// trash keeps deleted databases for a while (trash.go); free returns
	// the space available at a path in MB, -1 when unknown (tests replace
	// it).
	trash *dbtrash.Trash
	free  func(path string) int64

	clientMu   sync.Mutex // guards clientOpts
	clientOpts map[Engine]clientOption

	grantsRepaired atomic.Bool // see RepairGrants
	// busy is set while an upgrade or a switch runs: other changes are
	// refused at once (db_busy) rather than waiting for its lock.
	busy atomic.Bool
}

// SetDumpFixer makes Import adapt dumps made by the other engine, such as a
// backup restored after a switch (the website import's collation rewriting,
// see package siteimport).
func (m *Manager) SetDumpFixer(f DumpFixer) { m.fix = f }

// New returns a Manager.
func New(r run.Runner, st *store.Store, log *slog.Logger) *Manager {
	return &Manager{run: r, store: st, log: log, supported: supported, repo: defaultMySQLRepo(),
		mariaKeyURLs: []string{mariadbKeyURL, mariadbKeyserverURL}, mariaKeyring: mariadbKeyring, mariaList: mariadbRepoList,
		dumpsDir: DefaultDumpsDir, trash: dbtrash.New(), free: freeDiskMB}
}

// Status describes the database server.
type Status struct {
	Supported bool `json:"supported"`
	Installed bool `json:"installed"`
	// Engine is the installed server, "mariadb" or "mysql" ("" while none is).
	Engine  Engine `json:"engine"`
	Version string `json:"version"`
	Running bool   `json:"running"`
	// Series is the version's series ("10.11", "11.4", "8.4"), Source
	// where the packages come from: "distribution" (MariaDB's own
	// packages of the system), "mariadb" (MariaDB's repository, see
	// mariadbrepo.go) or "oracle" (MySQL).
	Series string `json:"series,omitempty"`
	Source string `json:"source,omitempty"`
}

var versionRe = regexp.MustCompile(`Ver ([0-9]+\.[0-9]+\.[0-9]+)`)

// mariadbBuildRe matches the version of MariaDB's own packages, which end in
// -ubu2404 or -deb12 (the distributions' have -0ubuntu0.24.04.1, -0+deb12u1).
var mariadbBuildRe = regexp.MustCompile(`Ver [0-9.]+-MariaDB-(ubu|deb)[0-9]+\b`)

func supported() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	_, err := exec.LookPath("apt-get")
	return err == nil
}

// Status reports whether the database server is installed and running.
func (m *Manager) Status(ctx context.Context) Status {
	st := Status{Supported: m.supported()}
	if !st.Supported {
		return st
	}
	e := m.engine()
	out, err := m.run.Output(ctx, e.daemon(), "--version")
	if err != nil {
		return st
	}
	st.Installed, st.Engine = true, e
	if mm := versionRe.FindStringSubmatch(out); mm != nil {
		st.Version = mm[1]
	}
	st.Series, st.Source = SeriesOf(st.Version), "oracle"
	if e == MariaDB {
		st.Source = "distribution"
		// MariaDB's own builds say so in their version ("11.4.14-MariaDB-ubu2404",
		// "-deb12"), also when someone else added its repository.
		if m.MariaDBRepoSeries() != "" || mariadbBuildRe.MatchString(out) {
			st.Source = "mariadb"
		}
	}
	out, err = m.run.Output(ctx, "systemctl", "is-active", e.service())
	st.Running = err == nil && strings.HasPrefix(out, "active")
	return st
}

func (m *Manager) ready(ctx context.Context) error {
	if m.busy.Load() {
		return usererr.New("db_busy")
	}
	if st := m.Status(ctx); !st.Installed {
		return ErrNotInstalled
	}
	return nil
}

// Install installs the distribution's MariaDB (see InstallMariaDB).
func (m *Manager) Install(ctx context.Context, lg Logger) error {
	return m.InstallMariaDB(ctx, "", lg)
}

// InstallMariaDB installs MariaDB, the distribution's (series "") or a
// series from MariaDB's repository (see mariadbrepo.go), limits its memory
// use to suit the server and removes the anonymous users and test database
// some versions ship with. It is refused while MySQL is installed (see
// InstallMySQL), when the data directory holds MySQL's data, or a newer
// MariaDB's.
func (m *Manager) InstallMariaDB(ctx context.Context, series string, lg Logger) error {
	if !m.supported() {
		return errors.New("MariaDB can only be installed on Debian or Ubuntu")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.installMariaDB(ctx, series, lg)
}

// installMariaDB is InstallMariaDB for a caller holding m.mu.
func (m *Manager) installMariaDB(ctx context.Context, series string, lg Logger) error {
	if err := m.CheckInstallMariaDB(ctx, series); err != nil {
		return err
	}
	name := "MariaDB"
	if series == "" {
		// A repository left behind would win over the distribution's
		// packages (its versions are higher).
		m.removeMariaDBRepo(lg)
	} else {
		name = "MariaDB " + series
		lg.Logf("Adding MariaDB's repository for MariaDB %s (signing key %s)", series, mariadbKeyFingerprint)
		if err := m.addMariaDBRepo(ctx, series); err != nil {
			return err
		}
	}
	lg.Logf("Updating the package lists")
	if err := run.Apt(ctx, m.run, lg, "update"); err != nil {
		if series != "" {
			m.removeMariaDBRepo(nil)
		}
		return err
	}
	if series != "" {
		if err := m.checkCandidate(ctx, series); err != nil {
			m.removeMariaDBRepo(nil)
			return err
		}
	}
	lg.Logf("Installing %s", name)
	if err := run.Apt(ctx, m.run, lg, "install", "--no-install-recommends", "mariadb-server", "mariadb-client"); err != nil {
		return err
	}
	if err := m.configureMariaDB(ctx, lg); err != nil {
		return err
	}
	lg.Logf("%s is ready", name)
	return nil
}

// configureMariaDB writes the panel's tuning, starts MariaDB with it and
// removes the anonymous users and the test database.
func (m *Manager) configureMariaDB(ctx context.Context, lg Logger) error {
	lg.Logf("Tuning MariaDB for this server's memory")
	if err := fsutil.WriteFileAtomic(filepath.Join(m.confDir(MariaDB), panelConfName), []byte(tuning(memTotal())), 0o644); err != nil {
		return err
	}
	if _, err := m.run.Output(ctx, "systemctl", "enable", "mariadb"); err != nil {
		return err
	}
	if _, err := m.run.Output(ctx, "systemctl", "restart", "mariadb"); err != nil {
		return err
	}
	lg.Logf("Removing anonymous users and the test database")
	_, err := m.sqlWith(ctx, MariaDB, `DELETE FROM mysql.global_priv WHERE User = '';
DROP DATABASE IF EXISTS test;
DELETE FROM mysql.db WHERE Db = 'test' OR Db = 'test\\_%';
FLUSH PRIVILEGES;`)
	return err
}

// tuning returns the panel's MariaDB settings for a server with memTotal
// bytes of RAM. MariaDB only listens on localhost.
func tuning(memTotal int64) string {
	pool := "128M"
	switch {
	case memTotal >= 7<<30:
		pool = "1G"
	case memTotal >= 3<<30:
		pool = "512M"
	case memTotal >= 1500<<20:
		pool = "256M"
	}
	return fmt.Sprintf(`# Managed by the panel. Do not edit: the panel rewrites this file.
[mysqld]
bind-address = 127.0.0.1
skip-name-resolve
performance_schema = OFF
innodb_buffer_pool_size = %s
max_connections = 100
character-set-server = utf8mb4
collation-server = utf8mb4_unicode_ci
`, pool)
}

// memTotal is the server's memory in bytes: in a container, its limit
// when that is smaller than what /proc/meminfo shows (see meminfo).
func memTotal() int64 { return meminfo.Total() }

// sql runs statements as the server's root user and returns tab-separated
// rows.
func (m *Manager) sql(ctx context.Context, statements string) (string, error) {
	return m.sqlWith(ctx, m.engine(), statements)
}

// sqlWith is sql with engine e's client.
func (m *Manager) sqlWith(ctx context.Context, e Engine, statements string) (string, error) {
	return m.run.Input(ctx, []byte(statements), e.client(), "--batch", "--skip-column-names", "--raw")
}

// Info is a database with its size, for the list in the UI.
type Info struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Username   string `json:"username"`
	SiteID     int64  `json:"site_id,omitempty"`
	SiteDomain string `json:"site_domain,omitempty"`
	Size       int64  `json:"size"`
	// RemoteHosts are the client addresses that may connect from other
	// machines (see SetRemote).
	RemoteHosts []string `json:"remote_hosts"`
	// Missing means the database was removed outside the panel.
	Missing   bool   `json:"missing"`
	CreatedAt string `json:"created_at"`
}

// List returns the panel's databases with their sizes.
func (m *Manager) List(ctx context.Context) ([]Info, error) {
	dbs, err := m.store.ListDatabases(ctx)
	if err != nil {
		return nil, err
	}
	sizes := map[string]int64{}
	if m.Status(ctx).Running {
		fresh := ""
		if m.engine() == MySQL {
			// MySQL caches table sizes for a day by default.
			fresh = "SET SESSION information_schema_stats_expiry = 0;\n"
		}
		out, err := m.sql(ctx, fresh+`SELECT s.SCHEMA_NAME, COALESCE(SUM(t.DATA_LENGTH + t.INDEX_LENGTH), 0)
FROM information_schema.SCHEMATA s LEFT JOIN information_schema.TABLES t ON t.TABLE_SCHEMA = s.SCHEMA_NAME
GROUP BY s.SCHEMA_NAME;`)
		if err == nil {
			for _, line := range strings.Split(out, "\n") {
				if f := strings.Split(line, "\t"); len(f) == 2 {
					sizes[f[0]], _ = strconv.ParseInt(f[1], 10, 64)
				}
			}
		}
	}
	sites, err := m.store.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	domains := map[int64]string{}
	for _, s := range sites {
		domains[s.ID] = s.Domain
	}
	remote, err := m.store.AllDBRemoteHosts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Info, 0, len(dbs))
	for _, d := range dbs {
		size, ok := sizes[d.Name]
		hosts := remote[d.ID]
		if hosts == nil {
			hosts = []string{}
		}
		out = append(out, Info{
			ID: d.ID, Name: d.Name, Username: d.Username, SiteID: d.SiteID, SiteDomain: domains[d.SiteID],
			Size: size, RemoteHosts: hosts,
			Missing: len(sizes) > 0 && !ok, CreatedAt: d.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
		})
	}
	return out, nil
}

// NewPassword returns a random database password.
func NewPassword() string { return secure.String(24, secure.PasswordChars) }

// Create makes a database and a user of the same name that may only use it.
// An empty password is replaced by a random one.
func (m *Manager) Create(ctx context.Context, name, password string, siteID int64) (*store.Database, error) {
	if err := m.ready(ctx); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	name = strings.ToLower(strings.TrimSpace(name))
	if err := validate.DBName(name); err != nil {
		return nil, usererr.New("invalid_db_name", name)
	}
	if password == "" {
		password = NewPassword()
	} else if err := validate.DBPassword(password); err != nil {
		return nil, usererr.New("invalid_db_password")
	}
	if siteID != 0 {
		if _, err := m.store.SiteByID(ctx, siteID); err != nil {
			return nil, err
		}
	}
	if taken, err := m.store.DBNameTaken(ctx, name); err != nil {
		return nil, err
	} else if taken {
		return nil, usererr.New("db_exists", name)
	}
	out, err := m.sql(ctx, fmt.Sprintf(`SELECT
 (SELECT COUNT(*) FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = '%[1]s') +
 (SELECT COUNT(*) FROM mysql.user WHERE User = '%[1]s');`, name))
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(out) != "0" {
		return nil, usererr.New("db_exists", name)
	}

	if _, err := m.sql(ctx, fmt.Sprintf(`CREATE DATABASE `+"`%[1]s`"+` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE USER '%[1]s'@'localhost' IDENTIFIED BY '%[2]s';
GRANT ALL PRIVILEGES ON `+"`%[3]s`"+`.* TO '%[1]s'@'localhost';`, name, password, grantPattern(name))); err != nil {
		m.drop(context.WithoutCancel(ctx), name, name)
		return nil, err
	}
	d := &store.Database{Name: name, Username: name, Password: password, SiteID: siteID}
	if err := m.store.CreateDatabase(ctx, d); err != nil {
		m.drop(context.WithoutCancel(ctx), name, name)
		return nil, err
	}
	return d, nil
}

// drop drops a database and its user, with the user's remote twins for
// remoteHosts (in MariaDB host form) and the import account Import may
// have kept.
func (m *Manager) drop(ctx context.Context, name, user string, remoteHosts ...string) error {
	if validate.DBName(name) != nil || validate.DBName(user) != nil {
		return fmt.Errorf("refusing to drop invalid name %q", name)
	}
	twins, err := remoteUserSQLFor(m.engine(), name, user, "", nil, remoteHosts)
	if err != nil {
		return err
	}
	_, err = m.sql(ctx, twins+fmt.Sprintf("DROP DATABASE IF EXISTS `%s`;\nDROP USER IF EXISTS '%s'@'localhost';\n"+
		"DROP USER IF EXISTS '%s'@'localhost';", name, user, m.importUser(name)))
	return err
}

// SetPassword changes a database user's password, also for the user's
// remote twins. An empty password is replaced by a random one.
func (m *Manager) SetPassword(ctx context.Context, id int64, password string) (*store.Database, error) {
	if err := m.ready(ctx); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	d, err := m.store.DatabaseByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if password == "" {
		password = NewPassword()
	} else if err := validate.DBPassword(password); err != nil {
		return nil, usererr.New("invalid_db_password")
	}
	if validate.DBName(d.Username) != nil {
		return nil, fmt.Errorf("invalid user name %q", d.Username)
	}
	hosts, err := m.store.DBRemoteHosts(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	var twins []string
	for _, h := range hosts {
		twins = append(twins, mariaHost(h))
	}
	// The twins are created again with the new password, which also
	// repairs one that went missing.
	twinSQL, err := remoteUserSQLFor(m.engine(), d.Name, d.Username, password, twins, nil)
	if err != nil {
		return nil, err
	}
	if _, err := m.sql(ctx, fmt.Sprintf("ALTER USER '%s'@'localhost' IDENTIFIED BY '%s';\n", d.Username, password)+twinSQL); err != nil {
		return nil, err
	}
	d.Password = password
	if err := m.store.UpdateDatabase(ctx, d); err != nil {
		return nil, err
	}
	return d, nil
}

// Delete drops a database and its user. confirm must equal the name.
//
// Remote access goes with it: the user's remote twins are dropped, its ufw
// rules removed, and the listen drop-in removed when no other database
// allows remote access. The server then still listens on every interface
// until it restarts, so callers should check RestartPending afterwards.
func (m *Manager) Delete(ctx context.Context, id int64, confirm string) error {
	if m.busy.Load() {
		return usererr.New("db_busy")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	d, err := m.store.DatabaseByID(ctx, id)
	if err != nil {
		return err
	}
	if strings.TrimSpace(confirm) != d.Name {
		return usererr.New("confirm_mismatch")
	}
	return m.deleteLocked(ctx, d)
}

// deleteLocked is Delete for a caller holding m.mu. DeleteKept uses it
// once the database is exported (trash.go).
func (m *Manager) deleteLocked(ctx context.Context, d *store.Database) error {
	running := m.Status(ctx).Running
	twins, err := m.remoteTwins(ctx, d, running)
	if err != nil {
		return err
	}
	if running {
		if err := m.drop(ctx, d.Name, d.Username, twins...); err != nil {
			return err
		}
	}
	// The twins are gone, so a rule left behind lets nobody in: it is not a
	// reason to keep the database.
	if err := m.syncRemoteFirewall(ctx, d.Name, nil); err != nil {
		m.log.Warn("remove the firewall rules of a deleted database", "db", d.Name, "err", err)
	}
	if err := m.store.SetDBRemoteHosts(ctx, d.ID, nil); err != nil {
		return err
	}
	if err := m.store.DeleteDatabase(ctx, d.ID); err != nil {
		return err
	}
	if err := m.writeListenConf(ctx); err != nil {
		m.log.Warn("update the database server's listen setting", "err", err)
	}
	return nil
}

// Dump writes an SQL dump of a database to w, without stopping the site.
func (m *Manager) Dump(ctx context.Context, name string, w io.Writer) error {
	if err := validate.DBName(name); err != nil {
		return err
	}
	e := m.engine()
	args := []string{"--single-transaction", "--quick", "--routines", "--triggers", "--default-character-set=utf8mb4"}
	if e == MySQL {
		// Without GTID statements the dump also imports as a plain user
		// (see Import), and into MariaDB.
		args = append(args, "--set-gtid-purged=OFF")
	}
	return m.run.Pipe(ctx, nil, w, e.dumper(), append(args, name)...)
}

// importUserPrefix starts the name of the temporary account an import runs
// as. The panel's own users never have a dash in their name (see
// validate.DBName), so it can't be one of them. With a database name of at
// most 32 characters it fits MariaDB's 80-character limit; MySQL's is 32,
// see Manager.importUser.
const importUserPrefix = "nefo-import-"

// Import runs an SQL dump against a database. The dump may come from
// anywhere (an upload, another panel's backup, a backup found on a
// storage), so it is treated as hostile:
//
//   - it runs as a temporary account that may only use this database, not
//     as root: a dump that says USE other_db, CREATE DATABASE other_db or
//     INSERT INTO other_db.t is refused (see OtherDBError) instead of
//     writing into another database;
//   - the account has no global privilege, so it can't create a trigger,
//     view, routine or event that runs as another user. The DEFINER
//     clauses of the dump (a dump made with --routines --triggers, as Dump
//     makes them, has them) are rewritten to the account itself while the
//     dump streams in (see definerRewriter);
//   - the client runs no client commands (\! and the like) and reads no
//     local files (see clientSafety).
func (m *Manager) Import(ctx context.Context, name string, r io.Reader) error {
	if err := validate.DBName(name); err != nil {
		return err
	}
	if m.busy.Load() {
		return usererr.New("db_busy")
	}
	// Two imports into the same database would share the account. Other
	// database operations don't wait for an import.
	lock := m.importLock(name)
	lock.Lock()
	defer lock.Unlock()

	user := m.importUser(name)
	password := secure.String(32, secure.PasswordChars)
	// The account goes away (see dropImportUser) also when the import
	// fails or ctx is cancelled, so the cleanup gets a context of its own.
	defer func() {
		dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		m.dropImportUser(dctx, name, user)
	}()
	socket, err := m.createImportUser(ctx, name, user, password)
	if err != nil {
		return err
	}
	cnf, err := writeClientConf(user, password, socket)
	if err != nil {
		return err
	}
	defer os.Remove(cnf)
	e := m.engine()
	r = skipSandboxLine(r)
	if e == MySQL {
		r = newNoAutoCreateUser(r)
	}
	if m.fix != nil {
		// A dump from the other engine (a backup from before a switch):
		// its collation names.
		r = m.fix(r, e)
	}
	defs := newDefinerRewriter(r)
	// --defaults-file must come first. It also keeps a ~/.my.cnf of root
	// from replacing the account's user name or password.
	args := append([]string{"--defaults-file=" + cnf}, m.clientSafety(ctx, e)...)
	err = m.run.Pipe(ctx, defs, io.Discard, e.client(), append(args, "--default-character-set=utf8mb4", name)...)
	if n := defs.rewritten.Load(); n > 0 {
		m.log.Info("import: DEFINER clauses set to the import account", "db", name, "count", n)
	}
	return importError(name, err)
}

// sandboxLineRe is the first line newer mariadb-dump versions write. The
// mysql client and MariaDB's before 10.5.25 stop at it ("Unknown command
// '\-'"); the newer ones turn on the sandbox mode, which the panel asks for
// itself where the client has it (see clientSafety). So the line is left
// out.
var sandboxLineRe = regexp.MustCompile(`^/\*M?!999999\\- enable the sandbox mode \*/\r?\n?$`)

// skipSandboxLine returns r without MariaDB's sandbox line, if it starts
// with one. Its line ending stays, so the client's line numbers in an error
// ("at line 12") are still those of the file.
func skipSandboxLine(r io.Reader) io.Reader {
	br := bufio.NewReaderSize(r, 4096)
	line, err := br.ReadSlice('\n')
	if (err == nil || err == io.EOF) && sandboxLineRe.Match(line) {
		line = line[len(bytes.TrimRight(line, "\r\n")):]
	}
	return io.MultiReader(bytes.NewReader(bytes.Clone(line)), br)
}

// importLock returns the lock for imports into the database name.
func (m *Manager) importLock(name string) *sync.Mutex {
	m.importMu.Lock()
	defer m.importMu.Unlock()
	if m.imports == nil {
		m.imports = map[string]*sync.Mutex{}
	}
	l := m.imports[name]
	if l == nil {
		l = new(sync.Mutex)
		m.imports[name] = l
	}
	return l
}

// grantPattern returns a database name for GRANT ON `…`.*, where _ matches
// any character: escaped, an account gets shop_db only, and not also shopxdb
// (WordPress database names come from domains, with _ for . and -). Every
// GRANT on a database uses it; RepairGrants fixes those made before.
// Database names have no % (see validate.DBName).
func grantPattern(name string) string { return strings.ReplaceAll(name, "_", `\_`) }

// createImportUser creates the account an import runs as, with every
// privilege on the database name and nothing else, and returns the path of
// the server's socket. An account left by an import that crashed, or kept by
// dropImportUser, gets a new password, loses any other privilege (Nefo
// 0.24.1 and older gave it SET USER, SUPER or SET_ANY_DEFINER during an
// import) and is unlocked.
func (m *Manager) createImportUser(ctx context.Context, name, user, password string) (string, error) {
	out, err := m.sql(ctx, fmt.Sprintf(`CREATE USER IF NOT EXISTS '%[1]s'@'localhost' IDENTIFIED BY '%[2]s';
ALTER USER '%[1]s'@'localhost' IDENTIFIED BY '%[2]s';
REVOKE ALL PRIVILEGES, GRANT OPTION FROM '%[1]s'@'localhost';
GRANT ALL PRIVILEGES ON `+"`%[3]s`"+`.* TO '%[1]s'@'localhost';
SELECT @@socket;`, user, password, grantPattern(name)))
	if err != nil {
		return "", err
	}
	// MariaDB before 10.4 can't lock accounts, so nothing to undo there.
	_, _ = m.sql(ctx, fmt.Sprintf("ALTER USER '%s'@'localhost' ACCOUNT UNLOCK;", user))
	return strings.TrimSpace(out), nil
}

// dropImportUser removes the account after an import. The triggers, views,
// routines and events the dump created run as the account, though (see
// definerRewriter), and would fail without it. Then the account is kept,
// with the privileges on its database only and locked, so nobody can log
// in with it; the next import drops it when nothing uses it any more, and
// so does deleting the database.
func (m *Manager) dropImportUser(ctx context.Context, name, user string) {
	out, err := m.sql(ctx, fmt.Sprintf(`SELECT
 (SELECT COUNT(*) FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA = '%[1]s' AND DEFINER = '%[2]s@localhost') +
 (SELECT COUNT(*) FROM information_schema.VIEWS WHERE TABLE_SCHEMA = '%[1]s' AND DEFINER = '%[2]s@localhost') +
 (SELECT COUNT(*) FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA = '%[1]s' AND DEFINER = '%[2]s@localhost') +
 (SELECT COUNT(*) FROM information_schema.EVENTS WHERE EVENT_SCHEMA = '%[1]s' AND DEFINER = '%[2]s@localhost');`, name, user))
	if err == nil && strings.TrimSpace(out) == "0" {
		if _, err := m.sql(ctx, fmt.Sprintf("DROP USER IF EXISTS '%s'@'localhost';", user)); err != nil {
			m.log.Warn("drop the temporary import user", "user", user, "err", err)
		}
		return
	}
	// In use, or unknown: keep the account, without what only the import
	// needed.
	if _, err := m.sql(ctx, fmt.Sprintf("REVOKE ALL PRIVILEGES, GRANT OPTION FROM '%[1]s'@'localhost';\n"+
		"GRANT ALL PRIVILEGES ON `%[2]s`.* TO '%[1]s'@'localhost';", user, grantPattern(name))); err != nil {
		m.log.Warn("take the privileges of the import user back", "user", user, "err", err)
		return
	}
	_, _ = m.sql(ctx, fmt.Sprintf("ALTER USER '%s'@'localhost' ACCOUNT LOCK;", user))
	m.log.Info("kept the import user, as objects in the database run as it", "user", user, "db", name)
}

// writeClientConf writes a client option file with an account's
// credentials (the import account's, a database user's), readable by root
// only, and returns its path. The password is never on the command line or
// in the environment, where other users of the server could read it.
func writeClientConf(user, password, socket string) (string, error) {
	// The password goes in double quotes: unquoted, a # starts a comment
	// anywhere on the line, and validate.DBPassword allows #. The panel's
	// passwords hold no quote, backslash or line break, which the quotes
	// would not keep as they are.
	if strings.ContainsAny(password, "\"\\\r\n") || strings.ContainsAny(user, "\"\\\r\n#' ") {
		return "", errors.New("the account's name or password can't be written to a client option file")
	}
	f, err := os.CreateTemp("", "nefo-import-*.cnf") // mode 0600
	if err != nil {
		return "", err
	}
	s := fmt.Sprintf("[client]\nuser=%s\npassword=\"%s\"\n", user, password)
	// With --defaults-file the client reads no other option file, such as
	// the client settings in /etc/mysql, so this one names the socket the
	// server really uses.
	if strings.HasPrefix(socket, "/") && !strings.ContainsAny(socket, "\r\n#\\") {
		s += "socket=" + socket + "\n"
	}
	_, err = f.WriteString(s)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

var (
	// ERROR 1044 (42000) at line 22: Access denied for user 'u'@'localhost' to database 'other'
	dbDeniedRe = regexp.MustCompile(`ERROR 1044 \([0-9A-Z]+\)[^\n]*? to database '([^'\n]+)'`)
	// ERROR 1142 (42000) at line 9: INSERT command denied to user 'u'@'localhost' for table `other`.`t`
	tableDeniedRe = regexp.MustCompile("ERROR 1142 \\([0-9A-Z]+\\)[^\\n]*? for table `([^`\\n]+)`\\.")
)

// OtherDBError means a dump uses a database other than the one it is
// imported into. errors.As finds a *usererr.Error in it, for the API; a job
// log shows the English sentence.
type OtherDBError struct {
	DB   string // the other database
	Into string // the database the dump was imported into
	ue   *usererr.Error
}

func (e *OtherDBError) Error() string {
	return fmt.Sprintf("the SQL file uses another database, %s, but Nefo imports only into the chosen database (%s): "+
		"remove its CREATE DATABASE and USE lines (or export the database again without --databases), "+
		"and make sure no table name starts with another database's name", e.DB, e.Into)
}

func (e *OtherDBError) Unwrap() error { return e.ue }

var (
	// What the clients say when they refuse a client command (see
	// clientSafety): --binary-mode, MariaDB's --sandbox, MySQL's
	// --skip-system-command.
	//	ERROR at line 2: Unknown command '\!'.
	clientCommandRe = regexp.MustCompile(`ERROR at line ([0-9]+): (?:Unknown command '\\.'|Not allowed in the sandbox mode|'system' command received)`)
	// LOAD DATA LOCAL INFILE with --local-infile=0: MariaDB (4166, 1148
	// before 10.5), MySQL's server (3948) and client (2068).
	//	ERROR 4166 (HY000) at line 5: The used command is not allowed because the MariaDB server or client has disabled the local infile capability
	localInfileRe = regexp.MustCompile(`ERROR (?:4166|1148|3948|2068) \([0-9A-Z]+\) at line ([0-9]+)`)
)

// RefusedError means a dump holds something an import does not do: a
// command of the client (\! runs a shell command, source reads a file…) or
// LOAD DATA LOCAL INFILE, which copies a file of the server into a table.
// errors.As finds a *usererr.Error in it (import_client_command or
// import_local_infile, with the line as detail), for the API; a job log
// shows the English sentence.
type RefusedError struct {
	Line string
	ue   *usererr.Error
}

func (e *RefusedError) Error() string {
	if e.ue.Code == "import_local_infile" {
		return fmt.Sprintf("line %s of the SQL file loads a file of this server into a table (LOAD DATA LOCAL INFILE), "+
			"which Nefo does not allow in an import: remove that statement and import the file again", e.Line)
	}
	return fmt.Sprintf("line %s of the SQL file is a command of the mysql client (a line starting with a backslash, such as \\! or \\.), "+
		"not SQL, and Nefo does not run such commands in an import: remove that line and import the file again", e.Line)
}

func (e *RefusedError) Unwrap() error { return e.ue }

// importError explains a failed import. A refused client command or local
// file becomes a RefusedError, the server refusing another database an
// OtherDBError; any other error keeps the client's own message.
func importError(name string, err error) error {
	var re *run.Error
	if err == nil || !errors.As(err, &re) {
		return err
	}
	for code, rx := range map[string]*regexp.Regexp{"import_client_command": clientCommandRe, "import_local_infile": localInfileRe} {
		if mm := rx.FindStringSubmatch(re.Output); mm != nil {
			return &RefusedError{Line: mm[1], ue: &usererr.Error{Code: code, Detail: mm[1]}}
		}
	}
	for _, rx := range []*regexp.Regexp{dbDeniedRe, tableDeniedRe} {
		if mm := rx.FindStringSubmatch(re.Output); mm != nil && mm[1] != name {
			return &OtherDBError{DB: mm[1], Into: name, ue: &usererr.Error{Code: "import_other_db", Detail: mm[1]}}
		}
	}
	return err
}

// Reset empties a database before a backup is restored into it: the
// database is dropped and created again, and its user keeps access.
func (m *Manager) Reset(ctx context.Context, name string) error {
	if err := m.ready(ctx); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	d, err := m.store.DatabaseByName(ctx, name)
	if err != nil {
		return err
	}
	if validate.DBName(d.Name) != nil || validate.DBName(d.Username) != nil {
		return fmt.Errorf("invalid database name %q", d.Name)
	}
	_, err = m.sql(ctx, fmt.Sprintf("DROP DATABASE IF EXISTS `%[1]s`;\n"+
		"CREATE DATABASE `%[1]s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;\n"+
		"GRANT ALL PRIVILEGES ON `%[3]s`.* TO '%[2]s'@'localhost';", d.Name, d.Username, grantPattern(d.Name)))
	return err
}

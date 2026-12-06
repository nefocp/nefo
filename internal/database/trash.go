package database

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/dbtrash"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
	"github.com/nefocp/nefo/internal/validate"
)

// Deleting a database keeps a copy first (see package dbtrash): DeleteKept
// exports it with the engine's dump program, as an upgrade does (routines,
// triggers and events included), notes its user, password and grants, and
// only then drops it as Delete does. If the export fails, nothing is
// dropped. RestoreDeleted creates the database and its user again and
// imports the export as the Databases page imports a file.
//
// The copy is the database as it was when its export began: the website
// keeps running meanwhile (the export uses --single-transaction), and what
// it writes after that point goes with the database.

// SetTrash makes deleted databases go to t, which PostgreSQL's manager
// shares (see api.New).
func (m *Manager) SetTrash(t *dbtrash.Trash) { m.trash = t }

// CheckKeep returns why a copy of the database can't be kept before it is
// deleted (a usererr), or nil: the server must run, and the trash's disk
// must have room for the export. confirm must equal the name. A database
// the server no longer has needs no room: DeleteKept then only forgets it.
func (m *Manager) CheckKeep(ctx context.Context, id int64, confirm string) error {
	if m.busy.Load() {
		return usererr.New("db_busy")
	}
	d, err := m.store.DatabaseByID(ctx, id)
	if err != nil {
		return err
	}
	if strings.TrimSpace(confirm) != d.Name {
		return usererr.New("confirm_mismatch")
	}
	if validate.DBName(d.Name) != nil || validate.DBName(d.Username) != nil {
		return fmt.Errorf("invalid database name %q", d.Name)
	}
	if !m.Status(ctx).Running {
		return usererr.New("db_trash_not_running", m.engine().Name())
	}
	size, exists, err := m.dbSize(ctx, d.Name)
	if err != nil || !exists {
		return err
	}
	return m.trash.CheckSpace(size)
}

// dbSize returns the size of a database's tables and indexes, and whether
// the server has the database.
func (m *Manager) dbSize(ctx context.Context, name string) (int64, bool, error) {
	fresh := ""
	if m.engine() == MySQL {
		fresh = "SET SESSION information_schema_stats_expiry = 0;\n"
	}
	out, err := m.sql(ctx, fmt.Sprintf(fresh+"SELECT (SELECT COUNT(*) FROM information_schema.SCHEMATA s WHERE s.SCHEMA_NAME = %[1]s), "+
		"(SELECT COALESCE(SUM(t.DATA_LENGTH + t.INDEX_LENGTH), 0) FROM information_schema.TABLES t WHERE t.TABLE_SCHEMA = %[1]s);", sqlString(name)))
	if err != nil {
		return 0, false, err
	}
	f := strings.Fields(out)
	if len(f) != 2 {
		return 0, false, fmt.Errorf("unexpected answer from %s: %q", m.engine().Name(), out)
	}
	size, _ := strconv.ParseInt(f[1], 10, 64)
	return size, f[0] != "0", nil
}

// DeleteKept exports a database into the trash, then drops it with its
// user, its remote access and the import account, as Delete does. It
// returns the trash entry's ID ("" when the server no longer had the
// database, which is then only forgotten). Callers check RestartPending
// afterwards, as for Delete. site is the website being deleted with the
// database (its record, and so the link, is gone by then); nil takes the
// website from the database's record.
func (m *Manager) DeleteKept(ctx context.Context, id int64, confirm string, site *store.Site, lg Logger) (string, error) {
	if err := m.CheckKeep(ctx, id, confirm); err != nil {
		return "", err
	}
	d, err := m.store.DatabaseByID(ctx, id)
	if err != nil {
		return "", err
	}
	e := m.engine()
	st := m.Status(ctx)
	size, exists, err := m.dbSize(ctx, d.Name)
	if err != nil {
		return "", err
	}
	if !exists {
		lg.Logf("%s has no database called %s any more, so there is nothing to keep: the panel only forgets it.", e.Name(), d.Name)
		m.mu.Lock()
		defer m.mu.Unlock()
		return "", m.deleteLocked(ctx, d)
	}
	dir, tid, err := m.trash.Create(store.EngineMySQL, d.Name, time.Now())
	if err != nil {
		return "", err
	}
	lg.Logf("Exporting %s (%s of data) to %s", d.Name, mbText(size), dir)
	fileSize, err := m.dumpOne(ctx, e, d.Name, filepath.Join(dir, dbtrash.DataFile))
	if err != nil {
		m.trash.Abort(dir)
		return "", fmt.Errorf("the export of %s failed, so it was not deleted: %w", d.Name, err)
	}
	mf := &dbtrash.Manifest{
		Engine: store.EngineMySQL, Server: strings.TrimSpace(e.Name() + " " + st.Version),
		Name: d.Name, User: d.Username, Password: d.Password,
		Deleted: time.Now().UTC(), DataSize: size, File: dbtrash.DataFile,
	}
	if cs, err := m.schemaCharsets(ctx, e, []string{d.Name}); err == nil {
		c := cs[d.Name]
		mf.Charset, mf.Collation = c[0], c[1]
	}
	if site == nil && d.SiteID != 0 {
		site, _ = m.store.SiteByID(ctx, d.SiteID)
	}
	if site != nil {
		mf.SiteID, mf.SiteDomain = site.ID, site.Domain
	}
	mf.RemoteHosts, _ = m.store.DBRemoteHosts(ctx, d.ID)
	mf.Grants = m.accountGrants(ctx, d.Username, mf.RemoteHosts)
	if err := m.trash.Commit(dir, mf); err != nil {
		m.trash.Abort(dir)
		return "", fmt.Errorf("the copy of %s could not be saved, so it was not deleted: %w", d.Name, err)
	}
	lg.Logf("Saved the copy (%s)", mbText(fileSize))

	m.mu.Lock()
	defer m.mu.Unlock()
	// Another deletion may have taken it meanwhile.
	if d, err = m.store.DatabaseByID(ctx, id); err != nil {
		m.trash.Abort(dir)
		return "", err
	}
	if err := m.deleteLocked(ctx, d); err != nil {
		m.trash.Abort(dir)
		return "", err
	}
	lg.Logf("Deleted the database %s and its user", d.Name)
	return tid, nil
}

// accountGrants returns SHOW GRANTS of the database user on localhost and
// on its remote addresses, without credentials.
func (m *Manager) accountGrants(ctx context.Context, user string, remote []string) []string {
	hosts := []string{"localhost"}
	for _, h := range remote {
		hosts = append(hosts, mariaHost(h))
	}
	var out []string
	for _, h := range hosts {
		res, err := m.sql(ctx, "SHOW GRANTS FOR "+sqlString(user)+"@"+sqlString(h)+";")
		if err != nil {
			continue // a remote twin that went missing
		}
		for _, g := range strings.Split(res, "\n") {
			if g = strings.TrimSpace(grantAuthRe.ReplaceAllString(strings.TrimSpace(g), "$2")); g != "" {
				out = append(out, g)
			}
		}
	}
	return out
}

// charsetRe matches character set and collation names.
var charsetRe = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

// RestoreDeleted creates a deleted database again from the trash entry
// trashID: the database with its old character set, its user with the
// password it had (a new one when the panel did not know it, which the log
// says), the link to its website if the website still exists, and the
// export, imported as the Databases page imports a file. The entry is
// deleted once that worked; if anything fails, what was created is dropped
// again and the entry stays. Remote access and grants other than the
// user's own database are not given again: the log lists them.
func (m *Manager) RestoreDeleted(ctx context.Context, trashID string, lg Logger) (*store.Database, error) {
	if err := m.CheckRestore(ctx, trashID); err != nil {
		return nil, err
	}
	mf, data, release, err := m.trash.Get(trashID)
	if err != nil {
		return nil, err
	}
	defer release()
	password, newPassword := mf.Password, false
	if validate.DBPassword(password) != nil {
		password, newPassword = NewPassword(), true
	}
	lg.Logf("Creating the database %s and its user %s", mf.Name, mf.User)
	d, err := m.createRestored(ctx, mf, password)
	if err != nil {
		return nil, err
	}
	undo := func() {
		bg := context.WithoutCancel(ctx)
		m.mu.Lock()
		defer m.mu.Unlock()
		m.drop(bg, d.Name, d.Username)
		m.store.DeleteDatabase(bg, d.ID)
	}
	lg.Logf("Importing the copy made on %s (%s)", mf.Deleted.Local().Format("2006-01-02 15:04"), mbText(mf.FileSize))
	r, done, err := gunzipFile(data)
	if err != nil {
		undo()
		return nil, err
	}
	err = m.Import(ctx, d.Name, r)
	done()
	if err != nil {
		undo()
		return nil, fmt.Errorf("the import failed, so %s was removed again (the copy is kept): %w", d.Name, err)
	}
	if newPassword {
		lg.Logf("The panel did not know the old password of %s: it has a new one. Show it with Show login, and put it in the website's settings.", d.Username)
	} else {
		lg.Logf("The user %s has its old password again.", d.Username)
	}
	if d.SiteID != 0 {
		lg.Logf("The database belongs to %s again.", mf.SiteDomain)
	} else if mf.SiteDomain != "" {
		lg.Logf("The website %s no longer exists, so the database belongs to no website.", mf.SiteDomain)
	}
	if len(mf.RemoteHosts) > 0 {
		lg.Logf("Remote access was allowed from %s. It was not turned on again: open Remote access to allow these addresses again.", strings.Join(mf.RemoteHosts, ", "))
	}
	for _, g := range extraGrants(mf) {
		lg.Logf("Not given again, as it may concern other databases: %s", g)
	}
	if err := m.trash.Removed(trashID); err != nil {
		lg.Logf("Warning: the copy could not be deleted: %v", err)
	}
	return d, nil
}

// CheckRestore returns why the trash entry trashID can't be restored now
// (a usererr), or nil: the server must run, the database's and its user's
// names must be free, and the data directory's disk must have room.
func (m *Manager) CheckRestore(ctx context.Context, trashID string) error {
	if err := m.ready(ctx); err != nil {
		return err
	}
	if !m.Status(ctx).Running {
		return ErrNotRunning
	}
	mf, _, release, err := m.trash.Get(trashID)
	if err != nil {
		return err
	}
	release()
	if mf.Engine != store.EngineMySQL {
		return store.ErrNotFound
	}
	if validate.DBName(mf.Name) != nil || validate.DBName(mf.User) != nil {
		return fmt.Errorf("invalid database name %q", mf.Name)
	}
	if err := m.namesFree(ctx, mf); err != nil {
		return err
	}
	need := (dbtrash.NeedBytes(mf.DataSize) + (1 << 20) - 1) >> 20
	if free := m.free(existingParent(m.dataDirPath())); free >= 0 && free < need {
		return usererr.New("db_disk_space", fmt.Sprintf("%d MB, %d MB", need, free))
	}
	return nil
}

// namesFree returns db_trash_taken when the panel or the server has a
// database or a user with the name of the entry's database or user.
func (m *Manager) namesFree(ctx context.Context, mf *dbtrash.Manifest) error {
	for _, n := range []string{mf.Name, mf.User} {
		if taken, err := m.store.DBNameTaken(ctx, n); err != nil {
			return err
		} else if taken {
			return usererr.New("db_trash_taken", n)
		}
	}
	out, err := m.sql(ctx, fmt.Sprintf(`SELECT
 (SELECT COUNT(*) FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = '%[1]s') +
 (SELECT COUNT(*) FROM mysql.user WHERE User = '%[1]s' OR User = '%[2]s');`, mf.Name, mf.User))
	if err != nil {
		return err
	}
	if strings.TrimSpace(out) != "0" {
		return usererr.New("db_trash_taken", mf.Name)
	}
	return nil
}

// createRestored creates the database of a trash entry, its user and the
// panel's record, as Create does. The name must be free again.
func (m *Manager) createRestored(ctx context.Context, mf *dbtrash.Manifest, password string) (*store.Database, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.namesFree(ctx, mf); err != nil {
		return nil, err
	}
	charset := "CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci"
	own := ""
	if charsetRe.MatchString(mf.Charset) && charsetRe.MatchString(mf.Collation) {
		own = "CHARACTER SET " + mf.Charset + " COLLATE " + mf.Collation
	}
	create := func(cs string) error {
		_, err := m.sql(ctx, fmt.Sprintf("CREATE DATABASE `%s` %s;", mf.Name, cs))
		return err
	}
	// A collation of the other engine (a copy made before a switch) falls
	// back to the panel's default; the tables keep their own.
	if own == "" || create(own) != nil {
		if err := create(charset); err != nil {
			return nil, err
		}
	}
	if _, err := m.sql(ctx, fmt.Sprintf("CREATE USER '%[1]s'@'localhost' IDENTIFIED BY '%[2]s';\n"+
		"GRANT ALL PRIVILEGES ON `%[3]s`.* TO '%[1]s'@'localhost';", mf.User, password, grantPattern(mf.Name))); err != nil {
		m.drop(context.WithoutCancel(ctx), mf.Name, mf.User)
		return nil, err
	}
	d := &store.Database{Name: mf.Name, Username: mf.User, Password: password}
	if mf.SiteID != 0 {
		if site, err := m.store.SiteByID(ctx, mf.SiteID); err == nil && site.Domain == mf.SiteDomain {
			d.SiteID = site.ID
		}
	}
	if err := m.store.CreateDatabase(ctx, d); err != nil {
		m.drop(context.WithoutCancel(ctx), mf.Name, mf.User)
		return nil, err
	}
	return d, nil
}

// extraGrants returns the grants of a trash entry that RestoreDeleted does
// not give again: everything but USAGE and the user's privileges on its
// own database, on localhost (remote access is listed on its own).
func extraGrants(mf *dbtrash.Manifest) []string {
	var out []string
	for _, g := range mf.Grants {
		if !grantTo(g, mf.User, "localhost") {
			continue // a remote twin's
		}
		on, _, ok := strings.Cut(strings.TrimPrefix(g, "GRANT "), " TO ")
		if !ok {
			continue
		}
		switch {
		case strings.HasPrefix(on, "USAGE ON *.*"):
		case on == "ALL PRIVILEGES ON `"+grantPattern(mf.Name)+"`.*", on == "ALL PRIVILEGES ON `"+mf.Name+"`.*":
		default:
			out = append(out, strings.TrimSuffix(g, ";"))
		}
	}
	return out
}

// grantTo reports whether a SHOW GRANTS line is for user@host, as MariaDB
// ('user'@'host') or MySQL (`user`@`host`) writes it.
func grantTo(g, user, host string) bool {
	_, to, ok := strings.Cut(g, " TO ")
	if !ok {
		return false
	}
	to = strings.TrimSuffix(strings.TrimSpace(to), ";")
	if i := strings.Index(to, " WITH "); i >= 0 {
		to = to[:i]
	}
	for _, q := range []string{"'", "`"} {
		if to == q+user+q+"@"+q+host+q {
			return true
		}
	}
	return false
}

// mbText is a size for a job log: "12 MB", "300 KB".
func mbText(n int64) string {
	if n < 1<<20 {
		return strconv.FormatInt((n+1023)>>10, 10) + " KB"
	}
	return strconv.FormatInt(n>>20, 10) + " MB"
}

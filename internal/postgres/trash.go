package postgres

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/dbtrash"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
	"github.com/nefocp/nefo/internal/validate"
)

// Deleting a PostgreSQL database keeps a copy first, as for MariaDB (see
// package dbtrash): DeleteKept exports it with pg_dump as its own role (as
// Export does: no owner, no privileges), then drops it as Delete does.
// RestoreDeleted creates the role with its password and the database again
// and imports the copy as that role, in one transaction.

// SetTrash makes deleted databases go to t, which the MariaDB manager
// shares (see api.New).
func (m *Manager) SetTrash(t *dbtrash.Trash) { m.trash = t }

// CheckKeep returns why a copy of the database can't be kept before it is
// deleted (a usererr), or nil: PostgreSQL must run, and the trash's disk
// must have room for the export. confirm must equal the name.
func (m *Manager) CheckKeep(ctx context.Context, id int64, confirm string) error {
	d, err := m.store.PGDatabaseByID(ctx, id)
	if err != nil {
		return err
	}
	if strings.TrimSpace(confirm) != d.Name {
		return usererr.New("confirm_mismatch")
	}
	c, err := m.ready(ctx)
	if err != nil {
		return usererr.New("db_trash_not_running", "PostgreSQL")
	}
	size, exists, err := m.dbSize(ctx, c, d.Name)
	if err != nil || !exists {
		return err
	}
	return m.trash.CheckSpace(size)
}

// dbSize returns a database's size, and whether the cluster has it.
func (m *Manager) dbSize(ctx context.Context, c cluster, name string) (int64, bool, error) {
	lit, err := literal(name)
	if err != nil {
		return 0, false, err
	}
	out, err := m.sql(ctx, c, "postgres", "SELECT pg_database_size(oid) FROM pg_database WHERE datname = "+lit+";\n")
	if err != nil {
		return 0, false, err
	}
	out = strings.TrimSpace(out)
	if out == "" {
		return 0, false, nil
	}
	n, err := strconv.ParseInt(out, 10, 64)
	return n, err == nil, err
}

// DeleteKept exports a database into the trash, then drops it with its role
// and its remote access, as Delete does. It returns the trash entry's ID
// ("" when the cluster no longer had the database, which is then only
// forgotten). Callers check RestartPending afterwards, as for Delete.
func (m *Manager) DeleteKept(ctx context.Context, id int64, confirm string, site *store.Site, lg Logger) (string, error) {
	if err := m.CheckKeep(ctx, id, confirm); err != nil {
		return "", err
	}
	d, err := m.store.PGDatabaseByID(ctx, id)
	if err != nil {
		return "", err
	}
	c, err := m.ready(ctx)
	if err != nil {
		return "", err
	}
	size, exists, err := m.dbSize(ctx, c, d.Name)
	if err != nil {
		return "", err
	}
	if !exists {
		lg.Logf("PostgreSQL has no database called %s any more, so there is nothing to keep: the panel only forgets it.", d.Name)
		m.mu.Lock()
		defer m.mu.Unlock()
		return "", m.deleteLocked(ctx, d, c, true)
	}
	dir, tid, err := m.trash.Create(store.EnginePostgres, d.Name, time.Now())
	if err != nil {
		return "", err
	}
	lg.Logf("Exporting %s (%s) to %s", d.Name, sizeText(uint64(size)), dir)
	if err := m.dumpTo(ctx, d.Name, filepath.Join(dir, dbtrash.DataFile)); err != nil {
		m.trash.Abort(dir)
		return "", fmt.Errorf("the export of %s failed, so it was not deleted: %w", d.Name, err)
	}
	mf := &dbtrash.Manifest{
		Engine: store.EnginePostgres, Server: "PostgreSQL " + m.Status(ctx).Version,
		Name: d.Name, User: d.Username, Password: d.Password, Charset: "UTF8", Collation: "C.UTF-8",
		Deleted: time.Now().UTC(), DataSize: size, File: dbtrash.DataFile,
	}
	if site == nil && d.SiteID != 0 {
		site, _ = m.store.SiteByID(ctx, d.SiteID)
	}
	if site != nil {
		mf.SiteID, mf.SiteDomain = site.ID, site.Domain
	}
	mf.RemoteHosts, _ = m.store.PGRemoteHosts(ctx, d.ID)
	if err := m.trash.Commit(dir, mf); err != nil {
		m.trash.Abort(dir)
		return "", fmt.Errorf("the copy of %s could not be saved, so it was not deleted: %w", d.Name, err)
	}
	lg.Logf("Saved the copy (%s)", sizeText(uint64(mf.FileSize)))

	m.mu.Lock()
	defer m.mu.Unlock()
	if d, err = m.store.PGDatabaseByID(ctx, id); err != nil {
		m.trash.Abort(dir)
		return "", err
	}
	if err := m.deleteLocked(ctx, d, c, true); err != nil {
		m.trash.Abort(dir)
		return "", err
	}
	lg.Logf("Deleted the database %s and its role", d.Name)
	return tid, nil
}

// dumpTo writes Dump's output, gzipped, to a new file at path (0600).
func (m *Manager) dumpTo(ctx context.Context, name, path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(f, 256<<10)
	gz, _ := gzip.NewWriterLevel(bw, gzip.BestSpeed)
	err = m.Dump(ctx, name, gz)
	if cerr := gz.Close(); err == nil {
		err = cerr
	}
	if ferr := bw.Flush(); err == nil {
		err = ferr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// RestoreDeleted creates a deleted database again from the trash entry
// trashID: its role with the password it had (a new one when the panel did
// not know it, which the log says), the database owned by it, the link to
// its website if the website still exists, and the copy, imported as the
// role in one transaction. The entry is deleted once that worked; if
// anything fails, what was created is dropped again and the entry stays.
// Remote access is not turned on again: the log says from where it was.
func (m *Manager) RestoreDeleted(ctx context.Context, trashID string, lg Logger) (*store.Database, error) {
	if err := m.CheckRestore(ctx, trashID); err != nil {
		return nil, err
	}
	c, err := m.ready(ctx)
	if err != nil {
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
	lg.Logf("Creating the role %s and the database %s", mf.User, mf.Name)
	d, err := m.createRestored(ctx, c, mf, password)
	if err != nil {
		return nil, err
	}
	undo := func() {
		bg := context.WithoutCancel(ctx)
		m.mu.Lock()
		defer m.mu.Unlock()
		m.drop(bg, c, d.Name, d.Username)
		m.store.DeleteDatabase(bg, d.ID)
	}
	lg.Logf("Importing the copy made on %s (%s)", mf.Deleted.Local().Format("2006-01-02 15:04"), sizeText(uint64(mf.FileSize)))
	f, err := os.Open(data)
	if err != nil {
		undo()
		return nil, err
	}
	gz, err := gzip.NewReader(bufio.NewReaderSize(f, 256<<10))
	if err != nil {
		f.Close()
		undo()
		return nil, err
	}
	err = m.Import(ctx, d.Name, gz)
	gz.Close()
	f.Close()
	if err != nil {
		undo()
		return nil, fmt.Errorf("the import failed, so %s was removed again (the copy is kept): %w", d.Name, err)
	}
	if newPassword {
		lg.Logf("The panel did not know the old password of %s: it has a new one. Show it with Show login, and put it in the application's settings.", d.Username)
	} else {
		lg.Logf("The role %s has its old password again.", d.Username)
	}
	if d.SiteID != 0 {
		lg.Logf("The database belongs to %s again.", mf.SiteDomain)
	} else if mf.SiteDomain != "" {
		lg.Logf("The website %s no longer exists, so the database belongs to no website.", mf.SiteDomain)
	}
	if len(mf.RemoteHosts) > 0 {
		lg.Logf("Remote access was allowed from %s. It was not turned on again: open Remote access to allow these addresses again.", strings.Join(mf.RemoteHosts, ", "))
	}
	if err := m.trash.Removed(trashID); err != nil {
		lg.Logf("Warning: the copy could not be deleted: %v", err)
	}
	return d, nil
}

// CheckRestore returns why the trash entry trashID can't be restored now
// (a usererr), or nil: PostgreSQL must run, the database's and its role's
// names must be free, and the data's disk must have room.
func (m *Manager) CheckRestore(ctx context.Context, trashID string) error {
	c, err := m.ready(ctx)
	if err != nil {
		return err
	}
	mf, _, release, err := m.trash.Get(trashID)
	if err != nil {
		return err
	}
	release()
	if mf.Engine != store.EnginePostgres {
		return store.ErrNotFound
	}
	if checkName(mf.Name) != nil || checkName(mf.User) != nil {
		return fmt.Errorf("invalid database name %q", mf.Name)
	}
	if err := m.namesFree(ctx, c, mf); err != nil {
		return err
	}
	need := dbtrash.NeedBytes(mf.DataSize)
	if free, ferr := m.freeBytes(existingDir(m.dataDir)); ferr == nil && int64(free) < need {
		return usererr.New("db_disk_space", fmt.Sprintf("%d MB, %d MB", (need+(1<<20)-1)>>20, free>>20))
	}
	return nil
}

// namesFree returns db_trash_taken when the panel or the cluster has a
// database or a role with the name of the entry's database or role.
func (m *Manager) namesFree(ctx context.Context, c cluster, mf *dbtrash.Manifest) error {
	for _, n := range []string{mf.Name, mf.User} {
		if taken, err := m.store.DBNameTaken(ctx, n); err != nil {
			return err
		} else if taken {
			return usererr.New("db_trash_taken", n)
		}
	}
	name, _ := literal(mf.Name) // checked
	user, _ := literal(mf.User)
	out, err := m.sql(ctx, c, "postgres", fmt.Sprintf(
		"SELECT (SELECT count(*) FROM pg_database WHERE datname = %s) + (SELECT count(*) FROM pg_roles WHERE rolname IN (%s, %s));\n", name, name, user))
	if err != nil {
		return err
	}
	if strings.TrimSpace(out) != "0" {
		return usererr.New("db_trash_taken", mf.Name)
	}
	return nil
}

// createRestored creates the role and the database of a trash entry and
// the panel's record, as Create does. The name must be free again.
func (m *Manager) createRestored(ctx context.Context, c cluster, mf *dbtrash.Manifest, password string) (*store.Database, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.namesFree(ctx, c, mf); err != nil {
		return nil, err
	}
	role, err := roleSQL(mf.User, password)
	if err != nil {
		return nil, err
	}
	db, err := databaseSQL(mf.Name, mf.User)
	if err != nil {
		return nil, err
	}
	undo := func() { m.drop(context.WithoutCancel(ctx), c, mf.Name, mf.User) }
	if _, err := m.sql(ctx, c, "postgres", role+db); err != nil {
		undo()
		return nil, err
	}
	if err := m.ownSchema(ctx, c, mf.Name, mf.User); err != nil {
		undo()
		return nil, err
	}
	d := &store.Database{Name: mf.Name, Username: mf.User, Password: password, Engine: store.EnginePostgres}
	if mf.SiteID != 0 {
		if site, err := m.store.SiteByID(ctx, mf.SiteID); err == nil && site.Domain == mf.SiteDomain {
			d.SiteID = site.ID
		}
	}
	if err := m.store.CreateDatabase(ctx, d); err != nil {
		undo()
		if errors.Is(err, store.ErrConflict) {
			return nil, usererr.New("db_trash_taken", mf.Name)
		}
		return nil, err
	}
	return d, nil
}

// existingDir returns path or its nearest folder that exists.
func existingDir(path string) string {
	for p := path; ; p = filepath.Dir(p) {
		if _, err := os.Stat(p); err == nil || p == filepath.Dir(p) {
			return p
		}
	}
}

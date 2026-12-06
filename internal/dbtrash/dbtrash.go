// Package dbtrash keeps the databases the panel deletes for a while, so a
// deletion can be undone (aaPanel calls it the database recycle bin).
//
// Before the database package (MariaDB, MySQL) or the postgres package
// drops a database, it exports the database into a new folder of Dir, a
// gzipped SQL file, and writes manifest.json last: the database's name, its
// user and password (the panel's own record of it, which the panel's
// database also holds), the server it came from, its website and what its
// user was allowed. A folder without a manifest is an export that did not
// finish; it is not listed, and pruned after two days.
//
// The folders are readable by root only. They are kept for a number of days
// (a setting, DefaultDays), then Prune deletes them; the maintenance loop
// runs it every hour. Restoring one creates the database and its user
// again and imports the file, as an import from the Databases page does:
// the file is treated as hostile there anyway.
package dbtrash

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
	"github.com/nefocp/nefo/internal/validate"
)

// DefaultDir is where the deleted databases are kept, next to the dumps an
// upgrade or a switch of the database server keeps (db-server).
const DefaultDir = "/var/backups/panel/db-deleted"

// How long a deleted database is kept, in days: the setting SettingDays,
// DefaultDays while it is not set.
const (
	SettingDays = "db_trash_days"
	DefaultDays = 7
	MinDays     = 1
	MaxDays     = 90
)

// Engines of an entry, as store.Database.Engine names them.
const (
	EngineMySQL    = store.EngineMySQL    // MariaDB or MySQL
	EnginePostgres = store.EnginePostgres // PostgreSQL
)

// DataFile is the export in an entry's folder.
const DataFile = "data.sql.gz"

// margin is the free space an export leaves on the disk at least, besides
// the export itself: a full disk stops the database server too.
const margin = 100 << 20

// Manifest describes a deleted database (manifest.json).
type Manifest struct {
	Version int    `json:"version"` // 1
	Engine  string `json:"engine"`  // EngineMySQL or EnginePostgres
	Server  string `json:"server"`  // "MariaDB 10.11.14", "PostgreSQL 16"
	Name    string `json:"name"`
	User    string `json:"user"`
	// Password is the user's, as the panel kept it; "" when it did not
	// know it (the restore then makes a new one).
	Password  string `json:"password,omitempty"`
	Charset   string `json:"charset,omitempty"`
	Collation string `json:"collation,omitempty"`
	// The website the database belonged to, when it did.
	SiteID     int64  `json:"site_id,omitempty"`
	SiteDomain string `json:"site_domain,omitempty"`
	// RemoteHosts were allowed to connect from other machines. A restore
	// does not open them again by itself.
	RemoteHosts []string `json:"remote_hosts,omitempty"`
	// Grants are SHOW GRANTS of the user's accounts (MariaDB and MySQL).
	Grants   []string  `json:"grants,omitempty"`
	Deleted  time.Time `json:"deleted"`
	DataSize int64     `json:"data_size"` // the database's size on its server
	File     string    `json:"file"`
	FileSize int64     `json:"file_size"`
}

// Entry is a deleted database, for the Databases page. It holds no secret:
// read-only API keys may list it.
type Entry struct {
	ID          string    `json:"id"` // the folder's name
	Engine      string    `json:"engine"`
	Server      string    `json:"server"`
	Name        string    `json:"name"`
	User        string    `json:"user"`
	SiteDomain  string    `json:"site_domain,omitempty"`
	RemoteHosts int       `json:"remote_hosts"`
	Deleted     time.Time `json:"deleted"`
	Expires     time.Time `json:"expires"`
	Size        int64     `json:"size"`      // the export's size on disk
	DataSize    int64     `json:"data_size"` // the database's size before
}

// Trash is the folder of deleted databases.
type Trash struct {
	Dir string
	// FreeBytes returns the space available at a path (tests replace it).
	FreeBytes func(path string) (uint64, error)

	mu    sync.Mutex
	inUse map[string]bool // entries a restore or a removal is working on
}

// New returns the trash in DefaultDir.
func New() *Trash { return &Trash{Dir: DefaultDir, FreeBytes: freeBytes} }

// idRe matches the folders: when, the engine, the database's name, and a
// number when two were deleted in the same second.
var idRe = regexp.MustCompile(`^([0-9]{8}-[0-9]{6})-(mysql|postgresql)-([a-z][a-z0-9_]{0,31})(-[2-9])?$`)

// ValidID reports whether id can name an entry.
func ValidID(id string) bool { return idRe.MatchString(id) }

// ParseID returns the engine and the database's name an entry's ID holds.
func ParseID(id string) (engine, name string, ok bool) {
	m := idRe.FindStringSubmatch(id)
	if m == nil {
		return "", "", false
	}
	return m[2], m[3], true
}

// Days returns how long deleted databases are kept, from the settings.
func Days(ctx context.Context, st *store.Store) int {
	v, err := st.Setting(ctx, SettingDays)
	if err != nil || v == "" {
		return DefaultDays
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < MinDays || n > MaxDays {
		return DefaultDays
	}
	return n
}

// SetDays changes how long deleted databases are kept.
func SetDays(ctx context.Context, st *store.Store, days int) error {
	if days < MinDays || days > MaxDays {
		return usererr.New("db_trash_days", fmt.Sprintf("%d-%d", MinDays, MaxDays))
	}
	return st.SetSetting(ctx, SettingDays, strconv.Itoa(days))
}

// NeedBytes is the free space an export of a database of dataSize bytes
// asks for. The gzipped export is nearly always much smaller than the data
// on the server; with the margin, the disk can't fill up while it is made.
func NeedBytes(dataSize int64) int64 { return max(dataSize, 0) + margin }

// CheckSpace returns db_trash_space when the trash's disk has less than
// NeedBytes(dataSize) free, with what it needs and what is free in MB.
func (t *Trash) CheckSpace(dataSize int64) error {
	free, err := t.FreeBytes(existingParent(t.Dir))
	if err != nil {
		return nil // unknown: the export fails cleanly if the disk fills up
	}
	need := NeedBytes(dataSize)
	if int64(free) >= need {
		return nil
	}
	return usererr.New("db_trash_space", fmt.Sprintf("%d MB, %d MB", (need+(1<<20)-1)>>20, free>>20))
}

// Create makes a new, empty folder for the export of a database and
// returns its path and ID. Abort removes it again; Commit finishes it.
func (t *Trash) Create(engine, name string, now time.Time) (dir, id string, err error) {
	if (engine != EngineMySQL && engine != EnginePostgres) || validate.DBName(name) != nil {
		return "", "", fmt.Errorf("refusing to keep the database %q (%s)", name, engine)
	}
	if err := fsutil.MkdirAll(t.Dir, 0o700); err != nil {
		return "", "", err
	}
	base := now.Format("20060102-150405") + "-" + engine + "-" + name
	id = base
	for i := 2; ; i++ {
		dir = filepath.Join(t.Dir, id)
		err := os.Mkdir(dir, 0o700)
		if err == nil {
			return dir, id, nil
		}
		if !errors.Is(err, fs.ErrExist) || i > 9 {
			return "", "", err
		}
		id = base + "-" + strconv.Itoa(i)
	}
}

// Abort removes an unfinished entry.
func (t *Trash) Abort(dir string) {
	if filepath.Dir(dir) == filepath.Clean(t.Dir) && ValidID(filepath.Base(dir)) {
		os.RemoveAll(dir)
	}
}

// Commit writes the manifest of an entry whose export is complete: from
// then on it is listed.
func (t *Trash) Commit(dir string, mf *Manifest) error {
	mf.Version = 1
	if mf.File == "" {
		mf.File = DataFile
	}
	if fi, err := os.Stat(filepath.Join(dir, mf.File)); err == nil {
		mf.FileSize = fi.Size()
	}
	b, err := json.MarshalIndent(mf, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(filepath.Join(dir, "manifest.json"), append(b, '\n'), 0o600)
}

// read returns the manifest of an entry, checked against its folder's
// name: what it names is used in SQL and in file names.
func (t *Trash) read(id string) (*Manifest, error) {
	m := idRe.FindStringSubmatch(id)
	if m == nil {
		return nil, store.ErrNotFound
	}
	dir := filepath.Join(t.Dir, id)
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return nil, store.ErrNotFound
	}
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var mf Manifest
	if err := json.Unmarshal(b, &mf); err != nil {
		return nil, fmt.Errorf("the description of the deleted database %s can't be read: %w", id, err)
	}
	if mf.Engine != m[2] || mf.Name != m[3] || validate.DBName(mf.User) != nil || mf.File != DataFile {
		return nil, fmt.Errorf("the description of the deleted database %s does not match its folder", id)
	}
	return &mf, nil
}

// Get returns an entry's manifest and the path of its export, and marks it
// in use until release is called: a second restore or a removal of the
// same entry is refused meanwhile (busy).
func (t *Trash) Get(id string) (mf *Manifest, data string, release func(), err error) {
	if !ValidID(id) {
		return nil, "", nil, store.ErrNotFound
	}
	if !t.claim(id) {
		return nil, "", nil, usererr.New("busy")
	}
	mf, err = t.read(id)
	if err != nil {
		t.unclaim(id)
		return nil, "", nil, err
	}
	data = filepath.Join(t.Dir, id, mf.File)
	if fi, err := os.Lstat(data); err != nil || !fi.Mode().IsRegular() {
		t.unclaim(id)
		return nil, "", nil, fmt.Errorf("the export of the deleted database %s is missing", mf.Name)
	}
	return mf, data, func() { t.unclaim(id) }, nil
}

func (t *Trash) claim(id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.inUse[id] {
		return false
	}
	if t.inUse == nil {
		t.inUse = map[string]bool{}
	}
	t.inUse[id] = true
	return true
}

func (t *Trash) unclaim(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.inUse, id)
}

// List returns the deleted databases, newest first, with when they expire
// when kept for days.
func (t *Trash) List(days int) ([]Entry, error) {
	entries, err := os.ReadDir(t.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return []Entry{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Entry{}
	for _, e := range entries {
		if !e.IsDir() || !ValidID(e.Name()) {
			continue
		}
		mf, err := t.read(e.Name())
		if err != nil {
			continue
		}
		out = append(out, Entry{
			ID: e.Name(), Engine: mf.Engine, Server: mf.Server, Name: mf.Name, User: mf.User,
			SiteDomain: mf.SiteDomain, RemoteHosts: len(mf.RemoteHosts),
			Deleted: mf.Deleted, Expires: mf.Deleted.AddDate(0, 0, days), Size: mf.FileSize, DataSize: mf.DataSize,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Deleted.Equal(out[j].Deleted) {
			return out[i].Deleted.After(out[j].Deleted)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// Remove deletes an entry now. It is refused while it is being restored.
func (t *Trash) Remove(id string) error {
	if !ValidID(id) {
		return store.ErrNotFound
	}
	if !t.claim(id) {
		return usererr.New("busy")
	}
	defer t.unclaim(id)
	return t.remove(id)
}

func (t *Trash) remove(id string) error {
	dir := filepath.Join(t.Dir, id)
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return store.ErrNotFound
	}
	return os.RemoveAll(dir)
}

// Removed deletes an entry a restore has brought back (the caller holds it,
// see Get).
func (t *Trash) Removed(id string) error {
	if !ValidID(id) {
		return store.ErrNotFound
	}
	return t.remove(id)
}

// unfinishedAge is how old an export without a manifest may get before
// Prune deletes it: one that is still being written is younger.
const unfinishedAge = 48 * time.Hour

// Prune deletes the entries older than days, and exports that never
// finished, and returns the names of the databases it deleted.
func (t *Trash) Prune(days int, now time.Time) ([]string, error) {
	entries, err := os.ReadDir(t.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var gone []string
	var first error
	for _, e := range entries {
		m := idRe.FindStringSubmatch(e.Name())
		if !e.IsDir() || m == nil {
			continue
		}
		mf, err := t.read(e.Name())
		var expired bool
		if err == nil {
			expired = !now.Before(mf.Deleted.AddDate(0, 0, days))
		} else {
			made, perr := time.ParseInLocation("20060102-150405", m[1], time.Local)
			expired = perr == nil && now.Sub(made) > unfinishedAge && !fsutil.Exists(filepath.Join(t.Dir, e.Name(), "manifest.json"))
		}
		if !expired || !t.claim(e.Name()) {
			continue
		}
		if err := t.remove(e.Name()); err != nil && first == nil {
			first = err
		} else if err == nil {
			gone = append(gone, m[3])
		}
		t.unclaim(e.Name())
	}
	return gone, first
}

// existingParent returns path or its nearest folder that exists.
func existingParent(path string) string {
	for p := path; ; p = filepath.Dir(p) {
		if _, err := os.Stat(p); err == nil || p == filepath.Dir(p) {
			return p
		}
	}
}

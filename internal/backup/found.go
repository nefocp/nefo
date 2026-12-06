package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

// Backups found on a storage
//
// A new server (or one whose panel lost its list) can recover the backups
// that an earlier panel uploaded: ScanRemote lists the archive files on a
// storage that this panel does not know, and reads the manifest.json at
// the start of each one (decrypting the first chunk of an encrypted copy),
// without downloading the rest. ImportFound adds the chosen ones to the
// backup list as backups kept only on that storage; they are restored like
// any other (a website that does not exist here is created again).
//
// A found backup is not trusted like the panel's own: anyone who can write
// to the storage could have made it, and the panel recorded no checksum of
// it when it was made (that is how a backup is told to be found: its
// record has no checksum, and its restores never record one). Restoring it
// therefore takes less from it (see foundRestore in backup.go): the
// website's own web server directives only when the administrator saw and
// approved them, only the databases its manifest lists and that are the
// website's own, no root owners, setuid bits or links out of the folder
// for folder backups. The scan shows what a website backup would set up,
// and a copy that is not encrypted on a storage that encrypts is marked so
// and added only when the administrator confirms it.

// treeLister is a remote that can list every file under a prefix, at any
// depth. Names are keys relative to the storage's root ("site/a.com/x").
type treeLister interface {
	ListTree(ctx context.Context, prefix string) ([]RemoteFile, error)
}

// maxFound is the most files a scan reads.
const maxFound = 2000

// FoundBackup is a backup file on a storage that this panel does not list.
type FoundBackup struct {
	Remote     string    `json:"remote"`
	Key        string    `json:"key"`  // in the storage, as remote_key keeps it
	Kind       string    `json:"kind"` // site, database, folder, app
	Target     string    `json:"target"`
	Name       string    `json:"name"`        // the archive's file name, without .enc
	Size       int64     `json:"size"`        // of the archive (decrypted)
	StoredSize int64     `json:"stored_size"` // of the file on the storage
	Modified   time.Time `json:"modified"`
	Encrypted  bool      `json:"encrypted"`
	// Readable means the manifest was read; otherwise Error says why
	// (a passphrase is needed, it is wrong, the file is damaged…).
	Readable bool   `json:"readable"`
	Error    string `json:"error,omitempty"`
	// ErrorCode names the usual reasons, for the UI to translate:
	// need_passphrase, wrong_passphrase, damaged, not_backup, mismatch.
	ErrorCode    string     `json:"error_code,omitempty"`
	CreatedAt    *time.Time `json:"created_at,omitempty"`
	PHPVersion   string     `json:"php_version,omitempty"`
	App          string     `json:"app,omitempty"`
	Databases    []string   `json:"databases"`
	PanelVersion string     `json:"panel_version,omitempty"`
	// What a website backup sets up when its website is created again:
	// shown in the scan, since a found backup is only as trustworthy as
	// whoever can write to the storage.
	Settings *SiteSettings `json:"settings,omitempty"`
	// NotEncrypted marks a readable archive that is not encrypted, on a
	// storage that encrypts what the panel uploads: it was uploaded before
	// encryption was turned on, or by someone else. It is added to the
	// list only with an explicit confirmation (allowPlain).
	NotEncrypted bool `json:"not_encrypted,omitempty"`
	// Imported is set once the file is in the backup list.
	Imported bool `json:"imported,omitempty"`
}

// SiteSettings are what a website backup's manifest asks for when the
// website is created again, beyond its files and databases.
type SiteSettings struct {
	Aliases []string `json:"aliases,omitempty"`
	App     string   `json:"app,omitempty"`
	Rewrite string   `json:"rewrite,omitempty"`
	// NginxCustom is the website's own web server directives (Nginx,
	// Apache or OpenLiteSpeed), put into its configuration as they are.
	// NginxCustomSHA256 names this text when a restore approves it.
	NginxCustom       string `json:"nginx_custom,omitempty"`
	NginxCustomSHA256 string `json:"nginx_custom_sha256,omitempty"`
	ProxyURL          string `json:"proxy_url,omitempty"`
	// ProxyURLSHA256 names the proxy address when a restore approves it;
	// ProxyLocal (in Preview only) says that the address is on this server
	// itself, so that a restore needs that approval.
	ProxyURLSHA256 string `json:"proxy_url_sha256,omitempty"`
	ProxyLocal     bool   `json:"proxy_local,omitempty"`
	AppCommand     string `json:"app_command,omitempty"`
	AppRuntime     string `json:"app_runtime,omitempty"`
	AppPort        int    `json:"app_port,omitempty"`
}

// siteSettings returns what a site backup's manifest sets up, or nil.
func siteSettings(man *manifest) *SiteSettings {
	if man.Kind != KindSite {
		return nil
	}
	st := &SiteSettings{Aliases: man.Aliases, App: man.App, Rewrite: man.Rewrite, NginxCustom: man.NginxCustom,
		ProxyURL: man.ProxyURL, AppCommand: man.AppCommand, AppRuntime: man.AppRuntime, AppPort: man.ProxyPort}
	if man.NginxCustom != "" {
		st.NginxCustomSHA256 = textSHA256(man.NginxCustom)
	}
	if man.ProxyURL != "" {
		st.ProxyURLSHA256 = textSHA256(man.ProxyURL)
	}
	return st
}

func textSHA256(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// FoundList is the result of the last scan of a storage.
type FoundList struct {
	Remote    string        `json:"remote"`
	ScannedAt time.Time     `json:"scanned_at"`
	Found     []FoundBackup `json:"found"`
	// Known counts the archive files that are in the backup list already.
	Known int `json:"known"`
}

// foundScans keeps the last scan of each storage, for ImportFound.
type foundScans struct {
	mu   sync.Mutex
	last map[string]*FoundList
}

// errNotBackup is a file that is not a backup archive made by the panel.
var errNotBackup = errors.New("this file is not a backup archive made by the panel")

// errHeadRead stops a download once the manifest has been read.
var errHeadRead = errors.New("manifest read")

// headInfo is what the start of an archive tells.
type headInfo struct {
	man       *manifest
	encrypted bool
	chunk     int // of an encrypted copy
}

// readHead reads manifest.json at the start of a stored archive, plain or
// encrypted, and stops the download there.
func readHead(ctx context.Context, r remote, key string, passphrases []string) (*headInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	pr, pw := io.Pipe()
	type result struct {
		man *manifest
		err error
	}
	done := make(chan result, 1)
	go func() {
		man, err := readArchiveManifest(pr)
		pr.CloseWithError(errHeadRead) // the download stops at its next write
		done <- result{man, err}
	}()
	rw := newRestoreWriter(pw, passphrases).requireEncrypted(key)
	gerr := r.Get(ctx, key, rw)
	if gerr == nil {
		gerr = rw.Close()
	}
	if gerr == nil {
		gerr = io.EOF
	}
	pw.CloseWithError(gerr)
	res := <-done
	info := &headInfo{man: res.man, encrypted: rw.Encrypted()}
	if rw.dec != nil {
		info.chunk = rw.dec.chunk
	}
	if res.err == nil {
		return info, nil
	}
	// The decryption's own error says more than "not a backup archive".
	if rw.err != nil && !errors.Is(rw.err, errHeadRead) {
		return info, rw.err
	}
	if !errors.Is(gerr, io.EOF) && !errors.Is(gerr, errHeadRead) && !strings.Contains(gerr.Error(), errHeadRead.Error()) {
		return info, gerr
	}
	return info, res.err
}

// readArchiveManifest reads manifest.json at the start of an archive.
func readArchiveManifest(r io.Reader) (*manifest, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, errNotBackup
	}
	tr := tar.NewReader(gz)
	hdr, err := tr.Next()
	if err != nil || hdr.Name != "manifest.json" {
		return nil, errNotBackup
	}
	var man manifest
	if err := json.NewDecoder(io.LimitReader(tr, 1<<20)).Decode(&man); err != nil {
		return nil, fmt.Errorf("read manifest.json: %w", err)
	}
	return &man, nil
}

// plainSizeOf is the size of the archive inside an encrypted copy of
// stored bytes, or false when that size is impossible.
func plainSizeOf(stored int64, chunk int) (int64, bool) {
	if chunk <= 0 {
		return 0, false
	}
	m := stored - encHeaderSize - encTagSize
	if m < 0 {
		return 0, false
	}
	step := int64(chunk + encTagSize)
	full, last := m/step, m%step
	if last >= int64(chunk) {
		return 0, false
	}
	return full*int64(chunk) + last, true
}

// parseFoundKey splits "site/example.com/example.com_….tar.gz[.enc]".
func parseFoundKey(key string) (kind, dir, name string, encrypted, ok bool) {
	parts := strings.Split(key, "/")
	if len(parts) != 3 {
		return "", "", "", false, false
	}
	kind, dir, name = parts[0], parts[1], parts[2]
	name, encrypted = strings.CutSuffix(name, encSuffix)
	switch kind {
	case KindSite, KindDatabase, KindFolder, KindApp, KindPanel:
	default:
		return "", "", "", false, false
	}
	if dir == "" || !strings.HasSuffix(name, ".tar.gz") || len(name) <= len(".tar.gz") || strings.HasPrefix(name, ".") {
		return "", "", "", false, false
	}
	return kind, dir, name, encrypted, true
}

// targetOf is the target a manifest names for its kind of backup.
func targetOf(kind string, man *manifest) string {
	switch kind {
	case KindSite:
		return man.Domain
	case KindDatabase:
		if len(man.Databases) > 0 {
			return man.Databases[0]
		}
		if len(man.PGDatabases) > 0 {
			return man.PGDatabases[0]
		}
	case KindFolder:
		return man.Path
	case KindApp:
		return path.Base(man.Path)
	case KindPanel:
		return man.Server
	}
	return ""
}

// ScanRemote lists the backup archives on a storage that are not in the
// backup list, and reads their manifests. passphrase (optional) is tried
// first on encrypted copies, then the storage's own passphrases.
func (m *Manager) ScanRemote(ctx context.Context, name, passphrase string, lg Logger) (*FoundList, error) {
	r, enc, err := m.openRemote(ctx, name)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, usererr.New("storage_not_configured")
	}
	defer r.Close()
	tl, ok := r.(treeLister)
	if !ok {
		return nil, fmt.Errorf("%s storage cannot list its files", remoteLabel(name))
	}
	known := map[string]bool{}
	backups, err := m.store.ListBackups(ctx)
	if err != nil {
		return nil, err
	}
	for _, b := range backups {
		for _, l := range parseLocations(b.RemoteKey) {
			if l.remote == name {
				known[l.key] = true
			}
		}
	}
	lg.Logf("Listing the files on %s", remoteLabel(name))
	var files []RemoteFile
	for _, kind := range []string{KindSite, KindDatabase, KindFolder, KindApp, KindPanel} {
		f, err := tl.ListTree(ctx, kind)
		if err != nil {
			return nil, fmt.Errorf("list the files on %s: %w", remoteLabel(name), err)
		}
		files = append(files, f...)
	}
	res := &FoundList{Remote: name, ScannedAt: m.now(), Found: []FoundBackup{}}
	var todo []RemoteFile
	for _, f := range files {
		if _, _, _, _, ok := parseFoundKey(f.Name); !ok {
			continue
		}
		if known[f.Name] {
			res.Known++
			continue
		}
		todo = append(todo, f)
	}
	sort.Slice(todo, func(i, j int) bool { return todo[i].Name < todo[j].Name })
	if len(todo) > maxFound {
		lg.Logf("%d archives found: only the first %d are read", len(todo), maxFound)
		todo = todo[:maxFound]
	}
	lg.Logf("%d archives that are not in the backup list (%d are)", len(todo), res.Known)
	pass := enc.passphrases(passphrase)
	for i, f := range todo {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		fb := m.readFound(ctx, r, name, f, pass, enc.Encrypt)
		if (i+1)%20 == 0 || i == len(todo)-1 {
			lg.Logf("Read %d of %d", i+1, len(todo))
		}
		res.Found = append(res.Found, fb)
	}
	// Newest first, as in the backup list.
	sort.SliceStable(res.Found, func(i, j int) bool { return foundTime(res.Found[i]).After(foundTime(res.Found[j])) })
	m.found.mu.Lock()
	if m.found.last == nil {
		m.found.last = map[string]*FoundList{}
	}
	m.found.last[name] = res
	m.found.mu.Unlock()
	return res, nil
}

func foundTime(f FoundBackup) time.Time {
	if f.CreatedAt != nil {
		return *f.CreatedAt
	}
	return f.Modified
}

// readFound reads one archive's manifest and checks that it matches the
// archive's place on the storage. Whether it is encrypted is what its
// content says, not its name: a name ending in ".enc" must hold an
// encrypted copy (readHead refuses a plain one). encrypts tells that the
// storage encrypts what the panel uploads now.
func (m *Manager) readFound(ctx context.Context, r remote, name string, f RemoteFile, pass []string, encrypts bool) FoundBackup {
	kind, dir, file, _, _ := parseFoundKey(f.Name)
	fb := FoundBackup{Remote: name, Key: f.Name, Kind: kind, Name: file, StoredSize: f.Size, Size: f.Size,
		Modified: f.ModTime, Databases: []string{}}
	if kind != KindFolder {
		fb.Target = dir // until the manifest tells
	}
	info, err := readHead(ctx, r, f.Name, pass)
	if info != nil && info.encrypted {
		fb.Encrypted = true
		if n, ok := plainSizeOf(f.Size, info.chunk); ok {
			fb.Size = n
		}
	}
	if err != nil {
		fb.Error, fb.ErrorCode = err.Error(), foundErrorCode(err)
		return fb
	}
	man := info.man
	target := targetOf(kind, man)
	if man.Kind != kind || checkTarget(kind, target) != nil || storageDir(kind, target) != dir {
		fb.Error, fb.ErrorCode = "the archive's manifest does not match its place on the storage", "mismatch"
		return fb
	}
	fb.Readable, fb.Target = true, target
	t := man.CreatedAt
	fb.CreatedAt, fb.PHPVersion, fb.App, fb.PanelVersion = &t, man.PHPVersion, man.App, man.PanelVersion
	fb.Databases = append(append(fb.Databases, man.Databases...), man.PGDatabases...)
	fb.Settings = siteSettings(man)
	fb.NotEncrypted = encrypts && !fb.Encrypted
	return fb
}

func foundErrorCode(err error) string {
	switch {
	case errors.Is(err, ErrNeedPassphrase):
		return "need_passphrase"
	case errors.Is(err, ErrWrongPassphrase):
		return "wrong_passphrase"
	case errors.Is(err, ErrDamaged), errors.Is(err, ErrTruncated), strings.Contains(err.Error(), "header of the encrypted copy"):
		return "damaged"
	case errors.Is(err, errNotBackup):
		return "not_backup"
	case errors.Is(err, ErrNotEncrypted):
		return "not_encrypted"
	}
	return ""
}

// BackupPreview is what the manifest of a backup in the list says, for the
// restore dialog of a backup found on a storage: the dialog shows what a
// website backup would set up, and asks before its own web server
// directives are used.
type BackupPreview struct {
	// Found is a backup found on a storage (no checksum recorded): its
	// restore takes less from it (see foundRestore).
	Found        bool          `json:"found"`
	Kind         string        `json:"kind"`
	Target       string        `json:"target"`
	CreatedAt    time.Time     `json:"created_at"`
	PanelVersion string        `json:"panel_version,omitempty"`
	PHPVersion   string        `json:"php_version,omitempty"`
	Databases    []string      `json:"databases"`
	Settings     *SiteSettings `json:"settings,omitempty"`
}

// Preview reads the manifest of a backup in the list: from its file on
// this server, or from the start of a copy on a storage (decrypted with
// passphrase, then the storage's own passphrases), without downloading
// the rest. Errors of decryption are usererr codes for the UI:
// backup_need_passphrase, backup_wrong_passphrase.
func (m *Manager) Preview(ctx context.Context, id int64, passphrase string) (*BackupPreview, error) {
	b, err := m.store.BackupByID(ctx, id)
	if err != nil {
		return nil, err
	}
	man, err := m.backupManifest(ctx, b, passphrase)
	if err != nil {
		switch {
		case errors.Is(err, ErrNeedPassphrase):
			return nil, usererr.New("backup_need_passphrase")
		case errors.Is(err, ErrWrongPassphrase):
			return nil, usererr.New("backup_wrong_passphrase")
		}
		return nil, err
	}
	if man.Kind != b.Kind || targetOf(b.Kind, man) != b.Target {
		return nil, fmt.Errorf("the archive's manifest names another backup than %s", b.Target)
	}
	p := &BackupPreview{Found: b.SHA256 == "", Kind: man.Kind, Target: b.Target, CreatedAt: man.CreatedAt,
		PanelVersion: man.PanelVersion, PHPVersion: man.PHPVersion, Databases: []string{}, Settings: siteSettings(man)}
	p.Databases = append(append(p.Databases, man.Databases...), man.PGDatabases...)
	if p.Found && p.Settings != nil && p.Settings.ProxyURL != "" {
		local, why := proxyTarget(ctx, p.Settings.ProxyURL)
		p.Settings.ProxyLocal = local && why == ""
	}
	return p, nil
}

// backupManifest reads the manifest of a backup, from its local file or a
// copy on a storage.
func (m *Manager) backupManifest(ctx context.Context, b *store.Backup, passphrase string) (*manifest, error) {
	if f, err := os.Open(b.File); err == nil {
		defer f.Close()
		return readArchiveManifest(f)
	}
	var errs []error
	for _, l := range parseLocations(b.RemoteKey) {
		r, enc, err := m.openRemote(ctx, l.remote)
		if err == nil && r == nil {
			err = fmt.Errorf("%s storage is not set up any more", remoteLabel(l.remote))
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		info, err := readHead(ctx, r, l.key, enc.passphrases(passphrase))
		r.Close()
		if err == nil {
			return info.man, nil
		}
		if errors.Is(err, ErrNeedPassphrase) || errors.Is(err, ErrWrongPassphrase) {
			return nil, err
		}
		errs = append(errs, fmt.Errorf("%s: %w", remoteLabel(l.remote), err))
	}
	if len(errs) == 0 {
		return nil, usererr.New("backup_file_missing", b.File)
	}
	return nil, errors.Join(errs...)
}

// FoundOn returns the last scan of a storage, or nil.
func (m *Manager) FoundOn(name string) *FoundList {
	m.found.mu.Lock()
	defer m.found.mu.Unlock()
	if l := m.found.last[name]; l != nil {
		c := *l
		c.Found = append([]FoundBackup{}, l.Found...) // [] rather than null when nothing was found
		return &c
	}
	return nil
}

// ImportFound adds archives of the last scan of a storage to the backup
// list, as backups kept only there. An archive whose backup is in the list
// already (the same file name, uploaded to another storage) is added to
// that backup as one more copy. An archive that is not encrypted on a
// storage that encrypts (NotEncrypted) needs allowPlain. It returns the
// backups' IDs, in the order of keys.
func (m *Manager) ImportFound(ctx context.Context, name string, keys []string, allowPlain bool) ([]int64, error) {
	m.found.mu.Lock()
	scan := m.found.last[name]
	m.found.mu.Unlock()
	if scan == nil {
		return nil, usererr.New("backup_scan_first")
	}
	byKey := map[string]*FoundBackup{}
	for i := range scan.Found {
		byKey[scan.Found[i].Key] = &scan.Found[i]
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	backups, err := m.store.ListBackups(ctx)
	if err != nil {
		return nil, err
	}
	byFile := map[string]*store.Backup{}
	for _, b := range backups {
		byFile[b.File] = b
	}
	ids := []int64{}
	for _, key := range keys {
		fb := byKey[key]
		if fb == nil {
			return nil, usererr.New("backup_not_found_on_storage", key)
		}
		if !fb.Readable {
			return nil, usererr.New("backup_unreadable", fb.Name)
		}
		if fb.NotEncrypted && !allowPlain {
			return nil, usererr.New("backup_found_not_encrypted", fb.Name)
		}
		kind, dir, file, _, _ := parseFoundKey(key)
		local := filepath.Join(m.dir, kind, dir, file)
		if b := byFile[local]; b != nil {
			locs := parseLocations(b.RemoteKey)
			if !hasLocation(locs, name) {
				locs = append(locs, location{name, key})
				b.RemoteKey = formatLocations(locs)
				if err := m.store.SetBackupRemote(ctx, b.ID, b.RemoteKey); err != nil {
					return nil, err
				}
			}
			ids = append(ids, b.ID)
			fb.Imported = true
			continue
		}
		b := &store.Backup{Kind: kind, Target: fb.Target, File: local, Size: fb.Size,
			RemoteKey: formatLocations([]location{{name, key}}), CreatedAt: *fb.CreatedAt}
		if kind == KindApp {
			b.AppID = fb.App
		}
		// No checksum is known, and none is ever recorded: that is what
		// tells a found backup from the panel's own (see foundRestore).
		// Each restore reads the archive through once before it changes
		// anything.
		if err := m.store.CreateBackup(ctx, b); err != nil {
			return nil, err
		}
		byFile[local] = b
		ids = append(ids, b.ID)
		fb.Imported = true
	}
	return ids, nil
}

// archiveIndex is what a restore checks in an archive before it changes
// anything: the database dumps it holds.
type archiveIndex struct {
	databases, pgDatabases []string
}

// checkArchive reads a whole archive (gzip and tar), so that a damaged one
// is found before a restore changes anything, and lists its dumps.
func checkArchive(r io.Reader) (*archiveIndex, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, err
	}
	idx := &archiveIndex{}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if db, pg, ok := dumpName(hdr.Name); ok {
			if pg {
				idx.pgDatabases = append(idx.pgDatabases, db)
			} else {
				idx.databases = append(idx.databases, db)
			}
		}
		if _, err := io.Copy(io.Discard, tr); err != nil {
			return nil, err
		}
	}
	// The end of the gzip stream holds its checksum.
	if _, err = io.Copy(io.Discard, gz); err != nil {
		return nil, err
	}
	return idx, nil
}

// dumpName tells whether an archive entry is a database dump
// (databases/<name>.sql, or postgres/<name>.sql for PostgreSQL), and of
// which database.
func dumpName(entry string) (db string, pg, ok bool) {
	name := path.Clean(entry)
	if !strings.HasSuffix(name, ".sql") {
		return "", false, false
	}
	if rest, found := strings.CutPrefix(name, "databases/"); found {
		return strings.TrimSuffix(rest, ".sql"), false, true
	}
	if rest, found := strings.CutPrefix(name, pgDir); found {
		return strings.TrimSuffix(rest, ".sql"), true, true
	}
	return "", false, false
}

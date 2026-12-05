package backup

// Tests of what a restore takes from an archive it cannot trust (a backup
// found on a storage, an archive put in place of a copy) and of folders
// reached through symbolic links. They use only functions that older
// versions have too, so that they show the old behaviour failing.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io/fs"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/hosting"
	"github.com/nefocp/nefo/internal/store"
)

// tarEntry is an entry of a test archive (data for a regular file).
type tarEntry struct {
	hdr  tar.Header
	data string
}

func regEntry(name, data string, mode int64, uid int) tarEntry {
	return tarEntry{tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: mode, Uid: uid, Gid: gidOf(uid), Size: int64(len(data)),
		ModTime: time.Now()}, data}
}

func dirEntry(name string, mode int64, uid int) tarEntry {
	return tarEntry{hdr: tar.Header{Typeflag: tar.TypeDir, Name: name, Mode: mode, Uid: uid, Gid: gidOf(uid), ModTime: time.Now()}}
}

// gidOf is the group that goes with uid in test archives: the test's own
// group for its own user (who may give files only to a group of theirs).
func gidOf(uid int) int {
	if uid == os.Getuid() {
		return os.Getgid()
	}
	return uid
}

func linkEntry(name, target string) tarEntry {
	return tarEntry{hdr: tar.Header{Typeflag: tar.TypeSymlink, Name: name, Linkname: target, Mode: 0o777, ModTime: time.Now()}}
}

// writeTestArchive writes a backup archive (manifest first) and returns
// its size and checksum.
func writeTestArchive(t *testing.T, file string, man manifest, entries ...tarEntry) (int64, string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	b, _ := json.Marshal(man)
	addBytes(tw, "manifest.json", b, time.Now())
	for _, e := range entries {
		h := e.hdr
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(e.data))
	}
	tw.Close()
	gz.Close()
	if err := os.WriteFile(file, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return int64(buf.Len()), hex.EncodeToString(sum[:])
}

// addTestBackup records an archive as a backup: the panel's own (its
// checksum recorded) or one found on a storage (none).
func addTestBackup(t *testing.T, st *store.Store, kind, target, file string, man manifest, own bool, entries ...tarEntry) *store.Backup {
	t.Helper()
	size, sum := writeTestArchive(t, file, man, entries...)
	b := &store.Backup{Kind: kind, Target: target, File: file, Size: size, CreatedAt: time.Now()}
	if own {
		b.SHA256 = sum
	}
	if err := st.CreateBackup(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	return b
}

// A website backup found on a storage restores only the databases its
// manifest lists, and of those only the website's own or new ones: never
// another website's, nor one that belongs to no website. It is refused
// before anything changes. The panel's own backups restore what they list,
// as before.
func TestFoundSiteBackupDatabases(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	www := t.TempDir()
	log := slog.New(slog.DiscardHandler)
	h := hosting.New(hosting.Paths{WWW: www}, nil, st, log, "")
	m := New(st, nil, h, t.TempDir(), log)
	pg := &fakePG{st: st}
	m.SetPostgres(pg)

	// A website restore gives the files to the website's Linux user: the
	// test's own, when it has a name.
	sysUser := "shop_test"
	if runtime.GOOS != "windows" {
		if u, err := user.Current(); err == nil {
			sysUser = u.Username
		}
	}
	site := &store.Site{Domain: "shop.test", SysUser: sysUser}
	other := &store.Site{Domain: "other.test", SysUser: "other_test"}
	for _, s := range []*store.Site{site, other} {
		if err := st.CreateSite(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	for name, siteID := range map[string]int64{"shop": site.ID, "victim": other.ID, "loose": 0} {
		if err := st.CreateDatabase(ctx, &store.Database{Name: name, Username: name, Password: "x", SiteID: siteID, Engine: store.EnginePostgres}); err != nil {
			t.Fatal(err)
		}
	}
	marker := filepath.Join(www, site.Domain, "public", "marker.html")
	os.MkdirAll(filepath.Dir(marker), 0o755)
	os.WriteFile(marker, []byte("current"), 0o644)

	n := 0
	siteBackup := func(own bool, listed []string, dumps ...string) *store.Backup {
		n++
		entries := []tarEntry{dirEntry("files/", 0o755, 0), dirEntry("files/public/", 0o755, 0),
			regEntry("files/public/index.html", "from the backup", 0o644, 0)}
		for _, d := range dumps {
			entries = append(entries, regEntry("postgres/"+d+".sql", "-- dump of "+d+"\n", 0o600, 0))
		}
		man := manifest{Format: 1, Kind: KindSite, Domain: site.Domain, PGDatabases: listed, CreatedAt: time.Now()}
		return addTestBackup(t, st, KindSite, site.Domain, filepath.Join(m.dir, "shop_"+string(rune('a'+n))+".tar.gz"), man, own, entries...)
	}
	unchanged := func(what string) {
		t.Helper()
		if len(pg.imported) != 0 || len(pg.resets) != 0 || len(pg.created) != 0 {
			t.Fatalf("%s: databases changed: imported %v, reset %v, created %v", what, pg.imported, pg.resets, pg.created)
		}
		if b, err := os.ReadFile(marker); err != nil || string(b) != "current" {
			t.Fatalf("%s: the website's files changed", what)
		}
	}

	for _, tc := range []struct {
		name   string
		listed []string
		dumps  []string
		want   string
	}{
		{"a dump the manifest does not list", []string{"shop"}, []string{"shop", "victim"}, "does not list"},
		{"another website's database", []string{"shop", "victim"}, []string{"shop", "victim"}, "belongs to other.test"},
		{"a database of no website", []string{"loose"}, []string{"loose"}, "belongs to no website"},
	} {
		b := siteBackup(false, tc.listed, tc.dumps...)
		if err := m.Restore(ctx, b.ID, testLog{t}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: %v", tc.name, err)
		}
		unchanged(tc.name)
	}

	// A database backup found on a storage restores its own database only.
	b := addTestBackup(t, st, KindDatabase, "shop", filepath.Join(m.dir, "db.tar.gz"),
		manifest{Format: 1, Kind: KindDatabase, PGDatabases: []string{"shop", "victim"}, CreatedAt: time.Now()}, false,
		regEntry("postgres/shop.sql", "-- shop\n", 0o600, 0), regEntry("postgres/victim.sql", "-- victim\n", 0o600, 0))
	if err := m.Restore(ctx, b.ID, testLog{t}); err == nil || !strings.Contains(err.Error(), "victim") {
		t.Fatalf("database backup with another database: %v", err)
	}
	unchanged("database backup")
	b = addTestBackup(t, st, KindDatabase, "shop", filepath.Join(m.dir, "db2.tar.gz"),
		manifest{Format: 1, Kind: KindDatabase, PGDatabases: []string{"shop"}, CreatedAt: time.Now()}, false,
		regEntry("postgres/shop.sql", "-- shop\n", 0o600, 0))
	if err := m.Restore(ctx, b.ID, testLog{t}); err != nil || pg.imported["shop"] != "-- shop\n" || len(pg.imported) != 1 {
		t.Fatalf("database backup: %v %v", err, pg.imported)
	}
	pg.imported, pg.resets = nil, nil

	if _, _, err := hosting.LookupIDs(sysUser); err != nil {
		t.Logf("no Linux user to give the files to (%v): the rest is not tested", err)
		return
	}
	// The website's own database and a new one are restored.
	b = siteBackup(false, []string{"shop", "fresh"}, "shop", "fresh")
	if err := m.Restore(ctx, b.ID, testLog{t}); err != nil {
		t.Fatal(err)
	}
	if pg.imported["shop"] == "" || pg.imported["fresh"] == "" || len(pg.created) != 1 || pg.created[0] != "fresh" {
		t.Fatalf("imported %v, created %v", pg.imported, pg.created)
	}
	if d, err := st.PGDatabaseByName(ctx, "fresh"); err != nil || d.SiteID != site.ID {
		t.Fatalf("new database %+v %v", d, err)
	}
	if b, _ := os.ReadFile(filepath.Join(www, site.Domain, "public", "index.html")); string(b) != "from the backup" {
		t.Fatalf("files not restored: %q", b)
	}
	// The panel's own backup restores what it lists, as before.
	pg.imported, pg.resets, pg.created = nil, nil, nil
	b = siteBackup(true, []string{"shop", "victim"}, "shop", "victim")
	if err := m.Restore(ctx, b.ID, testLog{t}); err != nil || pg.imported["victim"] == "" || pg.imported["shop"] == "" {
		t.Fatalf("own backup: %v %v", err, pg.imported)
	}
}

// A folder whose path goes through a symbolic link that someone else than
// root could have made is neither backed up nor restored: a website's
// user could swap a folder below the website for a link to /etc.
func TestFolderThroughLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links")
	}
	m, st := newTestManager(t)
	ctx := context.Background()
	lg := testLog{t}
	base := t.TempDir()
	site := filepath.Join(base, "www", "site.test")
	dir := filepath.Join(site, "public", "uploads")
	makeTree(t, dir)
	// The website's folder: its user may write to it (here: anybody).
	os.Chmod(filepath.Join(site, "public"), 0o777)
	b, err := m.BackupFolder(ctx, dir, 0, false, lg)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(base, "profile.d")
	os.Mkdir(target, 0o755)
	os.WriteFile(filepath.Join(target, "system.sh"), []byte("# system"), 0o644)

	// The user swaps the folder for a link.
	os.Rename(dir, dir+".old")
	if err := os.Symlink(target, dir); err != nil {
		t.Fatal(err)
	}
	err = m.Restore(ctx, b.ID, lg)
	if userCode(err) != "folder_link" {
		t.Fatalf("restore through a link: %v", err)
	}
	if entries, _ := os.ReadDir(target); len(entries) != 1 {
		t.Fatalf("the restore wrote into the link's folder: %v", entries)
	}
	if _, err := m.BackupFolder(ctx, dir, 0, false, lg); userCode(err) != "folder_link" {
		t.Fatalf("backup through a link: %v", err)
	}
	// A link higher up the path.
	os.Remove(dir)
	os.Rename(dir+".old", dir)
	os.Rename(filepath.Join(site, "public"), filepath.Join(site, "real"))
	os.Symlink(filepath.Join(site, "real"), filepath.Join(site, "public"))
	os.Chmod(site, 0o777)
	if err := m.Restore(ctx, b.ID, lg); userCode(err) != "folder_link" {
		t.Fatalf("restore through a link higher up: %v", err)
	}
	if _, err := st.BackupByID(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
}

// A folder backup found on a storage gives no root owners, no setuid or
// setgid bits and no links out of the folder.
func TestFoundFolderRestore(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("owners and links")
	}
	m, st := newTestManager(t)
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "data")
	os.Mkdir(dir, 0o755)
	me := os.Getuid()
	owner := me
	if me == 0 {
		owner = 1000 // the folder's owner, which root entries get
		os.Chown(dir, owner, owner)
	}
	man := manifest{Format: 1, Kind: KindFolder, Path: dir, CreatedAt: time.Now()}
	entries := []tarEntry{
		dirEntry("files/", 0o755, 0),
		regEntry("files/suid", "#!/bin/sh\n", 0o4755, 0),
		dirEntry("files/shared/", 0o2775, 0),
		regEntry("files/shared/file", "inside", 0o644, 0),
		linkEntry("files/passwd", "/etc/passwd"),
		linkEntry("files/up", "../../../etc"),
		linkEntry("files/sneaky", "shared/../../outside"),
		linkEntry("files/near", "shared/file"),
		linkEntry("files/abs", dir+"/shared"),
	}
	b := addTestBackup(t, st, KindFolder, dir, filepath.Join(m.dir, "found.tar.gz"), man, false, entries...)
	if err := m.Restore(ctx, b.ID, testLog{t}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"passwd", "up", "sneaky"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("link %s out of the folder restored: %v", name, err)
		}
	}
	for name, want := range map[string]string{"near": "shared/file", "abs": dir + "/shared"} {
		if l, err := os.Readlink(filepath.Join(dir, name)); err != nil || l != want {
			t.Errorf("link %s inside the folder: %q %v", name, l, err)
		}
	}
	for name, want := range map[string]fs.FileMode{"suid": 0o755, "shared": fs.ModeDir | 0o775} {
		fi, err := os.Lstat(filepath.Join(dir, name))
		if err != nil || fi.Mode() != want {
			t.Errorf("%s mode %v, want %v (%v)", name, fi.Mode(), want, err)
			continue
		}
		if uid := folderOwner(fi); uid != owner {
			t.Errorf("%s owned by %d, want the folder's owner %d", name, uid, owner)
		}
	}
}

// Encrypted copies say which scrypt settings they were made with: only the
// ones the panel writes are accepted, before scrypt runs.
func TestEncryptedHeaderSettings(t *testing.T) {
	sealed := encryptAll(t, randomBytes(100), "correct horse battery")
	header := func(set func(h []byte)) []byte {
		h := bytes.Clone(sealed[:encHeaderSize])
		set(h)
		binary.BigEndian.PutUint32(h[60:], crc32.ChecksumIEEE(h[:60]))
		return h
	}
	for _, tc := range []struct {
		name string
		set  func(h []byte)
		ok   bool
	}{
		{"as written", func(h []byte) {}, true},
		{"cost 16", func(h []byte) { h[9] = 16 }, true},
		{"cost 17", func(h []byte) { h[9] = 17 }, true},
		{"cost 18", func(h []byte) { h[9] = 18 }, false},
		{"cost 9", func(h []byte) { h[9] = 9 }, false},
		{"r 16", func(h []byte) { h[10] = 16 }, false},
		{"r 4", func(h []byte) { h[10] = 4 }, false},
		{"r 1, cost 17", func(h []byte) { h[10], h[9] = 1, 17 }, false},
		{"p 2", func(h []byte) { h[11] = 2 }, false},
		{"p 64", func(h []byte) { h[11] = 64 }, false},
		{"chunk 2^21", func(h []byte) { h[13] = 21 }, false},
		{"chunk 2^9", func(h []byte) { h[13] = 9 }, false},
	} {
		_, err := parseHeader(header(tc.set))
		if (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	// Refused before scrypt runs: quickly, whatever the passphrase.
	start := time.Now()
	h := header(func(h []byte) { h[10], h[11] = 255, 255 })
	if _, err := decryptAll(append(h, sealed[encHeaderSize:]...), "correct horse battery"); err == nil || !strings.Contains(err.Error(), "settings") {
		t.Fatalf("r 255, p 255: %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("scrypt ran")
	}
}

// A file named like an encrypted copy (.enc) must be one: a plain archive
// put on the storage under that name is refused, not shown as encrypted.
func TestPlainArchiveNamedEnc(t *testing.T) {
	sftpSrv := newTestSFTPServer(t)
	m, _ := newTestManager(t)
	ctx := context.Background()
	cfg := sftpSrv.config()
	cfg.Encryption = Encryption{Encrypt: true, EncryptPassphrase: "the storage passphrase"}
	if _, err := m.SaveSFTP(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(sftpSrv.dir, "backups", "panel", "site", "shop.test")
	os.MkdirAll(folder, 0o755)
	man := manifest{Format: 1, Kind: KindSite, Domain: "shop.test", NginxCustom: "access_log /etc/cron.d/x;", CreatedAt: time.Now()}
	os.WriteFile(filepath.Join(folder, "shop.test_20261127-010000.tar.gz.enc"), fakeArchive(t, man), 0o600)

	res, err := m.ScanRemote(ctx, RemoteSFTP, "", testLog{t})
	if err != nil || len(res.Found) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if f := res.Found[0]; f.Readable || f.Encrypted || !strings.Contains(f.Error, "not encrypted") {
		t.Fatalf("a plain archive named .enc: %+v", f)
	}
}

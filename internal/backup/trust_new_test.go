package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// recLog keeps a job's log lines.
type recLog struct{ lines []string }

func (l *recLog) Logf(format string, args ...any) {
	l.lines = append(l.lines, format)
}

// A website created again from a backup found on a storage gets the
// backup's own web server directives only when the admin approved this
// very text in the restore dialog; the panel's own backups keep theirs.
func TestFoundSiteConfig(t *testing.T) {
	ctx := context.Background()
	m := &Manager{}
	const custom = "access_log /etc/cron.d/x;\nlocation /x { alias /var/www/other.test/; }"
	man := manifest{Kind: KindSite, Domain: "shop.test", NginxCustom: custom}
	for _, tc := range []struct {
		name string
		fr   foundRestore
		want string
	}{
		{"own backup", foundRestore{}, custom},
		{"found, not approved", foundRestore{found: true}, ""},
		{"found, another text approved", foundRestore{found: true, opt: RestoreOptions{NginxCustomSHA256: textSHA256("listen 81;")}}, ""},
		{"found, approved", foundRestore{found: true, opt: RestoreOptions{NginxCustomSHA256: textSHA256(custom)}}, custom},
	} {
		lg := &recLog{}
		got, err := m.foundSiteConfig(ctx, man, tc.fr, lg)
		if err != nil || got != tc.want {
			t.Errorf("%s: %q %v", tc.name, got, err)
		}
		if tc.fr.found && tc.want == "" && !strings.Contains(strings.Join(lg.lines, "\n"), "left out") {
			t.Errorf("%s: the log does not say the directives were left out: %q", tc.name, lg.lines)
		}
	}
	// recreateSite asks foundSiteConfig first, before creating anything.
	_, _, err := m.recreateSite(ctx, manifest{Kind: KindSite, Domain: "shop.test", ProxyURL: "http://127.0.0.1:2083/"},
		foundRestore{found: true}, nopLog{})
	if err == nil || !strings.Contains(err.Error(), "this server itself") {
		t.Fatalf("recreateSite: %v", err)
	}
	if _, err := m.foundSiteConfig(ctx, manifest{Kind: KindSite, App: "../x"}, foundRestore{found: true}, nopLog{}); err == nil {
		t.Fatal("an odd app name was accepted")
	}
	if _, err := m.foundSiteConfig(ctx, manifest{Kind: KindSite, App: "wordpress"}, foundRestore{found: true}, nopLog{}); err != nil {
		t.Fatal(err)
	}
	// A proxy to this server itself, approved with the checksum of this very
	// address; a metadata address even when "approved".
	local := manifest{Kind: KindSite, Domain: "shop.test", ProxyURL: "http://127.0.0.1:3000"}
	for _, tc := range []struct {
		name    string
		man     manifest
		approve string
		ok      bool
	}{
		{"local, not approved", local, "", false},
		{"local, another address approved", local, textSHA256("http://127.0.0.1:3001"), false},
		{"local, approved", local, textSHA256("http://127.0.0.1:3000"), true},
		{"metadata, approved", manifest{Kind: KindSite, Domain: "shop.test", ProxyURL: "http://169.254.169.254/"},
			textSHA256("http://169.254.169.254/"), false},
	} {
		lg := &recLog{}
		_, err := m.foundSiteConfig(ctx, tc.man, foundRestore{found: true, opt: RestoreOptions{ProxyURLSHA256: tc.approve}}, lg)
		if (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.name, err)
		}
		if tc.ok && !strings.Contains(strings.Join(lg.lines, " "), "as approved") {
			t.Errorf("%s: the log does not say it was approved: %q", tc.name, lg.lines)
		}
	}
	// The panel's own backups need no approval.
	if _, err := m.foundSiteConfig(ctx, local, foundRestore{}, nopLog{}); err != nil {
		t.Fatal(err)
	}
}

// The reverse proxy of a website created again from a backup found on a
// storage may point at this server itself only when the admin approved the
// address, and never at link-local or metadata addresses.
func TestCheckFoundProxy(t *testing.T) {
	oldLookup, oldLocal := lookupIP, localAddrs
	t.Cleanup(func() { lookupIP, localAddrs = oldLookup, oldLocal })
	lookupIP = func(_ context.Context, host string) ([]net.IP, error) {
		switch host {
		case "app.lan.test":
			return []net.IP{net.ParseIP("192.168.1.20")}, nil
		case "rebind.test":
			return []net.IP{net.ParseIP("203.0.113.7"), net.ParseIP("127.0.0.1")}, nil
		case "meta.test":
			return []net.IP{net.ParseIP("169.254.169.254")}, nil
		}
		return nil, errors.New("no such host")
	}
	localAddrs = func() []net.IP { return []net.IP{net.ParseIP("203.0.113.99"), net.ParseIP("2001:db8::99")} }
	m := &Manager{}
	const ok, local, never = "ok", "local", "never"
	for raw, want := range map[string]string{
		"http://192.168.1.20:8080":       ok,
		"https://203.0.113.10:8443/app":  ok,
		"http://app.lan.test:3000":       ok,
		"http://[2001:db8::5]:80":        ok,
		"http://127.0.0.1:2083":          local,
		"http://127.1.2.3":               local,
		"http://localhost:8080":          local,
		"http://api.localhost":           local,
		"http://[::1]:8080":              local,
		"http://203.0.113.99:8080":       local,
		"http://[2001:db8::99]":          local,
		"http://rebind.test":             local,
		"http://169.254.169.254/latest/": never,
		"http://[fe80::1]/":              never,
		"http://100.100.100.200/":        never,
		"http://[fd00:ec2::254]/":        never,
		"http://0.0.0.0:80":              never,
		"http://224.0.0.1":               never,
		"http://meta.test":               never,
		"http://unknown.test":            never,
		"not a url":                      never,
	} {
		for _, approved := range []bool{false, true} {
			isLocal, err := m.checkFoundProxy(context.Background(), raw, approved)
			accepted := want == ok || (want == local && approved)
			if (err == nil) != accepted || isLocal != (want == local) {
				t.Errorf("%s (approved %v): local %v, %v", raw, approved, isLocal, err)
			}
		}
	}
}

func TestRestoreWriterRequireEncrypted(t *testing.T) {
	plain := fakeArchive(t, manifest{Format: 1, Kind: KindSite, Domain: "shop.test"})
	for _, tc := range []struct {
		key  string
		data []byte
		err  error
	}{
		{"site/shop.test/a.tar.gz.enc", plain, ErrNotEncrypted},
		{"site/shop.test/a.tar.gz.enc", []byte("NEF"), ErrNotEncrypted}, // shorter than the magic
		{"site/shop.test/a.tar.gz.enc", nil, ErrNotEncrypted},
		{"site/shop.test/a.tar.gz", plain, nil},
	} {
		var out bytes.Buffer
		rw := newRestoreWriter(&out, nil).requireEncrypted(tc.key)
		_, err := rw.Write(tc.data)
		if err == nil {
			err = rw.Close()
		}
		if !errors.Is(err, tc.err) {
			t.Errorf("%s (%d bytes): %v", tc.key, len(tc.data), err)
		}
		if tc.err != nil && out.Len() != 0 {
			t.Errorf("%s: %d bytes passed", tc.key, out.Len())
		}
	}
	sealed := encryptAll(t, plain, "correct horse battery")
	var out bytes.Buffer
	rw := newRestoreWriter(&out, []string{"correct horse battery"}).requireEncrypted("x.tar.gz.enc")
	if _, err := rw.Write(sealed); err != nil || rw.Close() != nil || !bytes.Equal(out.Bytes(), plain) {
		t.Fatalf("an encrypted copy: %v", err)
	}
}

// On a storage that encrypts, a plain archive is marked: it may be from
// before encryption was turned on, or someone else's. It joins the list
// only when the admin confirms. The scan shows what a website backup
// would set up, with the custom directives' checksum for the approval.
func TestFoundPlainOnEncryptedStorage(t *testing.T) {
	sftpSrv := newTestSFTPServer(t)
	m, st := newTestManager(t)
	ctx := context.Background()
	cfg := sftpSrv.config()
	cfg.Encryption = Encryption{Encrypt: true, EncryptPassphrase: "the storage passphrase"}
	if _, err := m.SaveSFTP(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(sftpSrv.dir, "backups", "panel", "site", "shop.test")
	os.MkdirAll(folder, 0o755)
	const custom = "access_log /etc/cron.d/x;"
	man := manifest{Format: 1, Kind: KindSite, Domain: "shop.test", NginxCustom: custom, ProxyURL: "http://10.0.0.5:8080",
		Aliases: []string{"www.shop.test"}, CreatedAt: time.Now()}
	os.WriteFile(filepath.Join(folder, "shop.test_20261127-010000.tar.gz"), fakeArchive(t, man), 0o600)
	os.WriteFile(filepath.Join(folder, "shop.test_20261127-020000.tar.gz.enc"), fakeArchive(t, man), 0o600)

	res, err := m.ScanRemote(ctx, RemoteSFTP, "", testLog{t})
	if err != nil || len(res.Found) != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	var plainKey, encKey string
	for _, f := range res.Found {
		if strings.HasSuffix(f.Key, ".enc") {
			encKey = f.Key
			if f.Readable || f.ErrorCode != "not_encrypted" || f.Encrypted {
				t.Errorf("plain archive named .enc: %+v", f)
			}
			continue
		}
		plainKey = f.Key
		if !f.Readable || f.Encrypted || !f.NotEncrypted || f.Settings == nil || f.Settings.NginxCustom != custom ||
			f.Settings.NginxCustomSHA256 != textSHA256(custom) || f.Settings.ProxyURL != man.ProxyURL {
			t.Errorf("plain archive: %+v %+v", f, f.Settings)
		}
	}
	if _, err := m.ImportFound(ctx, RemoteSFTP, []string{encKey}, true); userCode(err) != "backup_unreadable" {
		t.Fatalf("import of the plain .enc: %v", err)
	}
	if _, err := m.ImportFound(ctx, RemoteSFTP, []string{plainKey}, false); userCode(err) != "backup_found_not_encrypted" {
		t.Fatalf("import without confirmation: %v", err)
	}
	ids, err := m.ImportFound(ctx, RemoteSFTP, []string{plainKey}, true)
	if err != nil || len(ids) != 1 {
		t.Fatal(ids, err)
	}
	b, _ := st.BackupByID(ctx, ids[0])
	if b.SHA256 != "" {
		t.Fatalf("a found backup got a checksum: %+v", b)
	}
	// The restore dialog reads the same from the copy on the storage.
	p, err := m.Preview(ctx, ids[0], "")
	if err != nil || !p.Found || p.Settings == nil || p.Settings.NginxCustomSHA256 != textSHA256(custom) || p.Target != "shop.test" ||
		p.Settings.ProxyURLSHA256 != textSHA256(man.ProxyURL) || p.Settings.ProxyLocal {
		t.Fatalf("preview %+v %v", p, err)
	}
	// On the server that has this address, the dialog asks to approve it.
	oldLocal := localAddrs
	t.Cleanup(func() { localAddrs = oldLocal })
	localAddrs = func() []net.IP { return []net.IP{net.ParseIP("10.0.0.5")} }
	if p, err = m.Preview(ctx, ids[0], ""); err != nil || !p.Settings.ProxyLocal {
		t.Fatalf("preview of a proxy to this server: %+v %v", p, err)
	}
}

// An app restore takes only data/ from the archive: compose.json and the
// secret files stay the panel's, and data/ and each volume folder must be
// real folders. Links deeper in a volume are the containers' own.
func TestAppRestoreRules(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links")
	}
	me := os.Getuid() // the archive's owners: root when the test runs as root
	dir := filepath.Join(t.TempDir(), "kuma_test")
	os.MkdirAll(filepath.Join(dir, "secrets"), 0o700)
	os.MkdirAll(filepath.Join(dir, "data", "db"), 0o750)
	os.WriteFile(filepath.Join(dir, "compose.json"), []byte("panel compose"), 0o600)
	os.WriteFile(filepath.Join(dir, "secrets", "password"), []byte("panel secret"), 0o444)
	os.WriteFile(filepath.Join(dir, "data", "db", "old"), []byte("old"), 0o644)
	restore := func(found bool, entries ...tarEntry) error {
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		for _, e := range entries {
			h := e.hdr
			tw.WriteHeader(&h)
			tw.Write([]byte(e.data))
		}
		tw.Close()
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		return restoreTree(context.Background(), root, dir, tar.NewReader(&buf), testLog{t}, appRules(root, found), nil)
	}
	for _, bad := range [][]tarEntry{
		{dirEntry("files/data/", 0o700, me), linkEntry("files/data/db", "/etc")},
		{linkEntry("files/data", "/")},
		{dirEntry("files/data/", 0o700, me), {hdr: tar.Header{Typeflag: tar.TypeFifo, Name: "files/data/db", Mode: 0o600}}},
		{dirEntry("files/data/", 0o700, me), {hdr: tar.Header{Typeflag: tar.TypeLink, Name: "files/data/db", Linkname: "files/x"}}},
	} {
		if err := restore(true, bad...); err == nil || !strings.Contains(err.Error(), "refused") {
			t.Errorf("%s: %v", bad[len(bad)-1].hdr.Name, err)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "data", "db", "old")); string(b) != "old" {
			t.Fatal("the folder changed")
		}
	}
	err := restore(true,
		dirEntry("files/", 0o777, me),
		regEntry("files/compose.json", `{"services":{"x":{"privileged":true}}}`, 0o600, me),
		dirEntry("files/secrets/", 0o755, me),
		regEntry("files/secrets/password", "archive secret", 0o644, me),
		linkEntry("files/escape", "/etc"),
		dirEntry("files/data/", 0o700, me),
		dirEntry("files/data/db/", 0o750, me),
		regEntry("files/data/db/new", "new", 0o4755, me),
		linkEntry("files/data/db/current", "/var/lib/db/v2"),
	)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"compose.json": "panel compose", "secrets/password": "panel secret", "data/db/new": "new"} {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(b) != want {
			t.Errorf("%s = %q %v", name, b, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, "escape")); err == nil {
		t.Error("an entry outside data/ was restored")
	}
	if _, err := os.Lstat(filepath.Join(dir, "data", "db", "old")); err == nil {
		t.Error("the volume was not replaced")
	}
	if l, err := os.Readlink(filepath.Join(dir, "data", "db", "current")); err != nil || l != "/var/lib/db/v2" {
		t.Errorf("a link inside a volume: %q %v", l, err)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "data", "db", "new")); fi.Mode()&os.ModeSetuid != 0 {
		t.Error("setuid kept from a found backup")
	}
	if fi, _ := os.Stat(dir); fi.Mode().Perm() == 0o777 {
		t.Error("the instance folder took the archive's mode")
	}
}

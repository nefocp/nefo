package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/store"
)

func samplePanelState() *PanelState {
	exp := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	return &PanelState{
		Server:     "old.example.com",
		OS:         "ubuntu 24.04",
		WebServer:  "nginx",
		Software:   []PanelSoftware{{ID: "php8.3", Version: "8.3"}, {ID: "redis"}},
		NodeMajors: []int{20},
		Sites: []PanelSite{{
			Domain: "shop.test", Aliases: []string{"www.shop.test"}, SysUser: "shop_test", PHPVersion: "8.3",
			Settings: &PanelSiteSettings{PHPMemory: 256, PHPUpload: 64, PHPTime: 60, PHPWorkers: 5, PHPPM: "ondemand",
				AuthUser: "boss", AuthHash: "$2a$10$abcdefghijklmnopqrstuv.abcdefghijklmnopqrstuvwxyzABCD", ForceHTTPS: true, ExpiresAt: &exp,
				Note: "the shop"},
			Cert: &PanelCert{Source: "custom", CertPEM: "-----BEGIN CERTIFICATE-----", KeyPEM: "-----BEGIN PRIVATE KEY-----", NotAfter: exp},
			SFTP: &PanelSFTP{Keys: "ssh-ed25519 AAAAC3Nza dev@laptop\n", HadPassword: true},
			Git:  &PanelGit{Repo: "git@github.com:a/b.git", Branch: "main", Target: "public", Script: "composer install", HookSecret: strings.Repeat("ab", 32)},
		}},
		Cron:      []PanelCron{{Name: "cleanup", Schedule: "0 3 * * *", Command: "/usr/bin/find /tmp -mtime +7 -delete", RunAs: "root", Enabled: true}},
		Daemons:   []PanelDaemon{{Site: "shop.test", Fields: json.RawMessage(`{"ID":4,"SiteID":2,"Name":"worker","Command":"php artisan queue:work","Dir":"","Env":["A=1"],"Enabled":true}`)}},
		Firewall:  &PanelFirewall{Active: true, Rules: []PanelRule{{Action: "allow", Port: "8080", Proto: "tcp"}}},
		Fail2ban:  true,
		Alerts:    json.RawMessage(`{"webhook_url":"https://hooks.example.com/x"}`),
		Schedules: []PanelSchedule{{Kind: KindSite, Target: AllTargets, Frequency: Hourly, EveryHours: 6, Hour: 1, Keep: 4, Remote: true, Exclude: []string{"*.log"}}},
	}
}

// A panel backup is an archive like the others, read back as it was saved;
// a changed byte, a site backup or a restore through RestoreWith is refused.
func TestPanelBackupRoundTrip(t *testing.T) {
	m, st := newTestManager(t)
	ctx := context.Background()
	lg := testLog{t}
	m.now = func() time.Time { return time.Date(2026, 12, 6, 3, 0, 0, 0, time.Local) }
	want := samplePanelState()
	b, err := m.BackupPanel(ctx, want, 0, false, lg)
	if err != nil {
		t.Fatal(err)
	}
	if b.Kind != KindPanel || b.Target != "old.example.com" || b.SHA256 == "" ||
		!strings.HasSuffix(b.File, filepath.Join(KindPanel, "old.example.com", "old.example.com_20261206-030000.tar.gz")) {
		t.Fatalf("backup %+v", b)
	}
	if names := archiveNames(t, b.File); !slices.Equal(names, []string{"manifest.json", "panel.json"}) {
		t.Fatalf("archive %q", names)
	}
	if fi, _ := os.Stat(b.File); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
	got, b2, found, err := m.ReadPanel(ctx, b.ID, "", lg)
	if err != nil || found || b2.ID != b.ID {
		t.Fatal(found, err)
	}
	sameState(t, got, want)

	// Not through the usual paths.
	if _, err := m.Backup(ctx, KindPanel, "old.example.com", 0, false, lg); err == nil {
		t.Fatal("Backup made a panel backup")
	}
	if err := m.RestoreWith(ctx, b.ID, RestoreOptions{}, lg); userCode(err) != "backup_is_panel" {
		t.Fatalf("RestoreWith: %v", err)
	}
	site := &store.Backup{Kind: KindSite, Target: "shop.test", File: filepath.Join(m.dir, "x.tar.gz"), SHA256: "x", CreatedAt: time.Now()}
	st.CreateBackup(ctx, site)
	if _, _, _, err := m.ReadPanel(ctx, site.ID, "", lg); userCode(err) != "backup_not_panel" {
		t.Fatalf("ReadPanel of a site backup: %v", err)
	}

	// One changed byte: the checksum no longer matches.
	data, _ := os.ReadFile(b.File)
	data[len(data)/2] ^= 1
	os.WriteFile(b.File, data, 0o600)
	if _, _, _, err := m.ReadPanel(ctx, b.ID, "", lg); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatalf("tampered: %v", err)
	}
}

// sameState compares two states as panel.json has them (JSON values
// inside come back indented).
func sameState(t *testing.T, got, want *PanelState) {
	t.Helper()
	w := *want
	w.Format = panelFormat
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(&w)
	if !bytes.Equal(a, b) {
		t.Fatalf("read back\n%s\nwant\n%s", a, b)
	}
}

func panelArchive(t *testing.T, man manifest, panel any) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range []struct {
		name string
		v    any
	}{{"manifest.json", man}, {"panel.json", panel}} {
		if f.v == nil {
			continue
		}
		b, _ := json.Marshal(f.v)
		tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o600, Size: int64(len(b)), Typeflag: tar.TypeReg})
		tw.Write(b)
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func TestReadPanelArchive(t *testing.T) {
	man := manifest{Format: 1, Kind: KindPanel, Server: "old.example.com"}
	good := &PanelState{Format: panelFormat, Server: "old.example.com"}
	if st, err := readPanelArchive(bytes.NewReader(panelArchive(t, man, good)), "old.example.com"); err != nil || st.Server != "old.example.com" {
		t.Fatal(st, err)
	}
	other := &PanelState{Format: panelFormat, Server: "evil.example.com"}
	later := &PanelState{Format: panelFormat + 1, Server: "old.example.com"}
	siteMan := manifest{Format: 1, Kind: KindSite, Domain: "old.example.com"}
	for name, data := range map[string][]byte{
		"another server's manifest": panelArchive(t, man, good),
		"site manifest":             panelArchive(t, siteMan, good),
		"panel.json of another":     panelArchive(t, manifest{Format: 1, Kind: KindPanel, Server: "x.example.com"}, other),
		"later format":              panelArchive(t, man, later),
		"no panel.json":             panelArchive(t, man, nil),
		"not gzip":                  []byte("hello"),
	} {
		target := "old.example.com"
		if name == "another server's manifest" {
			target = "new.example.com"
		}
		if name == "panel.json of another" {
			target = "x.example.com"
		}
		if _, err := readPanelArchive(bytes.NewReader(data), target); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// A panel backup uploaded encrypted to a storage is found by a new server
// on the same storage, added to its list and read with the storage's
// passphrase; without it, it is refused with a code the UI translates.
func TestPanelBackupFoundOnStorage(t *testing.T) {
	srv := newTestSFTPServer(t)
	ctx := context.Background()
	lg := testLog{t}
	const pass = "the storage passphrase 2026"
	cfg := srv.config()
	cfg.Encryption = Encryption{Encrypt: true, EncryptPassphrase: pass}

	old, _ := newTestManager(t)
	if _, err := old.SaveSFTP(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	old.now = func() time.Time { return time.Date(2026, 12, 6, 3, 0, 0, 0, time.Local) }
	want := samplePanelState()
	b, err := old.BackupPanel(ctx, want, 0, true, lg)
	if err != nil {
		t.Fatal(err)
	}
	if got := EncryptedRemotes(b); !slices.Equal(got, []string{RemoteSFTP}) {
		t.Fatalf("encrypted copies %v", got)
	}
	stored, _ := os.ReadFile(filepath.Join(srv.dir, "backups", "panel", filepath.FromSlash(remoteKey(b)+encSuffix)))
	if !bytes.HasPrefix(stored, []byte("NEFOENC")) || bytes.Contains(stored, []byte("queue:work")) {
		t.Fatal("the copy on the storage is readable")
	}

	// The new server, on the same storage with the same passphrase.
	nw, nst := newTestManager(t)
	if _, err := nw.SaveSFTP(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	res, err := nw.ScanRemote(ctx, RemoteSFTP, "", lg)
	if err != nil || len(res.Found) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	f := res.Found[0]
	if f.Kind != KindPanel || f.Target != "old.example.com" || !f.Readable || !f.Encrypted {
		t.Fatalf("found %+v", f)
	}
	ids, err := nw.ImportFound(ctx, RemoteSFTP, []string{f.Key}, false)
	if err != nil || len(ids) != 1 {
		t.Fatal(ids, err)
	}
	got, nb, found, err := nw.ReadPanel(ctx, ids[0], "", lg)
	if err != nil || !found || nb.SHA256 != "" {
		t.Fatal(found, err)
	}
	sameState(t, got, want)

	// A third server whose storage does not encrypt: the scan needs the
	// passphrase, and so does reading it.
	third, tst := newTestManager(t)
	plainCfg := srv.config()
	if _, err := third.SaveSFTP(ctx, plainCfg); err != nil {
		t.Fatal(err)
	}
	res, err = third.ScanRemote(ctx, RemoteSFTP, pass, lg)
	if err != nil || len(res.Found) != 1 || !res.Found[0].Readable {
		t.Fatalf("%+v %v", res, err)
	}
	ids, err = third.ImportFound(ctx, RemoteSFTP, []string{res.Found[0].Key}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := third.ReadPanel(ctx, ids[0], "", lg); userCode(err) != "backup_need_passphrase" {
		t.Fatalf("without passphrase: %v", err)
	}
	if _, _, _, err := third.ReadPanel(ctx, ids[0], "not the passphrase", lg); userCode(err) != "backup_wrong_passphrase" {
		t.Fatalf("wrong passphrase: %v", err)
	}
	if _, _, _, err := third.ReadPanel(ctx, ids[0], pass, lg); err != nil {
		t.Fatal(err)
	}
	_ = nst
	_ = tst
}

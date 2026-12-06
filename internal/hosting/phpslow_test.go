package hosting

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nefocp/nefo/internal/software"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

// The slow log and the time limit render for every PHP version the panel
// offers (5.6 and later know all three directives), and a pool without
// them is the pool it was before (the golden files).
func TestPoolSlowLog(t *testing.T) {
	base := poolData{Domain: "example.com", User: "example_com", Root: "/var/www/example.com", Socket: "/run/php/panel-example_com.sock"}
	plain, err := renderPool(base)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plain), "slowlog") || strings.Contains(string(plain), "request_terminate_timeout") {
		t.Fatalf("off, yet:\n%s", plain)
	}
	d := base
	d.SlowSec, d.SlowLog, d.TerminateSec = 5, "/var/log/panel-php-slow/example.com.log", 120
	for _, v := range append([]string{""}, software.PHPVersions...) {
		d.PHP = v
		out, err := renderPool(d)
		if err != nil {
			t.Fatalf("PHP %s: %v", v, err)
		}
		for _, want := range []string{"\nslowlog = /var/log/panel-php-slow/example.com.log\n", "\nrequest_slowlog_timeout = 5s\n", "\nrequest_terminate_timeout = 120s\n"} {
			if !strings.Contains(string(out), want) {
				t.Fatalf("PHP %s: no %q in:\n%s", v, want, out)
			}
		}
	}
	// The time limit alone.
	d = base
	d.TerminateSec = 60
	if out, err := renderPool(d); err != nil || strings.Contains(string(out), "slowlog") || !strings.Contains(string(out), "request_terminate_timeout = 60s") {
		t.Fatalf("%v:\n%s", err, out)
	}
	for _, bad := range []poolData{
		{SlowSec: 5}, // no file
		{SlowSec: 5, SlowLog: "/var/log/x y.log"}, // not a safe path
		{SlowSec: 3601, SlowLog: "/var/log/x.log"},
		{TerminateSec: -1},
	} {
		b := base
		b.SlowSec, b.SlowLog, b.TerminateSec = bad.SlowSec, bad.SlowLog, bad.TerminateSec
		if _, err := renderPool(b); err == nil {
			t.Errorf("rendered %+v", bad)
		}
	}
}

func TestPoolBytesSlowLog(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("real paths: Linux only")
	}
	ctx := context.Background()
	m := newTestManager(t)
	dir := t.TempDir()
	m.paths.PHPSlow = filepath.Join(dir, "log", "panel-php-slow")
	old := phpSlowLogrotate
	phpSlowLogrotate = filepath.Join(dir, "logrotate.d", "panel-php-slow")
	t.Cleanup(func() { phpSlowLogrotate = old })
	os.MkdirAll(filepath.Dir(phpSlowLogrotate), 0o755)

	site := &store.Site{Domain: "shop.example.com", SysUser: "shop_example_com", PHPVersion: "8.3"}
	if err := m.store.CreateSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	before, err := m.poolBytes(site)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.paths.PHPSlow); !os.IsNotExist(err) {
		t.Fatal("the folder was made for a site without a slow log")
	}
	if err := m.store.SetSitePHP(ctx, &store.SitePHP{SiteID: site.ID, SlowLog: 3, Terminate: 90}); err != nil {
		t.Fatal(err)
	}
	out, err := m.poolBytes(site)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "slowlog = "+filepath.Join(m.paths.PHPSlow, "shop.example.com.log")+"\n") ||
		!strings.Contains(string(out), "request_slowlog_timeout = 3s\n") || !strings.Contains(string(out), "request_terminate_timeout = 90s\n") {
		t.Fatalf("pool:\n%s", out)
	}
	fi, err := os.Stat(m.paths.PHPSlow)
	if err != nil || !fi.IsDir() || (runtime.GOOS == "linux" && fi.Mode().Perm() != 0o700) {
		t.Fatalf("folder %v %v", fi, err)
	}
	conf, err := os.ReadFile(phpSlowLogrotate)
	if err != nil || !strings.Contains(string(conf), m.paths.PHPSlow+"/*.log {") || !strings.Contains(string(conf), "maxsize 10M") {
		t.Fatalf("logrotate %q %v", conf, err)
	}
	// Off again: the pool is what it was.
	if err := m.store.SetSitePHP(ctx, &store.SitePHP{SiteID: site.ID}); err != nil {
		t.Fatal(err)
	}
	if out, _ := m.poolBytes(site); string(out) != string(before) {
		t.Fatalf("off, the pool changed:\n%s", out)
	}
	// The setting goes with the site.
	m.store.SetSitePHP(ctx, &store.SitePHP{SiteID: site.ID, SlowLog: 3})
	if err := m.store.DeleteSite(ctx, site.ID); err != nil {
		t.Fatal(err)
	}
	if p, err := m.store.SitePHP(ctx, site.ID); err != nil || p.SlowLog != 0 {
		t.Fatalf("kept %+v %v", p, err)
	}
}

func TestSetPHPTimesChecks(t *testing.T) {
	m := newTestManager(t)
	ctx := context.Background()
	for _, c := range []struct {
		slow, term int
		code       string
	}{
		{-1, 0, "invalid_php_slowlog"},
		{3601, 0, "invalid_php_slowlog"},
		{5, 9, "invalid_php_terminate"},
		{5, 3601, "invalid_php_terminate"},
	} {
		if err := m.SetPHPTimes(ctx, 1, c.slow, c.term); !isUserErr(err, c.code) {
			t.Errorf("%d %d: %v", c.slow, c.term, err)
		}
	}
}

func TestSlowTail(t *testing.T) {
	log := "nction] /var/www/x/a.php:3\n\n" +
		"[06-Dec-2026 10:00:00]  [pool web1] pid 1234\nscript_filename = /var/www/x/public/slow.php\n[0x00007f] sleep() /var/www/x/public/slow.php:2\n\n" +
		"[06-Dec-2026 10:01:00]  [pool web1] pid 1235\nscript_filename = /var/www/x/public/slow.php\n"
	got := slowTail(log)
	if !strings.HasPrefix(got, "[06-Dec-2026 10:00:00]  [pool web1] pid 1234\n") || !strings.HasSuffix(got, "pid 1235\nscript_filename = /var/www/x/public/slow.php\n") {
		t.Fatalf("%q", got)
	}
	if slowTail("no entry here\n") != "" {
		t.Fatal("a cut entry was shown")
	}
}

func TestReadSlowLog(t *testing.T) {
	m := newTestManager(t)
	m.paths.PHPSlow = t.TempDir()
	if text, err := m.readSlowLog("x.example.com", 100); err != nil || text != "" {
		t.Fatalf("no log: %q %v", text, err)
	}
	entry := "[06-Dec-2026 10:00:00]  [pool web1] pid 1234\nscript_filename = /var/www/x/public/slow.php\n[0x00007f] sleep() /var/www/x/public/slow.php:2\n"
	os.WriteFile(filepath.Join(m.paths.PHPSlow, "x.example.com.log"), []byte("\n"+entry+"\n"+entry), 0o600)
	text, err := m.readSlowLog("x.example.com", 4)
	if err != nil || text != strings.TrimRight(entry, "\n") {
		t.Fatalf("%q %v", text, err)
	}
	// A link is not followed (the folder is root's, but still).
	if err := os.Symlink("/etc/passwd", filepath.Join(m.paths.PHPSlow, "y.example.com.log")); err == nil {
		if _, err := m.readSlowLog("y.example.com", 10); err == nil {
			t.Fatal("followed a link")
		}
	}
}

func TestRemoveSiteLogs(t *testing.T) {
	dir := t.TempDir()
	files := []string{
		"example.com.access.log", "example.com.access.log.1", "example.com.error.log.2.gz", "example.com.error.log-20261201",
		"example.com.br.access.log", "example.com.br.error.log.1", "sub.example.com.access.log", "example.com.log", "example.comx.access.log",
	}
	for _, f := range files {
		os.WriteFile(filepath.Join(dir, f), nil, 0o600)
	}
	if errs := removeSiteLogs(dir, "example.com", "access", "error"); len(errs) != 0 {
		t.Fatal(errs)
	}
	var left []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		left = append(left, e.Name())
	}
	want := []string{"example.com.br.access.log", "example.com.br.error.log.1", "example.com.log", "example.comx.access.log", "sub.example.com.access.log"}
	if !slices.Equal(left, want) {
		t.Fatalf("left %q", left)
	}
	// The slow logs' folder: <domain>.log and its rotations.
	slow := t.TempDir()
	for _, f := range []string{"example.com.log", "example.com.log.1", "example.com.log.2.gz", "example.com.br.log"} {
		os.WriteFile(filepath.Join(slow, f), nil, 0o600)
	}
	removeSiteLogs(slow, "example.com")
	entries, _ = os.ReadDir(slow)
	if len(entries) != 1 || entries[0].Name() != "example.com.br.log" {
		t.Fatalf("left %v", entries)
	}
	if errs := removeSiteLogs(dir, "../etc"); len(errs) != 0 {
		t.Fatal("a bad domain")
	}
}

func isUserErr(err error, code string) bool {
	var ue *usererr.Error
	return errors.As(err, &ue) && ue.Code == code
}

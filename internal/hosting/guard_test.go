package hosting

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/store"
)

func TestServerGeo(t *testing.T) {
	m := geoTestManager(t)
	a := netip.MustParseAddr
	v4, v6, cc, month, err := m.ServerGeo(context.Background(), []string{"CN", "VN"},
		[]netip.Addr{a("1.0.1.5"), a("8.8.8.8"), a("10.1.1.1"), a("14.160.3.3"), a("2001:db8::1")})
	if err != nil {
		t.Fatal(err)
	}
	if month != "2026-11" || cc[a("1.0.1.5")] != "CN" || cc[a("8.8.8.8")] != "US" || cc[a("14.160.3.3")] != "VN" || cc[a("2001:db8::1")] == "" {
		t.Fatalf("month %s, countries %v", month, cc)
	}
	if _, ok := cc[a("10.1.1.1")]; ok {
		t.Fatal("a reserved address has a country")
	}
	in := func(addr string) bool {
		x := a(addr)
		for _, r := range append(v4, v6...) {
			if !x.Less(r.Lo) && !r.Hi.Less(x) {
				return true
			}
		}
		return false
	}
	if !in("1.0.1.200") || !in("14.160.255.1") || in("8.8.8.8") || in("10.0.0.1") || len(v6) == 0 {
		t.Fatalf("ranges: %d v4, %d v6", len(v4), len(v6))
	}
	for _, r := range append(v4, v6...) {
		if r.CC != "CN" && r.CC != "VN" {
			t.Fatalf("range of %s", r.CC)
		}
	}
}

// The CSV form is downloaded when missing, whatever the web server, and
// refreshed once a month.
func TestEnsureGeoCSV(t *testing.T) {
	csv := gz(testGeoCSV(60000))
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "-2026-11.csv.gz") || strings.HasSuffix(r.URL.Path, "-2026-12.csv.gz") {
			w.Write(csv)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	oldURL, oldMin := geoCSVURL, geoMinDownload
	defer func() { geoCSVURL, geoMinDownload = oldURL, oldMin }()
	geoCSVURL, geoMinDownload = srv.URL+"/dbip-country-lite-%s.csv.gz", 1000
	m := newTestManager(t)
	m.paths.GeoIP = filepath.Join(t.TempDir(), "geo")
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }
	ctx := context.Background()
	if m.GeoCSV().Month != "" {
		t.Fatal("data before a download")
	}
	if err := m.EnsureGeoCSV(ctx); err != nil {
		t.Fatal(err)
	}
	if got := m.GeoCSV(); got.Month != "2026-11" {
		t.Fatalf("data %+v", got)
	}
	n := len(asked)
	if err := m.EnsureGeoCSV(ctx); err != nil || len(asked) != n {
		t.Fatalf("downloaded again: %v %v", err, asked[n:])
	}
	// The same month: nothing to do.
	if m.RefreshGeoCSV(ctx) || len(asked) != n {
		t.Fatalf("refreshed in the same month: %v", asked[n:])
	}
	// December: the new edition.
	now = time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	if !m.RefreshGeoCSV(ctx) || m.GeoCSV().Month != "2026-12" {
		t.Fatalf("not refreshed: %v %+v", asked[n:], m.GeoCSV())
	}
}

func TestLogFromCloudflare(t *testing.T) {
	dir := t.TempDir()
	cf := []netip.Prefix{netip.MustParsePrefix("173.245.48.0/20"), netip.MustParsePrefix("2400:cb00::/32")}
	line := func(addr string) string {
		return addr + ` - - [06/Dec/2026:10:00:00 +0000] "GET / HTTP/1.1" 200 512 "-" "Mozilla/5.0"` + "\n"
	}
	write := func(name string, addrs ...string) string {
		var b strings.Builder
		for _, a := range addrs {
			b.WriteString(line(a))
		}
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte(b.String()), 0o644)
		return p
	}
	if !logFromCloudflare(write("cf.log", "173.245.48.5", "2400:cb00::9", "173.245.50.1", "203.0.113.9"), cf) {
		t.Fatal("mostly Cloudflare")
	}
	if logFromCloudflare(write("direct.log", "173.245.48.5", "203.0.113.9", "198.51.100.7"), cf) {
		t.Fatal("mostly direct")
	}
	if logFromCloudflare(write("empty.log"), cf) || logFromCloudflare(filepath.Join(dir, "missing.log"), cf) {
		t.Fatal("no lines")
	}
	// Only the end counts: Cloudflare long ago, direct now.
	var old []string
	for i := 0; i < 400; i++ {
		old = append(old, "173.245.48.5")
	}
	for i := 0; i < 200; i++ {
		old = append(old, "203.0.113.9")
	}
	if logFromCloudflare(write("moved.log", old...), cf) {
		t.Fatal("the start of the log counted")
	}
}

func TestAccessLogFiles(t *testing.T) {
	m := geoTestManager(t) // Nginx
	m.paths.NginxLogs = t.TempDir()
	logDir := m.web().logDir()
	for _, n := range []string{"b.example.access.log", "a.example.access.log", "a.example.error.log"} {
		os.WriteFile(filepath.Join(logDir, n), nil, 0o644)
	}
	os.Mkdir(filepath.Join(logDir, "dir.access.log"), 0o755)
	got := m.AccessLogFiles()
	if len(got) != 2 || filepath.Base(got[0]) != "a.example.access.log" || filepath.Base(got[1]) != "b.example.access.log" {
		t.Fatalf("%v", got)
	}
}

// A scheduled scan reports only what the site's previous scan did not
// have, and a changed file again.
func TestScanSiteScheduledNewFindings(t *testing.T) {
	m := newTestManager(t)
	ctx := context.Background()
	m.paths.WWW = filepath.Join(t.TempDir(), "www")
	site := &store.Site{Domain: "example.com", SysUser: "example_com"}
	if err := m.store.CreateSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	if m.SiteHasFiles(site) {
		t.Fatal("files before the folder")
	}
	pub := filepath.Join(m.paths.WWW, "example.com", "public")
	os.MkdirAll(pub, 0o755)
	os.WriteFile(filepath.Join(pub, "shell.php"), []byte("<?php\n@eval($_POST['cmd']);\n"), 0o644)
	if !m.SiteHasFiles(site) {
		t.Fatal("no files")
	}
	found, err := m.ScanSiteScheduled(ctx, site.ID, false, nopLogger{})
	if err != nil || len(found) != 1 || found[0].Path != "public/shell.php" {
		t.Fatalf("first: %+v %v", found, err)
	}
	found, err = m.ScanSiteScheduled(ctx, site.ID, false, nopLogger{})
	if err != nil || len(found) != 0 {
		t.Fatalf("again: %+v %v", found, err)
	}
	os.WriteFile(filepath.Join(pub, "other.php"), []byte("<?php eval(base64_decode('ZWNobyAnaGknOw=='));"), 0o644)
	os.WriteFile(filepath.Join(pub, "shell.php"), []byte("<?php\n@eval($_POST['cmd2']);\n"), 0o644)
	found, err = m.ScanSiteScheduled(ctx, site.ID, false, nopLogger{})
	if err != nil || len(found) != 2 {
		t.Fatalf("changed: %+v %v", found, err)
	}
	// The scan is stored like one started by hand.
	if rep, _ := m.ScanReport(ctx, site.ID); rep.FinishedAt == nil || len(rep.Findings) != 2 {
		t.Fatalf("report %+v", rep)
	}
}

func TestServerBusy(t *testing.T) {
	// Whatever the machine: a reason or nothing, never a panic.
	if why := ServerBusy(); why != "" && !strings.Contains(why, "load") && !strings.Contains(why, "memory") {
		t.Fatal(why)
	}
}

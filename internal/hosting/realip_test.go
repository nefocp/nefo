package hosting

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/geoip"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

// altCloudflare is a list of addresses other than the built-in one.
func altCloudflare() []string {
	return append(slices.Clone(geoip.Cloudflare[1:]), "2001:db8:cf::/48")
}

// writeCFList stores list as the fetched Cloudflare list.
func writeCFList(t *testing.T, m *Manager, list []string) {
	t.Helper()
	b, _ := json.Marshal(list)
	if err := os.WriteFile(filepath.Join(m.geoDir(), geoCFFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// reloadWeb is a fakeWeb that counts reloads and can refuse them.
type reloadWeb struct {
	*fakeWeb
	reloads int
	err     error
}

func (r *reloadWeb) reload(context.Context) error {
	r.reloads++
	return r.err
}

// realIPTestManager is a Manager for kind through a fakeWeb that counts
// reloads, with its own country database folder (Cloudflare's list).
func realIPTestManager(t *testing.T, kind string) (*Manager, *reloadWeb) {
	t.Helper()
	m, fw := newSiteTestManager(t, kind)
	rw := &reloadWeb{fakeWeb: fw}
	switch kind {
	case ServerApache:
		m.apache = rw
	case ServerOLS:
		m.ols = rw
	default:
		m.nginx = rw
	}
	m.paths.GeoIP = t.TempDir()
	m.now = time.Now
	return m, rw
}

func TestRealIPRender(t *testing.T) {
	cases := nginxVhostCases()
	count := func(t *testing.T, s, sub string, want int) {
		t.Helper()
		if n := strings.Count(s, sub); n != want {
			t.Errorf("%q %d times, want %d:\n%s", sub, n, want, s)
		}
	}
	// Nginx: both server blocks include the shared file.
	for name, want := range map[string]int{"cloudflare-php": 1, "cloudflare-ssl": 2, "cloudflare-force": 2, "php-force": 0, "country-block": 0} {
		out, err := renderVhost(cases[name])
		if err != nil {
			t.Fatal(err)
		}
		count(t, string(out), "include /etc/nginx/panel/cloudflare-realip.conf;", want)
		count(t, string(out), "real_ip_recursive", 0)
	}
	// Apache: both virtual hosts trust Cloudflare's header; country
	// blocking does it without the setting.
	ap := apacheCases()
	for name, want := range map[string]int{"cloudflare-php": 1, "cloudflare-force": 2, "country-block": 1, "country-allow-force": 2, "php-force": 0} {
		s := renderApacheCase(t, ap[name])
		count(t, s, "RemoteIPHeader CF-Connecting-IP\n", want)
		count(t, s, "RemoteIPTrustedProxy 173.245.48.0/20 2400:cb00::/32 2a06:98c0::/29\n", want)
		count(t, s, "include ", 0)
	}
	// OpenLiteSpeed ignores both fields.
	for _, n := range []string{"php-force", "php", "blocked-static"} {
		plain := olsCases()[n]
		with := plain
		with.CFInclude, with.CFTrusted = "/usr/local/lsws/panel/cloudflare-realip.conf", []string{"173.245.48.0/20"}
		a, err1 := renderOLSVhost(plain, "")
		b, err2 := renderOLSVhost(with, "")
		if err1 != nil || err2 != nil || string(a) != string(b) {
			t.Fatalf("%s: OpenLiteSpeed changed with the Cloudflare fields: %v %v", n, err1, err2)
		}
	}
	// Values that could inject directives are refused.
	for _, bad := range []func(*vhostData){
		func(d *vhostData) { d.CFInclude = "/etc/nginx/panel/x.conf; return 200" },
		func(d *vhostData) { d.CFInclude = "panel/cloudflare-realip.conf" },
		func(d *vhostData) { d.CFInclude = "/etc/nginx/panel/cloudflare-realip" },
		func(d *vhostData) { d.CFInclude = "/etc/nginx/../panel/x.conf" },
		func(d *vhostData) { d.CFTrusted = []string{"173.245.48.0/20\nRemoteIPHeader X-Evil"} },
		func(d *vhostData) { d.CFTrusted = []string{"0.0.0.0/0 all"} },
	} {
		d := cases["cloudflare-php"]
		bad(&d)
		if _, err := renderVhost(d); err == nil {
			t.Errorf("rendered %q %q", d.CFInclude, d.CFTrusted)
		}
		if _, err := renderApacheVhost(d, ""); err == nil {
			t.Errorf("Apache rendered %q %q", d.CFInclude, d.CFTrusted)
		}
	}
}

func TestNginxRealIPFile(t *testing.T) {
	m, _ := realIPTestManager(t, ServerNginx)
	b, err := m.nginxRealIPBytes()
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, p := range geoip.Cloudflare {
		mustContain(t, s, "\nset_real_ip_from "+p+";\n")
	}
	mustContain(t, s, "\nreal_ip_header CF-Connecting-IP;\n", "Managed by")
	mustNotContain(t, s, "real_ip_recursive", "X-Forwarded-For", "127.0.0.1", "0.0.0.0/0")
	if n := strings.Count(s, "set_real_ip_from "); n != len(geoip.Cloudflare) {
		t.Fatalf("%d set_real_ip_from lines, want %d", n, len(geoip.Cloudflare))
	}
	// The stored list wins over the built-in one; a damaged one does not.
	writeCFList(t, m, altCloudflare())
	b, _ = m.nginxRealIPBytes()
	if strings.Count(string(b), "set_real_ip_from ") != len(altCloudflare()) || !strings.Contains(string(b), "set_real_ip_from 2001:db8:cf::/48;\n") ||
		strings.Contains(string(b), " "+geoip.Cloudflare[0]+";") {
		t.Fatalf("stored list not used:\n%s", b)
	}
	os.WriteFile(filepath.Join(m.geoDir(), geoCFFile), []byte(`["0.0.0.0/0; real_ip_header X"]`), 0o644)
	b, _ = m.nginxRealIPBytes()
	if strings.Count(string(b), "set_real_ip_from ") != len(geoip.Cloudflare) {
		t.Fatalf("damaged list used:\n%s", b)
	}
	// It is one of Nginx's base files, so a vhost never includes a missing file.
	base, err := nginxServer{m}.baseFiles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := base[m.nginxRealIPConf()]; !ok || filepath.Base(m.nginxRealIPConf()) != "cloudflare-realip.conf" ||
		filepath.Dir(m.nginxRealIPConf()) != (nginxServer{m}).snippetDir() {
		t.Fatalf("not a base file: %s", m.nginxRealIPConf())
	}
}

func TestRealIPVhost(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []string{ServerNginx, ServerApache, ServerOLS} {
		m, rw := realIPTestManager(t, kind)
		site := addSite(t, m, &store.Site{Domain: "cf.example.com", SysUser: "cf_example_com", PHPVersion: "8.3"})
		m.store.SetSiteProtect(ctx, &store.SiteProtect{SiteID: site.ID, LockOn: true})
		if _, err := m.vhostBytes(ctx, site); err != nil {
			t.Fatal(err)
		}
		if d := rw.last(t); d.CFInclude != "" || len(d.CFTrusted) != 0 {
			t.Fatalf("%s: on without the setting: %+v", kind, d)
		}
		if prot, _ := m.store.SiteProtects(ctx); realIPInUse(prot) {
			t.Fatal("in use without the setting")
		}
		m.store.SetSiteProtect(ctx, &store.SiteProtect{SiteID: site.ID, CFRealIP: true})
		if prot, _ := m.store.SiteProtects(ctx); !realIPInUse(prot) {
			t.Fatal("not in use")
		}
		if _, err := m.vhostBytes(ctx, site); err != nil {
			t.Fatal(err)
		}
		d := rw.last(t)
		switch kind {
		case ServerNginx:
			if d.CFInclude != m.nginxRealIPConf() || len(d.CFTrusted) != 0 {
				t.Fatalf("nginx: %q %q", d.CFInclude, d.CFTrusted)
			}
		case ServerApache:
			if d.CFInclude != "" || !slices.Equal(d.CFTrusted, geoip.Cloudflare) {
				t.Fatalf("apache: %q %q", d.CFInclude, d.CFTrusted)
			}
		case ServerOLS:
			if d.CFInclude != "" || len(d.CFTrusted) != 0 {
				t.Fatalf("openlitespeed: %q %q", d.CFInclude, d.CFTrusted)
			}
		}
	}
}

func TestSetCloudflareRealIP(t *testing.T) {
	ctx := context.Background()
	var ue *usererr.Error

	m, rw := realIPTestManager(t, ServerNginx)
	site := addSite(t, m, &store.Site{Domain: "cf.example.com", SysUser: "cf_example_com", PHPVersion: "8.3"})
	if _, err := m.setCloudflareRealIP(ctx, site.ID, true); err != nil {
		t.Fatal(err)
	}
	if p, _ := m.store.SiteProtect(ctx, site.ID); !p.CFRealIP {
		t.Fatal("not saved")
	}
	shared, err := os.ReadFile(m.nginxRealIPConf())
	if err != nil || !strings.Contains(string(shared), "real_ip_header CF-Connecting-IP;") {
		t.Fatalf("shared file: %v\n%s", err, shared)
	}
	if !fileExists(m.vhostFile(site.Domain)) || rw.reloads != 1 || rw.last(t).CFInclude == "" {
		t.Fatalf("vhost written %v, %d reloads", fileExists(m.vhostFile(site.Domain)), rw.reloads)
	}
	// Again: nothing to do.
	if _, err := m.setCloudflareRealIP(ctx, site.ID, true); err != nil || rw.reloads != 1 {
		t.Fatalf("again: %v, %d reloads", err, rw.reloads)
	}
	// Off: the vhost no longer includes the file, which stays.
	if _, err := m.setCloudflareRealIP(ctx, site.ID, false); err != nil {
		t.Fatal(err)
	}
	if p, _ := m.store.SiteProtect(ctx, site.ID); p.CFRealIP || rw.last(t).CFInclude != "" || !fileExists(m.nginxRealIPConf()) {
		t.Fatalf("off: %+v", p)
	}

	// The site's own directives set real_ip_header already: Nginx would
	// refuse the duplicate.
	site.NginxCustom = "set_real_ip_from 10.0.0.0/8;\n  real_ip_header X-Forwarded-For;\n"
	m.store.UpdateSite(ctx, site)
	if _, err := m.setCloudflareRealIP(ctx, site.ID, true); !errors.As(err, &ue) || ue.Code != "cf_real_ip_custom" {
		t.Fatalf("custom directives: %v", err)
	}
	site.NginxCustom = "# real_ip_header is set by the panel\n"
	m.store.UpdateSite(ctx, site)

	// The web server refuses: the setting and the files go back.
	vhost, _ := os.ReadFile(m.vhostFile(site.Domain))
	writeCFList(t, m, altCloudflare())
	rw.err = errors.New("nginx: [emerg] test")
	if _, err := m.setCloudflareRealIP(ctx, site.ID, true); err == nil {
		t.Fatal("refused reload accepted")
	}
	if p, _ := m.store.SiteProtect(ctx, site.ID); p.CFRealIP {
		t.Fatal("setting kept after a refused reload")
	}
	if b, _ := os.ReadFile(m.nginxRealIPConf()); string(b) != string(shared) {
		t.Fatalf("shared file not restored:\n%s", b)
	}
	if b, _ := os.ReadFile(m.vhostFile(site.Domain)); string(b) != string(vhost) {
		t.Fatal("vhost not restored")
	}

	// OpenLiteSpeed: not offered (it can be turned off).
	m, _ = realIPTestManager(t, ServerOLS)
	site = addSite(t, m, &store.Site{Domain: "cf.example.com", SysUser: "cf_example_com", PHPVersion: "8.3"})
	if _, err := m.setCloudflareRealIP(ctx, site.ID, true); !errors.As(err, &ue) || ue.Code != "cf_real_ip_unsupported" {
		t.Fatalf("openlitespeed: %v", err)
	}
	if _, err := m.setCloudflareRealIP(ctx, site.ID, false); err != nil {
		t.Fatalf("openlitespeed off: %v", err)
	}

	// Apache turns mod_remoteip on.
	m, rw = realIPTestManager(t, ServerApache)
	site = addSite(t, m, &store.Site{Domain: "cf.example.com", SysUser: "cf_example_com", PHPVersion: "8.3"})
	m.run = &fakeRunner{outputs: map[string]fakeResult{"a2enmod": {err: errors.New("exit status 1")}}}
	if _, err := m.setCloudflareRealIP(ctx, site.ID, true); err == nil || !strings.Contains(err.Error(), "remoteip") {
		t.Fatalf("a2enmod failure: %v", err)
	}
	if p, _ := m.store.SiteProtect(ctx, site.ID); p.CFRealIP || rw.reloads != 0 {
		t.Fatal("saved without mod_remoteip")
	}
	m.run = &fakeRunner{}
	if _, err := m.setCloudflareRealIP(ctx, site.ID, true); err != nil || rw.reloads != 1 {
		t.Fatalf("apache: %v, %d reloads", err, rw.reloads)
	}
	if fileExists(m.nginxRealIPConf()) || !slices.Equal(rw.last(t).CFTrusted, geoip.Cloudflare) {
		t.Fatal("apache: wrong files")
	}
}

// cfAPI serves Cloudflare's list of addresses; list is the current one.
func cfAPI(t *testing.T, list *atomic.Value, hits *atomic.Int32) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		l := list.Load().([]string)
		if len(l) == 0 {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		var v4, v6 []string
		for _, p := range l {
			if strings.Contains(p, ":") {
				v6 = append(v6, `"`+p+`"`)
			} else {
				v4 = append(v4, `"`+p+`"`)
			}
		}
		fmt.Fprintf(w, `{"success":true,"result":{"ipv4_cidrs":[%s],"ipv6_cidrs":[%s]}}`, strings.Join(v4, ","), strings.Join(v6, ","))
	}))
	t.Cleanup(srv.Close)
	old := geoCloudflareURL
	geoCloudflareURL = srv.URL
	t.Cleanup(func() { geoCloudflareURL = old })
}

func TestRefreshCloudflareIPs(t *testing.T) {
	ctx := context.Background()
	var list atomic.Value
	var hits atomic.Int32
	next := altCloudflare()
	list.Store(next)
	cfAPI(t, &list, &hits)

	m, rw := realIPTestManager(t, ServerApache)
	now := time.Now()
	m.now = func() time.Time { return now }
	site := addSite(t, m, &store.Site{Domain: "cf.example.com", SysUser: "cf_example_com", PHPVersion: "8.3"})
	other := addSite(t, m, &store.Site{Domain: "plain.example.com", SysUser: "plain_example_com"})
	m.store.SetSiteProtect(ctx, &store.SiteProtect{SiteID: site.ID, CFRealIP: true})
	m.store.SetSiteProtect(ctx, &store.SiteProtect{SiteID: other.ID, LockOn: true})

	// Never fetched: fetched, and the site that trusts the list follows.
	m.refreshCloudflareIPs(ctx)
	if hits.Load() != 1 || !slices.Equal(m.geoCloudflare(), func() []string { l, _ := geoip.CheckPrefixes(next); return l }()) {
		t.Fatalf("%d fetches, list %v", hits.Load(), m.geoCloudflare())
	}
	if rw.reloads != 1 || !slices.Contains(rw.last(t).CFTrusted, "2001:db8:cf::/48") || rw.last(t).Domain != site.Domain {
		t.Fatalf("%d reloads, last %+v", rw.reloads, rw.last(t))
	}
	if fileExists(m.vhostFile(other.Domain)) {
		t.Fatal("a site without the setting was rewritten")
	}
	// Fresh: not fetched again.
	m.refreshCloudflareIPs(ctx)
	if hits.Load() != 1 {
		t.Fatal("fetched a fresh list")
	}
	// A month old: fetched; the same list rewrites nothing.
	old := now.Add(-cfListMaxAge - time.Hour)
	os.Chtimes(filepath.Join(m.geoDir(), geoCFFile), old, old)
	now = now.Add(cfRetry)
	m.refreshCloudflareIPs(ctx)
	if hits.Load() != 2 || rw.reloads != 1 {
		t.Fatalf("%d fetches, %d reloads", hits.Load(), rw.reloads)
	}
	// Cloudflare fails: the old list stays, and the next try waits.
	os.Chtimes(filepath.Join(m.geoDir(), geoCFFile), old, old)
	now = now.Add(cfRetry)
	list.Store([]string{})
	m.refreshCloudflareIPs(ctx)
	m.refreshCloudflareIPs(ctx)
	if hits.Load() != 3 || !slices.Contains(m.geoCloudflare(), "2001:db8:cf::/48") || rw.reloads != 1 {
		t.Fatalf("%d fetches, list %v", hits.Load(), m.geoCloudflare())
	}
	// A list that is not Cloudflare's (too few prefixes) is not taken.
	now = now.Add(cfRetry)
	list.Store([]string{"0.0.0.0/0", "::/0"})
	m.refreshCloudflareIPs(ctx)
	if hits.Load() != 4 || slices.Contains(m.geoCloudflare(), "0.0.0.0/0") {
		t.Fatalf("%d fetches, list %v", hits.Load(), m.geoCloudflare())
	}
}

func TestNginxRealIPDirective(t *testing.T) {
	for s, want := range map[string]bool{
		"real_ip_header X-Forwarded-For;":              true,
		"location / {\n    real_ip_header\tX-Real-IP;": true,
		"# real_ip_header X-Forwarded-For;":            false,
		"set_real_ip_from 10.0.0.0/8;":                 false,
		"proxy_set_header X-Real-IP $remote_addr;":     false,
	} {
		if got := nginxRealIPDirective.MatchString(s); got != want {
			t.Errorf("%q: %v", s, got)
		}
	}
}

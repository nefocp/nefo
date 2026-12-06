package hosting

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/geoip"
	"github.com/nefocp/nefo/internal/malware"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

// What the server-wide protections (Firewall & SSH: the website jails,
// country blocking; the malware scan schedule) need from the websites: their
// access logs, which of them sit behind Cloudflare, the country database in
// CSV form whatever the web server, and a scan of a site at low priority.

// AccessLogFiles lists the websites' access logs of the managed web server
// (<domain>.access.log, regular files only), none before one is installed.
func (m *Manager) AccessLogFiles() []string {
	if m.serverKind() == "" {
		return nil
	}
	matches, _ := filepath.Glob(filepath.Join(m.web().logDir(), "*.access.log"))
	var out []string
	for _, f := range matches {
		if st, err := os.Lstat(f); err == nil && st.Mode().IsRegular() {
			out = append(out, f)
		}
	}
	slices.Sort(out)
	return out
}

// CloudflarePrefixes are Cloudflare's addresses: the list fetched with the
// country data, or the one built into the panel.
func (m *Manager) CloudflarePrefixes() []string { return m.geoCloudflare() }

// CFSite is a website whose visitors come through Cloudflare's proxy.
type CFSite struct {
	Domain string `json:"domain"`
	// RealIP: "Visitors come through Cloudflare's proxy" is on, so its log
	// holds the visitors' addresses (Nginx and Apache).
	RealIP bool `json:"real_ip"`
	// Seen: the latest lines of its access log come from Cloudflare's
	// addresses.
	Seen bool `json:"seen"`
}

// cfTail is how much of the end of each access log CloudflareSites reads.
const cfTail = 16 << 10

// CloudflareSites lists the websites whose visitors come through
// Cloudflare's proxy: the ones set so, and the ones whose access log ends
// with requests from Cloudflare's addresses. It reads the last 16 KB of
// each log, at most 500 websites.
func (m *Manager) CloudflareSites(ctx context.Context) ([]CFSite, error) {
	out := []CFSite{}
	sites, err := m.store.ListSites(ctx)
	if err != nil {
		return out, err
	}
	prot, _ := m.store.SiteProtects(ctx)
	realIP := map[int64]bool{}
	for _, p := range prot {
		realIP[p.SiteID] = p.CFRealIP
	}
	var cf []netip.Prefix
	for _, s := range m.geoCloudflare() {
		if p, err := netip.ParsePrefix(s); err == nil {
			cf = append(cf, p)
		}
	}
	dir := ""
	if m.serverKind() != "" {
		dir = m.web().logDir()
	}
	for i, site := range sites {
		if i == 500 || ctx.Err() != nil {
			break
		}
		c := CFSite{Domain: site.Domain, RealIP: realIP[site.ID]}
		if dir != "" && !c.RealIP {
			c.Seen = logFromCloudflare(filepath.Join(dir, site.Domain+".access.log"), cf)
		}
		if c.RealIP || c.Seen {
			out = append(out, c)
		}
	}
	return out, nil
}

// logFromCloudflare reports whether most of the last lines of an access log
// come from Cloudflare's addresses.
func logFromCloudflare(path string, cf []netip.Prefix) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	off := max(st.Size()-cfTail, 0)
	b := make([]byte, min(st.Size(), cfTail))
	n, _ := f.ReadAt(b, off)
	b = b[:n]
	if off > 0 {
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			b = b[i+1:]
		}
	}
	lines, from := 0, 0
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		addr, _, _ := strings.Cut(sc.Text(), " ")
		a, err := netip.ParseAddr(addr)
		if err != nil {
			continue
		}
		lines++
		for _, p := range cf {
			if p.Contains(a.Unmap()) {
				from++
				break
			}
		}
	}
	return lines > 0 && from*2 > lines
}

// ---- the country database for the server's firewall ----

// GeoCSVInfo describes the stored CSV country database.
type GeoCSVInfo struct {
	Month   string    `json:"month"`
	Fetched time.Time `json:"fetched"`
}

// GeoCSV describes the stored CSV country database (Month "" when there is
// none).
func (m *Manager) GeoCSV() GeoCSVInfo {
	meta := m.readGeoMeta()["csv"]
	if meta == nil || !fileExists(m.geoDataFile("csv")) {
		return GeoCSVInfo{}
	}
	return GeoCSVInfo{Month: meta.Month, Fetched: meta.Fetched}
}

// EnsureGeoCSV downloads DB-IP's CSV country database if it is not stored
// yet. The server's firewall needs this form whatever the web server
// (OpenLiteSpeed's websites use the MaxMind DB form).
func (m *Manager) EnsureGeoCSV(ctx context.Context) error {
	m.geoMu.Lock()
	defer m.geoMu.Unlock()
	if m.readGeoMeta()["csv"] != nil && fileExists(m.geoDataFile("csv")) {
		return nil
	}
	meta, err := m.geoDownload(ctx, "csv", m.now())
	if err != nil {
		m.log.Warn("country database", "err", err)
		return usererr.New("geo_download_failed", err.Error())
	}
	meta.Tried = meta.Fetched
	all := m.readGeoMeta()
	all["csv"] = meta
	return m.writeGeoMeta(all)
}

// RefreshGeoCSV replaces the CSV country database with DB-IP's monthly
// edition once it is out, as RefreshGeoDB does for the websites: at most
// every 12 hours, and only when called (while the server's country block is
// on). It reports whether the stored edition changed.
func (m *Manager) RefreshGeoCSV(ctx context.Context) bool {
	m.geoMu.Lock()
	defer m.geoMu.Unlock()
	all := m.readGeoMeta()
	cur := all["csv"]
	now := m.now()
	if cur != nil && (cur.Month == now.UTC().Format("2006-01") || now.Sub(cur.Tried) < 12*time.Hour) {
		return false
	}
	meta, err := m.geoDownload(ctx, "csv", now)
	if err != nil || (cur != nil && meta.Month == cur.Month) {
		if err != nil {
			m.log.Warn("country database refresh", "err", err)
		}
		if cur != nil {
			cur.Tried = now
			m.writeGeoMeta(all)
		}
		return false
	}
	meta.Tried = now
	all["csv"] = meta
	m.writeGeoMeta(all)
	m.log.Info("country database updated", "month", meta.Month)
	return true
}

// ServerGeo reads the CSV country database once: the ranges of the
// countries listed, and the country of each address in addrs ("" for
// reserved addresses).
func (m *Manager) ServerGeo(ctx context.Context, countries []string, addrs []netip.Addr) (v4, v6 []geoip.Range, cc map[netip.Addr]string, month string, err error) {
	rc, meta, err := m.openGeoCSV()
	if err != nil {
		return nil, nil, nil, "", err
	}
	defer rc.Close()
	want := map[string]bool{}
	for _, c := range countries {
		want[c] = true
	}
	cc = map[netip.Addr]string{}
	todo := slices.Clone(addrs)
	_, err = geoip.Scan(rc, nil, func(r geoip.Range) {
		if want[r.CC] {
			if r.Lo.Is4() {
				v4 = append(v4, r)
			} else {
				v6 = append(v6, r)
			}
		}
		for i := 0; i < len(todo); i++ {
			a := todo[i]
			if a.Is4() == r.Lo.Is4() && !a.Less(r.Lo) && !r.Hi.Less(a) {
				if r.CC != geoip.Reserved {
					cc[a] = r.CC
				}
				todo = slices.Delete(todo, i, i+1)
				i--
			}
		}
	})
	if err != nil {
		return nil, nil, nil, "", err
	}
	return v4, v6, cc, meta.Month, nil
}

// ---- scheduled malware scans ----

// ScanSiteScheduled scans a site at the lowest CPU and disk priority and
// returns the findings that the site's previous scan did not have (same
// file, rule, size and modification time).
func (m *Manager) ScanSiteScheduled(ctx context.Context, id int64, clamav bool, lg Logger) ([]malware.Finding, error) {
	known := map[string]bool{}
	if prev, err := m.store.MalwareScan(ctx, id); err == nil {
		var fs []malware.Finding
		if json.Unmarshal([]byte(prev.Findings), &fs) == nil {
			for _, f := range fs {
				known[FindingKey(f)] = true
			}
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	var found []malware.Finding
	err := m.scanSite(ctx, id, clamav, lg, true, func(fs []malware.Finding) {
		for _, f := range fs {
			if !known[FindingKey(f)] {
				found = append(found, f)
			}
		}
	})
	return found, err
}

// FindingKey identifies a finding across scans: a file changed since is
// reported again.
func FindingKey(f malware.Finding) string {
	return fmt.Sprintf("%s\x00%s\x00%d\x00%d", f.Path, f.Rule, f.Size, f.ModTime.Unix())
}

// siteHasFiles reports whether a site's folder exists (a scan has
// something to read).
func (m *Manager) SiteHasFiles(site *store.Site) bool {
	st, err := os.Stat(m.paths.siteRoot(site.Domain))
	return err == nil && st.IsDir()
}

// ServerBusy reports why the server is too busy for a scheduled scan now:
// a load average over the last minute of at least one per CPU, or under
// 150 MB of memory available. "" when it is not busy. The CPUs are those
// the system schedules the panel on, not a container's CPU quota: the
// load average counts the whole machine.
func ServerBusy() string {
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		if f := strings.Fields(string(b)); len(f) > 0 {
			cpus := runtime.NumCPU()
			if l, err := strconv.ParseFloat(f[0], 64); err == nil && l >= float64(cpus) {
				return fmt.Sprintf("load %.2f on %d CPU", l, cpus)
			}
		}
	}
	if avail := memAvailable(); avail > 0 && avail < 150<<20 {
		return fmt.Sprintf("%d MB of memory available", avail>>20)
	}
	return ""
}

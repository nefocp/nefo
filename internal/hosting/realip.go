package hosting

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

// The visitor's own address behind Cloudflare's proxy. A website whose DNS
// record Cloudflare proxies gets every request from Cloudflare's addresses;
// with this setting (store.SiteProtect.CFRealIP, off by default) the web
// server takes the visitor's address from CF-Connecting-IP instead, so the
// site's access log, PHP's REMOTE_ADDR, the blocked addresses, the rate
// limit and the traffic statistics see the visitor. The header is trusted
// only on requests from Cloudflare's addresses: anyone else could send it.
//
//   - Nginx: the realip module. One shared file (cloudflare-realip.conf in
//     the panel's folder, a base file, so it always exists) holds a
//     set_real_ip_from line per Cloudflare prefix and
//     "real_ip_header CF-Connecting-IP"; the site's server blocks include
//     it. Without real_ip_recursive, the header's last address is used.
//   - Apache: mod_remoteip, as country blocking already does (RemoteIPHeader
//     and RemoteIPTrustedProxy in the virtual host).
//   - OpenLiteSpeed: not offered. Its "Use Client IP in Header" is a
//     server-wide setting, and its "Trusted IP Only" mode takes the address
//     from CF-Connecting-IP or X-Real-IP, whichever comes last, or else from
//     the first address of X-Forwarded-For (OpenLiteSpeed's
//     src/http/httpsession.cpp and httpreq.cpp). Cloudflare passes a
//     visitor's own X-Real-IP and X-Forwarded-For on, so visitors could
//     choose the address PHP and the access rules see. Country blocking
//     there uses Cloudflare's CF-IPCountry instead (see geo.go). The
//     server configuration sets useIpInProxyHeader to 0: left unset,
//     OpenLiteSpeed 1.9 trusts those headers from every client.
//
// Cloudflare's list is the one country blocking keeps (geoCloudflare: the
// list fetched from Cloudflare, or the one built into the panel). While a
// website uses the setting, the hourly maintenance refreshes it once it is
// a month old, and rewrites the files that hold it. Nothing runs and
// nothing is downloaded while no website uses either feature.

// cfListMaxAge is the age at which Cloudflare's stored list is fetched again
// while a website trusts it; cfRetry spaces out failed attempts.
const (
	cfListMaxAge = 30 * 24 * time.Hour
	cfRetry      = 12 * time.Hour
)

// nginxRealIPConf is the shared Nginx file with Cloudflare's addresses.
func (m *Manager) nginxRealIPConf() string {
	return filepath.Join(m.server(ServerNginx).snippetDir(), "cloudflare-realip.conf")
}

var nginxRealIPTmpl = mustTemplate("nginx-realip", `# Managed by {{app}}. Do not edit: the panel rewrites this file.
# Included by the websites whose visitors come through Cloudflare's proxy
# (Websites → Block access): for requests from Cloudflare's addresses, and
# only those, the visitor's address is the one in CF-Connecting-IP. The list
# is refreshed every month while a website uses it.
{{- range .}}
set_real_ip_from {{.}};
{{- end}}
real_ip_header CF-Connecting-IP;
`)

// nginxRealIPBytes renders the shared file from Cloudflare's current list.
func (m *Manager) nginxRealIPBytes() ([]byte, error) {
	cf := m.geoCloudflare()
	if len(cf) == 0 {
		return nil, errors.New("no Cloudflare addresses to trust")
	}
	for _, p := range cf {
		if !safeCIDR(p) {
			return nil, fmt.Errorf("refusing to render the Cloudflare address %q", p)
		}
	}
	return render(nginxRealIPTmpl, cf)
}

// realIPVhost fills in the visitor's address behind Cloudflare for a site
// that has the setting.
func (m *Manager) realIPVhost(p *store.SiteProtect, d *vhostData) {
	if !p.CFRealIP {
		return
	}
	switch m.serverKind() {
	case ServerNginx:
		d.CFInclude, d.CFRealIP = m.nginxRealIPConf(), true
	case ServerApache:
		d.CFTrusted, d.CFRealIP = m.geoCloudflare(), true
	}
}

// checkRealIP validates the Cloudflare fields of vhostData.
func (d *vhostData) checkRealIP() error {
	if d.CFInclude != "" && (!safePath(d.CFInclude) || !strings.HasPrefix(d.CFInclude, "/") || !strings.HasSuffix(d.CFInclude, ".conf")) {
		return fmt.Errorf("refusing to render the include %q", d.CFInclude)
	}
	for _, c := range d.CFTrusted {
		if !safeCIDR(c) {
			return fmt.Errorf("refusing to render the trusted address %q", c)
		}
	}
	return nil
}

// nginxRealIPDirective finds real_ip_header in a site's own Nginx
// directives: set twice in the server block, Nginx refuses the
// configuration ("directive is duplicate").
var nginxRealIPDirective = regexp.MustCompile(`(?m)^[ \t]*real_ip_header[ \t]`)

// SetCloudflareRealIP turns the visitor's address from Cloudflare's proxy on
// or off for a site (see above). If the web server rejects the result, the
// old setting and files are put back.
func (m *Manager) SetCloudflareRealIP(ctx context.Context, id int64, on bool) (*store.Site, error) {
	if !m.Supported() {
		return nil, ErrUnsupported
	}
	if !fileExists(m.web().hookFile()) {
		return nil, ErrNotReady
	}
	if err := m.tryLock(); err != nil {
		return nil, err
	}
	defer m.ops.Unlock()
	return m.setCloudflareRealIP(ctx, id, on)
}

// setCloudflareRealIP is SetCloudflareRealIP once the web server is known
// to be ready; the caller holds ops.
func (m *Manager) setCloudflareRealIP(ctx context.Context, id int64, on bool) (*store.Site, error) {
	kind := m.serverKind()
	if on && kind != ServerNginx && kind != ServerApache {
		return nil, usererr.New("cf_real_ip_unsupported")
	}
	site, err := m.store.SiteByID(ctx, id)
	if err != nil {
		return nil, err
	}
	p, err := m.store.SiteProtect(ctx, id)
	if err != nil {
		return nil, err
	}
	if p.CFRealIP == on {
		return site, nil
	}
	if on && kind == ServerNginx && nginxRealIPDirective.MatchString(site.NginxCustom) {
		return nil, usererr.New("cf_real_ip_custom")
	}
	if on && kind == ServerApache {
		if err := m.apacheEnableRemoteIP(ctx); err != nil {
			return nil, err
		}
	}
	old := *p
	p.CFRealIP = on
	if err := m.store.SetSiteProtect(ctx, p); err != nil {
		return nil, err
	}
	if err := m.applyRealIP(ctx, []*store.Site{site}); err != nil {
		if err2 := m.store.SetSiteProtect(context.WithoutCancel(ctx), &old); err2 != nil {
			m.log.Warn("restore the Cloudflare setting", "domain", site.Domain, "err", err2)
		}
		return nil, err
	}
	return site, nil
}

// applyRealIP writes Nginx's shared file and the vhosts of sites as the
// stored settings and Cloudflare's list make them, and reloads the web
// server if a file changed. If the web server rejects the result, the old
// files are put back. The caller holds ops.
func (m *Manager) applyRealIP(ctx context.Context, sites []*store.Site) error {
	files := map[string][]byte{}
	var order []string
	add := func(path string, data []byte) {
		files[path] = data
		order = append(order, path)
	}
	if m.serverKind() == ServerNginx {
		data, err := m.nginxRealIPBytes()
		if err != nil {
			return err
		}
		add(m.nginxRealIPConf(), data)
	}
	for _, s := range sites {
		data, err := m.vhostBytes(ctx, s)
		if err != nil {
			return err
		}
		add(m.vhostFile(s.Domain), data)
	}
	type saved struct {
		data    []byte
		existed bool
	}
	backup := map[string]saved{}
	undo := func() {
		for path, s := range backup {
			if s.existed {
				writeFile(path, s.data, 0o644)
			} else {
				os.Remove(path)
			}
		}
	}
	// The shared file first: the vhosts include it.
	for _, path := range order {
		old, err := os.ReadFile(path)
		if err == nil && bytes.Equal(old, files[path]) {
			continue
		}
		backup[path] = saved{old, err == nil}
		if err := mkdir(filepath.Dir(path), 0o755); err != nil {
			undo()
			return err
		}
		if err := writeFile(path, files[path], 0o644); err != nil {
			undo()
			return err
		}
	}
	if len(backup) == 0 {
		return nil
	}
	ws := m.web()
	if err := ws.reload(ctx); err != nil {
		undo()
		ws.reload(context.WithoutCancel(ctx))
		return err
	}
	return nil
}

// applyCloudflareIPs brings the files that hold Cloudflare's list in line
// with it, after the list changed: Nginx's shared file, and the vhosts of
// the sites that use the setting or country blocking (Apache's trusted
// addresses, OpenLiteSpeed's country rules). The caller holds ops.
func (m *Manager) applyCloudflareIPs(ctx context.Context) error {
	prot, err := m.store.SiteProtects(ctx)
	if err != nil {
		return err
	}
	use := map[int64]bool{}
	for _, p := range prot {
		use[p.SiteID] = p.CFRealIP || p.GeoOn()
	}
	all, err := m.store.ListSites(ctx)
	if err != nil {
		return err
	}
	var sites []*store.Site
	for _, s := range all {
		if use[s.ID] {
			sites = append(sites, s)
		}
	}
	return m.applyRealIP(ctx, sites)
}

// refreshCloudflareIPs fetches Cloudflare's list again once the stored one
// is cfListMaxAge old (or was never fetched), at most every cfRetry, and
// rewrites the files that hold it if it changed. It runs from the hourly
// maintenance loop (RefreshGeoDB) while a website uses the setting or
// country blocking.
func (m *Manager) refreshCloudflareIPs(ctx context.Context) {
	m.geoMu.Lock()
	now := m.now()
	if fi, err := os.Stat(filepath.Join(m.geoDir(), geoCFFile)); (err == nil && now.Sub(fi.ModTime()) < cfListMaxAge) ||
		(!m.cfTried.IsZero() && now.Sub(m.cfTried) < cfRetry) {
		m.geoMu.Unlock()
		return
	}
	m.cfTried = now
	before := m.geoCloudflare()
	if err := mkdir(m.geoDir(), 0o755); err != nil {
		m.geoMu.Unlock()
		m.log.Warn("cloudflare addresses", "err", err)
		return
	}
	m.refreshCloudflare(ctx)
	changed := !slices.Equal(before, m.geoCloudflare())
	m.geoMu.Unlock()
	if !changed {
		return
	}
	m.ops.Lock()
	defer m.ops.Unlock()
	if err := m.applyCloudflareIPs(ctx); err != nil {
		m.log.Warn("files after the Cloudflare address refresh", "err", err)
		return
	}
	m.log.Info("cloudflare addresses updated")
}

// realIPInUse reports whether some site on Apache needs mod_remoteip for
// the setting (Refresh turns it on).
func realIPInUse(prot []*store.SiteProtect) bool {
	for _, p := range prot {
		if p.CFRealIP {
			return true
		}
	}
	return false
}

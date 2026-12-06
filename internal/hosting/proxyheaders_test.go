package hosting

import (
	"strings"
	"testing"
)

// The forwarding headers of app sites, Docker apps and reverse proxy sites
// (proxyheaders.go): the backend gets one address, the visitor's as the
// web server saw it, and none of the visitor's own forwarding headers.

// proxyHeaderCases: an app site (also a Docker app's), a reverse proxy site
// with and without X-Forwarded-*, each with and without the Cloudflare
// setting, over HTTP and HTTPS, and an app site with country blocking only
// (Apache then trusts Cloudflare's addresses too, without the setting).
func proxyHeaderCases() map[string]vhostData {
	c := nginxVhostCases()
	cf := func(d vhostData) vhostData {
		d.CFInclude = "/etc/nginx/panel/cloudflare-realip.conf"
		d.CFTrusted = []string{"173.245.48.0/20", "2400:cb00::/32"}
		d.CFRealIP = true
		return d
	}
	geo := func(d vhostData) vhostData {
		d.GeoMode, d.GeoRegex = GeoBlock, "CN"
		d.GeoFiles = []string{"/etc/apache2/panel/geo/CN.conf"}
		d.CFTrusted = []string{"173.245.48.0/20", "2400:cb00::/32"}
		d.GeoCF = addrRegex(d.CFTrusted)
		return d
	}
	off := func(d vhostData) vhostData {
		u := *d.Upstream
		u.Forwarded = false
		d.Upstream = &u
		return d
	}
	return map[string]vhostData{
		"app":           c["app"],
		"app-force":     c["app-force"],
		"app-cf":        cf(c["app"]),
		"app-geo":       geo(c["app"]),
		"proxy":         c["proxy"],
		"proxy-ssl":     c["proxy-ssl"],
		"proxy-cf":      cf(c["proxy"]),
		"proxy-off":     off(c["proxy"]),
		"proxy-off-cf":  cf(off(c["proxy"])),
		"proxy-named":   c["proxy-named-https"],
		"everything-up": c["everything-proxy"],
	}
}

func forwarding(d vhostData) bool { return d.Upstream == nil || d.Upstream.Forwarded }

func TestNginxProxyHeaders(t *testing.T) {
	for name, d := range proxyHeaderCases() {
		out, err := renderVhost(d)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		s := string(out)
		// The visitor's own X-Forwarded-For is never kept and added to.
		mustNotContain(t, s, "$proxy_add_x_forwarded_for", "$http_x_forwarded")
		for _, h := range proxyClearHeaders {
			if strings.Count(s, "proxy_set_header "+h+` "";`) != strings.Count(s, "proxy_pass ")-strings.Count(s, "proxy_pass http://unix:") {
				t.Errorf("%s: %s not cleared in every proxied location:\n%s", name, h, s)
			}
		}
		if forwarding(d) {
			mustContain(t, s,
				"proxy_set_header X-Real-IP $remote_addr;",
				"proxy_set_header X-Forwarded-For $remote_addr;",
				"proxy_set_header X-Forwarded-Proto $scheme;",
				"proxy_set_header X-Forwarded-Host $host;")
		} else {
			mustContain(t, s,
				`proxy_set_header X-Real-IP "";`,
				`proxy_set_header X-Forwarded-For "";`,
				`proxy_set_header X-Forwarded-Proto "";`,
				`proxy_set_header X-Forwarded-Host "";`)
			// (the Git webhook's own location still sets X-Real-IP)
			mustNotContain(t, s, "X-Forwarded-For $remote_addr", "X-Forwarded-Proto $scheme")
		}
		// Behind Cloudflare, with the setting, the app reading
		// CF-Connecting-IP gets the address the server trusted, not one sent
		// straight to it; otherwise it gets none.
		set, unset := "proxy_set_header CF-Connecting-IP $remote_addr;", `proxy_set_header CF-Connecting-IP "";`
		if !d.CFRealIP || !forwarding(d) {
			set, unset = unset, set
		}
		if strings.Count(s, set) != strings.Count(s, "proxy_pass ")-strings.Count(s, "proxy_pass http://unix:") || strings.Contains(s, unset) {
			t.Errorf("%s: want %q in every proxied location:\n%s", name, set, s)
		}
	}
}

func TestApacheProxyHeaders(t *testing.T) {
	for name, d := range proxyHeaderCases() {
		d.LogDir, d.SnippetDir, d.EmptyRoot = "/var/log/apache2", "/etc/apache2/panel", "/var/lib/panel-acme"
		if d.AuthFile != "" {
			d.AuthFile = "/etc/apache2/panel/auth/example.com.htpasswd"
		}
		if d.CustomFile != "" {
			d.CustomFile = "/etc/apache2/panel/custom/example.com.conf"
		}
		s := renderApacheCase(t, d)
		hosts := strings.Count(s, "<VirtualHost")
		count := func(line string) int { return strings.Count(s, "    "+line+"\n") }
		// mod_proxy adds X-Forwarded-For, -Host and -Server to what is left:
		// the visitor's own are removed first in every virtual host.
		for _, h := range append([]string{"X-Forwarded-For", "X-Forwarded-Host"}, proxyClearHeaders...) {
			if n := count("RequestHeader unset " + h); n != hosts-boolInt(d.ForceHTTPS) {
				t.Errorf("%s: %q in %d of %d virtual hosts:\n%s", name, "RequestHeader unset "+h, n, hosts, s)
			}
		}
		if forwarding(d) {
			mustContain(t, s, "\n    RequestHeader set X-Real-IP expr=%{REMOTE_ADDR}\n", "\n    RequestHeader set X-Forwarded-Proto expr=%{REQUEST_SCHEME}\n")
			mustNotContain(t, s, "ProxyAddHeaders Off")
		} else {
			mustContain(t, s, "ProxyAddHeaders Off", "RequestHeader unset X-Real-IP\n", "RequestHeader unset X-Forwarded-Proto\n")
			// (the Git webhook's own location still sets X-Real-IP)
			mustNotContain(t, s, "\n    RequestHeader set X-Real-IP", "RequestHeader set X-Forwarded-Proto")
		}
		// Only with the setting, not for country blocking alone.
		set, unset := "RequestHeader set CF-Connecting-IP expr=%{REMOTE_ADDR}", "RequestHeader unset CF-Connecting-IP"
		if !d.CFRealIP || !forwarding(d) {
			set, unset = unset, set
		}
		if n := count(set); n != hosts-boolInt(d.ForceHTTPS) || strings.Contains(s, unset) {
			t.Errorf("%s: %q in %d of %d virtual hosts:\n%s", name, set, n, hosts, s)
		}
	}
}

func TestOLSProxyHeaders(t *testing.T) {
	c := olsCases()
	off := c["proxy"]
	u := *off.Upstream
	u.Forwarded = false
	off.Upstream = &u
	for name, v := range map[string]olsVhost{
		"app": c["app"], "app-force": c["app-force"], "proxy": c["proxy"], "proxy-off": off,
		"proxy-named": c["proxy-named-https"], "everything-proxy": c["everything-proxy"],
	} {
		s := renderOLSCase(t, v)
		// OpenLiteSpeed appends the client's address to a visitor's own
		// X-Forwarded-For: it is removed, with or without the option, and
		// OpenLiteSpeed then sends the client's address alone.
		// CF-Connecting-IP is always removed (no Cloudflare setting there).
		block := s[strings.Index(s, "  context / {"):]
		block = block[:strings.Index(block, "\nEND_extraHeaders")+1]
		for _, h := range append([]string{"X-Real-IP", "X-Forwarded-For", "CF-Connecting-IP"}, proxyClearHeaders...) {
			if !strings.Contains(block, "\nRequestHeader unset "+h+"\n") {
				t.Errorf("%s: %s not removed in the proxied context:\n%s", name, h, block)
			}
		}
		mustNotContain(t, block, "RequestHeader set ")
	}
}

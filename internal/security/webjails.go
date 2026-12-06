package security

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/usererr"
)

// Website jails: optional fail2ban jails that read the websites' access
// logs. Nginx, Apache and OpenLiteSpeed all write them in Nginx's
// "combined" format (the panel's templates), one file per website:
//
//	198.51.100.7 - - [06/Dec/2026:10:00:00 +0000] "POST /wp-login.php HTTP/1.1" 200 4512 "-" "Mozilla/5.0"
//
// The address is the one that connected, or, on a website whose visitors
// come through Cloudflare with "Visitors come through Cloudflare's proxy"
// on (Nginx, Apache), the visitor's. A firewall ban of a visitor behind
// Cloudflare does not stop their requests (they arrive from Cloudflare),
// and banning one of Cloudflare's addresses would block every visitor that
// comes through it, on every website: Cloudflare's addresses are never
// banned (ignoreip), and the page names the websites behind it.
//
// Bans use nftables (fail2ban's nftables-multiport action; the panel
// installs nft with the jails) on ports 80 and 443 only, TCP and UDP, so
// HTTP/3 (QUIC, UDP 443) is covered too: SSH and the panel stay reachable
// from a banned address. nftables' multiport action takes "tcp,udp" (one
// rule per protocol), which iptables-multiport doesn't: that is why these
// jails name their action instead of using the system's default.
// The jails read the files by polling (a stat per file per second), which
// needs no extra package; the files are listed by name and the list
// follows the websites (RefreshFail2ban, at start and every hour).

// The website jails, by name.
const (
	JailWordPress = "nefo-wordpress"
	JailScan      = "nefo-scan"
	JailAuth      = "nefo-auth"
)

// WebJailNames are the website jails in the order the page lists them.
var WebJailNames = []string{JailWordPress, JailScan, JailAuth}

// JailSettings are one website jail's switch and limits: an address that
// matches the filter MaxRetry times within FindTime minutes is banned for
// BanTime minutes.
type JailSettings struct {
	On       bool `json:"on"`
	MaxRetry int  `json:"maxretry"`
	FindTime int  `json:"findtime"` // minutes
	BanTime  int  `json:"bantime"`  // minutes
}

// WebJails are the website jails' settings, and the addresses that no jail
// ever bans.
type WebJails struct {
	WordPress JailSettings `json:"wordpress"`
	// XMLRPC: the WordPress jail counts POST requests to xmlrpc.php too
	// (nil, as in settings saved before it existed, is on). Jetpack and
	// the WordPress mobile app use xmlrpc.php: their sites turn it off.
	XMLRPC *bool        `json:"xmlrpc"`
	Scan   JailSettings `json:"scan"`
	Auth   JailSettings `json:"auth"`
	// Ignore are addresses and networks no jail bans, the sshd and panel
	// jails included (fail2ban's ignoreip).
	Ignore []string `json:"ignore"`
}

// DefaultWebJails are the settings before the administrator changes them:
// every jail off.
func DefaultWebJails() WebJails {
	return WebJails{
		WordPress: JailSettings{MaxRetry: 10, FindTime: 10, BanTime: 60},
		XMLRPC:    boolPtr(true),
		Scan:      JailSettings{MaxRetry: 8, FindTime: 10, BanTime: 60},
		Auth:      JailSettings{MaxRetry: 10, FindTime: 10, BanTime: 60},
		Ignore:    []string{},
	}
}

// jails returns the jails' settings by name.
func (w *WebJails) jails() map[string]*JailSettings {
	return map[string]*JailSettings{JailWordPress: &w.WordPress, JailScan: &w.Scan, JailAuth: &w.Auth}
}

func boolPtr(b bool) *bool { return &b }

// XMLRPCOn reports whether the WordPress jail counts xmlrpc.php (the
// default).
func (w WebJails) XMLRPCOn() bool { return w.XMLRPC == nil || *w.XMLRPC }

// AnyOn reports whether a website jail is on.
func (w WebJails) AnyOn() bool { return w.WordPress.On || w.Scan.On || w.Auth.On }

// maxIgnore is how many addresses the never-ban list may hold.
const maxIgnore = 50

// Check validates the settings and returns them in canonical form: the
// limits in range, the never-ban list as addresses and networks (no
// duplicates, none wider than a /8 or an IPv6 /16, which would turn the
// jails off for a large part of the internet).
func (w WebJails) Check() (WebJails, error) {
	out := w
	out.XMLRPC = boolPtr(w.XMLRPCOn())
	for name, j := range out.jails() {
		if j.MaxRetry < 1 || j.MaxRetry > 1000 || j.FindTime < 1 || j.FindTime > 1440 || j.BanTime < 1 || j.BanTime > 43200 {
			return out, usererr.New("invalid_jail_limits", name)
		}
	}
	ignore, err := checkAddrList(w.Ignore, maxIgnore)
	if err != nil {
		return out, err
	}
	out.Ignore = ignore
	return out, nil
}

// checkAddrList checks a list of addresses and networks (IPv4 or IPv6) and
// returns it in canonical form.
func checkAddrList(in []string, limit int) ([]string, error) {
	out := []string{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		p, err := parseNet(s)
		if err != nil || (p.Addr().Is4() && p.Bits() < 8) || (p.Addr().Is6() && p.Bits() < 16) {
			return nil, usererr.New("invalid_ip", s)
		}
		c := netString(p)
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	if len(out) > limit {
		return nil, usererr.New("too_many_addresses", strconv.Itoa(limit))
	}
	return out, nil
}

// parseNet reads an address or a network; an address is a /32 or /128.
func parseNet(s string) (netip.Prefix, error) {
	if a, err := netip.ParseAddr(s); err == nil {
		if a.Zone() != "" {
			return netip.Prefix{}, fmt.Errorf("zone in %q", s)
		}
		a = a.Unmap()
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	if p.Addr().Is4In6() {
		return netip.Prefix{}, fmt.Errorf("mapped address %q", s)
	}
	return p.Masked(), nil
}

// netString writes a network, or a single address without its /32 or /128.
func netString(p netip.Prefix) string {
	if p.Bits() == p.Addr().BitLen() {
		return p.Addr().String()
	}
	return p.String()
}

// Ignored reports whether addr is on the never-ban list (or loopback,
// which fail2ban never bans).
func (w WebJails) Ignored(addr string) bool {
	a := clientAddr(addr)
	if !a.IsValid() {
		return false
	}
	if a.IsLoopback() {
		return true
	}
	for _, s := range w.Ignore {
		if p, err := parseNet(s); err == nil && p.Contains(a) {
			return true
		}
	}
	return false
}

// WebJailSource gives the website jails' settings, the websites' access
// logs and Cloudflare's addresses (SetWebJailSource).
type WebJailSource func(ctx context.Context) (cfg WebJails, logs []string, cloudflare []string)

// SetWebJailSource tells the manager where the website jails' settings and
// log files come from. Without one, only the sshd and panel jails exist.
func (m *Manager) SetWebJailSource(src WebJailSource) {
	m.mu.Lock()
	m.webJails = src
	m.mu.Unlock()
}

// webJailFile is the jail file of the website jails, next to panel.conf.
func (m *Manager) webJailFile() string {
	return filepath.Join(filepath.Dir(m.f2bJail), "nefo-web.conf")
}

// webFilterFile is a website jail's filter file, next to the panel's.
func (m *Manager) webFilterFile(name string) string {
	return filepath.Join(filepath.Dir(m.f2bFilter), name+".conf")
}

// The filters. Each line is "ADDR IDENT USER [TIME] "REQUEST" STATUS …".
// fail2ban cuts the time its datepattern found out of the line before it
// applies failregex, so the brackets are empty by then ("[]"), as in
// fail2ban's own nginx-botsearch filter.
// <ADDR> is an IPv4 or IPv6 address (fail2ban never looks a host name up
// for it). They are written so that Go's regexp reads them as Python's
// does (no look-arounds), which lets the unit tests run them.
const (
	logHead = `^<ADDR> \S+ \S+ \[[^\]]*\] `
	// WordPress: a POST to wp-login.php answered 200. A successful
	// sign-in answers 302; a refused one shows the form again with 200.
	wpLogin = logHead + `"POST /(?:[^" ?]*/)?wp-login\.php(?:\?[^" ]*)? HTTP/[0-9.]+" 200 `
	// And, unless turned off, a POST to xmlrpc.php: it answers 200 either
	// way, and system.multicall tries hundreds of passwords in one request.
	wpXMLRPC = logHead + `"POST /(?:[^" ?]*/)?xmlrpc\.php(?:\?[^" ]*)? HTTP/[0-9.]+" 200 `
	// Scanners: requests for files that only someone looking for leaks or
	// holes asks for (whatever the answer), and for PHP files that don't
	// exist (404). Other 404s are left alone: a page's broken links and
	// search engines' old addresses make them too.
	scanProbe  = logHead + `"[A-Z]+ /(?:[^" ?]*/)?(?:\.env(?:\.[A-Za-z0-9_-]+)?|\.git/[^" ]*|\.svn/[^" ]*|\.hg/[^" ]*|\.DS_Store|\.aws/[^" ]*|\.ssh/[^" ]*|\.htpasswd|wp-config\.php(?:\.[A-Za-z0-9_-]+|~)|(?:backup|backups|dump|database|db|site|www)\.(?:sql|sql\.gz|zip|tar|tar\.gz|tgz|rar|7z)|eval-stdin\.php|phpunit/[^" ]*)(?:\?[^" ]*)? HTTP/[0-9.]+" [0-9]{3} `
	scanPHP404 = logHead + `"[A-Z]+ /[^" ?]*\.php[0-9]?(?:\?[^" ]*)? HTTP/[0-9.]+" 404 `
	// HTTP basic authentication: 401 with a user name, so wrong
	// credentials. The browser's first request carries none (user "-") and
	// is answered 401 too: it is not counted.
	authFail = `^<ADDR> \S+ (?:[^-\s]\S*|-\S+) \[[^\]]*\] "[^"]*" 401 `
)

// webFilters are a website jail's failregex lines.
func webFilters(name string, cfg WebJails) []string {
	switch name {
	case JailWordPress:
		if cfg.XMLRPCOn() {
			return []string{wpLogin, wpXMLRPC}
		}
		return []string{wpLogin}
	case JailScan:
		return []string{scanProbe, scanPHP404}
	case JailAuth:
		return []string{authFail}
	}
	return nil
}

func webFilterConf(name string, cfg WebJails) string {
	var b strings.Builder
	b.WriteString("# Managed by the panel. Do not edit: the panel rewrites this file.\n[Definition]\n")
	for i, re := range webFilters(name, cfg) {
		if i == 0 {
			b.WriteString("failregex = " + re + "\n")
		} else {
			b.WriteString("            " + re + "\n")
		}
	}
	b.WriteString("ignoreregex =\n")
	// The time in the brackets, "06/Dec/2026:10:00:00 +0000".
	b.WriteString("datepattern = ^[^\\[]*\\[({DATE})\n")
	return b.String()
}

// webJailConf renders the website jails. It returns "" when no jail is on
// or there is no log to read.
func webJailConf(cfg WebJails, logs, cloudflare []string) string {
	if !cfg.AnyOn() || len(logs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(`# Managed by the panel. Do not edit: the panel rewrites this file.
# Website jails (Firewall & SSH, Brute-force protection): they read the
# websites' access logs and ban an address from ports 80 and 443.
`)
	ignore := append([]string{"127.0.0.1/8", "::1"}, cfg.Ignore...)
	ignore = append(ignore, cloudflare...)
	for _, name := range WebJailNames {
		j := cfg.jails()[name]
		if !j.On {
			continue
		}
		fmt.Fprintf(&b, "\n[%s]\nenabled = true\nfilter = %s\nbackend = polling\nbanaction = nftables-multiport\nport = 80,443\nprotocol = tcp,udp\n", name, name)
		fmt.Fprintf(&b, "maxretry = %d\nfindtime = %dm\nbantime = %dm\n", j.MaxRetry, j.FindTime, j.BanTime)
		b.WriteString("ignoreip = " + strings.Join(ignore, " ") + "\n")
		for i, l := range logs {
			if i == 0 {
				b.WriteString("logpath = " + l + "\n")
			} else {
				b.WriteString("          " + l + "\n")
			}
		}
	}
	return b.String()
}

// safeLogPath keeps a log file's name out of fail2ban's syntax: an absolute
// path of plain characters (websites' domains are), without "%", which
// fail2ban would interpolate, or spaces and newlines.
func safeLogPath(p string) bool {
	if !strings.HasPrefix(p, "/") || len(p) > 255 {
		return false
	}
	for _, c := range p {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("/._-", c)) {
			return false
		}
	}
	return true
}

// webJailFiles returns the website jails' files (path → content), with ""
// for a file that must not exist.
func (m *Manager) webJailFiles(ctx context.Context) map[string]string {
	files := map[string]string{}
	var cfg WebJails
	var logs, cf []string
	if m.webJails != nil {
		cfg, logs, cf = m.webJails(ctx)
	}
	var ok []string
	for _, l := range logs {
		if safeLogPath(l) {
			ok = append(ok, l)
		}
	}
	sort := slices.Clone(ok)
	slices.Sort(sort)
	conf := webJailConf(cfg, sort, cf)
	files[m.webJailFile()] = conf
	for _, name := range WebJailNames {
		if conf != "" && cfg.jails()[name].On {
			files[m.webFilterFile(name)] = webFilterConf(name, cfg)
		} else {
			files[m.webFilterFile(name)] = ""
		}
	}
	return files
}

// writeFiles writes or removes (content "") files, and reports whether one
// changed.
func writeFiles(files map[string]string) (bool, error) {
	changed := false
	for path, content := range files {
		old, err := os.ReadFile(path)
		exists := err == nil
		if content == "" {
			if exists {
				if err := os.Remove(path); err != nil {
					return changed, err
				}
				changed = true
			}
			continue
		}
		if exists && string(old) == content {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return changed, err
		}
		if err := fsutil.WriteFileAtomic(path, []byte(content), 0o644); err != nil {
			return changed, err
		}
		changed = true
	}
	return changed, nil
}

// RefreshWebJails makes the website jails follow the websites, from the
// scheduler's minute tick: a new website's log is read, a deleted one's
// dropped, within a minute. It only reads the files, and rewrites them and
// reloads fail2ban when they would change. Nothing when the panel never set
// fail2ban up.
func (m *Manager) RefreshWebJails(ctx context.Context) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.webJails == nil {
		return false, nil
	}
	if _, err := os.Stat(m.f2bJail); err != nil || !filesDiffer(m.webJailFiles(ctx)) {
		return false, nil
	}
	return m.writeFail2ban(ctx, m.sshPort(ctx), false)
}

// filesDiffer reports whether writeFiles would change a file.
func filesDiffer(files map[string]string) bool {
	for path, content := range files {
		old, err := os.ReadFile(path)
		if content == "" {
			if err == nil {
				return true
			}
		} else if err != nil || string(old) != content {
			return true
		}
	}
	return false
}

// ApplyFail2ban rewrites the panel's fail2ban files from the settings the
// source set with SetWebJailSource gives (the caller stores them first) and
// reloads fail2ban when one changed. fail2ban_not_installed when the panel
// never set fail2ban up.
func (m *Manager) ApplyFail2ban(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := os.Stat(m.f2bJail); err != nil {
		return usererr.New("fail2ban_not_installed")
	}
	_, err := m.writeFail2ban(ctx, m.sshPort(ctx), false)
	return err
}

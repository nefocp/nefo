package backup

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/netip"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/nefocp/nefo/internal/dbtrash"
	"github.com/nefocp/nefo/internal/dnsprov"
	"github.com/nefocp/nefo/internal/monitor"
	"github.com/nefocp/nefo/internal/security"
)

// Restoring a panel backup: the plan
//
// PlanPanel lists what a panel backup would create or change on this
// server, as items the administrator ticks. It is pure: PanelEnv says what
// this server has. Each item has a Digest of what applying it does; the
// restore (api/panelbackup.go) reads the archive again, plans again and
// applies only the requested items that are still "new" with the same
// digest.

// Item statuses.
const (
	ItemNew         = "new"          // can be applied
	ItemExists      = "exists"       // this server has it already: skipped
	ItemMissingSite = "missing_site" // its website is neither here nor restored
	ItemNoBackup    = "no_backup"    // no backup of the website on the storage
	ItemInvalid     = "invalid"      // refused (Reason says why)
	ItemManual      = "manual"       // listed only: do it by hand
	ItemUnavailable = "unavailable"  // this server cannot have it
)

// PanelItem is one thing a panel restore can do.
type PanelItem struct {
	ID     string `json:"id"`
	Group  string `json:"group"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	Site   string `json:"site,omitempty"`
	// Risky items run commands (as root, or as a website's user), change
	// the firewall, or decide where data, mail and alerts go: they are
	// shown verbatim and never ticked in advance for a found backup.
	Risky  bool   `json:"risky"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	// Default is ticked when the dialog opens.
	Default bool   `json:"default"`
	Digest  string `json:"digest"`
}

// SiteBackupRef is the newest backup of a website on the panel backup's
// storage: in the list (ID), or in the last scan of the storage (Key).
type SiteBackupRef struct {
	ID        int64         `json:"id,omitempty"`
	Remote    string        `json:"remote,omitempty"`
	Key       string        `json:"key,omitempty"`
	Name      string        `json:"name"`
	CreatedAt time.Time     `json:"created_at"`
	Found     bool          `json:"found"`
	Settings  *SiteSettings `json:"settings,omitempty"`
	Databases []string      `json:"databases,omitempty"`
}

// PanelEnv is what this server has, for PlanPanel.
type PanelEnv struct {
	Now   time.Time
	Found bool // the panel backup was found on a storage
	// Sites are the websites here now.
	Sites map[string]bool
	// WebServer is the installed web server ("" for none); Software the
	// installed items and Offered those the Software page offers here.
	WebServer  string
	Software   map[string]bool
	Offered    map[string]bool
	NodeMajors map[int]bool
	// Cron jobs and programs here, to skip copies.
	Cron    []PanelCron
	Daemons []DaemonKey
	// The firewall here.
	UFW       bool
	UFWActive bool
	Rules     []PanelRule
	SSHPort   int
	PanelPort int
	Fail2ban  bool
	Alerts    bool
	MailRelay bool
	Remotes   map[string]bool
	// DNSAccounts are the DNS provider accounts here, to skip copies.
	DNSAccounts []PanelDNSAccount
	// DockerNetworks are the subnets of each Docker network here (by
	// name), DockerRegistries the hosts of the registries with credentials.
	DockerNetworks   map[string][]string
	DockerRegistries map[string]bool
	// MetricsRetention and DBTrashDays are this server's own choices, 0
	// when it keeps the default.
	MetricsRetention int
	DBTrashDays      int
	// The guard's settings here: nil or empty when not in use.
	WebJails        *security.WebJails
	CountryBlock    *security.CountryBlock
	Forwards        []security.Forward
	MalwareSchedule *PanelScanSchedule
	Schedules       []PanelSchedule
	SiteBackups     map[string]SiteBackupRef
	ProxyTarget     func(raw string) (local bool, why string)
}

// DaemonKey tells programs apart: the same command for the same website.
type DaemonKey struct{ Site, Command string }

// itemDigest names what applying an item does.
func itemDigest(id string, payload any) string {
	b, _ := json.Marshal(payload)
	h := sha256.New()
	h.Write([]byte(id))
	h.Write([]byte{0})
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil))
}

// PlanPanel lists what restoring st on this server would do.
func PlanPanel(st *PanelState, env *PanelEnv) []PanelItem {
	p := &planner{st: st, env: env}
	p.software()
	p.sites()
	p.cron()
	p.daemons()
	p.firewall()
	p.services()
	p.docker() // paneldocker.go
	p.schedules()
	return p.items
}

type planner struct {
	st    *PanelState
	env   *PanelEnv
	items []PanelItem
	// willExist are the websites that are here or that the plan restores.
	willExist map[string]bool
}

func (p *planner) add(it PanelItem, payload any) {
	it.Digest = itemDigest(it.ID, payload)
	if it.Status == "" {
		it.Status = ItemNew
	}
	if it.Status == ItemNew && !it.Default {
		it.Default = !it.Risky || !p.env.Found
	} else if it.Status != ItemNew {
		it.Default = false
	}
	p.items = append(p.items, it)
}

// noDefault adds an item that starts unticked (a website that exists).
func (p *planner) addUnticked(it PanelItem, payload any) {
	it.Digest = itemDigest(it.ID, payload)
	if it.Status == "" {
		it.Status = ItemNew
	}
	it.Default = false
	p.items = append(p.items, it)
}

func (p *planner) software() {
	env := p.env
	if p.st.WebServer != "" {
		it := PanelItem{ID: "webserver", Group: "software", Title: p.st.WebServer}
		switch {
		case env.WebServer == p.st.WebServer:
			it.Status = ItemExists
		case env.WebServer != "":
			it.Status, it.Reason = ItemExists, "other_web_server:"+env.WebServer
		}
		p.add(it, p.st.WebServer)
	}
	for _, s := range p.st.Software {
		it := PanelItem{ID: "software:" + s.ID, Group: "software", Title: s.ID, Detail: s.Version}
		switch {
		case env.Software[s.ID]:
			it.Status = ItemExists
		case !env.Offered[s.ID]:
			it.Status, it.Reason = ItemUnavailable, "not_offered"
		}
		p.add(it, s.ID)
	}
	for _, n := range p.st.NodeMajors {
		it := PanelItem{ID: "node:" + strconv.Itoa(n), Group: "software", Title: "Node.js " + strconv.Itoa(n)}
		if env.NodeMajors[n] {
			it.Status = ItemExists
		}
		p.add(it, n)
	}
}

func (p *planner) sites() {
	env := p.env
	p.willExist = map[string]bool{}
	for d := range env.Sites {
		p.willExist[d] = true
	}
	for _, s := range p.st.Sites {
		it := PanelItem{ID: "site:" + s.Domain, Group: "sites", Title: s.Domain, Site: s.Domain}
		ref, hasBackup := env.SiteBackups[s.Domain]
		var payload any = s.Domain
		switch {
		case checkTarget(KindSite, s.Domain) != nil:
			it.Status, it.Reason = ItemInvalid, "invalid_name"
		case env.Sites[s.Domain]:
			it.Status = ItemExists
		case strings.HasPrefix(s.App, "docker:"):
			it.Status, it.Reason = ItemManual, "docker_app"
		case !hasBackup:
			it.Status = ItemNoBackup
		default:
			it.Detail = ref.Name
			payload = ref
			if ref.Found && ref.Settings != nil && ref.Settings.ProxyURL != "" && env.ProxyTarget != nil {
				if _, why := env.ProxyTarget(ref.Settings.ProxyURL); why != "" {
					it.Status, it.Reason = ItemInvalid, "proxy_refused"
				}
			}
		}
		if it.Status == "" {
			it.Status = ItemNew
		}
		p.add(it, payload)
		if it.Status != ItemNew {
			continue
		}
		p.willExist[s.Domain] = true
		// A website backup found on a storage: its own web server
		// directives and a proxy to this server need their approval.
		if ref.Found && ref.Settings != nil {
			if c := ref.Settings.NginxCustom; c != "" {
				p.add(PanelItem{ID: "site_nginx:" + s.Domain, Group: "sites", Title: s.Domain, Site: s.Domain, Detail: c,
					Risky: true, Reason: "nginx_custom"}, c)
			}
			if u := ref.Settings.ProxyURL; u != "" && env.ProxyTarget != nil {
				if local, why := env.ProxyTarget(u); local && why == "" {
					p.add(PanelItem{ID: "site_proxy:" + s.Domain, Group: "sites", Title: s.Domain, Site: s.Domain, Detail: u,
						Risky: true, Reason: "proxy_local"}, u)
				}
			}
		}
	}
	for _, a := range p.st.Apps {
		p.add(PanelItem{ID: "app:" + a.Name, Group: "sites", Title: a.Name, Detail: a.AppID, Site: a.Site,
			Status: ItemManual, Reason: "install_app"}, a)
	}
	// Each website's settings, for the websites that will be here.
	for _, s := range p.st.Sites {
		p.siteSettings(s)
	}
}

func (p *planner) siteItem(s PanelSite, it PanelItem, payload any) {
	it.Site = s.Domain
	if it.Title == "" {
		it.Title = s.Domain
	}
	if it.Status == "" && !p.willExist[s.Domain] {
		it.Status = ItemMissingSite
	}
	// A website that is here already keeps its settings unless they are ticked.
	if p.env.Sites[s.Domain] {
		p.addUnticked(it, payload)
		return
	}
	p.add(it, payload)
}

func (p *planner) siteSettings(s PanelSite) {
	// The certificate first: the settings' redirect to HTTPS and HSTS
	// need one.
	if c := s.Cert; c != nil {
		it := PanelItem{ID: "cert:" + s.Domain, Group: "certificates",
			Detail: c.Source + ", " + c.NotAfter.UTC().Format("2006-01-02")}
		if !c.NotAfter.After(p.env.Now) {
			it.Status, it.Reason = ItemInvalid, "cert_expired"
		}
		p.siteItem(s, it, c)
	}
	if s.Settings != nil {
		p.siteItem(s, PanelItem{ID: "settings:" + s.Domain, Group: "site_settings", Detail: describeSettings(s.Settings)}, s.Settings)
	}
	if f := s.SFTP; f != nil {
		// Keys sign in to the website's files: for a backup found on a
		// storage, only when approved.
		it := PanelItem{ID: "sftp:" + s.Domain, Group: "sftp", Detail: keyLines(f.Keys), Risky: true, Reason: "sftp_keys"}
		if strings.TrimSpace(f.Keys) == "" {
			it.Status, it.Risky, it.Reason = ItemInvalid, false, "sftp_password_only"
		} else if f.HadPassword {
			it.Reason = "sftp_password_not_moved"
		}
		p.siteItem(s, it, f)
	}
	if g := s.Git; g != nil {
		d := g.Repo + " (" + g.Branch + ", " + g.Target + ")"
		if g.Script != "" {
			d += "\n" + g.Script
		}
		p.siteItem(s, PanelItem{ID: "git:" + s.Domain, Group: "git", Detail: d, Risky: true, Reason: "git_script"}, g)
	}
	if mo := s.Monitor; mo != nil {
		p.siteItem(s, PanelItem{ID: "monitor:" + s.Domain, Group: "monitors",
			Detail: fmt.Sprintf("%s, %d min", mo.Path, mo.Interval)}, mo)
	}
	if r := s.Redis; r != nil {
		p.siteItem(s, PanelItem{ID: "redis:" + s.Domain, Group: "redis", Detail: r.Username + ", db " + strconv.Itoa(r.DB)}, r)
	}
}

// describeSettings writes a website's settings in one line each.
func describeSettings(s *PanelSiteSettings) string {
	var l []string
	if s.PHPMemory != 0 {
		l = append(l, fmt.Sprintf("PHP: %d MB, %d MB upload, %d s, %d workers (%s)", s.PHPMemory, s.PHPUpload, s.PHPTime, s.PHPWorkers, s.PHPPM))
	}
	if len(s.PHPAllow) > 0 {
		l = append(l, "PHP functions: "+strings.Join(s.PHPAllow, " "))
	}
	if s.Disabled {
		l = append(l, "suspended")
	}
	if s.RedirectURL != "" {
		l = append(l, "redirect → "+s.RedirectURL)
	}
	if s.AuthUser != "" && len(s.Protect) == 0 {
		l = append(l, "password protection: "+s.AuthUser)
	}
	for _, p := range s.Protect {
		names := make([]string, len(p.Users))
		for i, u := range p.Users {
			names[i] = u.Name
		}
		l = append(l, "password-protected folder "+p.Path+": "+strings.Join(names, ", "))
	}
	if n := len(s.Redirects); n > 0 {
		l = append(l, fmt.Sprintf("%d redirect rules", n))
	}
	var https []string
	if s.ForceHTTPS {
		https = append(https, "force HTTPS")
	}
	if s.HSTS {
		https = append(https, "HSTS")
	}
	if s.PageCache {
		https = append(https, "page cache")
	}
	if s.CFRealIP {
		https = append(https, "Cloudflare real IP")
	}
	if s.Custom404 {
		https = append(https, "own 404 page")
	}
	if s.Hotlink {
		https = append(https, "hotlink protection")
	}
	if len(https) > 0 {
		l = append(l, strings.Join(https, ", "))
	}
	if s.WAF != "" || s.RateLimit != 0 || len(s.BlockedIPs) > 0 {
		l = append(l, fmt.Sprintf("firewall: WAF %q, %d req/s, %d blocked addresses", s.WAF, s.RateLimit, len(s.BlockedIPs)))
	}
	if s.GeoMode != "" {
		l = append(l, "countries ("+s.GeoMode+"): "+strings.Join(s.GeoCountries, " "))
	}
	if s.PHPSlowLog != 0 || s.PHPTerminate != 0 {
		slow, limit := "off", "none"
		if s.PHPSlowLog != 0 {
			slow = fmt.Sprintf("%d s", s.PHPSlowLog)
		}
		if s.PHPTerminate != 0 {
			limit = fmt.Sprintf("%d s", s.PHPTerminate)
		}
		l = append(l, "PHP slow log: "+slow+", time limit: "+limit)
	}
	if s.DomainCheckOff {
		l = append(l, "domain expiry: not checked")
	}
	if s.ExpiresAt != nil {
		l = append(l, "expires "+s.ExpiresAt.Format("2006-01-02"))
	}
	if s.Note != "" {
		l = append(l, "note: "+s.Note)
	}
	return strings.Join(l, "\n")
}

// keyLines lists the keys of an authorized_keys text, one per line: type,
// SHA-256 fingerprint and comment (type and comment for a line that does
// not parse).
func keyLines(keys string) string {
	var out []string
	for _, line := range strings.Split(keys, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || strings.HasPrefix(f[0], "#") {
			continue
		}
		if pk, comment, _, _, err := ssh.ParseAuthorizedKey([]byte(line)); err == nil {
			s := pk.Type() + " " + ssh.FingerprintSHA256(pk)
			if comment != "" {
				s += " " + comment
			}
			out = append(out, s)
			continue
		}
		s := f[0]
		if len(f) > 2 {
			s += " " + strings.Join(f[2:], " ")
		}
		out = append(out, s)
	}
	return strings.Join(out, "\n")
}

func (p *planner) cron() {
	for i, c := range p.st.Cron {
		it := PanelItem{ID: "cron:" + strconv.Itoa(i), Group: "cron", Title: c.Name, Site: c.Site,
			Detail: c.Schedule + "  " + c.Command}
		switch {
		case c.Site == "" && c.RunAs != "root":
			it.Status, it.Reason = ItemInvalid, "unknown_user"
		case c.Site == "":
			it.Risky, it.Reason = true, "runs_as_root"
		case !p.willExist[c.Site]:
			it.Status = ItemMissingSite
		case p.env.Sites[c.Site]:
			// A website here already: a job as its user only when approved.
			it.Risky, it.Reason = true, "runs_as_site"
		}
		if it.Status == "" && slices.ContainsFunc(p.env.Cron, func(e PanelCron) bool {
			return e.Schedule == c.Schedule && e.Command == c.Command && e.Site == c.Site && (c.Site != "" || e.RunAs == c.RunAs)
		}) {
			it.Status = ItemExists
		}
		p.add(it, c)
	}
}

func (p *planner) daemons() {
	for i, d := range p.st.Daemons {
		v := d.View()
		det := v.Command
		if v.Dir != "" {
			det += "\n(in " + v.Dir + ")"
		}
		if len(v.Env) > 0 {
			det += "\n" + strings.Join(v.Env, "\n")
		}
		it := PanelItem{ID: "daemon:" + strconv.Itoa(i), Group: "daemons", Title: v.Name, Site: d.Site, Detail: det,
			Risky: true, Reason: "runs_as_site"}
		switch {
		case !p.willExist[d.Site]:
			it.Status = ItemMissingSite
		case slices.Contains(p.env.Daemons, DaemonKey{d.Site, v.Command}):
			it.Status = ItemExists
		}
		p.add(it, d)
	}
}

func (p *planner) firewall() {
	fw := p.st.Firewall
	if fw == nil {
		if len(p.st.Forwards) == 0 {
			return
		}
		fw = &PanelFirewall{}
	}
	env := p.env
	// Debian has no ufw by default: it is installed first (off until it is
	// turned on), so that the rules and forwards can be added.
	if !env.UFW && (len(fw.Rules) > 0 || fw.Active || len(p.st.Forwards) > 0) {
		p.add(PanelItem{ID: "fw_install", Group: "firewall", Title: "ufw", Reason: "install_ufw"}, "ufw")
	}
	for i, r := range fw.Rules {
		it := PanelItem{ID: "fw_rule:" + strconv.Itoa(i), Group: "firewall", Title: r.String(), Detail: r.String(),
			Risky: true, Reason: "firewall"}
		port, _ := strconv.Atoi(r.Port)
		switch {
		case r.Action != "allow" && r.Action != "deny":
			it.Status, it.Reason = ItemInvalid, "firewall_form"
		case r.Action == "deny" && (port == env.SSHPort || port == env.PanelPort || strings.Contains(r.Port, ":")):
			// Never restored: a deny rule could lock the administrator out.
			it.Status, it.Reason = ItemInvalid, "rule_locks_out"
		case slices.ContainsFunc(env.Rules, func(e PanelRule) bool {
			return e.Action == r.Action && e.Port == r.Port && e.Proto == r.Proto && e.From == r.From
		}):
			it.Status = ItemExists
		}
		p.add(it, r)
	}
	for i, o := range fw.Other {
		p.add(PanelItem{ID: "fw_other:" + strconv.Itoa(i), Group: "firewall", Title: o, Detail: o,
			Status: ItemManual, Reason: "firewall_form"}, o)
	}
	// Port forwards: the restore checks each one again on this server, as
	// adding it on the Firewall page does, before it loads it.
	for i, f := range p.st.Forwards {
		d := describeForward(f)
		it := PanelItem{ID: "forward:" + strconv.Itoa(i), Group: "firewall", Title: d, Detail: d, Risky: true, Reason: "port_forward"}
		switch {
		case !forwardShape(f):
			it.Status, it.Reason = ItemInvalid, "invalid_value"
		case slices.ContainsFunc(env.Forwards, func(e security.Forward) bool {
			return e.Proto == f.Proto && e.Port == f.Port && e.ToAddr == f.ToAddr && e.ToPort == f.ToPort
		}):
			it.Status = ItemExists
		}
		f.ID = 0 // this server numbers its own
		p.add(it, f)
	}
	if fw.Active {
		it := PanelItem{ID: "fw_on", Group: "firewall", Title: "ufw", Risky: true, Reason: "firewall_on",
			Detail: fmt.Sprintf("SSH %d, panel %d", env.SSHPort, env.PanelPort)}
		if env.UFWActive {
			it.Status = ItemExists
		}
		// Its digest does not name this server's ports: turning ufw on
		// always keeps SSH, the panel and the websites open.
		p.add(it, true)
	}
}

func (p *planner) services() {
	st, env := p.st, p.env
	if st.Fail2ban {
		it := PanelItem{ID: "fail2ban", Group: "security", Title: "fail2ban"}
		if env.Fail2ban {
			it.Status = ItemExists
		}
		p.add(it, true)
	}
	p.guard()
	if len(st.Alerts) > 0 {
		it := PanelItem{ID: "alerts", Group: "alerts", Title: "alerts", Detail: describeAlerts(st.Alerts),
			Risky: true, Reason: "alert_channels"}
		if env.Alerts {
			it.Status = ItemExists
		}
		p.add(it, st.Alerts)
	}
	names := make([]string, 0, len(st.Storages))
	for n := range st.Storages {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		raw := st.Storages[n]
		it := PanelItem{ID: "storage:" + n, Group: "storages", Title: remoteLabel(n), Risky: true, Reason: "storage"}
		det, ok := describeStorage(n, raw)
		it.Detail = det
		switch {
		case !ok:
			it.Status, it.Reason = ItemInvalid, "storage_form"
		case env.Remotes[n]:
			it.Status = ItemExists
		}
		p.add(it, raw)
	}
	p.dnsAccounts()
	if len(st.MailRelay) > 0 {
		it := PanelItem{ID: "mail_relay", Group: "mail", Title: "mail relay", Detail: describeRelay(st.MailRelay),
			Risky: true, Reason: "mail_relay"}
		if env.MailRelay {
			it.Status = ItemExists
		}
		p.add(it, st.MailRelay)
	}
	p.panelSettings()
}

// guard lists the website jails, server-wide country blocking and the
// malware scan schedule. The jails and country blocking decide who reaches
// the server: shown verbatim, and the restore runs this server's lock-out
// guard for country blocking again before it applies it. A server that
// uses one of them already keeps its own unless the item is ticked.
func (p *planner) guard() {
	st, env := p.st, p.env
	if w := st.WebJails; w != nil {
		it := PanelItem{ID: "fail2ban_web", Group: "security", Title: "fail2ban_web", Detail: describeWebJails(*w),
			Risky: true, Reason: "web_jails"}
		var payload any = *w
		c, err := w.Check()
		switch {
		case err != nil:
			it.Status, it.Reason = ItemInvalid, "invalid_value"
		case env.WebJails != nil && reflect.DeepEqual(*env.WebJails, c):
			it.Status = ItemExists
		}
		if err == nil {
			payload = c
		}
		if env.WebJails != nil {
			p.addUnticked(it, payload)
		} else {
			p.add(it, payload)
		}
	}
	if c := st.CountryBlock; c != nil && c.On() {
		it := PanelItem{ID: "country_block", Group: "security", Title: "country_block", Detail: describeCountry(*c),
			Risky: true, Reason: "country_block"}
		var payload any = *c
		cb, err := security.CheckCountryBlock(*c)
		switch {
		case err != nil:
			it.Status, it.Reason = ItemInvalid, "invalid_value"
		case env.CountryBlock != nil && reflect.DeepEqual(*env.CountryBlock, cb):
			it.Status = ItemExists
		}
		if err == nil {
			payload = cb
		}
		if env.CountryBlock != nil {
			p.addUnticked(it, payload)
		} else {
			p.add(it, payload)
		}
	}
	if m := st.MalwareSchedule; m != nil && m.On {
		it := PanelItem{ID: "malware_schedule", Group: "security", Title: "malware_schedule", Detail: m.String()}
		switch {
		case !m.Valid():
			it.Status, it.Reason = ItemInvalid, "invalid_value"
		case env.MalwareSchedule != nil && *env.MalwareSchedule == *m:
			it.Status = ItemExists
		}
		if env.MalwareSchedule != nil {
			p.addUnticked(it, *m)
		} else {
			p.add(it, *m)
		}
	}
}

// describeWebJails lists the website jails and the addresses never banned.
func describeWebJails(w security.WebJails) string {
	var l []string
	for _, j := range []struct {
		name string
		set  security.JailSettings
	}{{security.JailWordPress, w.WordPress}, {security.JailScan, w.Scan}, {security.JailAuth, w.Auth}} {
		if !j.set.On {
			l = append(l, j.name+": off")
			continue
		}
		line := fmt.Sprintf("%s: %d in %d min, banned for %d min", j.name, j.set.MaxRetry, j.set.FindTime, j.set.BanTime)
		if j.name == security.JailWordPress && !w.XMLRPCOn() {
			line += ", xmlrpc.php not counted"
		}
		l = append(l, line)
	}
	if len(w.Ignore) > 0 {
		l = append(l, "never banned: "+strings.Join(w.Ignore, " "))
	}
	return strings.Join(l, "\n")
}

// describeCountry writes the country blocking settings out.
func describeCountry(c security.CountryBlock) string {
	l := []string{c.Mode + ": " + strings.Join(c.Countries, " ")}
	var ports []string
	if c.AllPorts {
		ports = append(ports, "all")
	}
	if c.SSH {
		ports = append(ports, "SSH")
	}
	if c.Panel {
		ports = append(ports, "panel")
	}
	if c.Web {
		ports = append(ports, "web")
	}
	if strings.TrimSpace(c.Custom) != "" {
		ports = append(ports, strings.TrimSpace(c.Custom))
	}
	l = append(l, "ports: "+strings.Join(ports, ", "))
	if len(c.Allow) > 0 {
		l = append(l, "never blocked: "+strings.Join(c.Allow, " "))
	}
	return strings.Join(l, "\n")
}

// describeForward writes a port forward as the Firewall page lists it.
func describeForward(f security.Forward) string {
	to := "this server"
	if f.ToAddr != "" {
		to = f.ToAddr
	}
	d := fmt.Sprintf("%d/%s → %s:%d", f.Port, f.Proto, to, f.ToPort)
	if f.Comment != "" {
		d += " (" + f.Comment + ")"
	}
	return d
}

// forwardShape checks what a forward's form allows; the restore checks the
// rest on the server (security.Manager.CheckForward).
func forwardShape(f security.Forward) bool {
	if (f.Proto != "tcp" && f.Proto != "udp") || f.Port < 1 || f.Port > 65535 || f.ToPort < 1 || f.ToPort > 65535 {
		return false
	}
	if f.ToAddr != "" {
		if _, err := netip.ParseAddr(f.ToAddr); err != nil {
			return false
		}
	}
	return true
}

// dnsAccounts lists the DNS provider accounts. Their credentials are
// checked as the settings page checks them before it asks the provider
// (the restore asks it, as "Add" does); secrets are masked.
func (p *planner) dnsAccounts() {
	for i, a := range p.st.DNSAccounts {
		it := PanelItem{ID: "dns:" + strconv.Itoa(i), Group: "dns", Title: a.Provider}
		info := dnsprov.Lookup(a.Provider)
		if info == nil {
			it.Status, it.Reason = ItemInvalid, "dns_provider_unknown"
			p.add(it, a)
			continue
		}
		it.Title = info.Name
		if a.Label != "" {
			it.Title += " (" + a.Label + ")"
		}
		var det []string
		for _, f := range info.Fields {
			v := a.Credentials[f.Key]
			if f.Secret {
				v = mask(v)
			}
			det = append(det, f.Key+" "+v)
		}
		it.Detail = strings.Join(det, ", ")
		clean, bad := dnsprov.CheckCredentials(info, a.Credentials)
		switch {
		case bad != "":
			it.Status, it.Reason = ItemInvalid, "invalid_value"
		case slices.ContainsFunc(p.env.DNSAccounts, func(e PanelDNSAccount) bool {
			return e.Provider == a.Provider && maps.Equal(e.Credentials, clean)
		}):
			it.Status = ItemExists
		}
		p.add(it, a)
	}
}

// panelSettings lists the panel's own settings: how long the monitoring
// history and deleted databases are kept (Detail: the days). A server that
// made its own choice keeps it unless the item is ticked.
func (p *planner) panelSettings() {
	setting := func(id string, v, here int, valid bool) {
		if v == 0 {
			return
		}
		it := PanelItem{ID: id, Group: "panel", Title: id, Detail: strconv.Itoa(v)}
		switch {
		case !valid:
			it.Status, it.Reason = ItemInvalid, "invalid_value"
		case here == v:
			it.Status = ItemExists
		}
		if here != 0 {
			p.addUnticked(it, v)
			return
		}
		p.add(it, v)
	}
	n := p.st.MetricsRetention
	setting("history_retention", n, p.env.MetricsRetention, monitor.ValidRetention(n))
	n = p.st.DBTrashDays
	setting("db_trash_days", n, p.env.DBTrashDays, n >= dbtrash.MinDays && n <= dbtrash.MaxDays)
}

func (p *planner) schedules() {
	for i, sc := range p.st.Schedules {
		it := PanelItem{ID: "schedule:" + strconv.Itoa(i), Group: "schedules", Title: sc.Kind + " " + sc.Target,
			Detail: describeSchedule(sc)}
		switch {
		case sc.Kind == KindSite && sc.Target != AllTargets && !p.willExist[sc.Target]:
			it.Status = ItemMissingSite
		case slices.ContainsFunc(p.env.Schedules, func(e PanelSchedule) bool {
			return e.Kind == sc.Kind && e.Target == sc.Target && e.Frequency == sc.Frequency && e.Hour == sc.Hour &&
				e.Weekday == sc.Weekday && e.EveryHours == sc.EveryHours
		}):
			it.Status = ItemExists
		}
		p.add(it, sc)
	}
}

func describeSchedule(sc PanelSchedule) string {
	var when string
	switch sc.Frequency {
	case Hourly:
		when = fmt.Sprintf("every %d h from %02d:00", sc.EveryHours, sc.Hour)
	case Weekly:
		when = fmt.Sprintf("weekly (day %d) at %02d:00", sc.Weekday, sc.Hour)
	default:
		when = fmt.Sprintf("daily at %02d:00", sc.Hour)
	}
	s := fmt.Sprintf("%s, keep %d", when, sc.Keep)
	if sc.Remote {
		s += ", upload"
	}
	if len(sc.Exclude) > 0 {
		s += "\nexclude: " + strings.Join(sc.Exclude, " ")
	}
	if len(sc.Skip) > 0 {
		s += "\nskip: " + strings.Join(sc.Skip, " ")
	}
	return s
}

func mask(s string) string {
	if len(s) <= 4 {
		return "••••"
	}
	return "••••" + s[len(s)-4:]
}

// describeAlerts lists the alert channels: addresses verbatim (a webhook's
// address is where the alerts go), tokens and passwords masked.
func describeAlerts(raw json.RawMessage) string {
	var a map[string]any
	if json.Unmarshal(raw, &a) != nil {
		return ""
	}
	str := func(k string) string { s, _ := a[k].(string); return s }
	var l []string
	if str("telegram_token") != "" {
		l = append(l, "Telegram: chat "+str("telegram_chat")+", token "+mask(str("telegram_token")))
	}
	if str("smtp_host") != "" {
		l = append(l, fmt.Sprintf("E-mail: %s → %s via %s (user %s)", str("email_from"), str("email_to"), str("smtp_host"), str("smtp_user")))
	}
	for _, k := range []string{"discord_url", "slack_url", "webhook_url"} {
		if v := str(k); v != "" {
			l = append(l, strings.TrimSuffix(k, "_url")+": "+v)
		}
	}
	// The daily report sends the server's facts, the domain expiry check
	// looks the websites' domains up at their registries: shown too.
	if on, _ := a["report"].(bool); on {
		h, _ := a["report_hour"].(float64)
		via := "every channel"
		if chs, _ := a["report_channels"].([]any); len(chs) > 0 {
			var names []string
			for _, c := range chs {
				names = append(names, fmt.Sprint(c))
			}
			via = strings.Join(names, ", ")
		}
		l = append(l, fmt.Sprintf("Daily report at %02d:00 through %s", int(h), via))
	}
	if on, _ := a["domain_expiry"].(bool); on {
		l = append(l, "Domain expiry alerts: on (looked up at the registries)")
	}
	return strings.Join(l, "\n")
}

// describeRelay shows a mail relay without its password.
func describeRelay(raw json.RawMessage) string {
	var a map[string]any
	if json.Unmarshal(raw, &a) != nil {
		return ""
	}
	return fmt.Sprintf("%v:%v (%v), user %v, from %v", a["host"], a["port"], a["security"], a["username"], a["from"])
}

// describeStorage shows where a storage sends the backups, without its
// secrets, and checks that the settings have the storage's form.
func describeStorage(name string, raw json.RawMessage) (string, bool) {
	switch name {
	case RemoteS3:
		var c S3Config
		if json.Unmarshal(raw, &c) != nil || c.Validate() != nil {
			return "", false
		}
		return fmt.Sprintf("%s, bucket %s/%s, key %s, encrypted %v", c.Endpoint, c.Bucket, c.Prefix, c.AccessKey, c.Encrypt), true
	case RemoteSFTP:
		var c SFTPConfig
		if json.Unmarshal(raw, &c) != nil || c.Host == "" || c.Username == "" {
			return "", false
		}
		return fmt.Sprintf("%s@%s:%d %s, encrypted %v", c.Username, c.Host, c.Port, c.Folder, c.Encrypt), true
	case RemoteDrive:
		var c DriveConfig
		if json.Unmarshal(raw, &c) != nil || c.ClientID == "" || c.RefreshToken == "" {
			return "", false
		}
		return fmt.Sprintf("Google Drive %s, folder %s, encrypted %v", c.Account, c.Folder, c.Encrypt), true
	}
	return "", false
}

// FindItem returns the plan's item with id.
func FindItem(items []PanelItem, id string) *PanelItem {
	for i := range items {
		if items[i].ID == id {
			return &items[i]
		}
	}
	return nil
}

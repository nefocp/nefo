package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/nefocp/nefo/internal/backup"
	"github.com/nefocp/nefo/internal/daemons"
	"github.com/nefocp/nefo/internal/gitdeploy"
	"github.com/nefocp/nefo/internal/hosting"
	"github.com/nefocp/nefo/internal/security"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/uptime"
	"github.com/nefocp/nefo/internal/usererr"
	"github.com/nefocp/nefo/internal/validate"
)

// Applying a panel backup's items for one website, its cron jobs and its
// background programs (see panelbackup.go). Everything goes through the
// managers the website's pages use, with their checks; what they cannot
// take (a password hash, a webhook secret, a Redis password) is put into
// the store first and then applied by the manager.

var (
	// bcryptRe is a bcrypt hash, as password protection keeps it.
	bcryptRe = regexp.MustCompile(`^\$2[aby]\$[0-9]{2}\$[./A-Za-z0-9]{53}$`)
	// hookSecretRe is a Git webhook secret as the panel makes one.
	hookSecretRe = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// redisPassRe is a Redis password as the panel makes one.
	redisPassRe = regexp.MustCompile(`^[A-Za-z0-9]{16,64}$`)
)

func (ap *panelApply) siteItem(ctx context.Context, kind string, ps *backup.PanelSite, site *store.Site) error {
	switch kind {
	case "settings":
		return ap.siteSettings(ctx, ps.Settings, site)
	case "cert":
		return ap.cert(ctx, ps.Cert, site)
	case "sftp":
		keys := ps.SFTP.Keys
		_, err := ap.s.hosting.SetSFTP(ctx, site.ID, hosting.SFTPSettings{Enabled: true, Keys: &keys})
		if err == nil && ps.SFTP.HadPassword {
			ap.lg.Logf("The SFTP account of %s signs in with its keys; its password was not moved: set a new one on the website's SFTP tab if it needs one", site.Domain)
		}
		return err
	case "git":
		return ap.git(ctx, ps.Git, site)
	case "monitor":
		m := ps.Monitor
		set := uptime.Settings{Enabled: m.Enabled, Interval: m.Interval, Path: m.Path, Keyword: m.Keyword, Strict4xx: m.Strict4xx}
		if err := set.Validate(); err != nil {
			return err
		}
		if err := ap.s.store.SaveSiteMonitor(ctx, &store.SiteMonitor{SiteID: site.ID, Enabled: set.Enabled, Interval: set.Interval,
			Path: set.Path, Keyword: set.Keyword, Strict4xx: set.Strict4xx}); err != nil {
			return err
		}
		ap.s.uptime.CheckNow(ctx, site.ID)
		return nil
	case "redis":
		return ap.redis(ctx, ps.Redis, site)
	}
	return fmt.Errorf("unknown item %s", kind)
}

// siteSettings applies a website's settings one manager call at a time; a
// refused one is logged and the others go on.
func (ap *panelApply) siteSettings(ctx context.Context, set *backup.PanelSiteSettings, site *store.Site) error {
	s, lg := ap.s, ap.lg
	var errs []error
	step := func(what string, err error) {
		if err != nil {
			lg.Logf("Warning: %s of %s: %v", what, site.Domain, err)
			errs = append(errs, fmt.Errorf("%s: %w", what, err))
		}
	}
	if site.PHPVersion != "" && set.PHPMemory > 0 {
		_, _, err := s.hosting.UpdateSettings(ctx, site.ID, hosting.Settings{Aliases: site.Aliases, PHPVersion: site.PHPVersion,
			PHPMemory: set.PHPMemory, PHPUpload: set.PHPUpload, PHPTime: set.PHPTime, PHPWorkers: set.PHPWorkers,
			PHPPM: set.PHPPM, PHPAllow: set.PHPAllow})
		step("PHP settings", err)
	}
	if site.PHPVersion != "" && (set.PHPSlowLog != 0 || set.PHPTerminate != 0) {
		step("PHP slow log and time limit", s.hosting.SetPHPTimes(ctx, site.ID, set.PHPSlowLog, set.PHPTerminate))
	}
	if set.DomainCheckOff {
		step("domain expiry check", s.monitor.SetSiteDomainIgnored(ctx, site.ID, true))
	}
	if set.Disabled || set.RedirectURL != "" {
		_, err := s.hosting.SetAccess(ctx, site.ID, hosting.Access{Disabled: set.Disabled, RedirectURL: set.RedirectURL})
		step("access", err)
	}
	// Password-protected folders (with their users' hashes) and redirect
	// rules; the whole-site password of an older version's backup is the
	// folder "/".
	rules := store.SiteRules{Protect: set.Protect, Redirects: set.Redirects}
	if len(rules.Protect) == 0 && set.AuthUser != "" {
		if bcryptRe.MatchString(set.AuthHash) {
			rules.Protect = []store.ProtectedPath{{Path: "/", Users: []store.AuthUser{{Name: set.AuthUser, Hash: set.AuthHash}}}}
		} else {
			lg.Logf("Warning: the password protection of %s is not restored: its password hash has an unknown form", site.Domain)
		}
	}
	if len(rules.Protect) > 0 || len(rules.Redirects) > 0 {
		notes, err := s.hosting.ImportRules(ctx, site.ID, rules, nil)
		for _, n := range notes {
			lg.Logf("Warning: %s: %s", site.Domain, n)
		}
		step("password-protected folders and redirect rules", err)
	}
	if set.Custom404 || set.Hotlink || set.ExpiresAt != nil {
		o := hosting.SiteOptions{Custom404: set.Custom404, Hotlink: set.Hotlink, HotlinkAllow: set.HotlinkAllow}
		if set.ExpiresAt != nil {
			o.ExpiresAt = *set.ExpiresAt
		}
		_, err := s.hosting.SetSiteOptions(ctx, site.ID, o)
		step("options", err)
	}
	if set.WAF != "" || set.RateLimit != 0 || len(set.BlockedIPs) > 0 {
		_, err := s.hosting.SetFirewall(ctx, site.ID, hosting.Firewall{WAF: set.WAF, RateLimit: set.RateLimit, BlockedIPs: set.BlockedIPs})
		step("website firewall", err)
	}
	if set.GeoMode != "" {
		_, err := s.hosting.SetCountryBlock(ctx, site.ID, hosting.CountryBlock{Mode: set.GeoMode, Countries: set.GeoCountries})
		step("country blocking", err)
	}
	if set.CFRealIP {
		_, err := s.hosting.SetCloudflareRealIP(ctx, site.ID, true)
		step("Cloudflare real IP", err)
	}
	if set.PageCache {
		_, err := s.hosting.SetPageCache(ctx, site.ID, true)
		step("page cache", err)
	}
	if set.Note != "" {
		step("note", s.store.SetSiteNote(ctx, site.ID, set.Note))
	}
	if set.ForceHTTPS || set.HSTS {
		cur, err := s.store.SiteByID(ctx, site.ID)
		switch {
		case err != nil:
			step("HTTPS", err)
		case !cur.SSL:
			lg.Logf("Warning: %s has no certificate here yet: turn on the redirect to HTTPS and HSTS once it has one", site.Domain)
		default:
			if set.ForceHTTPS {
				_, err := s.hosting.SetForceHTTPS(ctx, site.ID, true)
				step("redirect to HTTPS", err)
			}
			if set.HSTS {
				_, err := s.hosting.SetHSTS(ctx, site.ID, true, set.HSTSSubdomains)
				step("HSTS", err)
			}
		}
	}
	return errors.Join(errs...)
}

// cert installs a website's certificate. One from Let's Encrypt is renewed
// by this panel again once it is due (the website's DNS must point here by
// then).
func (ap *panelApply) cert(ctx context.Context, c *backup.PanelCert, site *store.Site) error {
	s := ap.s
	if _, _, err := s.hosting.InstallCertificate(ctx, site.ID, c.CertPEM, c.KeyPEM); err != nil {
		return err
	}
	if c.Source != "letsencrypt" {
		return nil
	}
	cur, err := s.store.SiteByID(ctx, site.ID)
	if err != nil {
		return err
	}
	cur.SSLSource = ""
	if err := s.store.UpdateSite(ctx, cur); err != nil {
		return err
	}
	ap.lg.Logf("The Let's Encrypt certificate of %s is installed and renewed here from %s on, once the website's DNS points to this server",
		site.Domain, c.NotAfter.Add(-30*24*time.Hour).UTC().Format("2006-01-02"))
	return nil
}

// git sets up a website's Git deploy with the webhook secret it had, so
// that the repository's webhook keeps working. The deploy key is new.
func (ap *panelApply) git(ctx context.Context, g *backup.PanelGit, site *store.Site) error {
	s := ap.s
	if hookSecretRe.MatchString(g.HookSecret) {
		if err := s.store.SaveGitDeploy(ctx, &store.GitDeploy{SiteID: site.ID, Repo: g.Repo, Branch: g.Branch,
			Target: g.Target, Script: g.Script, HookSecret: g.HookSecret}); err != nil {
			return err
		}
	}
	info, err := s.gitDeploy().Save(ctx, site.ID, gitdeploy.Settings{Repo: g.Repo, Branch: g.Branch, Target: g.Target, Script: g.Script})
	if err != nil {
		s.store.DeleteGitDeploy(context.WithoutCancel(ctx), site.ID)
		return err
	}
	if info.SSH {
		ap.lg.Logf("The Git deploy of %s has a new deploy key: add it to the repository (Git tab of the website): %s", site.Domain, info.PublicKey)
	}
	return nil
}

// redis gives a website its Redis account back with its user name,
// password and database, so that its configuration keeps working; when
// that is not possible here, a new account (with a new password).
func (ap *panelApply) redis(ctx context.Context, r *backup.PanelRedis, site *store.Site) error {
	s := ap.s
	stat, err := s.software.RedisStatus(ctx)
	if err != nil {
		return err
	}
	if !stat.Installed || !stat.Managed {
		return errors.New("Redis is not installed and secured on this server: install it, then create the website's access under Redis")
	}
	same := r.Username == site.SysUser && r.Prefix == site.SysUser+":" && r.DB >= 1 && r.DB <= 15 && redisPassRe.MatchString(r.Password)
	if same {
		u := &store.RedisUser{SiteID: site.ID, Username: r.Username, Password: r.Password, Prefix: r.Prefix, DB: r.DB}
		if err := s.store.CreateRedisUser(ctx, u); err == nil {
			if err := s.software.SyncRedisUsers(ctx); err != nil {
				s.store.DeleteRedisUser(context.WithoutCancel(ctx), u.ID)
				return err
			}
			return nil
		}
	}
	a, err := s.software.CreateRedisAccess(ctx, site.ID)
	if err != nil {
		return err
	}
	ap.lg.Logf("Warning: %s got a new Redis account (%s, database %d) with a new password: change the website's configuration (Redis shows the password)",
		site.Domain, a.Username, a.DB)
	return nil
}

// cron adds a cron job, as root or as its website's Linux user here.
func (ap *panelApply) cron(ctx context.Context, c backup.PanelCron) error {
	runAs := c.RunAs
	if c.Site != "" {
		site, err := ap.s.siteByDomain(ctx, c.Site)
		if err != nil {
			return err
		}
		runAs = site.SysUser
	}
	if validate.SystemUsername(runAs) != nil {
		return fmt.Errorf("invalid user %q", runAs)
	}
	return ap.s.cron.Save(ctx, &store.CronJob{Name: c.Name, Schedule: c.Schedule, Command: c.Command, RunAs: runAs, Enabled: c.Enabled})
}

// snakeKeys adds to a JSON object of Go field names (store.Daemon has no
// JSON names) each key in the form the API's requests name it: SiteID
// becomes site_id, MemoryMB memory_mb. Fields added to both later come
// along without a change here.
func snakeKeys(raw json.RawMessage) json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return raw
	}
	out := make(map[string]json.RawMessage, 2*len(m))
	for k, v := range m {
		out[k] = v
		out[snakeCase(k)] = v
	}
	b, err := json.Marshal(out)
	if err != nil {
		return raw
	}
	return b
}

func snakeCase(s string) string {
	r := []rune(s)
	var b strings.Builder
	for i, c := range r {
		upper := unicode.IsUpper(c)
		if upper && i > 0 && (unicode.IsLower(r[i-1]) || unicode.IsDigit(r[i-1]) ||
			unicode.IsUpper(r[i-1]) && i+1 < len(r) && unicode.IsLower(r[i+1])) {
			b.WriteByte('_')
		}
		b.WriteRune(unicode.ToLower(c))
	}
	return b.String()
}

// daemon adds a background program to its website here, from every field
// the backup stored (the manager checks them as for one made by hand).
func (ap *panelApply) daemon(ctx context.Context, d backup.PanelDaemon) error {
	site, err := ap.s.siteByDomain(ctx, d.Site)
	if err != nil {
		return err
	}
	var req daemons.Request
	if err := json.Unmarshal(snakeKeys(d.Fields), &req); err != nil {
		return err
	}
	req.SiteID = site.ID
	_, err = ap.s.daemonsManager().Create(ctx, req)
	return err
}

// panelGuard returns the guard's settings that are in use (guard.go): the
// website jails when one is on or addresses are never banned, country
// blocking when it blocks something, the port forwards, and the malware
// scan schedule when it is on.
func (s *Server) panelGuard(ctx context.Context) (*security.WebJails, *security.CountryBlock, []security.Forward, *backup.PanelScanSchedule) {
	var wj *security.WebJails
	if raw, _ := s.store.Setting(ctx, webJailsKey); raw != "" {
		if w := s.webJailSettings(ctx); w.AnyOn() || len(w.Ignore) > 0 {
			wj = &w
		}
	}
	var cb *security.CountryBlock
	if c := s.countryBlockSettings(ctx); c.On() {
		cb = &c
	}
	var ms *backup.PanelScanSchedule
	if m := s.malwareSchedule(ctx); m.On {
		p := backup.PanelScanSchedule(m)
		ms = &p
	}
	return wj, cb, s.forwards(ctx), ms
}

// webJails applies the website jails as their settings page does: fail2ban
// must be installed (the fail2ban item comes first), nftables is installed
// when a jail is on and it is missing.
func (ap *panelApply) webJails(ctx context.Context) error {
	s := ap.s
	cfg, err := ap.st.WebJails.Check()
	if err != nil {
		return err
	}
	if !s.security.Fail2banJails(ctx).Installed {
		return usererr.New("fail2ban_not_installed")
	}
	if cfg.AnyOn() && !security.NftInstalled() {
		if err := s.security.InstallNft(ctx, ap.lg); err != nil {
			return err
		}
	}
	return s.applyWebJails(ctx, cfg, s.webJailSettings(ctx))
}

// countryBlock applies country blocking after the checks of its settings
// page, on this server: the lock-out guard with the address of the
// administrator who started the restore and the open sessions, and the
// size limit.
func (ap *panelApply) countryBlock(ctx context.Context) error {
	s := ap.s
	cb, err := security.CheckCountryBlock(*ap.st.CountryBlock)
	if err != nil || !cb.On() {
		return err
	}
	p, err := s.planCountry(ctx, cb, ap.client)
	if err != nil {
		return err
	}
	if p.Lockout != "" {
		return usererr.New("country_locks_out", p.Lockout)
	}
	if p.TooLarge {
		return usererr.New("country_too_large", strconv.Itoa(p.Count))
	}
	if err := s.security.InstallNft(ctx, ap.lg); err != nil {
		return err
	}
	ap.lg.Logf("%d address ranges, about %d MB of kernel memory", p.Count, (p.Memory+(1<<20)-1)>>20)
	if err := s.security.ApplyCountryBlock(ctx, cb, p.Ranges, p.Month, ap.lg); err != nil {
		return err
	}
	return s.setJSONSetting(ctx, countryBlockKey, cb)
}

// forwardWarnings are CheckForward's warnings, for the log: the Firewall
// page asks to confirm them, the restore applies a forward that was ticked
// as shown and says what the check found.
var forwardWarnings = map[string]string{
	security.WarnTargetLimited:      "the firewall limits or closes the target port",
	security.WarnTargetService:      "the target is a database, cache or similar service",
	security.WarnTargetSSH:          "it opens SSH on one more port",
	security.WarnTargetNotListening: "nothing listens on the target port now",
	security.WarnRemote:             "the server forwards to another host (IP forwarding on), which sees this server's address",
}

// forward adds a port forward after the checks of the Firewall page on
// this server (ports of SSH and the panel, ports in use, the targets it
// refuses).
func (ap *panelApply) forward(ctx context.Context, f security.Forward) error {
	s := ap.s
	if !s.security.Firewall(ctx).Installed {
		return usererr.New("ufw_missing")
	}
	fs := s.forwards(ctx)
	f.ID = 0
	f, warn, err := s.security.CheckForward(ctx, f, fs, ownAddr)
	if err != nil {
		return err
	}
	for _, w := range warn {
		if text, ok := forwardWarnings[w]; ok {
			w = text
		}
		ap.lg.Logf("Note: %s", w)
	}
	_, err = s.addForward(ctx, fs, f)
	return err
}

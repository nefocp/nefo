package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/backup"
	"github.com/nefocp/nefo/internal/database"
	"github.com/nefocp/nefo/internal/dbtrash"
	"github.com/nefocp/nefo/internal/hosting"
	"github.com/nefocp/nefo/internal/jobs"
	"github.com/nefocp/nefo/internal/mailrelay"
	"github.com/nefocp/nefo/internal/monitor"
	"github.com/nefocp/nefo/internal/run"
	"github.com/nefocp/nefo/internal/security"
	"github.com/nefocp/nefo/internal/software"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

// The panel's own backup and "move this server" (see backup/panel.go):
//
//	POST /api/backups  {kind: "panel"}                  a panel backup now (also on a schedule)
//	POST /api/backups/{id}/panel-preview {passphrase}  what restoring it would do: the plan's items
//	POST /api/backups/{id}/panel-restore {passphrase, confirm, items: {id: digest}}
//	                                                    applies the ticked items, as one job
//
// The state is gathered from the stores and the managers here; a restore
// applies each item through the manager that makes it by hand (websites
// through the website backups' restore, cron jobs through the cron
// manager, firewall rules through the firewall's, …), with their checks.

// ---- gathering ----

// backupPanel makes a panel backup.
func (s *Server) backupPanel(ctx context.Context, scheduleID int64, remote bool, lg backup.Logger) (*store.Backup, error) {
	lg.Logf("Reading the panel's settings")
	st, err := s.panelState(ctx)
	if err != nil {
		return nil, err
	}
	return s.backup.BackupPanel(ctx, st, scheduleID, remote, lg)
}

// panelState gathers what a panel backup holds.
func (s *Server) panelState(ctx context.Context) (*backup.PanelState, error) {
	st := &backup.PanelState{Server: backup.ServerName(), OS: s.sys.Info().OS, WebServer: s.hosting.WebServer(),
		Software: []backup.PanelSoftware{}, Sites: []backup.PanelSite{}, Databases: []backup.PanelDatabase{},
		Apps: []backup.PanelApp{}, Cron: []backup.PanelCron{}, Daemons: []backup.PanelDaemon{}, Schedules: []backup.PanelSchedule{}}
	if items, err := s.softwareItems(ctx); err == nil {
		for _, it := range items {
			if !it.Installed {
				continue
			}
			if series, ok := database.ParseMariaDBID(it.ID); ok && series != "" {
				continue // the series is MariaDB's own repository: "mariadb" installs it
			}
			st.Software = append(st.Software, backup.PanelSoftware{ID: it.ID, Version: it.Version})
		}
	}
	// The Node.js versions installed besides the default one, read from
	// /opt: not from nodejs.org's list (NodeVersions), so a backup neither
	// waits for the internet nor leaves them out when it can't be reached.
	for major, v := range software.InstalledNode() {
		if !v.Default {
			st.NodeMajors = append(st.NodeMajors, major)
		}
	}
	slices.Sort(st.NodeMajors)
	sites, err := s.store.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[int64]*store.Site{}
	byUser := map[string]string{}
	for _, site := range sites {
		byID[site.ID], byUser[site.SysUser] = site, site.Domain
	}
	redis := map[int64]*store.RedisUser{}
	if list, err := s.store.ListRedisUsers(ctx); err == nil {
		for _, u := range list {
			redis[u.SiteID] = u
		}
	}
	ignored, err := s.store.DomainIgnored(ctx)
	if err != nil {
		return nil, err
	}
	for _, site := range sites {
		st.Sites = append(st.Sites, s.panelSite(ctx, site, redis[site.ID], ignored[site.ID]))
	}
	dbs, _ := s.store.ListDatabases(ctx)
	pgs, _ := s.store.ListPGDatabases(ctx)
	for _, d := range append(dbs, pgs...) {
		pd := backup.PanelDatabase{Name: d.Name, Engine: "mysql"}
		if slices.Contains(pgs, d) {
			pd.Engine = "postgresql"
		}
		if site := byID[d.SiteID]; site != nil {
			pd.Site = site.Domain
		}
		st.Databases = append(st.Databases, pd)
	}
	if apps, err := s.store.ListApps(ctx); err == nil {
		for _, a := range apps {
			pa := backup.PanelApp{Name: a.Name, AppID: a.AppID}
			if site := byID[a.SiteID]; site != nil {
				pa.Site = site.Domain
			}
			st.Apps = append(st.Apps, pa)
		}
	}
	jobsList, err := s.store.ListCronJobs(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range jobsList {
		st.Cron = append(st.Cron, backup.PanelCron{Name: c.Name, Schedule: c.Schedule, Command: c.Command, RunAs: c.RunAs,
			Site: byUser[c.RunAs], Enabled: c.Enabled})
	}
	ds, err := s.store.ListDaemons(ctx)
	if err != nil {
		return nil, err
	}
	for _, d := range ds {
		site := byID[d.SiteID]
		if site == nil {
			continue
		}
		// Every stored field: a field added later comes along.
		f, err := json.Marshal(d)
		if err != nil {
			return nil, err
		}
		st.Daemons = append(st.Daemons, backup.PanelDaemon{Site: site.Domain, Fields: f})
	}
	if fw := s.security.Firewall(ctx); fw.Installed {
		st.Firewall = panelFirewall(fw)
	}
	st.Fail2ban = s.security.Fail2banJails(ctx).Installed
	setting := func(key string) json.RawMessage {
		if v, _ := s.store.Setting(ctx, key); v != "" && json.Valid([]byte(v)) {
			return json.RawMessage(v)
		}
		return nil
	}
	st.Alerts = setting(alertsSettingKey)
	st.MailRelay = setting(mailRelaySettingKey)
	st.Storages = map[string]json.RawMessage{}
	for name, key := range backup.RemoteSettingKeys() {
		if v := setting(key); v != nil {
			st.Storages[name] = v
		}
	}
	accts, err := s.store.DNSAccounts(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range accts {
		st.DNSAccounts = append(st.DNSAccounts, backup.PanelDNSAccount{Provider: a.Provider, Label: a.Label, Credentials: a.Credentials})
	}
	if d := s.monitor.Retention(ctx); d != monitor.DefaultRetention {
		st.MetricsRetention = d
	}
	if d := dbtrash.Days(ctx, s.store); d != dbtrash.DefaultDays {
		st.DBTrashDays = d
	}
	st.WebJails, st.CountryBlock, st.Forwards, st.MalwareSchedule = s.panelGuard(ctx)
	if st.DockerNetworks, st.DockerRegistries, err = s.panelDocker(ctx); err != nil { // paneldocker.go
		return nil, err
	}
	scheds, err := s.store.ListSchedules(ctx)
	if err != nil {
		return nil, err
	}
	for _, sc := range scheds {
		st.Schedules = append(st.Schedules, backup.PanelSchedule{Kind: sc.Kind, Target: sc.Target, Frequency: sc.Frequency,
			Hour: sc.Hour, Weekday: sc.Weekday, EveryHours: sc.EveryHours, Keep: sc.Keep, Remote: sc.Remote,
			Exclude: sc.Exclude, Skip: sc.Skip})
	}
	return st, nil
}

// The settings the alerts and the mail relay keep (monitor and mailrelay).
const (
	alertsSettingKey    = "alerts"
	mailRelaySettingKey = "mail_relay"
)

// panelSite gathers one website's settings. domainOff: the domain expiry
// check leaves the website out.
func (s *Server) panelSite(ctx context.Context, site *store.Site, redis *store.RedisUser, domainOff bool) backup.PanelSite {
	ps := backup.PanelSite{Domain: site.Domain, Aliases: site.Aliases, SysUser: site.SysUser, PHPVersion: site.PHPVersion, App: site.App}
	set := &backup.PanelSiteSettings{Disabled: site.Disabled, RedirectURL: site.RedirectURL,
		ForceHTTPS: site.ForceHTTPS, HSTS: site.HSTS,
		HSTSSubdomains: site.HSTSSubdomains, PageCache: site.PageCache, Custom404: site.Custom404, Hotlink: site.Hotlink,
		HotlinkAllow: strings.Fields(site.HotlinkAllow), Note: site.Note, WAF: site.WAF, RateLimit: site.RateLimit,
		BlockedIPs: strings.Fields(site.BlockedIPs)}
	if site.PHPVersion != "" {
		set.PHPMemory, set.PHPUpload, set.PHPTime = site.PHPMemory, site.PHPUpload, site.PHPTime
		set.PHPWorkers, set.PHPPM, set.PHPAllow = site.PHPWorkers, site.PHPPM, strings.Fields(site.PHPAllow)
		if p, err := s.store.SitePHP(ctx, site.ID); err == nil {
			set.PHPSlowLog, set.PHPTerminate = p.SlowLog, p.Terminate
		}
	}
	set.DomainCheckOff = domainOff
	if !site.ExpiresAt.IsZero() {
		t := site.ExpiresAt
		set.ExpiresAt = &t
	}
	if p, err := s.store.SiteProtect(ctx, site.ID); err == nil && p != nil {
		set.GeoMode, set.GeoCountries, set.CFRealIP = p.GeoMode, p.GeoCountries, p.CFRealIP
	}
	if r, err := s.store.SiteRules(ctx, site.ID); err == nil {
		set.Protect, set.Redirects = r.Protect, r.Redirects
	}
	ps.Settings = set
	if site.SSL {
		dir := filepath.Join(s.cfg.DataDir, "certs", site.Domain)
		cert, cerr := os.ReadFile(filepath.Join(dir, "fullchain.pem"))
		key, kerr := os.ReadFile(filepath.Join(dir, "privkey.pem"))
		if cerr == nil && kerr == nil {
			src := "letsencrypt"
			if site.SSLSource == hosting.SSLCustom {
				src = "custom"
			}
			ps.Cert = &backup.PanelCert{Source: src, CertPEM: string(cert), KeyPEM: string(key), NotAfter: site.CertNotAfter}
		}
	}
	if site.SFTP {
		if info, err := s.hosting.SFTP(ctx, site.ID); err == nil {
			ps.SFTP = &backup.PanelSFTP{Keys: info.KeysText, HadPassword: info.HasPassword}
		}
	}
	if g, err := s.store.GitDeploy(ctx, site.ID); err == nil && g != nil {
		ps.Git = &backup.PanelGit{Repo: g.Repo, Branch: g.Branch, Target: g.Target, Script: g.Script, HookSecret: g.HookSecret}
	}
	if m, err := s.store.SiteMonitor(ctx, site.ID); err == nil && m != nil && m.Enabled {
		ps.Monitor = &backup.PanelMonitor{Enabled: m.Enabled, Interval: m.Interval, Path: m.Path, Keyword: m.Keyword, Strict4xx: m.Strict4xx}
	}
	if redis != nil {
		ps.Redis = &backup.PanelRedis{Username: redis.Username, Password: redis.Password, Prefix: redis.Prefix, DB: redis.DB}
	}
	return ps
}

// ufwPortRe is the "to" of a rule the panel can add again: a port or a
// range, with or without a protocol.
var ufwPortRe = regexp.MustCompile(`^([0-9]{1,5}(?::[0-9]{1,5})?)(?:/(tcp|udp))?$`)

// panelFirewall turns ufw's rules into the form the panel adds them in.
// Rules of the panel's port and of the database tools' port belong to this
// server's panel (a new server opens its own), and IPv6 twins of a rule
// from anywhere are one rule.
func panelFirewall(fw security.Firewall) *backup.PanelFirewall {
	out := &backup.PanelFirewall{Active: fw.Active, Rules: []backup.PanelRule{}}
	seen := map[string]bool{}
	panelPort := strconv.Itoa(fw.PanelPort)
	addRule := func(r backup.PanelRule) {
		k := r.String()
		if r.Comment == security.ToolsComment || (fw.PanelPort > 0 && r.Port == panelPort) {
			return
		}
		if !seen[k] {
			seen[k] = true
			out.Rules = append(out.Rules, r)
		}
	}
	for _, r := range fw.Rules {
		if r.Comment == security.ToolsComment {
			continue
		}
		to := strings.TrimSpace(strings.TrimSuffix(r.To, "(v6)"))
		from := strings.TrimSpace(strings.TrimSuffix(r.From, "(v6)"))
		m := ufwPortRe.FindStringSubmatch(to)
		action := strings.ToLower(r.Action)
		if m == nil || (action != "allow" && action != "deny") {
			out.Other = append(out.Other, strings.TrimSpace(r.To+" "+r.Action+" "+r.From))
			continue
		}
		if from == "Anywhere" {
			from = ""
		}
		addRule(backup.PanelRule{Action: action, Port: m[1], Proto: m[2], From: from, Comment: r.Comment})
	}
	// ufw is off: its rules are the commands "ufw show added" prints.
	for _, c := range fw.Added {
		if r, ok := parseAddedRule(c); ok {
			if r.Comment != security.ToolsComment {
				addRule(r)
			}
		} else {
			out.Other = append(out.Other, c)
		}
	}
	return out
}

// parseAddedRule reads "allow 22/tcp comment 'SSH'" or "allow from
// 1.2.3.4 to any port 3306 proto tcp" as "ufw show added" prints them.
func parseAddedRule(c string) (backup.PanelRule, bool) {
	comment := ""
	if i := strings.Index(c, " comment '"); i >= 0 {
		comment = strings.TrimSuffix(c[i+len(" comment '"):], "'")
		c = c[:i]
	}
	f := strings.Fields(c)
	if len(f) < 2 || (f[0] != "allow" && f[0] != "deny") {
		return backup.PanelRule{}, false
	}
	r := backup.PanelRule{Action: f[0], Comment: comment}
	if f[1] != "from" {
		m := ufwPortRe.FindStringSubmatch(f[1])
		if m == nil || len(f) != 2 {
			return backup.PanelRule{}, false
		}
		r.Port, r.Proto = m[1], m[2]
		return r, true
	}
	// allow from X to any port P [proto Q]
	if len(f) < 7 || f[3] != "to" || f[4] != "any" || f[5] != "port" {
		return backup.PanelRule{}, false
	}
	r.From, r.Port = f[2], f[6]
	if r.From == "any" {
		r.From = ""
	}
	if len(f) == 9 && f[7] == "proto" {
		r.Proto = f[8]
	} else if len(f) != 7 {
		return backup.PanelRule{}, false
	}
	return r, ufwPortRe.MatchString(r.Port)
}

// ---- planning ----

// panelEnv says what this server has, for the plan of a panel backup b.
func (s *Server) panelEnv(ctx context.Context, b *store.Backup, found bool) (*backup.PanelEnv, error) {
	env := &backup.PanelEnv{Now: time.Now(), Found: found, Sites: map[string]bool{}, WebServer: s.hosting.WebServer(),
		Software: map[string]bool{}, Offered: map[string]bool{}, NodeMajors: map[int]bool{}, Remotes: map[string]bool{},
		SiteBackups: map[string]backup.SiteBackupRef{},
		ProxyTarget: func(raw string) (bool, string) { return backup.ProxyTarget(ctx, raw) }}
	sites, err := s.store.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	byUser := map[string]string{}
	byID := map[int64]string{}
	for _, site := range sites {
		env.Sites[site.Domain], byUser[site.SysUser], byID[site.ID] = true, site.Domain, site.Domain
	}
	if items, err := s.softwareItems(ctx); err == nil {
		for _, it := range items {
			env.Software[it.ID] = it.Installed
			env.Offered[it.ID] = it.NotOffered == ""
		}
	}
	for major := range software.InstalledNode() {
		env.NodeMajors[major] = true
	}
	if list, err := s.store.ListCronJobs(ctx); err == nil {
		for _, c := range list {
			env.Cron = append(env.Cron, backup.PanelCron{Schedule: c.Schedule, Command: c.Command, RunAs: c.RunAs, Site: byUser[c.RunAs]})
		}
	}
	if list, err := s.store.ListDaemons(ctx); err == nil {
		for _, d := range list {
			env.Daemons = append(env.Daemons, backup.DaemonKey{Site: byID[d.SiteID], Command: d.Command})
		}
	}
	fw := s.security.Firewall(ctx)
	env.UFW, env.UFWActive, env.SSHPort, env.PanelPort = fw.Installed, fw.Active, fw.SSHPort, fw.PanelPort
	if fw.Installed {
		// Every rule here, those of this panel's port included: a rule of
		// the backup for the same port is here already.
		all := fw
		all.PanelPort = 0
		env.Rules = panelFirewall(all).Rules
	}
	env.Fail2ban = s.security.Fail2banJails(ctx).Installed
	if v, _ := s.store.Setting(ctx, alertsSettingKey); v != "" {
		var a monitor.Settings
		if json.Unmarshal([]byte(v), &a) == nil {
			env.Alerts = a.HasTelegram() || a.HasEmail() || a.DiscordURL != "" || a.SlackURL != "" || a.WebhookURL != ""
		}
	}
	if v, _ := s.store.Setting(ctx, mailRelaySettingKey); v != "" {
		env.MailRelay = true
	}
	if list, err := s.store.DNSAccounts(ctx); err == nil {
		for _, a := range list {
			env.DNSAccounts = append(env.DNSAccounts, backup.PanelDNSAccount{Provider: a.Provider, Label: a.Label, Credentials: a.Credentials})
		}
	}
	if d := s.monitor.Retention(ctx); d != monitor.DefaultRetention {
		env.MetricsRetention = d
	}
	if d := dbtrash.Days(ctx, s.store); d != dbtrash.DefaultDays {
		env.DBTrashDays = d
	}
	env.WebJails, env.CountryBlock, env.Forwards, env.MalwareSchedule = s.panelGuard(ctx)
	env.DockerNetworks, env.DockerRegistries = s.panelDockerEnv(ctx) // paneldocker.go
	if names, err := s.backup.ConfiguredRemotes(ctx); err == nil {
		for _, n := range names {
			env.Remotes[n] = true
		}
	}
	if list, err := s.store.ListSchedules(ctx); err == nil {
		for _, sc := range list {
			env.Schedules = append(env.Schedules, backup.PanelSchedule{Kind: sc.Kind, Target: sc.Target, Frequency: sc.Frequency,
				Hour: sc.Hour, Weekday: sc.Weekday, EveryHours: sc.EveryHours})
		}
	}
	if err := s.siteBackupRefs(ctx, b, env.SiteBackups); err != nil {
		return nil, err
	}
	return env, nil
}

// siteBackupRefs finds the newest backup of each website on the storage
// that holds the panel backup b (or on this server, for a panel backup
// kept here): in the backup list, or in the last scan of that storage
// ("Find backups"), which also says what a found backup sets up.
func (s *Server) siteBackupRefs(ctx context.Context, b *store.Backup, out map[string]backup.SiteBackupRef) error {
	remotes := backup.Remotes(b)
	storage := ""
	if len(remotes) > 0 {
		storage = remotes[0]
	}
	list, err := s.store.ListBackups(ctx)
	if err != nil {
		return err
	}
	consider := func(domain string, ref backup.SiteBackupRef) {
		if cur, ok := out[domain]; !ok || ref.CreatedAt.After(cur.CreatedAt) {
			out[domain] = ref
		}
	}
	inList := map[string]*store.Backup{} // by file name
	for _, x := range list {
		if x.Kind != backup.KindSite {
			continue
		}
		inList[filepath.Base(x.File)] = x
		_, statErr := os.Stat(x.File)
		if storage != "" && statErr != nil && !slices.Contains(backup.Remotes(x), storage) {
			continue
		}
		consider(x.Target, backup.SiteBackupRef{ID: x.ID, Name: filepath.Base(x.File), CreatedAt: x.CreatedAt, Found: x.SHA256 == ""})
	}
	if storage == "" {
		return nil
	}
	// A found backup added to the list (by an earlier move, say) that the
	// last scan no longer shows: its manifest says what it sets up, so that
	// its directives and proxy are offered for approval again.
	defer func() {
		for domain, ref := range out {
			if ref.ID == 0 || !ref.Found || ref.Settings != nil {
				continue
			}
			if p, err := s.backup.Preview(ctx, ref.ID, ""); err == nil {
				ref.Settings, ref.Databases = p.Settings, p.Databases
				out[domain] = ref
			}
		}
	}()
	scan := s.backup.FoundOn(storage)
	if scan == nil {
		return nil
	}
	for _, f := range scan.Found {
		if f.Kind != backup.KindSite || !f.Readable || f.CreatedAt == nil || f.NotEncrypted {
			continue
		}
		ref := backup.SiteBackupRef{Remote: storage, Key: f.Key, Name: f.Name, CreatedAt: *f.CreatedAt, Found: true,
			Settings: f.Settings, Databases: f.Databases}
		if x := inList[f.Name]; x != nil && x.Target == f.Target {
			// Added to the list already: restored from there, with what
			// the scan read of it.
			ref.ID, ref.Remote, ref.Key, ref.Found = x.ID, "", "", x.SHA256 == ""
		}
		consider(f.Target, ref)
	}
	return nil
}

// panelPlan is a panel backup read, and the plan of its restore.
type panelPlan struct {
	st    *backup.PanelState
	b     *store.Backup
	env   *backup.PanelEnv
	items []backup.PanelItem
	found bool
}

// planPanel reads a panel backup and plans its restore.
func (s *Server) planPanel(ctx context.Context, id int64, passphrase string, lg backup.Logger) (*panelPlan, error) {
	st, b, found, err := s.backup.ReadPanel(ctx, id, passphrase, lg)
	if err != nil {
		return nil, err
	}
	env, err := s.panelEnv(ctx, b, found)
	if err != nil {
		return nil, err
	}
	return &panelPlan{st: st, b: b, env: env, items: backup.PlanPanel(st, env), found: found}, nil
}

type nopLog struct{}

func (nopLog) Logf(string, ...any) {}

func (s *Server) handlePanelPreview(w http.ResponseWriter, r *http.Request, a *authed) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	var req struct {
		Passphrase string `json:"passphrase"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	// Downloading a copy from a storage can take a while.
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Minute))
	p, err := s.planPanel(r.Context(), id, req.Passphrase, nopLog{})
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"server": p.st.Server, "os": p.st.OS, "web_server": p.st.WebServer,
		"created_at": p.b.CreatedAt, "found": p.found, "items": p.items, "this_server": backup.ServerName()})
}

// ---- restoring ----

func (s *Server) handlePanelRestore(w http.ResponseWriter, r *http.Request, a *authed) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	var req struct {
		Passphrase string `json:"passphrase"`
		Confirm    string `json:"confirm"`
		// Items are the ticked items with the digest the preview showed.
		Items map[string]string `json:"items"`
	}
	if !decodeJSONLimit(w, r, &req, 1<<20) {
		return
	}
	b, err := s.store.BackupByID(r.Context(), id)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	if b.Kind != backup.KindPanel {
		s.opError(w, r, usererr.New("backup_not_panel"))
		return
	}
	if req.Confirm != b.Target {
		s.opError(w, r, usererr.New("confirm_mismatch"))
		return
	}
	if len(req.Items) == 0 || len(req.Items) > 5000 {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	user, ip := a.user.Username, clientIP(r)
	job, err := s.jobs.Start("move_server", b.Target, 24*time.Hour, func(ctx context.Context, j *jobs.Job) error {
		err := s.restorePanel(ctx, id, req.Passphrase, req.Items, ip, j)
		action := "panel_restored"
		if err != nil {
			action = "panel_restore_failed"
		}
		s.audit(ctx, user, action, ip, fmt.Sprintf("%s: %d items", b.Target, len(req.Items)))
		return err
	})
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job.Snapshot())
}

// restorePanel applies the ticked items of a panel backup's plan, in the
// order the plan lists them (software, websites, their settings, cron,
// programs, firewall, the panel's services, schedules). An item whose
// digest is not the plan's (the archive changed since the preview) or
// that is no longer "new" is skipped with a line in the log; a failed item
// does not stop the others. client is the address of the administrator
// who started it, for the lock-out guard of country blocking.
func (s *Server) restorePanel(ctx context.Context, id int64, passphrase string, ticked map[string]string, client string, lg *jobs.Job) error {
	lg.Logf("Reading the panel backup")
	p, err := s.planPanel(ctx, id, passphrase, lg)
	if err != nil {
		return err
	}
	items := p.items
	if p.found {
		lg.Logf("This backup was found on a storage, so the panel cannot tell who made it: only the items ticked in the dialog are applied")
	}
	approved := func(itemID string) bool {
		it := backup.FindItem(items, itemID)
		return it != nil && it.Status == backup.ItemNew && ticked[itemID] == it.Digest
	}
	for itemID, digest := range ticked {
		it := backup.FindItem(items, itemID)
		switch {
		case it == nil:
			lg.Logf("Skipped %s: the backup has no such item", itemID)
		case it.Digest != digest:
			lg.Logf("Skipped %s: the backup says something else now than the dialog showed", itemID)
		case it.Status != backup.ItemNew:
			lg.Logf("Skipped %s: %s", itemID, it.Status)
		}
	}
	ap := &panelApply{s: s, st: p.st, lg: lg, passphrase: passphrase, approved: approved, refs: p.env.SiteBackups, client: client}
	for _, it := range items {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !approved(it.ID) || strings.HasPrefix(it.ID, "site_nginx:") || strings.HasPrefix(it.ID, "site_proxy:") {
			continue
		}
		ap.apply(ctx, it)
	}
	lg.Logf("Done: %d applied, %d failed", ap.done, len(ap.failed))
	if len(ap.failed) > 0 {
		return fmt.Errorf("%d items failed: %s", len(ap.failed), strings.Join(ap.failed, ", "))
	}
	return nil
}

// panelApply applies the items of a plan.
type panelApply struct {
	s          *Server
	st         *backup.PanelState
	lg         *jobs.Job
	passphrase string
	approved   func(id string) bool
	refs       map[string]backup.SiteBackupRef // the websites' backups the plan restores
	client     string                          // the administrator's address
	done       int
	failed     []string
}

func (ap *panelApply) apply(ctx context.Context, it backup.PanelItem) {
	ap.lg.Logf("— %s", it.ID)
	err := ap.do(ctx, it)
	if err != nil {
		ap.lg.Logf("Failed: %s: %v", it.ID, err)
		ap.failed = append(ap.failed, it.ID)
		return
	}
	ap.done++
}

func (ap *panelApply) site(domain string) *backup.PanelSite {
	for i := range ap.st.Sites {
		if ap.st.Sites[i].Domain == domain {
			return &ap.st.Sites[i]
		}
	}
	return nil
}

func (ap *panelApply) do(ctx context.Context, it backup.PanelItem) error {
	s, st, lg := ap.s, ap.st, ap.lg
	kind, arg, _ := strings.Cut(it.ID, ":")
	idx, _ := strconv.Atoi(arg)
	switch kind {
	case "webserver":
		k, err := s.hosting.CheckInstall(ctx, st.WebServer)
		if err != nil {
			return err
		}
		return s.hosting.InstallServer(ctx, k, lg)
	case "software":
		if err := s.software.CheckInstall(ctx, arg, false); err != nil {
			return err
		}
		if err := s.checkDBInstall(ctx, arg); err != nil {
			return err
		}
		return s.installSoftware(ctx, arg, lg)
	case "node":
		return s.software.InstallNodeMajor(ctx, idx, lg)
	case "site":
		return ap.restoreSite(ctx, arg)
	case "settings", "cert", "sftp", "git", "monitor", "redis":
		ps := ap.site(arg)
		if ps == nil {
			return errors.New("not in the backup")
		}
		site, err := s.siteByDomain(ctx, arg)
		if err != nil {
			return err
		}
		return ap.siteItem(ctx, kind, ps, site)
	case "cron":
		return ap.cron(ctx, st.Cron[idx])
	case "daemon":
		return ap.daemon(ctx, st.Daemons[idx])
	case "fw_rule":
		r := st.Firewall.Rules[idx]
		return s.security.AddRule(ctx, security.NewRule{Action: r.Action, Port: r.Port, Proto: r.Proto, From: r.From, Comment: r.Comment})
	case "fw_install":
		lg.Logf("Installing ufw (it stays off until the firewall is turned on)")
		if err := run.Apt(ctx, run.System{}, lg, "update"); err != nil {
			return err
		}
		return run.Apt(ctx, run.System{}, lg, "install", "--no-install-recommends", "ufw")
	case "fw_on":
		return s.security.EnableFirewall(ctx)
	case "fail2ban":
		return s.security.InstallFail2ban(ctx, lg)
	case "alerts":
		var a monitor.Settings
		if err := json.Unmarshal(st.Alerts, &a); err != nil {
			return err
		}
		return s.monitor.Save(ctx, a)
	case "storage":
		return s.backup.RestoreStorage(ctx, arg, st.Storages[arg])
	case "dns":
		// Checked with the provider and saved as "Add" on the DNS
		// providers settings does.
		a := st.DNSAccounts[idx]
		_, err := s.hosting.AddDNSAccount(ctx, a.Provider, a.Label, a.Credentials)
		return err
	case "docker_network", "docker_registry":
		return ap.docker(ctx, kind, idx) // paneldocker.go
	case "history_retention":
		return s.monitor.SetRetention(ctx, st.MetricsRetention)
	case "db_trash_days":
		return dbtrash.SetDays(ctx, s.store, st.DBTrashDays)
	case "fail2ban_web":
		return ap.webJails(ctx)
	case "country_block":
		return ap.countryBlock(ctx)
	case "forward":
		return ap.forward(ctx, st.Forwards[idx])
	case "malware_schedule":
		if !st.MalwareSchedule.Valid() {
			return usererr.New("invalid_scan_schedule")
		}
		return s.saveMalwareSchedule(ctx, malwareSchedule(*st.MalwareSchedule))
	case "mail_relay":
		var m mailrelay.Settings
		if err := json.Unmarshal(st.MailRelay, &m); err != nil {
			return err
		}
		return s.mail.Configure(ctx, m, lg)
	case "schedule":
		ps := st.Schedules[idx]
		sc := &store.Schedule{Kind: ps.Kind, Target: ps.Target, Frequency: ps.Frequency, Hour: ps.Hour, Weekday: ps.Weekday,
			EveryHours: ps.EveryHours, Keep: ps.Keep, Remote: ps.Remote, Exclude: ps.Exclude, Skip: ps.Skip}
		if err := s.backup.CheckSchedule(ctx, sc); err != nil {
			return err
		}
		return s.store.CreateSchedule(ctx, sc)
	}
	return fmt.Errorf("unknown item %s", it.ID)
}

// restoreSite restores a website from its newest backup on the storage,
// adding it to the backup list first when the scan found it.
func (ap *panelApply) restoreSite(ctx context.Context, domain string) error {
	s := ap.s
	if _, err := s.siteByDomain(ctx, domain); err == nil {
		ap.lg.Logf("%s exists on this server: skipped", domain)
		return nil
	}
	ref, ok := ap.refs[domain]
	if !ok {
		return fmt.Errorf("no backup of %s on the storage", domain)
	}
	id := ref.ID
	if id == 0 {
		ids, err := s.backup.ImportFound(ctx, ref.Remote, []string{ref.Key}, false)
		if err != nil {
			return fmt.Errorf("add %s to the backup list: %w", ref.Name, err)
		}
		id = ids[0]
	}
	b, err := s.store.BackupByID(ctx, id)
	if err != nil {
		return err
	}
	opt := backup.RestoreOptions{Passphrase: ap.passphrase}
	if ref.Settings != nil {
		if ap.approved("site_nginx:"+domain) && ref.Settings.NginxCustom != "" {
			opt.NginxCustomSHA256 = backup.TextSHA256(ref.Settings.NginxCustom)
		}
		if ap.approved("site_proxy:"+domain) && ref.Settings.ProxyURL != "" {
			opt.ProxyURLSHA256 = backup.TextSHA256(ref.Settings.ProxyURL)
		}
	}
	ap.lg.Logf("Restoring %s from %s", domain, filepath.Base(b.File))
	return s.backup.RestoreWith(ctx, b.ID, opt, ap.lg)
}

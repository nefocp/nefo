package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/nefocp/nefo/internal/dnsprov"
	"github.com/nefocp/nefo/internal/security"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

// The panel's own backup
//
// A panel backup (kind "panel") holds what a new server needs to take over
// from this one, beyond the websites' own backups: each website's settings
// that its backup does not carry (access, PHP, protection, HTTPS,
// certificates with their keys, SFTP keys, Git deploy, monitoring, Redis
// account, PHP slow log and time limit, domain expiry check), cron jobs,
// background programs, firewall rules, alert channels (with the daily
// report), remote storages, backup schedules, the DNS provider accounts,
// the mail relay, how long the monitoring history and deleted databases
// are kept, the Docker networks the administrator made and the private
// registries' credentials, and the software that was installed. It is one
// archive like the others: manifest.json, then panel.json (PanelState),
// with its SHA-256 recorded, uploaded and encrypted like any backup. It holds
// secrets (tokens, private keys, password hashes), like a website's backup
// holds its database passwords: root-only on this server, encrypted on a
// storage that encrypts.
//
// Never in it: the panel's administrator account, its sessions and API
// keys, and /etc/nefo/config.json (the panel's port, its TLS and the keys
// that sign sessions belong to the machine). A new server keeps its own.
//
// Restoring it ("move this server") is a plan (PlanPanel): one item per
// thing it would create or change, each with the SHA-256 of what applying
// it does. The administrator ticks the items; the restore applies only
// the ticked items whose digest still matches (the archive is read again),
// so nothing is applied that was not shown. Items that run commands as
// root or decide where data goes (Risky) are shown verbatim and are never
// ticked in advance for a backup found on a storage.

// KindPanel is a backup of the panel's own state.
const KindPanel = "panel"

// panelFormat is the version of panel.json.
const panelFormat = 1

// maxPanelJSON is the most panel.json may hold.
const maxPanelJSON = 32 << 20

// hostRe is a server's host name, as a panel backup's target.
var hostRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

func checkServerName(s string) error {
	if len(s) > 253 || !hostRe.MatchString(s) {
		return usererr.New("invalid_target", s)
	}
	return nil
}

// ServerName is this server's host name as a panel backup names it.
func ServerName() string {
	h, _ := os.Hostname()
	h = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(h), "."))
	if checkServerName(h) != nil {
		return "server"
	}
	return h
}

// PanelState is panel.json.
type PanelState struct {
	Format    int    `json:"format"`
	Server    string `json:"server"`
	OS        string `json:"os,omitempty"`
	WebServer string `json:"web_server,omitempty"` // nginx, apache, openlitespeed
	// Software lists what was installed (the Software page's IDs, such
	// as php8.3, redis, mariadb, postgresql, docker), NodeMajors the
	// Node.js versions next to the default one.
	Software   []PanelSoftware `json:"software"`
	NodeMajors []int           `json:"node_majors,omitempty"`
	Sites      []PanelSite     `json:"sites"`
	// Databases and Apps are for the preview: website backups bring the
	// databases back, apps are installed from the App store again.
	Databases []PanelDatabase `json:"databases"`
	Apps      []PanelApp      `json:"apps"`
	Cron      []PanelCron     `json:"cron"`
	Daemons   []PanelDaemon   `json:"daemons"`
	Firewall  *PanelFirewall  `json:"firewall,omitempty"`
	Fail2ban  bool            `json:"fail2ban,omitempty"`
	// Alerts, MailRelay and Storages are the settings as stored, with
	// their secrets.
	Alerts    json.RawMessage            `json:"alerts,omitempty"`
	MailRelay json.RawMessage            `json:"mail_relay,omitempty"`
	Storages  map[string]json.RawMessage `json:"storages,omitempty"`
	Schedules []PanelSchedule            `json:"schedules"`
	// DNSAccounts are the DNS provider accounts, with their credentials.
	DNSAccounts []PanelDNSAccount `json:"dns_accounts,omitempty"`
	// CloudflareToken is only read: panel backups made before DNS provider
	// accounts (builds of 0.27.0 before its release) kept the Cloudflare
	// token here. readPanelArchive turns it into an account.
	CloudflareToken string `json:"cloudflare_token,omitempty"`
	// MetricsRetention is how many days of monitoring history were kept,
	// DBTrashDays how many days deleted databases were kept; 0 when the
	// server kept the default.
	MetricsRetention int `json:"metrics_retention,omitempty"`
	DBTrashDays      int `json:"db_trash_days,omitempty"`
	// The website jails (with the addresses never banned), server-wide
	// country blocking, port forwards and the scheduled malware scan, as
	// the panel stores them; each only when it was in use.
	WebJails        *security.WebJails     `json:"fail2ban_web,omitempty"`
	CountryBlock    *security.CountryBlock `json:"country_block,omitempty"`
	Forwards        []security.Forward     `json:"port_forwards,omitempty"`
	MalwareSchedule *PanelScanSchedule     `json:"malware_schedule,omitempty"`
	// DockerNetworks are the Docker networks no Compose project or app
	// owns (Docker's own excluded); DockerRegistries the private
	// registries' credentials, with their secrets. Volumes are data: they
	// are not here (app backups carry the apps' data).
	DockerNetworks   []PanelNetwork  `json:"docker_networks,omitempty"`
	DockerRegistries []PanelRegistry `json:"docker_registries,omitempty"`
}

// PanelScanSchedule is the schedule of the malware scan of every website
// (api/guard.go).
type PanelScanSchedule struct {
	On        bool   `json:"on"`
	Frequency string `json:"frequency"` // daily or weekly
	Weekday   int    `json:"weekday"`   // 0 = Sunday
	Hour      int    `json:"hour"`      // server time
	ClamAV    bool   `json:"clamav"`
	Alert     bool   `json:"alert"`
}

// Valid reports whether the panel accepts the schedule.
func (m PanelScanSchedule) Valid() bool {
	return (m.Frequency == "daily" || m.Frequency == "weekly") && m.Weekday >= 0 && m.Weekday <= 6 && m.Hour >= 0 && m.Hour <= 23
}

// String describes the schedule for the restore dialog.
func (m PanelScanSchedule) String() string {
	s := fmt.Sprintf("daily at %02d:00", m.Hour)
	if m.Frequency == "weekly" {
		s = fmt.Sprintf("weekly on %s at %02d:00", time.Weekday(m.Weekday), m.Hour)
	}
	if m.ClamAV {
		s += ", with ClamAV"
	}
	if m.Alert {
		s += ", alerts on new findings"
	}
	return s
}

// PanelDNSAccount is an account at a DNS provider (see internal/dnsprov).
type PanelDNSAccount struct {
	Provider    string            `json:"provider"`
	Label       string            `json:"label,omitempty"`
	Credentials map[string]string `json:"credentials"`
}

// upgrade reads what older panel backups kept in another form: the
// Cloudflare token of those made before DNS provider accounts becomes the
// first account, unless an account has it already.
func (st *PanelState) upgrade() {
	tok := st.CloudflareToken
	st.CloudflareToken = ""
	if tok == "" || slices.ContainsFunc(st.DNSAccounts, func(a PanelDNSAccount) bool {
		return a.Provider == dnsprov.Cloudflare && a.Credentials["token"] == tok
	}) {
		return
	}
	st.DNSAccounts = append([]PanelDNSAccount{{Provider: dnsprov.Cloudflare, Credentials: map[string]string{"token": tok}}}, st.DNSAccounts...)
}

// PanelSoftware is an installed item of the Software page.
type PanelSoftware struct {
	ID      string `json:"id"`
	Version string `json:"version,omitempty"`
}

// PanelSite is a website and its settings that its own backup does not carry.
type PanelSite struct {
	Domain     string             `json:"domain"`
	Aliases    []string           `json:"aliases,omitempty"`
	SysUser    string             `json:"sys_user"`
	PHPVersion string             `json:"php_version,omitempty"`
	App        string             `json:"app,omitempty"`
	Settings   *PanelSiteSettings `json:"settings,omitempty"`
	Cert       *PanelCert         `json:"certificate,omitempty"`
	SFTP       *PanelSFTP         `json:"sftp,omitempty"`
	Git        *PanelGit          `json:"git,omitempty"`
	Monitor    *PanelMonitor      `json:"monitor,omitempty"`
	Redis      *PanelRedis        `json:"redis,omitempty"`
}

// PanelSiteSettings are a website's settings beyond what creates it.
type PanelSiteSettings struct {
	PHPMemory      int        `json:"php_memory,omitempty"`
	PHPUpload      int        `json:"php_upload,omitempty"`
	PHPTime        int        `json:"php_time,omitempty"`
	PHPWorkers     int        `json:"php_workers,omitempty"`
	PHPPM          string     `json:"php_pm,omitempty"`
	PHPAllow       []string   `json:"php_allow,omitempty"`
	Disabled       bool       `json:"disabled,omitempty"`
	RedirectURL    string     `json:"redirect_url,omitempty"`
	AuthUser       string     `json:"auth_user,omitempty"` // backups before 0.28: the folder "/"
	AuthHash       string     `json:"auth_hash,omitempty"` // bcrypt
	ForceHTTPS     bool       `json:"force_https,omitempty"`
	HSTS           bool       `json:"hsts,omitempty"`
	HSTSSubdomains bool       `json:"hsts_subdomains,omitempty"`
	PageCache      bool       `json:"page_cache,omitempty"`
	Custom404      bool       `json:"custom_404,omitempty"`
	Hotlink        bool       `json:"hotlink,omitempty"`
	HotlinkAllow   []string   `json:"hotlink_allow,omitempty"`
	ExpiresAt      *time.Time `json:"expires_at,omitempty"`
	Note           string     `json:"note,omitempty"`
	WAF            string     `json:"waf,omitempty"`
	RateLimit      int        `json:"rate_limit,omitempty"`
	BlockedIPs     []string   `json:"blocked_ips,omitempty"`
	GeoMode        string     `json:"geo_mode,omitempty"`
	GeoCountries   []string   `json:"geo_countries,omitempty"`
	CFRealIP       bool       `json:"cf_real_ip,omitempty"`
	// Password-protected folders, with their users' bcrypt hashes, and
	// redirect rules (0.28). The whole-site password of older backups
	// (AuthUser, AuthHash) is the folder "/".
	Protect   []store.ProtectedPath `json:"protect,omitempty"`
	Redirects []store.RedirectRule  `json:"redirects,omitempty"`
	// PHP-FPM's slow log threshold and hard time limit in seconds (0 for
	// off; see hosting/phpslow.go).
	PHPSlowLog   int `json:"php_slowlog,omitempty"`
	PHPTerminate int `json:"php_terminate,omitempty"`
	// DomainCheckOff: the domain expiry check leaves the website out.
	DomainCheckOff bool `json:"domain_check_off,omitempty"`
}

// PanelCert is a website's certificate with its key. Source is
// "letsencrypt" (renewed by the panel) or "custom".
type PanelCert struct {
	Source   string    `json:"source"`
	CertPEM  string    `json:"cert_pem"`
	KeyPEM   string    `json:"key_pem"`
	NotAfter time.Time `json:"not_after"`
}

// PanelSFTP is a website's SFTP account: its keys. A password is not
// moved (HadPassword says there was one): set a new one.
type PanelSFTP struct {
	Keys        string `json:"keys,omitempty"` // authorized_keys
	HadPassword bool   `json:"had_password,omitempty"`
}

// PanelGit is a website's Git deploy, with its webhook secret (the
// deploy key is not moved: the new server makes one to add to the repository).
type PanelGit struct {
	Repo       string `json:"repo"`
	Branch     string `json:"branch"`
	Target     string `json:"target"`
	Script     string `json:"script,omitempty"`
	HookSecret string `json:"hook_secret,omitempty"`
}

// PanelMonitor is a website's uptime monitoring.
type PanelMonitor struct {
	Enabled   bool   `json:"enabled"`
	Interval  int    `json:"interval"`
	Path      string `json:"path"`
	Keyword   string `json:"keyword,omitempty"`
	Strict4xx bool   `json:"strict_4xx,omitempty"`
}

// PanelRedis is a website's own Redis account.
type PanelRedis struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Prefix   string `json:"prefix"`
	DB       int    `json:"db"`
}

// PanelDatabase and PanelApp are listed for the preview.
type PanelDatabase struct {
	Name   string `json:"name"`
	Engine string `json:"engine"`
	Site   string `json:"site,omitempty"`
}

type PanelApp struct {
	Name  string `json:"name"`
	AppID string `json:"app_id"`
	Site  string `json:"site,omitempty"`
}

// PanelCron is a cron job. Site names the website whose Linux user runs
// it ("" for root or another account).
type PanelCron struct {
	Name     string `json:"name"`
	Schedule string `json:"schedule"`
	Command  string `json:"command"`
	RunAs    string `json:"run_as"`
	Site     string `json:"site,omitempty"`
	Enabled  bool   `json:"enabled"`
}

// PanelDaemon is a background program: its website and every field the
// panel stores for it (Fields, store.Daemon as JSON), so that fields added
// later come along without a change here.
type PanelDaemon struct {
	Site   string          `json:"site"`
	Fields json.RawMessage `json:"fields"`
}

// DaemonView is what a daemon's fields say, for the preview.
type DaemonView struct {
	Name    string   `json:"name"`
	Command string   `json:"command"`
	Dir     string   `json:"dir"`
	Env     []string `json:"env"`
	Enabled bool     `json:"enabled"`
}

// View decodes a daemon's fields (store.Daemon has no JSON names; the
// decoder matches them without case).
func (d PanelDaemon) View() DaemonView {
	var v DaemonView
	json.Unmarshal(d.Fields, &v)
	return v
}

// PanelFirewall is ufw's state: whether it was on, and its rules in the
// form the panel adds them (Rules) or as ufw printed them when they have
// no such form (Other: application profiles, LIMIT, REJECT, outgoing…).
type PanelFirewall struct {
	Active bool        `json:"active"`
	Rules  []PanelRule `json:"rules"`
	Other  []string    `json:"other,omitempty"`
}

// PanelRule is a ufw rule as the panel adds one.
type PanelRule struct {
	Action  string `json:"action"` // allow or deny
	Port    string `json:"port"`   // 80, 8000:8100
	Proto   string `json:"proto,omitempty"`
	From    string `json:"from,omitempty"` // "" for anywhere
	Comment string `json:"comment,omitempty"`
}

// String writes a rule as ufw would take it.
func (r PanelRule) String() string {
	s := r.Action + " " + r.Port
	if r.Proto != "" {
		s += "/" + r.Proto
	}
	if r.From != "" {
		s += " from " + r.From
	}
	if r.Comment != "" {
		s += " comment '" + r.Comment + "'"
	}
	return s
}

// PanelSchedule is a backup schedule.
type PanelSchedule struct {
	Kind       string   `json:"kind"`
	Target     string   `json:"target"`
	Frequency  string   `json:"frequency"`
	Hour       int      `json:"hour"`
	Weekday    int      `json:"weekday"`
	EveryHours int      `json:"every_hours,omitempty"`
	Keep       int      `json:"keep"`
	Remote     bool     `json:"remote"`
	Exclude    []string `json:"exclude,omitempty"`
	Skip       []string `json:"skip,omitempty"`
}

// ---- making and reading ----

// BackupPanel makes a backup of the panel's state, which the caller
// gathered (see api/panelbackup.go).
func (m *Manager) BackupPanel(ctx context.Context, st *PanelState, scheduleID int64, remote bool, lg Logger) (*store.Backup, error) {
	st.Format = panelFormat
	if checkServerName(st.Server) != nil {
		st.Server = ServerName()
	}
	b, err := json.MarshalIndent(st, "", " ")
	if err != nil {
		return nil, err
	}
	if len(b) > maxPanelJSON {
		return nil, errors.New("the panel's settings are too large for a panel backup")
	}
	man := manifest{Format: 1, Kind: KindPanel, Server: st.Server}
	lg.Logf("Saving the panel's settings: %d websites, %d cron jobs, %d background programs", len(st.Sites), len(st.Cron), len(st.Daemons))
	return m.make(ctx, KindPanel, st.Server, man, scheduleID, remote, lg, func(tw *tar.Writer) error {
		return addBytes(tw, "panel.json", b, m.now())
	})
}

// ReadPanel reads a panel backup of the list: its file here, or a copy
// downloaded (and decrypted) from a storage. The panel's own backups must
// match their recorded checksum; one found on a storage (found) is read
// through and checked for damage. Errors of decryption are usererr codes.
func (m *Manager) ReadPanel(ctx context.Context, id int64, passphrase string, lg Logger) (st *PanelState, b *store.Backup, found bool, err error) {
	if b, err = m.store.BackupByID(ctx, id); err != nil {
		return nil, nil, false, err
	}
	if b.Kind != KindPanel || checkServerName(b.Target) != nil {
		return nil, nil, false, usererr.New("backup_not_panel")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	f, cleanup, err := m.openArchive(ctx, b, passphrase, lg)
	if err != nil {
		switch {
		case errors.Is(err, ErrNeedPassphrase):
			return nil, nil, false, usererr.New("backup_need_passphrase")
		case errors.Is(err, ErrWrongPassphrase):
			return nil, nil, false, usererr.New("backup_wrong_passphrase")
		}
		return nil, nil, false, err
	}
	defer cleanup()
	found = b.SHA256 == ""
	if found {
		if _, err := checkArchive(f); err != nil {
			return nil, nil, false, fmt.Errorf("the backup file is damaged: %w", err)
		}
	} else {
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return nil, nil, false, err
		}
		if hex.EncodeToString(h.Sum(nil)) != b.SHA256 {
			return nil, nil, false, errors.New("the backup file is damaged: its checksum does not match")
		}
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, nil, false, err
	}
	st, err = readPanelArchive(f, b.Target)
	return st, b, found, err
}

// readPanelArchive reads manifest.json and panel.json of a panel backup
// of the server target.
func readPanelArchive(r io.Reader, target string) (*PanelState, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, errNotBackup
	}
	tr := tar.NewReader(gz)
	hdr, err := tr.Next()
	if err != nil || hdr.Name != "manifest.json" {
		return nil, errNotBackup
	}
	var man manifest
	if err := json.NewDecoder(io.LimitReader(tr, 1<<20)).Decode(&man); err != nil {
		return nil, fmt.Errorf("read manifest.json: %w", err)
	}
	if man.Kind != KindPanel || man.Server != target {
		return nil, errors.New("the backup's manifest names another backup than this one")
	}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the panel backup has no panel.json")
		}
		if err != nil {
			return nil, fmt.Errorf("read backup: %w", err)
		}
		if hdr.Name != "panel.json" {
			continue
		}
		if hdr.Size > maxPanelJSON {
			return nil, errors.New("the panel backup's panel.json is too large")
		}
		var st PanelState
		if err := json.NewDecoder(io.LimitReader(tr, maxPanelJSON)).Decode(&st); err != nil {
			return nil, fmt.Errorf("read panel.json: %w", err)
		}
		if st.Format != panelFormat {
			return nil, fmt.Errorf("the panel backup has format %d, which this panel does not read: update the panel", st.Format)
		}
		if st.Server != target {
			return nil, errors.New("the backup's panel.json names another server than its manifest")
		}
		st.upgrade()
		return &st, nil
	}
}

// RestoreStorage sets up a remote storage from a panel backup's settings,
// tested like "Test and save". An SFTP server must present the host key
// the old server trusted, or nothing is saved.
func (m *Manager) RestoreStorage(ctx context.Context, name string, raw json.RawMessage) error {
	switch name {
	case RemoteS3:
		var c S3Config
		if err := json.Unmarshal(raw, &c); err != nil {
			return err
		}
		return m.SaveStorage(ctx, c)
	case RemoteSFTP:
		var c SFTPConfig
		if err := json.Unmarshal(raw, &c); err != nil {
			return err
		}
		if k, err := parsePublicKey(c.HostKey); err == nil {
			c.AcceptHostKey = ssh.FingerprintSHA256(k)
		}
		_, err := m.SaveSFTP(ctx, c)
		return err
	case RemoteDrive:
		var c DriveConfig
		if err := json.Unmarshal(raw, &c); err != nil {
			return err
		}
		if c.ClientID == "" || c.RefreshToken == "" || c.FolderID == "" {
			return errors.New("the Google Drive settings are incomplete")
		}
		if err := testStorage(ctx, newDriveClient(c), c.Encryption); err != nil {
			return usererr.New("storage_test_failed", err.Error())
		}
		b, err := json.Marshal(c)
		if err != nil {
			return err
		}
		return m.store.SetSetting(ctx, driveSettingKey, string(b))
	}
	return fmt.Errorf("unknown remote storage %q", name)
}

// ProxyTarget sorts a reverse proxy address of a backup found on a
// storage (see proxyTarget in recreate.go).
func ProxyTarget(ctx context.Context, raw string) (local bool, why string) {
	return proxyTarget(ctx, raw)
}

// TextSHA256 is the hex SHA-256 of a text, as restore approvals name it.
func TextSHA256(s string) string { return textSHA256(s) }

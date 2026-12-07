// Package api serves the panel's HTTP API and the embedded user interface.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/nefocp/nefo/internal/auth"
	"github.com/nefocp/nefo/internal/backup"
	"github.com/nefocp/nefo/internal/config"
	"github.com/nefocp/nefo/internal/cron"
	"github.com/nefocp/nefo/internal/database"
	"github.com/nefocp/nefo/internal/dbtrash"
	"github.com/nefocp/nefo/internal/docker"
	"github.com/nefocp/nefo/internal/files"
	"github.com/nefocp/nefo/internal/gitdeploy"
	"github.com/nefocp/nefo/internal/hosting"
	"github.com/nefocp/nefo/internal/jobs"
	"github.com/nefocp/nefo/internal/mailrelay"
	"github.com/nefocp/nefo/internal/monitor"
	"github.com/nefocp/nefo/internal/postgres"
	"github.com/nefocp/nefo/internal/run"
	"github.com/nefocp/nefo/internal/security"
	"github.com/nefocp/nefo/internal/services"
	"github.com/nefocp/nefo/internal/software"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/system"
	"github.com/nefocp/nefo/internal/systools"
	"github.com/nefocp/nefo/internal/uptime"
	"github.com/nefocp/nefo/internal/web"
)

// Server holds the dependencies of the HTTP handlers.
type Server struct {
	cfg      *config.Config
	store    *store.Store
	sys      *system.Collector
	limiter  *auth.Limiter
	hosting  *hosting.Manager
	db       *database.Manager
	pg       *postgres.Manager
	dbTrash  *dbtrash.Trash // deleted databases of both engines (dbtrash.go)
	files    *files.Manager
	backup   *backup.Manager
	cron     *cron.Manager
	services *services.Manager
	security *security.Manager
	software *software.Manager
	monitor  *monitor.Monitor
	uptime   *uptime.Service
	docker   *docker.Manager
	mail     *mailrelay.Manager
	systools *systools.Manager
	jobs     *jobs.Manager
	log      *slog.Logger
	now      func() time.Time // replaceable in tests
	started  time.Time        // when the panel started

	setupTest *setupHooks // replaces the setup's facts and installs in tests (setup.go)

	totpMu   sync.Mutex
	totpUsed map[int64]uint64 // last accepted TOTP time step per user, to stop replays

	sessionsEnded sessionSignal // wakes the open terminals when sessions end (terminal.go)

	imports importState // websites being imported from other panels (siteimport.go)

	ports portsState // the database tools' port and the panel's restart (dbtools.go)
}

// New returns a Server.
func New(cfg *config.Config, st *store.Store, log *slog.Logger) *Server {
	s := &Server{
		cfg:   cfg,
		store: st,
		sys:   system.NewCollector(),
		// 5 failures in 15 minutes locks the IP (or IPv6 /64) out for 15 minutes.
		limiter: auth.NewLimiter(5, 15*time.Minute, 15*time.Minute),
		hosting: hosting.New(hosting.DefaultPaths(cfg.DataDir), run.System{}, st, log,
			cfg.ACMEDirectoryURL()),
		db:       database.New(run.System{}, st, log),
		pg:       postgres.New(run.System{}, st, log),
		jobs:     jobs.NewManager(log),
		log:      log,
		now:      time.Now,
		started:  time.Now(),
		totpUsed: map[int64]uint64{},
	}
	s.files = files.New(s.fileScope)
	s.backup = backup.New(st, s.db, s.hosting, backup.DefaultDir, log)
	s.backup.SetPostgres(s.pg)
	s.backup.ProtectFolders(cfg.DataDir) // folder backups never touch the panel's own data
	s.cron = cron.New(st, run.System{}, log, s.cronUsers)
	s.services = services.New(run.System{})
	s.security = security.New(run.System{}, cfg.Port())
	s.db.SetFirewall(s.security)    // remote database access opens and closes port 3306
	s.db.SetDumpFixer(dbNamesFixer) // backups from before a switch restore (dbserver.go)
	s.pg.SetFirewall(s.security)    // and PostgreSQL's port, see postgres.go
	s.dbTrash = dbtrash.New()       // both keep the databases they delete there (dbtrash.go)
	s.db.SetTrash(s.dbTrash)
	s.pg.SetTrash(s.dbTrash)
	s.security.SetWebPorts(s.hosting.FirewallPorts)
	s.docker = docker.New(run.System{})
	s.docker.SetRegistries(s.dockerRegistries)           // private registries' credentials (docker_registry.go)
	s.hosting.SetRegistryAuth(s.docker.WithRegistryAuth) // and the App store's pulls use them too
	s.mail = mailrelay.New(run.System{}, st)
	s.hosting.SetReservedPorts(cfg.Port(), gitdeploy.LegacyHookPort)
	s.monitor = monitor.New(st, s.sys, log, s.watchedServices)
	// SSH sign-in alerts read the journal once a minute (monitor/logins.go).
	s.monitor.SetSSHSource(s.procsManager().SSHJournal, s.procsManager().SSHSignIns)
	// CPU and memory alerts name the busiest processes; the daily report
	// gets its facts from the panel (dailyreport.go).
	s.monitor.SetTopSource(s.procsManager().List)
	s.monitor.SetReportSource(s.reportFacts)
	s.uptime = uptime.New(st, s.monitor.Notify, log)
	s.software = software.New(run.System{}, st, func(ctx context.Context) string { return s.hosting.Status(ctx).DefaultPHP })
	s.systools = systools.New(run.System{}, st)
	if cfg.DataDir != "" {
		s.systools.SetDiskUsageFile(cfg.DataDir + "/diskusage.json")
	}
	s.guardStartup() // website jails, country blocking, port forwarding (guard.go)
	return s
}

// Handler returns the complete HTTP handler.
func (s *Server) Handler() http.Handler {
	var h http.Handler = s.routes()
	h = requireCustomHeader(h)
	h = http.NewCrossOriginProtection().Handler(h)
	h = securityHeaders(h, s.toolsConnectSrc)
	return s.entrance(h)
}

// routes registers every route of the panel on a new mux (the tests walk
// them: apikeys_test.go, apikeys_scope_test.go).
func (s *Server) routes() *http.ServeMux {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	// sessionOnly: routes an API key must never reach, even a full one
	// (apikeys_test.go walks the routes to keep it so).
	mux.Handle("POST /api/auth/logout", s.sessionOnly(s.handleLogout))
	mux.Handle("GET /api/auth/me", s.sessionOnly(s.handleMe))
	mux.Handle("POST /api/auth/password", s.sessionOnly(s.handleChangePassword))
	mux.Handle("POST /api/auth/2fa/setup", s.sessionOnly(s.handleTOTPSetup))
	mux.Handle("POST /api/auth/2fa/enable", s.sessionOnly(s.handleTOTPEnable))
	mux.Handle("POST /api/auth/2fa/disable", s.sessionOnly(s.handleTOTPDisable))
	// API keys for scripts (apikeys.go).
	mux.Handle("GET /api/settings/api-keys", s.sessionOnly(s.handleListAPIKeys))
	mux.Handle("POST /api/settings/api-keys", s.sessionOnly(s.handleCreateAPIKey))
	mux.Handle("DELETE /api/settings/api-keys/{id}", s.sessionOnly(s.handleDeleteAPIKey))

	mux.Handle("GET /api/system/info", s.requireAuth(s.handleSystemInfo))
	mux.Handle("GET /api/system/stats", s.requireAuth(s.handleSystemStats))
	mux.Handle("GET /api/audit", s.requireAuth(s.handleAudit))

	mux.Handle("GET /api/web/status", s.requireAuth(s.handleWebStatus))
	mux.Handle("POST /api/web/install", s.requireAuth(s.handleWebInstall))
	mux.Handle("POST /api/web/remove", s.requireAuth(s.handleWebRemove))
	mux.Handle("GET /api/sites", s.requireAuth(s.handleListSites))
	mux.Handle("POST /api/sites", s.requireAuth(s.handleCreateSite))
	mux.Handle("DELETE /api/sites/{id}", s.requireAuth(s.handleDeleteSite))
	mux.Handle("GET /api/sites/{id}/delete-info", s.requireAuth(s.handleSiteDeleteInfo))
	mux.Handle("PUT /api/sites/{id}/proxy", s.requireAuth(s.handleSiteProxy))
	mux.Handle("POST /api/sites/{id}/ssl", s.requireAuth(s.handleIssueSSL))
	mux.Handle("POST /api/sites/{id}/force-https", s.requireAuth(s.handleForceHTTPS))
	mux.Handle("DELETE /api/sites/{id}/ssl", s.requireAuth(s.handleRemoveSSL))
	mux.Handle("PUT /api/sites/{id}/hsts", s.requireAuth(s.handleSetHSTS))
	mux.Handle("PUT /api/sites/{id}/page-cache", s.requireAuth(s.handleSetPageCache))
	mux.Handle("POST /api/sites/{id}/page-cache/purge", s.requireAuth(s.handlePurgePageCache))
	mux.Handle("POST /api/sites/{id}/wordpress", s.requireAuth(s.handleInstallApp))
	mux.Handle("POST /api/sites/{id}/apps/{app}", s.requireAuth(s.handleInstallApp))
	mux.Handle("GET /api/apps", s.requireAuth(s.handleAppCatalog))
	mux.Handle("POST /api/apps/docker", s.requireAuth(s.handleInstallDockerApp))
	mux.Handle("GET /api/apps/logos/{key}", s.requireAuth(s.handleAppLogo))
	mux.Handle("POST /api/apps/catalog/refresh", s.requireAuth(s.handleRefreshCatalog))
	mux.Handle("POST /api/apps/{id}/check", s.requireAuth(s.handleCheckApp))
	mux.Handle("POST /api/apps/{id}/install", s.requireAuth(s.handleInstallCatalogApp))
	mux.Handle("GET /api/apps/installed", s.requireAuth(s.handleInstalledApps))
	mux.Handle("GET /api/apps/installed/{name}/credentials", s.requireAuth(s.handleAppCredentials))
	mux.Handle("GET /api/apps/installed/{name}/logs", s.requireAuth(s.handleInstanceLogs))
	mux.Handle("POST /api/apps/installed/{name}/{action}", s.requireAuth(s.handleInstanceAction))
	mux.Handle("DELETE /api/apps/installed/{name}", s.requireAuth(s.handleUninstallApp))
	mux.Handle("PUT /api/sites/{id}/settings", s.requireAuth(s.handleSiteSettings))
	mux.Handle("PUT /api/sites/{id}/access", s.requireAuth(s.handleSiteAccess))
	// Password-protected folders and redirect rules (webrules.go).
	mux.Handle("GET /api/sites/{id}/protect", s.requireAuth(s.handleGetProtect))
	mux.Handle("PUT /api/sites/{id}/protect", s.requireAuth(s.handleSetProtect))
	mux.Handle("GET /api/sites/{id}/redirects", s.requireAuth(s.handleGetRedirects))
	mux.Handle("PUT /api/sites/{id}/redirects", s.requireAuth(s.handleSetRedirects))
	mux.Handle("PUT /api/sites/{id}/options", s.requireAuth(s.handleSiteOptions))
	mux.Handle("PUT /api/sites/{id}/note", s.requireAuth(s.handleSiteNote))
	mux.Handle("POST /api/sites/{id}/clone", s.requireAuth(s.handleSiteClone))
	mux.Handle("GET /api/sites/{id}/sftp", s.requireAuth(s.handleGetSFTP))
	mux.Handle("GET /api/sites/{id}/nginx", s.requireAuth(s.handleGetNginx))
	mux.Handle("GET /api/sites/{id}/firewall", s.requireAuth(s.handleGetFirewall))
	mux.Handle("GET /api/sites/{id}/scan", s.requireAuth(s.handleScanReport))
	mux.Handle("POST /api/sites/{id}/scan", s.requireAuth(s.handleScan))
	mux.Handle("POST /api/sites/{id}/quarantine", s.requireAuth(s.handleQuarantine))
	mux.Handle("POST /api/sites/{id}/quarantine/{qid}/restore", s.requireAuth(s.handleQuarantineAction))
	mux.Handle("DELETE /api/sites/{id}/quarantine/{qid}", s.requireAuth(s.handleQuarantineAction))
	mux.Handle("PUT /api/sites/{id}/firewall", s.requireAuth(s.handleSetFirewall))
	// Country blocking and the file lock (protect.go).
	mux.Handle("GET /api/sites/{id}/country", s.requireAuth(s.handleGetCountry))
	mux.Handle("PUT /api/sites/{id}/country", s.requireAuth(s.handleSetCountry))
	mux.Handle("GET /api/sites/{id}/filelock", s.requireAuth(s.handleGetFileLock))
	mux.Handle("PUT /api/sites/{id}/filelock", s.requireAuth(s.handleSetFileLock))
	mux.Handle("POST /api/sites/{id}/filelock/snapshot", s.requireAuth(s.handleFileLockSnapshot))
	mux.Handle("PUT /api/sites/{id}/cloudflare-ip", s.requireAuth(s.handleSetCloudflareIP))
	mux.Handle("POST /api/sites/{id}/certificate", s.requireAuth(s.handleInstallCertificate))
	mux.Handle("GET /api/settings/cloudflare", s.requireAuth(s.handleGetCloudflare))
	mux.Handle("GET /api/mail-relay", s.requireAuth(s.handleMailRelayStatus))
	mux.Handle("GET /api/php/{version}", s.requireAuth(s.handlePHPConfig))
	mux.Handle("GET /api/node-versions", s.requireAuth(s.handleNodeVersions))
	mux.Handle("POST /api/node-versions/{major}", s.requireAuth(s.handleNodeVersion))
	mux.Handle("DELETE /api/node-versions/{major}", s.requireAuth(s.handleNodeVersion))
	mux.Handle("GET /api/java-versions", s.requireAuth(s.handleJavaVersions))
	mux.Handle("POST /api/java-versions/{major}", s.requireAuth(s.handleJavaVersion))
	mux.Handle("DELETE /api/java-versions/{major}", s.requireAuth(s.handleJavaVersion))
	mux.Handle("POST /api/sites/{id}/app/deps", s.requireAuth(s.handleAppDeps))
	mux.Handle("POST /api/php/{version}/extensions/{ext}", s.requireAuth(s.handlePHPExtension))
	mux.Handle("DELETE /api/php/{version}/extensions/{ext}", s.requireAuth(s.handlePHPExtension))
	mux.Handle("PUT /api/php/{version}/ini", s.requireAuth(s.handlePHPIni))
	mux.Handle("PUT /api/mail-relay", s.requireAuth(s.handleMailRelaySave))
	mux.Handle("POST /api/mail-relay/test", s.requireAuth(s.handleMailRelayTest))
	mux.Handle("DELETE /api/mail-relay", s.requireAuth(s.handleMailRelayRemove))
	mux.Handle("PUT /api/settings/cloudflare", s.requireAuth(s.handleSetCloudflare))
	// DNS provider accounts (agent dns2: dns_providers.go).
	mux.Handle("GET /api/settings/dns-providers", s.requireAuth(s.handleDNSProviders))
	mux.Handle("POST /api/settings/dns-providers", s.requireAuth(s.handleAddDNSProvider))
	mux.Handle("PUT /api/settings/dns-providers/{id}", s.requireAuth(s.handleUpdateDNSProvider))
	mux.Handle("DELETE /api/settings/dns-providers/{id}", s.requireAuth(s.handleDeleteDNSProvider))
	mux.Handle("POST /api/settings/dns-providers/{id}/test", s.requireAuth(s.handleTestDNSProvider))
	mux.Handle("GET /api/sites/{id}/dns-provider", s.requireAuth(s.handleSiteDNSProvider))
	// The DNS page and "point DNS here" through the DNS provider accounts (dns.go).
	mux.Handle("GET /api/dns/zones", s.requireAuth(s.handleDNSZones))
	mux.Handle("GET /api/dns/zones/{zone}/records", s.requireAuth(s.handleDNSRecords))
	mux.Handle("POST /api/dns/zones/{zone}/records", s.requireAuth(s.handleCreateDNSRecord))
	mux.Handle("PUT /api/dns/zones/{zone}/records/{id}", s.requireAuth(s.handleUpdateDNSRecord))
	mux.Handle("DELETE /api/dns/zones/{zone}/records/{id}", s.requireAuth(s.handleDeleteDNSRecord))
	mux.Handle("POST /api/dns/zones/{zone}/purge", s.requireAuth(s.handlePurgeDNSCache))
	// The e-mail helper: MX, SPF, DMARC and DKIM of a mail provider (dns_mail.go).
	mux.Handle("POST /api/dns/zones/{zone}/mail/plan", s.requireAuth(s.handleMailDNSPlan))
	mux.Handle("POST /api/dns/zones/{zone}/mail/apply", s.requireAuth(s.handleMailDNSApply))
	mux.Handle("POST /api/sites/{id}/dns/plan", s.requireAuth(s.handlePointDNSPlan))
	mux.Handle("POST /api/sites/{id}/dns/apply", s.requireAuth(s.handlePointDNSApply))
	mux.Handle("PUT /api/sites/{id}/nginx", s.requireAuth(s.handleSetNginx))
	mux.Handle("PUT /api/sites/{id}/sftp", s.requireAuth(s.handleSetSFTP))
	mux.Handle("GET /api/databases/{id}/export", s.requireAuth(s.handleExportDatabase))
	mux.Handle("POST /api/databases/{id}/import", s.requireAuth(s.handleImportDatabase))
	mux.Handle("GET /api/sites/{id}/logs", s.requireAuth(s.handleSiteLog))
	mux.Handle("GET /api/sites/{id}/stats", s.requireAuth(s.handleSiteStats))
	mux.Handle("GET /api/sites/{id}/git", s.requireAuth(s.handleGetGit))
	mux.Handle("PUT /api/sites/{id}/git", s.requireAuth(s.handleSaveGit))
	mux.Handle("DELETE /api/sites/{id}/git", s.requireAuth(s.handleDeleteGit))
	mux.Handle("POST /api/sites/{id}/git/deploy", s.requireAuth(s.handleGitDeploy))
	mux.Handle("POST /api/sites/{id}/git/key", s.requireAuth(s.handleGitKey))
	mux.Handle("POST /api/sites/{id}/git/secret", s.requireAuth(s.handleGitSecret))
	// Website monitoring (uptime.go).
	mux.Handle("GET /api/sites/{id}/monitor", s.requireAuth(s.handleGetSiteMonitor))
	mux.Handle("PUT /api/sites/{id}/monitor", s.requireAuth(s.handleSaveSiteMonitor))
	mux.Handle("GET /api/uptime", s.requireAuth(s.handleUptimeSummary))
	// Importing websites from cPanel and other panels (siteimport.go).
	mux.Handle("POST /api/import", s.requireAuth(s.handleImportStart))
	mux.Handle("GET /api/import", s.requireAuth(s.handleImportList))
	mux.Handle("GET /api/import/{id}", s.requireAuth(s.handleImportGet))
	mux.Handle("POST /api/import/{id}/run", s.requireAuth(s.handleImportRun))
	mux.Handle("POST /api/import/{id}/stop", s.requireAuth(s.handleImportStop))
	mux.Handle("DELETE /api/import/{id}", s.requireAuth(s.handleImportDelete))

	mux.Handle("GET /api/wordpress", s.requireAuth(s.handleWPList))
	mux.Handle("GET /api/wordpress/{id}", s.requireAuth(s.handleWPStatus))
	mux.Handle("POST /api/wordpress/{id}/update", s.requireAuth(s.handleWPUpdate))
	mux.Handle("PUT /api/wordpress/{id}/maintenance", s.requireAuth(s.handleWPMaintenance))
	mux.Handle("PUT /api/wordpress/{id}/debug", s.requireAuth(s.handleWPDebug))
	mux.Handle("PUT /api/wordpress/{id}/auto-updates", s.requireAuth(s.handleWPAutoUpdates))
	mux.Handle("GET /api/wordpress/{id}/admins", s.requireAuth(s.handleWPAdmins))
	mux.Handle("POST /api/wordpress/{id}/password", s.requireAuth(s.handleWPPassword))
	mux.Handle("POST /api/wordpress/{id}/staging", s.requireAuth(s.handleWPStaging))
	mux.Handle("GET /api/wordpress/{id}/push", s.requireAuth(s.handleWPPushInfo))
	mux.Handle("POST /api/wordpress/{id}/push", s.requireAuth(s.handleWPPush))
	// One-time sign-in, file checks, plugins and themes, search engines
	// (wordpress_tools.go).
	mux.Handle("GET /api/wordpress/signin", s.sessionOnly(s.handleWPSigninPage))
	mux.Handle("POST /api/wordpress/{id}/login", s.sessionOnly(s.handleWPLogin))
	mux.Handle("PUT /api/wordpress/{id}/login-plugin", s.requireAuth(s.handleWPLoginPlugin))
	mux.Handle("PUT /api/wordpress/{id}/search-engines", s.requireAuth(s.handleWPSearchEngines))
	mux.Handle("GET /api/wordpress/{id}/integrity", s.requireAuth(s.handleWPIntegrityGet))
	mux.Handle("POST /api/wordpress/{id}/integrity", s.requireAuth(s.handleWPIntegrity))
	mux.Handle("POST /api/wordpress/{id}/reinstall-core", s.requireAuth(s.handleWPReinstallCore))
	mux.Handle("GET /api/wordpress/{id}/extensions", s.requireAuth(s.handleWPExtensions))
	mux.Handle("POST /api/wordpress/{id}/extensions", s.requireAuth(s.handleWPExtensionInstall))
	mux.Handle("POST /api/wordpress/{id}/extensions/upload", s.requireAuth(s.handleWPExtensionUpload))
	mux.Handle("PUT /api/wordpress/{id}/extensions/{kind}/{name}", s.requireAuth(s.handleWPExtensionSet))
	mux.Handle("DELETE /api/wordpress/{id}/extensions/{kind}/{name}", s.requireAuth(s.handleWPExtensionDelete))

	mux.Handle("GET /api/db/status", s.requireAuth(s.handleDBStatus))
	mux.Handle("POST /api/db/install", s.requireAuth(s.handleDBInstall))
	mux.Handle("GET /api/databases", s.requireAuth(s.handleListDatabases))
	mux.Handle("POST /api/databases", s.requireAuth(s.handleCreateDatabase))
	mux.Handle("GET /api/databases/{id}/credentials", s.requireAuth(s.handleDBCredentials))
	mux.Handle("POST /api/databases/{id}/password", s.requireAuth(s.handleDBPassword))
	mux.Handle("DELETE /api/databases/{id}", s.requireAuth(s.handleDeleteDatabase))
	mux.Handle("GET /api/databases/{id}/remote", s.requireAuth(s.handleDBRemote))
	mux.Handle("PUT /api/databases/{id}/remote", s.requireAuth(s.handleSetDBRemote))
	mux.Handle("POST /api/db/restart", s.requireAuth(s.handleDBRestart))
	// Upgrading MariaDB, switching to MySQL or back, and their dumps (dbserver.go).
	mux.Handle("GET /api/db/engine", s.requireAuth(s.handleDBEngine))
	mux.Handle("GET /api/db/upgrade", s.requireAuth(s.handleDBUpgradePlan))
	mux.Handle("POST /api/db/upgrade", s.requireAuth(s.handleDBUpgrade))
	mux.Handle("GET /api/db/switch", s.requireAuth(s.handleDBSwitchPlan))
	mux.Handle("POST /api/db/switch", s.requireAuth(s.handleDBSwitch))
	mux.Handle("DELETE /api/db/dumps/{name}", s.requireAuth(s.handleDeleteDBDump))
	mux.Handle("GET /api/db/definers", s.requireAuth(s.handleDBDefiners))
	mux.Handle("POST /api/db/definers/fix", s.requireAuth(s.handleFixDBDefiners))
	mux.Handle("GET /api/db/slowlog", s.requireAuth(s.handleDBSlowLog))
	mux.Handle("PUT /api/db/slowlog", s.requireAuth(s.handleSetDBSlowLog))
	mux.Handle("DELETE /api/db/slowlog", s.requireAuth(s.handleClearDBSlowLog))

	s.postgresRoutes(mux) // PostgreSQL and Memcached (postgres.go)
	s.dbTrashRoutes(mux)  // deleted databases, table maintenance (dbtrash.go)
	s.phpSlowRoutes(mux)  // a website's PHP slow log and time limit (phpslow.go)

	mux.Handle("GET /api/redis", s.requireAuth(s.handleRedisInfo))
	mux.Handle("GET /api/redis/keys", s.requireAuth(s.handleRedisScan))
	mux.Handle("GET /api/redis/key", s.requireAuth(s.handleRedisKey))
	mux.Handle("DELETE /api/redis/key", s.requireAuth(s.handleRedisDeleteKey))
	mux.Handle("POST /api/redis/flush", s.requireAuth(s.handleRedisFlush))
	// Who may use Redis: the shared password and each website's own account (redis.go).
	mux.Handle("GET /api/redis/access", s.requireAuth(s.handleRedisAccess))
	mux.Handle("POST /api/redis/access", s.requireAuth(s.handleRedisAccessCreate))
	mux.Handle("GET /api/redis/access/{id}", s.requireAuth(s.handleRedisAccessGet))
	mux.Handle("DELETE /api/redis/access/{id}", s.requireAuth(s.handleRedisAccessDelete))
	mux.Handle("GET /api/redis/password", s.requireAuth(s.handleRedisPassword))
	mux.Handle("POST /api/redis/secure", s.requireAuth(s.handleRedisSecure))

	mux.Handle("GET /api/files", s.requireAuth(s.handleListFiles))
	mux.Handle("GET /api/files/content", s.requireAuth(s.handleReadFile))
	mux.Handle("PUT /api/files/content", s.requireAuth(s.handleWriteFile))
	mux.Handle("POST /api/files/mkdir", s.requireAuth(s.handleMkdir))
	mux.Handle("POST /api/files/rename", s.requireAuth(s.handleRenameFile))
	mux.Handle("POST /api/files/delete", s.requireAuth(s.handleDeleteFiles))
	mux.Handle("POST /api/files/chmod", s.requireAuth(s.handleChmod))
	mux.Handle("POST /api/files/upload", s.requireAuth(s.handleUpload))
	mux.Handle("GET /api/files/download", s.requireAuth(s.handleDownload))
	mux.Handle("POST /api/files/compress", s.requireAuth(s.handleCompress))
	mux.Handle("POST /api/files/extract", s.requireAuth(s.handleExtract))
	mux.Handle("POST /api/files/fetch", s.requireAuth(s.handleFetchURL))
	mux.Handle("GET /api/files/search", s.requireAuth(s.handleSearchFiles))
	mux.Handle("POST /api/files/delete-permanently", s.requireAuth(s.handleDeletePermanently))
	mux.Handle("GET /api/files/trash", s.requireAuth(s.handleListTrash))
	mux.Handle("POST /api/files/trash/restore", s.requireAuth(s.handleRestoreTrash))
	mux.Handle("POST /api/files/trash/delete", s.requireAuth(s.handleDeleteTrash))
	mux.Handle("POST /api/files/trash/empty", s.requireAuth(s.handleEmptyTrash))
	// Folder sizes, copy and move, owners, fixing a website's permissions, preview.
	mux.Handle("GET /api/files/size", s.requireAuth(s.handleFolderSize))
	mux.Handle("POST /api/files/paste", s.requireAuth(s.handlePaste))
	mux.Handle("POST /api/files/chown", s.requireAuth(s.handleChown))
	mux.Handle("POST /api/files/fix-permissions", s.requireAuth(s.handleFixPermissions))
	mux.Handle("GET /api/files/preview", s.requireAuth(s.handlePreview))

	mux.Handle("GET /api/backups", s.requireAuth(s.handleListBackups))
	mux.Handle("POST /api/backups", s.requireAuth(s.handleCreateBackup))
	mux.Handle("POST /api/backups/{id}/restore", s.requireAuth(s.handleRestoreBackup))
	mux.Handle("POST /api/backups/{id}/preview", s.requireAuth(s.handleBackupPreview))
	mux.Handle("POST /api/backups/{id}/upload", s.requireAuth(s.handleUploadBackup))
	mux.Handle("GET /api/backups/{id}/download", s.requireAuth(s.handleDownloadBackup))
	mux.Handle("DELETE /api/backups/{id}", s.requireAuth(s.handleDeleteBackup))
	mux.Handle("POST /api/backups/schedules", s.requireAuth(s.handleCreateSchedule))
	mux.Handle("DELETE /api/backups/schedules/{id}", s.requireAuth(s.handleDeleteSchedule))
	// The panel's own backup and moving a whole server (panelbackup.go).
	mux.Handle("POST /api/backups/{id}/panel-preview", s.requireAuth(s.handlePanelPreview))
	mux.Handle("POST /api/backups/{id}/panel-restore", s.requireAuth(s.handlePanelRestore))
	mux.Handle("PUT /api/backups/storage", s.requireAuth(s.handleSaveStorage))
	mux.Handle("DELETE /api/backups/storage", s.requireAuth(s.handleRemoveStorage))
	mux.Handle("PUT /api/backups/sftp", s.requireAuth(s.handleSaveSFTP))
	mux.Handle("DELETE /api/backups/sftp", s.requireAuth(s.handleRemoveSFTP))
	mux.Handle("POST /api/backups/remote-scan", s.requireAuth(s.handleRemoteScan))
	mux.Handle("GET /api/backups/remote-scan", s.requireAuth(s.handleRemoteFound))
	mux.Handle("POST /api/backups/remote-import", s.requireAuth(s.handleRemoteImport))
	mux.Handle("POST /api/backups/gdrive/connect", s.requireAuth(s.handleDriveConnect))
	mux.Handle("GET /api/backups/gdrive/connect", s.requireAuth(s.handleDriveConnectStatus))
	mux.Handle("DELETE /api/backups/gdrive/connect", s.requireAuth(s.handleDriveConnectCancel))
	mux.Handle("PUT /api/backups/gdrive", s.requireAuth(s.handleSaveDrive))
	mux.Handle("DELETE /api/backups/gdrive", s.requireAuth(s.handleRemoveDrive))

	mux.Handle("GET /api/cron", s.requireAuth(s.handleListCron))
	mux.Handle("POST /api/cron", s.requireAuth(s.handleSaveCron))
	mux.Handle("PUT /api/cron/{id}", s.requireAuth(s.handleSaveCron))
	mux.Handle("DELETE /api/cron/{id}", s.requireAuth(s.handleDeleteCron))
	mux.Handle("POST /api/cron/{id}/run", s.requireAuth(s.handleRunCron))
	mux.Handle("GET /api/cron/{id}/log", s.requireAuth(s.handleCronLog))

	mux.Handle("GET /api/services", s.requireAuth(s.handleListServices))
	mux.Handle("POST /api/services/{name}/{action}", s.requireAuth(s.handleServiceAction))
	mux.Handle("GET /api/services/{name}/logs", s.requireAuth(s.handleServiceLogs))

	mux.Handle("GET /api/system/processes", s.requireAuth(s.handleProcesses))
	mux.Handle("POST /api/system/processes/{pid}/kill", s.requireAuth(s.handleKillProcess))
	mux.Handle("GET /api/system/ports", s.requireAuth(s.handlePorts))
	mux.Handle("GET /api/system/ssh-logins", s.requireAuth(s.handleSSHLogins))

	mux.Handle("GET /api/daemons", s.requireAuth(s.handleListDaemons))
	mux.Handle("POST /api/daemons", s.requireAuth(s.handleSaveDaemon))
	mux.Handle("PUT /api/daemons/{id}", s.requireAuth(s.handleSaveDaemon))
	mux.Handle("DELETE /api/daemons/{id}", s.requireAuth(s.handleDeleteDaemon))
	mux.Handle("POST /api/daemons/{id}/{action}", s.requireAuth(s.handleDaemonAction))
	mux.Handle("GET /api/daemons/{id}/logs", s.requireAuth(s.handleDaemonLogs))

	mux.Handle("GET /api/security", s.requireAuth(s.handleSecurityStatus))
	mux.Handle("POST /api/security/firewall/rules", s.requireAuth(s.handleAddRule))
	mux.Handle("POST /api/security/firewall/rules/delete", s.requireAuth(s.handleDeleteRule))
	mux.Handle("POST /api/security/firewall/enable", s.requireAuth(s.handleEnableFirewall))
	mux.Handle("PUT /api/security/ssh", s.requireAuth(s.handleSetSSH))
	mux.Handle("GET /api/security/ssh/keys", s.requireAuth(s.handleSSHKeys))
	mux.Handle("POST /api/security/ssh/keys", s.requireAuth(s.handleAddSSHKey))
	mux.Handle("POST /api/security/ssh/keys/delete", s.requireAuth(s.handleRemoveSSHKey))
	mux.Handle("POST /api/security/fail2ban/install", s.requireAuth(s.handleInstallFail2ban))
	mux.Handle("POST /api/security/fail2ban/unban", s.requireAuth(s.handleUnban))
	// Website jails, server-wide country blocking, port forwarding and the
	// malware scan schedule (guard.go).
	s.guardRoutes(mux)
	// The security check (seccheck.go).
	mux.Handle("GET /api/security/check", s.requireAuth(s.handleSecurityCheck))
	mux.Handle("POST /api/security/check", s.requireAuth(s.handleRunSecurityCheck))
	mux.Handle("PUT /api/security/check/settings", s.requireAuth(s.handleSecurityCheckSettings))
	mux.Handle("POST /api/security/check/accept", s.requireAuth(s.handleAcceptFinding))

	mux.Handle("GET /api/panel", s.requireAuth(s.handlePanelSettings))
	mux.Handle("POST /api/panel/certificate", s.requireAuth(s.handlePanelCertificate))
	mux.Handle("DELETE /api/panel/certificate", s.requireAuth(s.handleRemovePanelCertificate))
	mux.Handle("GET /api/panel/update", s.requireAuth(s.handleCheckUpdate))
	mux.Handle("POST /api/panel/update", s.requireAuth(s.handleApplyUpdate))
	// phpMyAdmin and Adminer open on their own port, with a ticket (dbtools.go).
	mux.Handle("POST /api/dbtools/ticket", s.sessionOnly(s.handleDBToolTicket))

	mux.Handle("GET /api/features", s.requireAuth(s.handleFeatures))
	mux.Handle("GET /api/software", s.requireAuth(s.handleSoftware))
	mux.Handle("POST /api/software/{id}/install", s.requireAuth(s.handleSoftwareInstall))
	mux.Handle("POST /api/software/{id}/remove", s.requireAuth(s.handleSoftwareRemove))
	mux.Handle("POST /api/software/{id}/update", s.requireAuth(s.handleSoftwareUpdate))
	// The setup wizard (setup.go); "nefo setup" reaches it through ServeLocal (local.go).
	mux.Handle("GET /api/setup", s.requireAuth(s.handleGetSetup))
	mux.Handle("POST /api/setup", s.requireAuth(s.handleStartSetup))
	mux.Handle("POST /api/setup/skip", s.requireAuth(s.handleSkipSetup))

	mux.Handle("GET /api/system/history", s.requireAuth(s.handleHistory))
	mux.Handle("GET /api/alerts", s.requireAuth(s.handleGetAlerts))
	mux.Handle("PUT /api/alerts", s.requireAuth(s.handleSaveAlerts))
	mux.Handle("POST /api/alerts/test", s.requireAuth(s.handleTestAlerts))
	// History retention, the daily report and domain expiry (monitor.go).
	mux.Handle("PUT /api/system/history/retention", s.requireAuth(s.handleSetRetention))
	mux.Handle("POST /api/alerts/report/test", s.requireAuth(s.handleTestReport))
	mux.Handle("GET /api/sites/{id}/domain-expiry", s.requireAuth(s.handleSiteDomains))
	mux.Handle("PUT /api/sites/{id}/domain-expiry", s.requireAuth(s.handleSetSiteDomains))

	mux.Handle("POST /api/sites/{id}/app/{action}", s.requireAuth(s.handleAppAction))
	mux.Handle("GET /api/sites/{id}/app/logs", s.requireAuth(s.handleAppLogs))
	mux.Handle("GET /api/docker", s.requireAuth(s.handleDocker))
	mux.Handle("POST /api/docker/run", s.requireAuth(s.handleDockerRun))
	mux.Handle("POST /api/docker/containers/{id}/{action}", s.requireAuth(s.handleDockerAction))
	mux.Handle("GET /api/docker/containers/{id}/logs", s.requireAuth(s.handleDockerLogs))
	mux.Handle("GET /api/docker/containers/{id}/terminal", s.sessionOnly(s.handleContainerTerminal))
	mux.Handle("GET /api/docker/images", s.requireAuth(s.handleListImages))
	mux.Handle("POST /api/docker/images/remove", s.requireAuth(s.handleRemoveImage))
	mux.Handle("POST /api/docker/images/prune", s.requireAuth(s.handlePruneImages))
	mux.Handle("GET /api/docker/compose", s.requireAuth(s.handleListCompose))
	mux.Handle("POST /api/docker/compose", s.requireAuth(s.handleSaveCompose))
	mux.Handle("GET /api/docker/compose/{name}", s.requireAuth(s.handleGetCompose))
	mux.Handle("PUT /api/docker/compose/{name}", s.requireAuth(s.handleSaveCompose))
	mux.Handle("DELETE /api/docker/compose/{name}", s.requireAuth(s.handleDeleteCompose))
	mux.Handle("POST /api/docker/compose/{name}/{action}", s.requireAuth(s.handleComposeAction))
	mux.Handle("GET /api/docker/compose/{name}/logs", s.requireAuth(s.handleComposeLogs))
	// Networks, volumes, pulls and private registries (docker_net.go, docker_registry.go).
	mux.Handle("GET /api/docker/networks", s.requireAuth(s.handleListNetworks))
	mux.Handle("POST /api/docker/networks", s.requireAuth(s.handleCreateNetwork))
	mux.Handle("DELETE /api/docker/networks/{name}", s.requireAuth(s.handleDeleteNetwork))
	mux.Handle("POST /api/docker/networks/{name}/{action}", s.requireAuth(s.handleNetworkConnect))
	mux.Handle("GET /api/docker/volumes", s.requireAuth(s.handleListVolumes))
	mux.Handle("GET /api/docker/volumes/sizes", s.requireAuth(s.handleVolumeSizes))
	mux.Handle("POST /api/docker/volumes", s.requireAuth(s.handleCreateVolume))
	mux.Handle("POST /api/docker/volumes/prune", s.requireAuth(s.handlePruneVolumes))
	mux.Handle("DELETE /api/docker/volumes/{name}", s.requireAuth(s.handleDeleteVolume))
	mux.Handle("POST /api/docker/images/pull", s.requireAuth(s.handlePullImage))
	mux.Handle("GET /api/docker/registries", s.requireAuth(s.handleListRegistries))
	mux.Handle("POST /api/docker/registries", s.requireAuth(s.handleAddRegistry))
	mux.Handle("POST /api/docker/registries/test", s.requireAuth(s.handleTestRegistry))
	mux.Handle("PUT /api/docker/registries/{id}", s.requireAuth(s.handleUpdateRegistry))
	mux.Handle("DELETE /api/docker/registries/{id}", s.requireAuth(s.handleDeleteRegistry))

	mux.Handle("GET /api/terminal", s.sessionOnly(s.handleTerminal))

	mux.Handle("GET /api/jobs", s.requireAuth(s.handleListJobs))
	mux.Handle("GET /api/jobs/{id}", s.requireAuth(s.handleGetJob))
	// The UI frame: running job without logs, and this server's addresses (ui_summary.go).
	mux.Handle("GET /api/jobs/summary", s.requireAuth(s.handleJobSummary))
	mux.Handle("GET /api/system/addresses", s.requireAuth(s.handleAddresses))
	// Reboot the server, restart the panel (power.go).
	mux.Handle("POST /api/system/reboot", s.requireAuth(s.handleReboot))
	mux.Handle("POST /api/panel/restart", s.requireAuth(s.handlePanelRestart))
	// The System page: OS updates, swap, time and name, BBR, cleanup (ostools.go).
	mux.Handle("GET /api/system/updates", s.requireAuth(s.handleOSUpdates))
	mux.Handle("POST /api/system/updates/check", s.requireAuth(s.handleOSUpdatesCheck))
	mux.Handle("POST /api/system/updates/install", s.requireAuth(s.handleOSUpgrade))
	mux.Handle("PUT /api/system/updates/auto", s.requireAuth(s.handleOSAutoUpdates))
	mux.Handle("GET /api/system/swap", s.requireAuth(s.handleSwap))
	mux.Handle("POST /api/system/swap", s.requireAuth(s.handleCreateSwap))
	mux.Handle("DELETE /api/system/swap", s.requireAuth(s.handleRemoveSwap))
	mux.Handle("PUT /api/system/swap/swappiness", s.requireAuth(s.handleSwappiness))
	mux.Handle("GET /api/system/time", s.requireAuth(s.handleSystemTime))
	mux.Handle("GET /api/system/timezones", s.requireAuth(s.handleTimezones))
	mux.Handle("PUT /api/system/timezone", s.requireAuth(s.handleSetTimezone))
	mux.Handle("PUT /api/system/ntp", s.requireAuth(s.handleSetNTP))
	mux.Handle("PUT /api/system/hostname", s.requireAuth(s.handleSetHostname))
	mux.Handle("GET /api/system/network", s.requireAuth(s.handleNetwork))
	mux.Handle("PUT /api/system/network/bbr", s.requireAuth(s.handleSetBBR))
	mux.Handle("GET /api/system/cleanup", s.requireAuth(s.handleCleanup))
	mux.Handle("POST /api/system/cleanup/{item}", s.requireAuth(s.handleClean))
	mux.Handle("GET /api/system/disk-usage", s.requireAuth(s.handleDiskUsage))
	mux.Handle("POST /api/system/disk-usage", s.requireAuth(s.handleDiskUsageScan))
	mux.Handle("POST /api/system/disk-usage/stop", s.requireAuth(s.handleDiskUsageStop))

	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found")
	})
	// Their old addresses lead to the Databases page (dbtools.go).
	mux.HandleFunc("/adminer/", s.handleOldDBToolPath)
	mux.HandleFunc("/phpmyadmin/", s.handleOldDBToolPath)
	mux.Handle("/", s.staticHandler())
	return mux
}

// WaitJobs waits for running background jobs, such as a package
// installation, until ctx is done.
func (s *Server) WaitJobs(ctx context.Context) { s.jobs.Wait(ctx) }

// RefreshConfig brings the web server configuration up to date with this
// version's templates. It is called once at start-up.
func (s *Server) RefreshConfig(ctx context.Context) {
	// Website code may not listen on other programs' ports (bindfilter.go):
	// first, so the units the panel writes from now on have the filter.
	s.refreshBindFilter(ctx, true)
	// The cron file, and the timers of the jobs that run every few
	// seconds, with the filter as just found (internal/cron).
	s.cron.Refresh(ctx)
	n, err := s.hosting.Refresh(ctx)
	if err != nil {
		s.log.Error("refresh web server configuration", "err", err)
	} else if n > 0 {
		s.log.Info("updated web server configuration files", "files", n)
	}
	// fail2ban's jails follow the SSH and panel ports.
	if changed, err := s.security.RefreshFail2ban(ctx); err != nil {
		s.log.Error("refresh fail2ban configuration", "err", err)
	} else if changed {
		s.log.Info("updated the fail2ban jails")
	}
	// Country blocking and port forwarding follow the ports (guard.go).
	s.guardRefresh(ctx)
	// Redis's users file follows the websites and the Redis version (redis.go).
	s.syncRedisUsers(ctx)
	// Registry credentials a panel that stopped during a pull left in
	// /run/nefo-docker (docker/registry.go).
	docker.CleanAuthConfigs(s.started)
	// WordPress sign-in plugins written by an older version (wordpress_tools.go).
	s.refreshWPLoginPlugins(ctx)
	// Ubuntu servers still on the frozen ppa:ondrej/php move to
	// packages.sury.org/php (once; no apt-get update here).
	if msg, err := s.software.MigratePHPRepository(ctx, s.cfg.DataDir+"/apt-backup"); err != nil {
		s.log.Warn("PHP repository", "err", err)
	} else if msg != "" {
		s.log.Info("PHP repository: " + msg)
	}
}

// RunHtaccessWatch applies changed .htaccess rewrite rules of the websites
// on an OpenLiteSpeed server, until ctx is done (it idles on Nginx and
// Apache servers).
func (s *Server) RunHtaccessWatch(ctx context.Context) { s.hosting.WatchHtaccess(ctx) }

// RunMaintenance removes expired sessions and old audit entries and renews
// website certificates every hour until ctx is cancelled.
func (s *Server) RunMaintenance(ctx context.Context) {
	// Warm asks apt a slow question (seconds); in its own goroutine, so
	// it does not hold up the first maintenance pass (expired sites etc.).
	go s.hosting.Warm(ctx)
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		now := time.Now()
		if _, err := s.store.PurgeExpiredSessions(ctx, now); err != nil && ctx.Err() == nil {
			s.log.Warn("purge sessions", "err", err)
		}
		if _, err := s.store.PurgeAuditBefore(ctx, now.AddDate(0, 0, -90)); err != nil && ctx.Err() == nil {
			s.log.Warn("purge audit log", "err", err)
		}
		s.renewCertificates(ctx)
		s.expireSites(ctx)
		s.checkLockedFiles(ctx) // protect.go
		s.refreshGeo(ctx)
		// Website jails' logs and country data (guard.go).
		s.guardMaintenance(ctx)
		s.cron.TrimLogs()
		s.pruneDBTrash(ctx) // copies of deleted databases (dbtrash.go)
		if n, err := s.files.PurgeTrash(ctx, files.TrashMaxAge); err != nil && ctx.Err() == nil {
			s.log.Warn("purge trash", "err", err)
		} else if n > 0 {
			s.log.Info("removed old trash entries", "entries", n)
		}
		s.renewPanelCertificate(ctx)
		s.refreshCatalog(ctx, false)
		s.checkOSUpdates(ctx) // apt-get update at most every few hours (ostools.go)
		// The bind filter: units installed since, background programs' ports (bindfilter.go).
		s.refreshBindFilter(ctx, false)
		// The security check, in the background when due (seccheck.go).
		s.dailySecurityCheck(ctx)
		if err := s.db.RefreshMySQLKey(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("renew the MySQL repository key", "err", err)
		}
		// The slow query log, past 50 MB or a week old (database/slowrotate.go).
		if _, err := s.db.RotateSlowLog(ctx, time.Now()); err != nil && ctx.Err() == nil {
			s.log.Warn("rotate the slow query log", "err", err)
		}
		// Database privileges granted by older versions, until done once
		// per start (database/grants.go).
		if err := s.db.RepairGrants(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("repair database privileges", "err", err)
		}
		// Moodle and Drupal websites installed before the files they make
		// world-writable were handled (hosting/appperms.go): once per site.
		if n, err := s.hosting.RepairAppPermissions(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("app file permissions", "err", err)
		} else if n > 0 {
			s.log.Info("Moodle and Drupal websites: their runtime files are no longer world-writable", "sites", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// entrance hides everything outside /<entrance>/. Requests elsewhere get a
// bare 404, so the server does not reveal that a panel is running.
func (s *Server) entrance(next http.Handler) http.Handler {
	prefix := "/" + s.cfg.Entrance
	inner := http.StripPrefix(prefix, next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == prefix:
			http.Redirect(w, r, prefix+"/", http.StatusFound)
		case strings.HasPrefix(r.URL.Path, prefix+"/"):
			inner.ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

// securityHeaders sets the panel's headers. tools returns the database
// tools' origin, which the page may connect to (to check that the browser
// reaches it), or "".
func securityHeaders(next http.Handler, tools func(*http.Request) string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		// no-referrer also keeps the secret entrance out of other sites' logs.
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		connect := "'self'"
		if o := tools(r); o != "" {
			connect += " " + o
		}
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; "+
			"style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src "+connect+"; "+
			"object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// requireCustomHeader is a second CSRF defence next to
// http.CrossOriginProtection: browsers cannot send a custom header to another
// origin without a CORS preflight, and the panel never answers preflights.
func requireCustomHeader(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet, r.Method == http.MethodHead, r.Method == http.MethodOptions:
		case hasBearer(r):
			// An API key (apikeys.go): a browser cannot send this header to
			// another origin without a preflight either, and a request with
			// it is never treated as a cookie session.
		default:
			if r.Header.Get("X-Requested-With") != "panel" {
				writeError(w, http.StatusForbidden, "csrf")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// staticHandler serves the embedded single-page app.
func (s *Server) staticHandler() http.Handler {
	files := web.FS()
	_, err := fs.Stat(files, "index.html")
	hasUI := err == nil
	fileServer := http.FileServerFS(files)
	gz := newGzipAssets(files)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !hasUI {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write([]byte(uiNotBuilt))
			return
		}
		switch {
		case r.URL.Path == "/":
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFileFS(w, r, files, "index.html")
		case strings.HasSuffix(r.URL.Path, "/"):
			http.NotFound(w, r) // no directory listings
		default:
			if strings.HasPrefix(r.URL.Path, "/assets/") {
				// Vite puts a content hash in every asset name.
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				if gz.serve(w, r, strings.TrimPrefix(r.URL.Path, "/")) {
					return
				}
			}
			fileServer.ServeHTTP(w, r)
		}
	})
}

const uiNotBuilt = `<!doctype html><meta charset="utf-8"><title>Nefo</title>
<body style="font-family:system-ui,sans-serif;max-width:40rem;margin:4rem auto;padding:0 1rem">
<h1>The API is running, but the UI is not built</h1>
<p>Run <code>npm ci &amp;&amp; npm run build</code> in <code>web/</code>, then rebuild the binary.
During development, use <code>npm run dev</code> in <code>web/</code> instead.</p>`

// ---- helpers ----

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func (s *Server) internalError(w http.ResponseWriter, r *http.Request, err error) {
	s.log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	writeError(w, http.StatusInternalServerError, "internal")
}

// decodeJSON reads a small JSON body into v and rejects unknown fields.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeJSONLimit(w, r, v, 1<<20)
}

// decodeJSONLimit is decodeJSON with a custom body size limit.
func decodeJSONLimit(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request")
		return false
	}
	return true
}

// clientIP is the TCP peer address. X-Forwarded-For is deliberately ignored:
// the panel is reached directly, and trusting that header would let anyone
// dodge the login rate limit.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// limiterKey groups IPv6 clients by /64, since one user usually controls a whole /64.
func limiterKey(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	if addr.Is6() && !addr.Is4In6() {
		if p, err := addr.Prefix(64); err == nil {
			return p.String()
		}
	}
	return addr.Unmap().String()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func (s *Server) audit(ctx context.Context, username, action, ip, detail string) {
	s.log.Info("audit", "user", username, "action", action, "ip", ip)
	if text, ok := alertEvents[action]; ok {
		s.monitor.Event(ctx, text+": "+detail)
	}
	if err := s.store.Audit(ctx, truncate(username, 64), action, ip, detail); err != nil {
		s.log.Warn("write audit log", "err", err)
	}
}

// rateLimited answers 429 and returns true when the client is locked out.
func (s *Server) rateLimited(w http.ResponseWriter, r *http.Request) bool {
	ok, wait := s.limiter.Check(limiterKey(clientIP(r)), s.now())
	if ok {
		return false
	}
	// Only in the journal, not the audit log, which a flood would fill:
	// fail2ban's panel jail counts these, and bans an address that keeps
	// trying while it is locked out.
	s.log.Info("audit", "user", "", "action", "login_blocked", "ip", clientIP(r))
	secs := int(wait.Seconds()) + 1
	w.Header().Set("Retry-After", itoa(secs))
	writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "too_many_attempts", "retry_after": secs})
	return true
}

func (s *Server) recordFailure(r *http.Request) {
	s.limiter.Fail(limiterKey(clientIP(r)), s.now())
}

var errNoSession = errors.New("no session")

func sprintf(format string, args ...any) string { return fmt.Sprintf(format, args...) }

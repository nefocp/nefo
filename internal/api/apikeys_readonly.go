package api

// What a read-only API key may read. Read-only keys are for monitoring:
// status, lists, statistics, health and versions. They never read
// secrets, the contents of files, databases or caches, exports and
// downloads, commands and environments (cron, daemons, Compose, process
// command lines) or logs, which would make a "read-only" key as good as
// the administrator's.
//
// readOnlyScope classifies every GET route of the panel. A read-only key may
// make the reads marked readMonitor and is refused everything else,
// including a GET route that is not in the table: a new route stays closed
// to read-only keys until it is classified here, and
// TestReadOnlyScopeCoversEveryRoute fails until it is. A full key may make
// every read (masked secrets in its answers stay masked).

// readScope is why a read is open or closed to read-only keys.
type readScope int

const (
	readMonitor  readScope = iota + 1 // status, lists, statistics, health, versions: allowed
	readSecret                        // passwords, tokens, sign-in codes
	readContent                       // the contents of files, databases, caches or configuration files
	readDownload                      // exports, downloads, backups
	readCommand                       // commands and environments: cron, daemons, Compose, processes
	readLog                           // logs, job output, the audit log
	readSession                       // session-only routes: no API key reaches them
)

var readOnlyScope = map[string]readScope{
	// Account, keys, shells and the database tools: browser sessions only.
	"GET /api/auth/me":                         readSession,
	"GET /api/settings/api-keys":               readSession,
	"GET /api/terminal":                        readSession,
	"GET /api/docker/containers/{id}/terminal": readSession,

	// The server.
	"GET /api/system/info":          readMonitor,
	"GET /api/system/stats":         readMonitor,
	"GET /api/system/history":       readMonitor,
	"GET /api/system/addresses":     readMonitor,
	"GET /api/system/ports":         readMonitor,
	"GET /api/system/updates":       readMonitor,
	"GET /api/system/swap":          readMonitor,
	"GET /api/system/time":          readMonitor,
	"GET /api/system/timezones":     readMonitor,
	"GET /api/system/network":       readMonitor,
	"GET /api/system/cleanup":       readMonitor,
	"GET /api/system/disk-usage":    readContent, // the names of folders and files of the whole server
	"GET /api/system/processes":     readCommand, // full command lines
	"GET /api/system/ssh-logins":    readLog,     // from the journal
	"GET /api/audit":                readLog,     // a mistyped password can be a "username"
	"GET /api/services":             readMonitor,
	"GET /api/services/{name}/logs": readLog,
	"GET /api/features":             readMonitor,
	"GET /api/software":             readMonitor,
	"GET /api/setup":                readMonitor,
	"GET /api/panel":                readMonitor,
	"GET /api/panel/update":         readMonitor,
	"GET /api/alerts":               readMonitor, // tokens and webhook addresses masked
	"GET /api/mail-relay":           readMonitor, // without the password
	"GET /api/settings/cloudflare":  readMonitor, // the token's last characters only
	"GET /api/security":             readMonitor,
	"GET /api/security/ssh/keys":    readMonitor, // public keys
	"GET /api/security/check":       readMonitor,
	// Website jails, country blocking, port forwarding, the malware scan
	// schedule (guard.go): settings, no secrets.
	"GET /api/security/fail2ban/web": readMonitor,
	"GET /api/security/country":      readMonitor,
	"GET /api/security/forwards":     readMonitor,
	"GET /api/malware/schedule":      readMonitor,
	"GET /api/jobs":                  readLog,
	"GET /api/jobs/{id}":             readLog,
	"GET /api/jobs/summary":          readLog, // each job's last log line and error

	// Websites.
	"GET /api/web/status":               readMonitor,
	"GET /api/sites":                    readMonitor,
	"GET /api/sites/{id}/delete-info":   readMonitor,
	"GET /api/sites/{id}/sftp":          readMonitor, // has_password, public keys
	"GET /api/sites/{id}/firewall":      readMonitor,
	"GET /api/sites/{id}/protect":       readMonitor, // paths and user names, never the hashes
	"GET /api/sites/{id}/redirects":     readMonitor,
	"GET /api/sites/{id}/country":       readMonitor,
	"GET /api/sites/{id}/filelock":      readMonitor,
	"GET /api/sites/{id}/stats":         readMonitor, // pages without query strings, referrer hosts
	"GET /api/sites/{id}/monitor":       readMonitor,
	"GET /api/uptime":                   readMonitor,
	"GET /api/sites/{id}/domain-expiry": readMonitor, // registration expiry of the website's domains
	"GET /api/sites/{id}/nginx":         readContent, // custom configuration text
	"GET /api/sites/{id}/scan":          readContent, // snippets of the matching files
	"GET /api/sites/{id}/git":           readSecret,  // the webhook secret
	"GET /api/sites/{id}/logs":          readLog,
	"GET /api/sites/{id}/php-slowlog":   readMonitor, // two numbers of settings
	"GET /api/sites/{id}/app/logs":      readLog,
	"GET /api/import":                   readSecret, // database passwords, cron lines of the archive
	"GET /api/import/{id}":              readSecret,
	"GET /api/wordpress":                readMonitor,
	"GET /api/wordpress/{id}":           readMonitor,
	"GET /api/wordpress/{id}/push":      readMonitor,
	"GET /api/wordpress/{id}/admins":    readContent, // the site's users and their e-mail addresses
	"GET /api/php/{version}":            readMonitor,
	"GET /api/node-versions":            readMonitor,
	"GET /api/java-versions":            readMonitor,
	"GET /api/dns/zones":                readMonitor,
	"GET /api/dns/zones/{zone}/records": readMonitor,

	// DNS provider accounts (agent dns2).
	"GET /api/settings/dns-providers":  readMonitor, // without any credential field for read-only keys
	"GET /api/sites/{id}/dns-provider": readMonitor, // which account's zone holds each name
	// WordPress sign-in, file checks, plugins and themes (wordpress_tools.go).
	"GET /api/wordpress/signin":          readSession, // the page a WP Admin sign-in is posted from
	"GET /api/wordpress/{id}/extensions": readMonitor,
	"GET /api/wordpress/{id}/integrity":  readContent, // names of the site's changed files

	// Docker networks and volumes (docker_net.go): names, addresses,
	// containers. Measuring the volumes walks their folders at the lowest
	// priority, a minute at most. Private registries
	// (docker_registry.go): read-only keys get the hosts only.
	"GET /api/docker/networks":      readMonitor,
	"GET /api/docker/volumes":       readMonitor,
	"GET /api/docker/volumes/sizes": readMonitor,
	"GET /api/docker/registries":    readMonitor,

	// Apps.
	"GET /api/apps":                              readMonitor,
	"GET /api/apps/logos/{key}":                  readMonitor,
	"GET /api/apps/installed":                    readMonitor,
	"GET /api/apps/installed/{name}/credentials": readSecret,
	"GET /api/apps/installed/{name}/logs":        readLog,
	"GET /api/docker":                            readMonitor,
	"GET /api/docker/images":                     readMonitor,
	"GET /api/docker/compose":                    readMonitor,
	"GET /api/docker/compose/{name}":             readCommand, // compose.yaml: passwords, environment
	"GET /api/docker/compose/{name}/logs":        readLog,
	"GET /api/docker/containers/{id}/logs":       readLog,
	"GET /api/daemons":                           readCommand, // commands and environment
	"GET /api/daemons/{id}/logs":                 readLog,
	"GET /api/cron":                              readCommand, // commands, often with tokens
	"GET /api/cron/{id}/log":                     readLog,

	// Databases and caches.
	"GET /api/db/status":                           readMonitor,
	"GET /api/db/engine":                           readMonitor,
	"GET /api/db/upgrade":                          readMonitor,
	"GET /api/db/switch":                           readMonitor,
	"GET /api/db/slowlog":                          readLog,     // queries with their data
	"GET /api/db/definers":                         readMonitor, // names of stored programs and their definers
	"GET /api/databases":                           readMonitor,
	"GET /api/databases/{id}/remote":               readMonitor,
	"GET /api/databases/{id}/credentials":          readSecret,
	"GET /api/databases/{id}/export":               readDownload,
	"GET /api/databases/{id}/tables":               readMonitor, // names, engines, sizes, row counts
	"GET /api/db/deleted":                          readMonitor, // deleted databases kept for a while (no secrets)
	"GET /api/postgres/status":                     readMonitor,
	"GET /api/postgres/versions":                   readMonitor,
	"GET /api/postgres/dumps":                      readMonitor,
	"GET /api/postgres/databases":                  readMonitor,
	"GET /api/postgres/databases/{id}/remote":      readMonitor,
	"GET /api/postgres/databases/{id}/credentials": readSecret,
	"GET /api/postgres/databases/{id}/export":      readDownload,
	"GET /api/postgres/databases/{id}/tables":      readMonitor,
	"GET /api/memcached":                           readMonitor,
	"GET /api/redis":                               readMonitor,
	"GET /api/redis/keys":                          readContent, // key names: session IDs, tokens
	"GET /api/redis/key":                           readContent,
	"GET /api/redis/access":                        readMonitor, // without passwords
	"GET /api/redis/access/{id}":                   readSecret,
	"GET /api/redis/password":                      readSecret,

	// Files and backups.
	"GET /api/files":                  readContent,
	"GET /api/files/content":          readContent,
	"GET /api/files/search":           readContent,
	"GET /api/files/trash":            readContent,
	"GET /api/files/download":         readDownload,
	"GET /api/files/size":             readContent,
	"GET /api/files/preview":          readDownload,
	"GET /api/backups":                readMonitor, // storage secrets masked
	"GET /api/backups/remote-scan":    readMonitor,
	"GET /api/backups/{id}/download":  readDownload,
	"GET /api/backups/gdrive/connect": readSecret, // the Google sign-in code while connecting
}

// readOnlyAllows reports whether a read-only key may make a request that
// the mux matched to pattern (a GET route: the panel refuses read-only keys
// every other method before this).
func readOnlyAllows(pattern string) bool { return readOnlyScope[pattern] == readMonitor }

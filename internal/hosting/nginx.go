package hosting

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nefocp/nefo/internal/run"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/validate"
	"github.com/nefocp/nefo/internal/version"
)

// nginxServer is Nginx, the default web server. Its files are exactly those
// the panel wrote before Apache was added (testdata/golden pins them).
type nginxServer struct{ m *Manager }

func (n nginxServer) kind() string  { return ServerNginx }
func (n nginxServer) title() string { return "Nginx" }
func (n nginxServer) unit() string  { return "nginx" }

func (n nginxServer) snippetDir() string { return filepath.Join(n.m.paths.Nginx, "panel") }
func (n nginxServer) sitesDir() string   { return filepath.Join(n.m.paths.Nginx, "panel", "sites") }
func (n nginxServer) hookFile() string   { return filepath.Join(n.m.paths.Nginx, "conf.d", "panel.conf") }
func (n nginxServer) logDir() string     { return n.m.paths.NginxLogs }

func (n nginxServer) packages() []string { return []string{"nginx"} }
func (n nginxServer) removable() []string {
	return []string{"nginx", "nginx-common", "nginx-core", "nginx-full", "nginx-light", "nginx-extras",
		"libnginx-mod-http-modsecurity", "modsecurity-crs"}
}

func (n nginxServer) info(ctx context.Context) ServerInfo {
	var info ServerInfo
	out, err := n.m.run.Output(ctx, "nginx", "-v")
	if err != nil {
		return info
	}
	info.Installed = true
	if mm := nginxVersionRe.FindStringSubmatch(out); mm != nil {
		info.Version = mm[1]
	}
	info.Running = n.m.unitActive(ctx, "nginx")
	return info
}

func (n nginxServer) features(ctx context.Context) nginxFeatures {
	return featuresFor(n.info(ctx).Version, ipv6Enabled())
}

func (n nginxServer) prepare(ctx context.Context) error { return nil }

// writeBase writes the panel's shared Nginx files and turns off the
// distribution's default site, whose default_server would clash with ours.
func (n nginxServer) writeBase(ctx context.Context) error {
	p := n.m.paths
	for _, d := range []string{n.snippetDir(), n.sitesDir(), p.WWW, p.ACMEWebroot, filepath.Dir(p.challengeDir()), p.challengeDir()} {
		if err := mkdir(d, 0o755); err != nil {
			return err
		}
	}
	files, err := n.baseFiles(ctx)
	if err != nil {
		return err
	}
	for path, data := range files {
		if err := writeFile(path, data, 0o644); err != nil {
			return err
		}
	}
	def := filepath.Join(p.Nginx, "sites-enabled", "default")
	if fi, err := os.Lstat(def); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		if err := os.Remove(def); err != nil {
			return fmt.Errorf("turn off the default Nginx site: %w", err)
		}
	}
	return nil
}

func (n nginxServer) removeBase() error {
	if err := removeIfExists(n.hookFile()); err != nil {
		return err
	}
	if err := os.RemoveAll(n.snippetDir()); err != nil {
		return err
	}
	// The database tools' sockets folder (dbtools.go): Nginx's unit is gone.
	removeIfExists(nginxDropIn)
	os.Remove(filepath.Dir(nginxDropIn)) // only if empty
	os.RemoveAll(dbToolRunDir)
	removeEmptyDirs(n.m.paths.Nginx)
	// The page cache's folders (the sites, and so their caches, are gone).
	if cache := n.m.paths.NginxCache; filepath.IsAbs(cache) {
		if err := os.RemoveAll(cache); err != nil {
			return err
		}
		os.Remove(filepath.Dir(cache)) // only if empty
	}
	return nil
}

// baseFiles renders the panel's shared Nginx files.
func (n nginxServer) baseFiles(ctx context.Context) (map[string][]byte, error) {
	m := n.m
	p := m.paths
	acme, err := render(acmeSnippetTmpl, struct{ Webroot string }{p.ACMEWebroot})
	if err != nil {
		return nil, err
	}
	ssl, err := render(sslSnippetTmpl, nil)
	if err != nil {
		return nil, err
	}
	waf := m.wafEnabled()
	httpConf := n.httpConf()
	hook, err := render(hookTmpl, hookData{nginxFeatures: n.features(ctx), SitesDir: n.sitesDir(), SnippetDir: n.snippetDir(), WAF: waf,
		Gzip: gzipDirectives(httpConf), NamesHash: n.namesHashFree(httpConf)})
	if err != nil {
		return nil, err
	}
	// Cloudflare's addresses for the sites behind its proxy (realip.go):
	// always written, so a vhost never includes a missing file.
	realip, err := m.nginxRealIPBytes()
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{
		filepath.Join(n.snippetDir(), "acme.conf"): acme,
		filepath.Join(n.snippetDir(), "ssl.conf"):  ssl,
		m.nginxRealIPConf():                        realip,
		n.hookFile():                               hook,
	}
	if waf {
		sites, err := m.store.ListSites(ctx)
		if err != nil {
			return nil, err
		}
		for path, data := range n.wafFiles(sites) {
			files[path] = data
		}
	}
	return files, nil
}

// httpConf returns the text of the files that share the http block with the
// hook file: nginx.conf and the other files in conf.d.
func (n nginxServer) httpConf() string {
	if n.m.nginxHTTPConf != nil {
		return n.m.nginxHTTPConf()
	}
	var b strings.Builder
	paths, _ := filepath.Glob(filepath.Join(n.m.paths.Nginx, "conf.d", "*.conf"))
	paths = append([]string{filepath.Join(n.m.paths.Nginx, "nginx.conf")}, paths...)
	for _, p := range paths {
		if p == n.hookFile() {
			continue
		}
		if data, err := os.ReadFile(p); err == nil {
			b.Write(data)
			b.WriteString("\n")
		}
	}
	return b.String()
}

// namesHashFree reports whether no other file of the http block (httpConf,
// and the files in sites-enabled) sets server_names_hash_bucket_size, so
// that the hook may set it.
func (n nginxServer) namesHashFree(httpConf string) bool {
	return !httpDirectives(httpConf + n.sitesEnabledConf())["server_names_hash_bucket_size"]
}

// sitesEnabledConf returns the text of the files in sites-enabled, which
// Debian's and Ubuntu's nginx.conf also include in the http block. Only
// directives that can't be in a server block are looked up in them.
func (n nginxServer) sitesEnabledConf() string {
	if n.m.nginxHTTPConf != nil {
		return ""
	}
	var b strings.Builder
	paths, _ := filepath.Glob(filepath.Join(n.m.paths.Nginx, "sites-enabled", "*"))
	for _, p := range paths {
		if data, err := os.ReadFile(p); err == nil {
			b.Write(data)
			b.WriteString("\n")
		}
	}
	return b.String()
}

func (n nginxServer) vhost(ctx context.Context, d vhostData, rewrite string) ([]byte, error) {
	d.nginxFeatures = n.features(ctx)
	d.RewriteRules = rewriteRules(rewrite, d.PHPSocket != "")
	return renderVhost(d)
}

func (n nginxServer) customBytes(site *store.Site) []byte { return customBytes(site) }

// test checks the configuration. The database tools' sockets need their
// folder (see dbtools.go): "nginx -t" opens every listener.
func (n nginxServer) test(ctx context.Context) (string, error) {
	n.dbToolsReady()
	return n.m.run.Output(ctx, "nginx", "-t")
}

func (n nginxServer) testError(out string) string { return nginxTestError(out) }

// nginxWorkers and nginxErrorLog are what reload watches; tests replace
// them.
var (
	nginxWorkers  = activeNginxWorkers
	nginxErrorLog = func(n nginxServer) string { return filepath.Join(n.logDir(), "error.log") }
)

// reload checks the configuration, reloads Nginx and waits until the new
// configuration answers requests. A reload Nginx could not apply (see
// awaitReload: it logs "[emerg]" and keeps its old workers) is an error.
func (n nginxServer) reload(ctx context.Context) error {
	if out, err := n.test(ctx); err != nil {
		return fmt.Errorf("nginx configuration test failed:\n%s", run.Tail(out, 10))
	}
	errorLog := nginxErrorLog(n)
	mark := logMark(errorLog)
	before := nginxWorkers()
	if err := n.m.systemctl(ctx, "reload", "nginx"); err != nil {
		return err
	}
	fresh, stale := awaitReload(func() (bool, bool) { return workerDiff(before, nginxWorkers()) },
		func() bool { return nginxReloadGivenUp(logSince(errorLog, mark, "[emerg]")) }, reloadTimes.settle, reloadTimes.limit)
	switch {
	case !fresh:
		msg := "nginx did not apply the new configuration: its old workers still serve the websites"
		if lines := logSince(errorLog, mark, "[emerg]", "[alert]"); len(lines) > 0 {
			msg += ":\n" + strings.Join(lines, "\n")
		}
		return errors.New(msg)
	case stale:
		n.m.log.Warn("nginx reload: old workers still accept connections", "after", reloadTimes.settle)
	}
	return nil
}

// nginxReloadGivenUp reports whether the [emerg] lines Nginx logged since a
// reload show that it gave the reload up. An address in use is tried five
// times, half a second apart, before "still could not bind()": until then
// the reload is not over, and another one now would get its last lines.
func nginxReloadGivenUp(emerg []string) bool {
	if len(emerg) == 0 {
		return false
	}
	last := emerg[len(emerg)-1]
	return !(strings.Contains(last, "bind() to ") && strings.Contains(last, "(98: "))
}

func (n nginxServer) restart(ctx context.Context) error {
	if out, err := n.test(ctx); err != nil {
		return fmt.Errorf("nginx configuration test failed:\n%s", run.Tail(out, 10))
	}
	return n.m.systemctl(ctx, "restart", "nginx")
}

// adminerConf is the internal Nginx server for Adminer, on a unix socket
// (see dbtools.go). With the token, /.nefo-check answers 410 (see
// checkDBTool). The token is a secret: the file is readable by root only.
func (n nginxServer) adminerConf(addr, token, php string) []byte {
	sock, ok := nginxDBToolListen(addr)
	if !ok || !adminerTokenRe.MatchString(token) || validate.PHPVersion(php) != nil {
		return nil
	}
	return []byte(fmt.Sprintf(`# Managed by %[1]s. Adminer, reachable only through the panel.
server {
    listen unix:%[2]s;
    server_name _;
    access_log off;
    server_tokens off;
    client_max_body_size 256m;

    if ($http_x_panel_adminer != "%[3]s") {
        return 404;
    }

    location = /.nefo-check {
        return 410;
    }

    location / {
        include fastcgi_params;
        fastcgi_param SCRIPT_FILENAME %[4]s/index.php;
        fastcgi_param HTTPS $http_x_panel_https if_not_empty;
        fastcgi_param HTTP_X_PANEL_ADMINER "" if_not_empty;
        fastcgi_param HTTP_X_PANEL_HTTPS "" if_not_empty;
        fastcgi_param PHP_VALUE "upload_max_filesize=256M
post_max_size=256M
max_execution_time=600
memory_limit=256M";
        fastcgi_pass unix:/run/php/php%[5]s-fpm.sock;
        fastcgi_read_timeout 600s;
    }
}
`, version.AppName, sock, token, adminerDir, php))
}

func (n nginxServer) wafAvailable() bool {
	return fileExists(wafModuleConf) && fileExists(filepath.Join(wafCRSRules, "REQUEST-901-INITIALIZATION.conf")) && fileExists(wafCRSSetup)
}

func (n nginxServer) wafPackages() []string {
	return []string{"libnginx-mod-http-modsecurity", "modsecurity-crs"}
}

func (n nginxServer) wafFiles(sites []*store.Site) map[string][]byte { return n.m.nginxWAFFiles(sites) }

func (n nginxServer) wafExtraFiles() []string { return nil }

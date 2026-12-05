package hosting

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Refresh rewrites every configuration file the panel manages (the web
// server's shared files, each site's vhost and PHP-FPM pool) from the
// current templates, so a panel upgrade brings existing sites up to date.
// Files that are already current are left alone. If the web server rejects
// the result, all old files are put back. It runs when the panel starts.
func (m *Manager) Refresh(ctx context.Context) (changed int, err error) {
	ws := m.web()
	if !m.Supported() || !fileExists(ws.hookFile()) {
		return 0, nil
	}
	m.ops.Lock()
	defer m.ops.Unlock()
	if err := ws.prepare(ctx); err != nil {
		return 0, err
	}

	// Website accounts may not sign in over SSH (see sftp.go).
	if err := m.ensureSSHD(ctx); err != nil {
		m.log.Warn("ssh settings for websites", "err", err)
	}

	type saved struct {
		data    []byte
		existed bool
		mode    os.FileMode
	}
	backup := map[string]saved{}
	phpChanged := map[string]bool{}
	writeMode := func(path string, data []byte, mode os.FileMode) error {
		old, err := os.ReadFile(path)
		if err == nil && bytes.Equal(old, data) {
			return nil
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		backup[path] = saved{old, err == nil, mode}
		return writeFile(path, data, mode)
	}
	write := func(path string, data []byte) error { return writeMode(path, data, 0o644) }
	restorePath := func(path string) {
		if s, ok := backup[path]; ok && s.existed {
			writeFile(path, s.data, s.mode)
		} else if ok {
			os.Remove(path)
		}
	}
	restore := func() {
		for path := range backup {
			restorePath(path)
		}
	}

	base, err := ws.baseFiles(ctx)
	if err != nil {
		return 0, err
	}
	for path, data := range base {
		if err := write(path, data); err != nil {
			restore()
			return 0, err
		}
	}
	// Country blocking's shared files (see geo.go), before the vhosts that
	// use them; those no site needs any more go.
	if prot, err := m.store.SiteProtects(ctx); err == nil {
		files, remove, err := m.geoFiles(ctx, prot)
		if err != nil {
			m.log.Warn("country blocking files", "err", err)
		}
		for path, data := range files {
			if err := mkdir(filepath.Dir(path), 0o755); err != nil {
				restore()
				return 0, err
			}
			n := len(backup)
			if err := write(path, data); err != nil {
				restore()
				return 0, err
			}
			if len(backup) > n {
				os.Remove(path + ".bin") // Nginx's copy of a large list
			}
		}
		for _, path := range remove {
			if old, err := os.ReadFile(path); err == nil {
				backup[path] = saved{old, true, 0o644}
				os.Remove(path)
				os.Remove(path + ".bin")
			}
		}
		// mod_remoteip: country blocking and the visitor's address from
		// Cloudflare (see realip.go) use it.
		if (len(files) > 0 || realIPInUse(prot)) && ws.kind() == ServerApache {
			if err := m.apacheEnableRemoteIP(ctx); err != nil {
				m.log.Warn("country blocking", "err", err)
			}
		}
	}
	sites, err := m.store.ListSites(ctx)
	if err != nil {
		restore()
		return 0, err
	}
	for _, site := range sites {
		if site.NginxCustom != "" {
			if err := mkdir(filepath.Dir(m.customFile(site.Domain)), 0o755); err != nil {
				restore()
				return 0, err
			}
			if err := write(m.customFile(site.Domain), ws.customBytes(site)); err != nil {
				restore()
				return 0, err
			}
		}
		// The page cache's folder: Nginx does not create the folders above it.
		if site.PageCache && site.PHPVersion != "" && ws.kind() == ServerNginx {
			if dir := m.pageCacheDir(site.Domain); dir != "" && !fileExists(dir) {
				if err := m.makePageCacheDir(dir); err != nil {
					m.log.Warn("page cache folder", "domain", site.Domain, "err", err)
				}
			}
		}
		v, err := m.vhostBytes(ctx, site)
		if err == nil {
			err = write(m.vhostFile(site.Domain), v)
		}
		if err != nil {
			restore()
			return 0, err
		}
		if site.PHPVersion != "" && m.phpInstalled(site.PHPVersion) {
			before := len(backup)
			p, err := m.poolBytes(site)
			if err == nil {
				err = write(m.paths.poolFile(site.PHPVersion, site.SysUser), p)
			}
			if err != nil {
				restore()
				return 0, err
			}
			if len(backup) > before {
				phpChanged[site.PHPVersion] = true
			}
		}
	}
	// The database tools' internal servers (Adminer's, phpMyAdmin's): they
	// follow PHP upgrades and template changes, and move to the addresses
	// no website's user can take (dbtools.go; before 0.26 they listened on
	// ports from 40000 to 59999, which the panel no longer connects to).
	// A missing PHP is not fatal here; the old file is left in place.
	var dbToolsChanged []dbTool
	for _, t := range dbTools {
		installed, confBytes := m.PhpMyAdminInstalled(), m.phpMyAdminConfBytes
		if t == adminerTool {
			installed, confBytes = m.AdminerInstalled(), m.adminerConfBytes
		}
		if !installed {
			continue
		}
		if err := m.prepareDBTool(ctx, t); err != nil {
			m.log.Error("database tool: unavailable until its internal server can be set up", "tool", t.title, "err", err)
			continue
		}
		conf, err := confBytes(ctx)
		if err != nil || conf == nil {
			continue
		}
		path := m.dbToolConf(t)
		_, had := backup[path]
		if err := writeMode(path, conf, 0o600); err != nil {
			restore()
			return 0, err
		}
		if _, has := backup[path]; has && !had {
			dbToolsChanged = append(dbToolsChanged, t)
		}
		if t == adminerTool {
			if err := m.writeAdminerIni(); err != nil {
				m.log.Warn("adminer php limits", "err", err)
			}
		}
	}
	if len(backup) == 0 {
		return 0, nil
	}
	if err := ws.reload(ctx); err != nil {
		// A database tool's new internal server may be what the web server
		// could not apply: the websites get their new configuration
		// without it, and the tool keeps its old file (the panel does not
		// use that address, so the tool stays unavailable until fixed).
		retried := false
		if len(dbToolsChanged) > 0 {
			for _, t := range dbToolsChanged {
				restorePath(m.dbToolConf(t))
				delete(backup, m.dbToolConf(t))
			}
			retried = ws.reload(ctx) == nil
		}
		if !retried {
			restore()
			ws.reload(context.WithoutCancel(ctx))
			return 0, err
		}
		m.log.Error("database tools: the web server could not apply their new internal servers; they stay unavailable", "err", err)
		dbToolsChanged = nil
	}
	// The websites have their new configuration; a database tool whose
	// internal server does not answer is reported, and stays unavailable.
	for _, t := range dbToolsChanged {
		if err := m.checkDBTool(ctx, t); err != nil {
			m.log.Error("database tool", "tool", t.title, "err", err)
		}
	}
	for v := range phpChanged {
		if err := m.reloadPHP(ctx, v); err != nil {
			restore()
			ws.reload(context.WithoutCancel(ctx))
			m.reloadPHP(context.WithoutCancel(ctx), v)
			return 0, err
		}
	}
	return len(backup), nil
}

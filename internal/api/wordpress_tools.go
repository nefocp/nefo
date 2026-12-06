package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/hosting"
	"github.com/nefocp/nefo/internal/jobs"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
	"github.com/nefocp/nefo/internal/wptoolkit"
)

// More of the WordPress toolkit (see wptoolkit.go): one-time sign-in to WP
// Admin, file integrity checks and a core reinstall, plugins and themes,
// and the search engine setting.

// ---- one-time sign-in to WP Admin (wptoolkit/login.go) ----

// handleWPLogin makes a one-time sign-in for an administrator of the site:
// {"user_id": n} → {url, field, token, user, expires_in}. The browser posts
// the token to the site from the sign-in page (handleWPSigninPage). The
// site gets the sign-in plugin first if it does not have this version's.
// Session only: an API key never gets a WordPress sign-in.
func (s *Server) handleWPLogin(w http.ResponseWriter, r *http.Request, a *authed) {
	site, ok := s.wpSite(w, r)
	if !ok {
		return
	}
	var req struct {
		UserID int64 `json:"user_id"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	kit := s.wpkit()
	if site.Disabled {
		s.opError(w, r, usererr.New("wp_login_suspended", site.Domain))
		return
	}
	if kit.MaintenanceOn(site) {
		s.opError(w, r, usererr.New("wp_login_maintenance", site.Domain))
		return
	}
	if err := s.installWPLoginPlugin(ctx, a, r, site); err != nil {
		s.opError(w, r, err)
		return
	}
	login, err := kit.Login(ctx, site, req.UserID)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	s.audit(ctx, a.user.Username, "wp_admin_login", clientIP(r), site.Domain+" "+login.User)
	writeJSON(w, http.StatusOK, login)
}

// installWPLoginPlugin puts this version's sign-in plugin into the site,
// unlocking a locked site for it.
func (s *Server) installWPLoginPlugin(ctx context.Context, a *authed, r *http.Request, site *store.Site) error {
	kit := s.wpkit()
	installed, current := kit.LoginPluginState(site)
	if current {
		return nil
	}
	err := s.hosting.WithUnlocked(ctx, site.ID, nil, func() error {
		_, err := kit.InstallLoginPlugin(site)
		return err
	})
	if err == nil && !installed {
		s.audit(ctx, a.user.Username, "wp_login_plugin_on", clientIP(r), site.Domain)
	}
	return err
}

// handleWPLoginPlugin turns the one-time sign-in on (installs the plugin)
// or off (removes it): {"on": bool}.
func (s *Server) handleWPLoginPlugin(w http.ResponseWriter, r *http.Request, a *authed) {
	site, ok := s.wpSite(w, r)
	if !ok {
		return
	}
	var req struct {
		On bool `json:"on"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	if req.On {
		if err := s.installWPLoginPlugin(ctx, a, r, site); err != nil {
			s.opError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"on": true})
		return
	}
	kit := s.wpkit()
	if installed, _ := kit.LoginPluginState(site); installed {
		if err := s.hosting.WithUnlocked(ctx, site.ID, nil, func() error { return kit.RemoveLoginPlugin(ctx, site) }); err != nil {
			s.opError(w, r, err)
			return
		}
		s.audit(ctx, a.user.Username, "wp_login_plugin_off", clientIP(r), site.Domain)
	}
	writeJSON(w, http.StatusOK, map[string]any{"on": false})
}

// signinPage is the page of the panel from which the browser posts a
// sign-in token to a WordPress site. The panel's own pages may only send
// forms to the panel (form-action 'self'), so the page that opened it
// (WpLoginModal.vue) builds the form here, in a page whose policy allows
// the WordPress sites' addresses. The page runs no script of its own and
// shows nothing a site wrote; it sends no Referer, so the WordPress site
// never learns the panel's address.
const signinPage = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width">` +
	`<meta name="referrer" content="no-referrer"><meta name="robots" content="noindex"><title>WP Admin</title></head>` +
	`<body style="font-family:system-ui,sans-serif;max-width:36rem;margin:4rem auto;padding:0 1rem;line-height:1.5;color:#334155">` +
	`<p id="msg">Signing in to WP Admin…</p></body></html>`

// handleWPSigninPage answers GET /api/wordpress/signin?site=ID (see
// signinPage). Its forms may go to that WordPress site's names only; for
// any other ID, to nowhere.
func (s *Server) handleWPSigninPage(w http.ResponseWriter, r *http.Request, a *authed) {
	var dest []string
	if id, err := strconv.ParseInt(r.URL.Query().Get("site"), 10, 64); err == nil && id > 0 {
		site, err := s.store.SiteByID(r.Context(), id)
		if err == nil && site.App == hosting.AppWordPress && site.PHPVersion != "" {
			for _, n := range site.Names() {
				// Names are checked domains: letters, digits, dots and hyphens.
				dest = append(dest, "http://"+n+":*", "https://"+n+":*")
			}
		}
	}
	action := "'none'"
	if len(dest) > 0 {
		action = strings.Join(dest, " ")
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'; form-action "+action)
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	io.WriteString(w, signinPage)
}

// refreshWPLoginPlugins brings the sign-in plugin of the sites that have
// it up to date with this version (once at start; only sites with an older
// plugin are written, and nothing is added to sites without it).
func (s *Server) refreshWPLoginPlugins(ctx context.Context) {
	sites, err := s.store.ListSites(ctx)
	if err != nil {
		return
	}
	kit := s.wpkit()
	n := 0
	for _, site := range sites {
		if site.App != hosting.AppWordPress || site.PHPVersion == "" {
			continue
		}
		if installed, current := kit.LoginPluginState(site); !installed || current {
			continue
		}
		err := s.hosting.WithUnlocked(ctx, site.ID, nil, func() error {
			_, err := kit.RefreshLoginPlugin(site)
			return err
		})
		if err != nil {
			s.log.Warn("update the WordPress sign-in plugin", "site", site.Domain, "err", err)
			continue
		}
		n++
	}
	if n > 0 {
		s.log.Info("updated the WordPress sign-in plugin", "sites", n)
	}
}

// ---- search engines ----

// handleWPSearchEngines lets search engines index the site or asks them
// not to: {"on": bool}.
func (s *Server) handleWPSearchEngines(w http.ResponseWriter, r *http.Request, a *authed) {
	site, ok := s.wpSite(w, r)
	if !ok {
		return
	}
	var req struct {
		On bool `json:"on"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	if err := s.wpkit().SetSearchEngines(ctx, site, req.On); err != nil {
		s.opError(w, r, err)
		return
	}
	state := "off"
	if req.On {
		state = "on"
	}
	s.audit(ctx, a.user.Username, "wp_search_engines_"+state, clientIP(r), site.Domain)
	// The pages carry the robots tag: cached copies must go.
	if site.PageCache {
		if _, err := s.hosting.PurgePageCache(ctx, site.ID); err != nil {
			s.log.Warn("purge the page cache", "site", site.Domain, "err", err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"on": req.On})
}

// ---- file integrity and core reinstall (wptoolkit/integrity.go) ----

func integrityKey(id int64) string { return "wp_integrity:" + strconv.FormatInt(id, 10) }

// integrityRecord is the last check of a site, kept as a setting. It names
// the site by Linux user and creation time too, so a later site with a
// reused ID never shows it.
type integrityRecord struct {
	User    string               `json:"user"`
	Created int64                `json:"created"`
	Result  *wptoolkit.Integrity `json:"result"`
}

func (s *Server) saveIntegrity(ctx context.Context, site *store.Site, res *wptoolkit.Integrity) {
	b, err := json.Marshal(integrityRecord{User: site.SysUser, Created: site.CreatedAt.Unix(), Result: res})
	if err == nil {
		err = s.store.SetSetting(ctx, integrityKey(site.ID), string(b))
	}
	if err != nil {
		s.log.Warn("save the WordPress file check", "site", site.Domain, "err", err)
	}
}

// forgetIntegrity removes the last file check of a deleted site.
func (s *Server) forgetIntegrity(ctx context.Context, id int64) {
	if err := s.store.SetSetting(ctx, integrityKey(id), ""); err != nil {
		s.log.Warn("forget the WordPress file check", "site", id, "err", err)
	}
}

func (s *Server) loadIntegrity(ctx context.Context, site *store.Site) *wptoolkit.Integrity {
	v, err := s.store.Setting(ctx, integrityKey(site.ID))
	if err != nil || v == "" {
		return nil
	}
	var rec integrityRecord
	if json.Unmarshal([]byte(v), &rec) != nil || rec.User != site.SysUser || rec.Created != site.CreatedAt.Unix() {
		return nil
	}
	return rec.Result
}

// handleWPIntegrityGet returns the site's last file check, or null.
func (s *Server) handleWPIntegrityGet(w http.ResponseWriter, r *http.Request, a *authed) {
	site, ok := s.wpSite(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": s.loadIntegrity(r.Context(), site)})
}

// handleWPIntegrity checks the site's files against wordpress.org's
// checksums, as a job.
func (s *Server) handleWPIntegrity(w http.ResponseWriter, r *http.Request, a *authed) {
	site, ok := s.wpSite(w, r)
	if !ok {
		return
	}
	kit := s.wpkit()
	job, err := s.jobs.Start("wp_integrity", site.Domain, 30*time.Minute, func(ctx context.Context, j *jobs.Job) error {
		res, err := kit.CheckIntegrity(ctx, site, j)
		if err != nil {
			return err
		}
		s.saveIntegrity(ctx, site, res)
		return nil
	})
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job": job.Snapshot()})
}

// handleWPReinstallCore downloads the site's WordPress version again and
// writes it over the core files, after a backup of the site: {"confirm":
// "<domain>", "remove_added": bool}.
func (s *Server) handleWPReinstallCore(w http.ResponseWriter, r *http.Request, a *authed) {
	site, ok := s.wpSite(w, r)
	if !ok {
		return
	}
	var req struct {
		Confirm     string `json:"confirm"`
		RemoveAdded bool   `json:"remove_added"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSuffix(strings.ToLower(strings.TrimSpace(req.Confirm)), ".") != site.Domain {
		s.opError(w, r, usererr.New("confirm_mismatch"))
		return
	}
	kit := s.wpkit()
	user, ip, domain := a.user.Username, clientIP(r), site.Domain
	opts := wptoolkit.ReinstallOptions{RemoveAdded: req.RemoveAdded, Backup: s.wpBackupSite}
	job, err := s.jobs.Start("wp_reinstall_core", domain, 2*time.Hour, func(ctx context.Context, j *jobs.Job) error {
		var res *wptoolkit.Integrity
		err := s.hosting.WithUnlocked(ctx, site.ID, j, func() error {
			var err error
			res, err = kit.ReinstallCore(ctx, site, opts, j)
			return err
		})
		if res != nil {
			s.saveIntegrity(ctx, site, res)
		}
		if err != nil {
			s.audit(ctx, user, "wp_core_reinstall_failed", ip, domain)
			return err
		}
		s.audit(ctx, user, "wp_core_reinstalled", ip, domain)
		return nil
	})
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job": job.Snapshot()})
}

// wpBackupSite backs up a site's files and linked databases, as a push to
// a live site does (the backup is on the Backups page).
func (s *Server) wpBackupSite(ctx context.Context, site *store.Site, lg wptoolkit.Logger) (string, error) {
	b, err := s.backup.BackupSite(ctx, site.Domain, 0, false, lg)
	if err != nil {
		return "", err
	}
	return b.File, nil
}

// ---- plugins and themes (wptoolkit/extensions.go) ----

// handleWPExtensions lists the site's plugins and themes.
func (s *Server) handleWPExtensions(w http.ResponseWriter, r *http.Request, a *authed) {
	site, ok := s.wpSite(w, r)
	if !ok {
		return
	}
	plugins, themes, err := s.wpkit().Extensions(r.Context(), site)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	byName := func(l []wptoolkit.ExtensionInfo) {
		sort.SliceStable(l, func(i, j int) bool { return strings.ToLower(l[i].Name) < strings.ToLower(l[j].Name) })
	}
	byName(plugins)
	byName(themes)
	writeJSON(w, http.StatusOK, map[string]any{"plugins": plugins, "themes": themes})
}

func wpKind(r *http.Request) (string, bool) {
	k := r.PathValue("kind")
	if k == "" {
		k = r.URL.Query().Get("kind")
	}
	return k, k == "plugin" || k == "theme"
}

// startWPInstall installs a plugin or theme as a job.
func (s *Server) startWPInstall(w http.ResponseWriter, r *http.Request, a *authed, site *store.Site, kind string, src wptoolkit.InstallSource, activate bool) {
	kit := s.wpkit()
	user, ip, domain := a.user.Username, clientIP(r), site.Domain
	what := src.Slug
	if what == "" {
		what = "zip file"
	}
	job, err := s.jobs.Start("wp_extension_install", domain, 30*time.Minute, func(ctx context.Context, j *jobs.Job) error {
		install := func() error { return kit.InstallExtension(ctx, site, kind, src, activate, j) }
		if err := s.hosting.WithUnlocked(ctx, site.ID, j, install); err != nil {
			return err
		}
		s.audit(ctx, user, "wp_extension_installed", ip, domain+" "+kind+" "+what)
		return nil
	})
	if err != nil {
		if src.Zip != "" {
			kit.RemoveUpload(site, src.Zip)
		}
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job": job.Snapshot()})
}

// handleWPExtensionInstall installs a plugin or theme from wordpress.org:
// {"kind": "plugin"|"theme", "slug": "...", "activate": bool}.
func (s *Server) handleWPExtensionInstall(w http.ResponseWriter, r *http.Request, a *authed) {
	site, ok := s.wpSite(w, r)
	if !ok {
		return
	}
	var req struct {
		Kind     string `json:"kind"`
		Slug     string `json:"slug"`
		Activate bool   `json:"activate"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Kind != "plugin" && req.Kind != "theme" {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	slug := strings.ToLower(strings.TrimSpace(req.Slug))
	if err := wptoolkit.CheckSlug(slug); err != nil {
		s.opError(w, r, err)
		return
	}
	s.startWPInstall(w, r, a, site, req.Kind, wptoolkit.InstallSource{Slug: slug}, req.Activate)
}

// handleWPExtensionUpload installs a plugin or theme from a zip file
// (multipart field "file"; ?kind=plugin|theme&activate=1).
func (s *Server) handleWPExtensionUpload(w http.ResponseWriter, r *http.Request, a *authed) {
	site, ok := s.wpSite(w, r)
	if !ok {
		return
	}
	kind, ok := wpKind(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Now().Add(time.Hour))
	rc.SetWriteDeadline(time.Now().Add(time.Hour))
	r.Body = http.MaxBytesReader(w, r.Body, wptoolkit.MaxUpload+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	kit := s.wpkit()
	name := ""
	for name == "" {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			s.opError(w, r, usererr.New("wp_upload_too_large", strconv.Itoa(wptoolkit.MaxUpload>>20)))
			return
		}
		if part.FormName() != "file" {
			part.Close()
			continue
		}
		if !strings.HasSuffix(strings.ToLower(part.FileName()), ".zip") {
			part.Close()
			s.opError(w, r, usererr.New("wp_not_zip"))
			return
		}
		name, err = kit.SaveUpload(site, part)
		part.Close()
		if err != nil {
			s.opError(w, r, err)
			return
		}
	}
	if name == "" {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	s.startWPInstall(w, r, a, site, kind, wptoolkit.InstallSource{Zip: name}, r.URL.Query().Get("activate") == "1")
}

// handleWPExtensionSet activates or deactivates a plugin, or activates a
// theme: {"active": bool}.
func (s *Server) handleWPExtensionSet(w http.ResponseWriter, r *http.Request, a *authed) {
	site, ok := s.wpSite(w, r)
	if !ok {
		return
	}
	kind, ok := wpKind(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	name := r.PathValue("name")
	var req struct {
		Active bool `json:"active"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if kind == "theme" && !req.Active {
		// A theme is switched off by activating another.
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	ctx := r.Context()
	kit := s.wpkit()
	// Activation runs the plugin's own code, which may write files: a
	// locked site is unlocked meanwhile.
	err := s.hosting.WithUnlocked(ctx, site.ID, nil, func() error {
		if kind == "theme" {
			return kit.ActivateTheme(ctx, site, name)
		}
		return kit.SetPluginActive(ctx, site, name, req.Active)
	})
	if err != nil {
		s.opError(w, r, err)
		return
	}
	action := "wp_extension_activated"
	if !req.Active {
		action = "wp_extension_deactivated"
	}
	s.audit(ctx, a.user.Username, action, clientIP(r), site.Domain+" "+kind+" "+name)
	writeJSON(w, http.StatusOK, map[string]any{"active": req.Active})
}

// handleWPExtensionDelete deletes a plugin or theme, as a job, after a
// backup of the site if asked: {"confirm": "<name>", "backup": bool}.
func (s *Server) handleWPExtensionDelete(w http.ResponseWriter, r *http.Request, a *authed) {
	site, ok := s.wpSite(w, r)
	if !ok {
		return
	}
	kind, ok := wpKind(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	name := r.PathValue("name")
	var req struct {
		Confirm string `json:"confirm"`
		Backup  bool   `json:"backup"`
		// RemoveData runs a plugin's uninstall routine first, as WP Admin
		// does when it deletes a plugin (wptoolkit.DeleteExtension).
		RemoveData bool `json:"remove_data"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Confirm) != name {
		s.opError(w, r, usererr.New("confirm_mismatch"))
		return
	}
	kit := s.wpkit()
	if err := kit.CheckDelete(r.Context(), site, kind, name); err != nil {
		s.opError(w, r, err)
		return
	}
	user, ip, domain := a.user.Username, clientIP(r), site.Domain
	job, err := s.jobs.Start("wp_extension_delete", domain, 2*time.Hour, func(ctx context.Context, j *jobs.Job) error {
		if req.Backup {
			j.Logf("Backing up %s", domain)
			file, err := s.wpBackupSite(ctx, site, j)
			if err != nil {
				return errors.New("the backup failed, so nothing was deleted: " + err.Error())
			}
			j.Logf("Backup: %s", file)
		}
		del := func() error { return kit.DeleteExtension(ctx, site, kind, name, req.RemoveData, j) }
		if err := s.hosting.WithUnlocked(ctx, site.ID, j, del); err != nil {
			return err
		}
		action := "wp_extension_deleted"
		if kind == "plugin" && req.RemoveData {
			action = "wp_extension_uninstalled"
		}
		s.audit(ctx, user, action, ip, domain+" "+kind+" "+name)
		return nil
	})
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job": job.Snapshot()})
}

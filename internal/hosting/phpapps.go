package hosting

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/appstore"
	"github.com/nefocp/nefo/internal/bindfilter"
	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/run"
	"github.com/nefocp/nefo/internal/software"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
	"github.com/nefocp/nefo/internal/validate"
	"github.com/nefocp/nefo/internal/version"
)

// PHP apps from the app store install into an empty PHP website, with a
// database of their own, and run as the site's user like everything else
// on the site. Passwords never go on a command line: PHP gets them as JSON
// on stdin, so other users cannot read them in the process list.

// PHPApp is a PHP app of the catalog, as the API lists it.
type PHPApp struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	MinPHP   string `json:"min_php"`
	Admin    bool   `json:"admin"`    // asks for an administrator account
	Composer bool   `json:"composer"` // built with Composer: needs the whole site folder
}

// PHPApps lists the catalog's PHP apps.
func PHPApps() []PHPApp {
	out := []PHPApp{}
	for _, a := range appstore.Current().Apps {
		if a.PHP != nil {
			out = append(out, PHPApp{ID: a.ID, Name: a.Name, MinPHP: a.PHP.MinPHP, Admin: a.PHP.Admin, Composer: a.PHP.Composer != nil})
		}
	}
	return out
}

const (
	maxArchive = 1 << 30
	maxEntry   = 256 << 20
)

// AppRequest describes an application installation.
type AppRequest = WordPressRequest

// phpApp returns a PHP app of the catalog.
func phpApp(id string) (*appstore.App, bool) {
	a, ok := appstore.Lookup(id)
	if !ok || a.PHP == nil {
		return nil, false
	}
	return a, true
}

// AppDBPrefix returns the database name prefix of an app ("wp", "nc"…).
func AppDBPrefix(id string) string {
	if a, ok := phpApp(id); ok {
		return a.PHP.DBPrefix
	}
	return "app"
}

// isWordPressApp: WooCommerce is WordPress with a plugin, and its site is
// a WordPress site for everything else (toolkit, SSL, firewall).
func isWordPressApp(id string) bool { return id == AppWordPress || id == "woocommerce" }

var siteDefaults = []string{"public", "logs", "tmp"}

// NeedsSiteFolder reports whether a PHP app takes the whole site folder,
// not just public/: apps built with Composer, and Moodle, whose release has
// its own public/ folder. Their site folder must hold nothing but the
// empty public/, logs/ and tmp/.
func NeedsSiteFolder(app *appstore.App) bool {
	return app.PHP != nil && (app.PHP.Composer != nil || app.ID == "moodle")
}

// CheckPHPApp validates a request before a job starts.
func (m *Manager) CheckPHPApp(ctx context.Context, siteID int64, id string, req AppRequest) error {
	app, ok := phpApp(id)
	if !ok {
		return usererr.New("unknown_app", id)
	}
	site, err := m.store.SiteByID(ctx, siteID)
	if err != nil {
		return err
	}
	// An install writes the whole site: unlock its files first (see
	// filelock.go).
	if err := m.RefuseLocked(ctx, site); err != nil {
		return err
	}
	if err := m.checkPHPAppSite(ctx, app, site, req); err != nil {
		return err
	}
	if isWordPressApp(id) {
		return m.CheckWordPress(ctx, siteID, req)
	}
	if site.App != "" {
		return usererr.New("app_exists", site.App)
	}
	if app.PHP.Admin {
		if t := strings.TrimSpace(req.Title); t == "" || len(t) > 200 {
			return usererr.New("invalid_wp_title")
		}
		if !wpUserRe.MatchString(req.AdminUser) {
			return usererr.New("invalid_wp_user")
		}
		if !emailRe.MatchString(req.AdminEmail) {
			return usererr.New("invalid_email")
		}
		if err := checkAdminPassword(req.AdminPassword); err != nil {
			return err
		}
	}
	if err := m.publicIsEmpty(site); err != nil {
		return err
	}
	if NeedsSiteFolder(app) {
		entries, err := os.ReadDir(m.paths.siteRoot(site.Domain))
		if err != nil {
			return err
		}
		for _, e := range entries {
			if !slices.Contains(siteDefaults, e.Name()) {
				return usererr.New("site_not_empty", filepath.Join(m.paths.siteRoot(site.Domain), e.Name()))
			}
		}
	}
	return nil
}

// InstallPHPApp installs an app into an empty PHP site. On failure the
// site's folder is emptied again.
func (m *Manager) InstallPHPApp(ctx context.Context, siteID int64, id string, req AppRequest, lg Logger) error {
	if !m.Supported() {
		return ErrUnsupported
	}
	app, ok := phpApp(id)
	if !ok {
		return usererr.New("unknown_app", id)
	}
	if isWordPressApp(id) {
		if err := m.CheckPHPApp(ctx, siteID, id, req); err != nil {
			return err
		}
		if err := m.InstallWordPress(ctx, siteID, req, lg); err != nil {
			return err
		}
		if id == "woocommerce" {
			if err := m.installWooCommerce(ctx, siteID, app, req, lg); err != nil {
				return err
			}
		}
		return m.finishApp(ctx, siteID, app, lg)
	}
	if err := m.CheckPHPApp(ctx, siteID, id, req); err != nil {
		return err
	}
	if req.DB == nil || validate.DBName(req.DB.Name) != nil || validate.DBName(req.DB.Username) != nil ||
		validate.DBPassword(req.DB.Password) != nil {
		return errors.New("invalid database settings")
	}
	if app.PHP.Composer != nil {
		if err := m.ensureComposer(ctx, lg); err != nil {
			return err
		}
	}
	m.ops.Lock()
	site, err := m.store.SiteByID(ctx, siteID)
	if err != nil {
		m.ops.Unlock()
		return err
	}
	uid, gid, err := lookupIDs(site.SysUser)
	if err != nil {
		m.ops.Unlock()
		return err
	}
	ok = false
	defer func() {
		if !ok {
			lg.Logf("Removing the partly installed files")
			m.emptySite(site, uid, gid)
		}
	}()
	switch id {
	case "joomla":
		err = m.installJoomla(ctx, site, req, uid, gid, lg)
	case "nextcloud":
		err = m.installNextcloud(ctx, site, req, uid, gid, lg)
	case "laravel":
		err = m.installLaravel(ctx, site, req, uid, gid, lg)
	case "drupal":
		err = m.installDrupal(ctx, site, req, uid, gid, lg)
	case "opencart":
		err = m.installOpenCart(ctx, site, app, req, uid, gid, lg)
	case "moodle":
		err = m.installMoodle(ctx, site, app, req, uid, gid, lg)
	default:
		err = fmt.Errorf("no installer for %s", id)
	}
	m.ops.Unlock()
	if err != nil {
		return err
	}
	if err := m.finishApp(ctx, siteID, app, lg); err != nil {
		return err
	}
	ok = true
	return nil
}

// finishApp records the app and gives the site its rewrite preset and the
// PHP limits the app needs.
func (m *Manager) finishApp(ctx context.Context, siteID int64, app *appstore.App, lg Logger) error {
	m.ops.Lock()
	defer m.ops.Unlock()
	site, err := m.store.SiteByID(ctx, siteID)
	if err != nil {
		return err
	}
	old := *site
	site.App, site.Rewrite = app.ID, app.PHP.Rewrite
	if isWordPressApp(app.ID) {
		site.App = AppWordPress
	}
	phpChanged := len(app.PHP.INI) > 0 // pool settings such as max_input_vars
	if app.PHP.MemoryMB > site.PHPMemory {
		site.PHPMemory, phpChanged = app.PHP.MemoryMB, true
	}
	if app.PHP.UploadMB > site.PHPUpload {
		site.PHPUpload, phpChanged = app.PHP.UploadMB, true
	}
	if phpChanged {
		lg.Logf("Raising the site's PHP limits to %d MB of memory and %d MB uploads", site.PHPMemory, site.PHPUpload)
		if err := m.writePool(site); err != nil {
			return err
		}
		if err := m.reloadPHP(ctx, site.PHPVersion); err != nil {
			return err
		}
	}
	lg.Logf("Applying the %s rewrite rules", app.Name)
	return m.updateSite(ctx, site, &old)
}

// emptySite puts a site back as it was created: the placeholder page in an
// empty public folder, and nothing else but the logs and tmp folders.
func (m *Manager) emptySite(site *store.Site, uid, gid int) {
	if root, err := os.OpenRoot(m.paths.siteRoot(site.Domain)); err == nil {
		names, _ := fsutil.ReadDirNames(root, ".")
		for _, n := range names {
			if !slices.Contains(siteDefaults, n) {
				root.RemoveAll(n)
			}
		}
		root.Close()
	}
	m.emptyPublic(site, uid, gid)
}

// ---- downloads and archives ----

// download saves url to a temporary file and checks its SHA-256 against
// want (hex). The caller closes and removes the file.
func download(ctx context.Context, url, want string) (*os.File, int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", version.AppName+"/"+version.Version)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("download %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("download %s: HTTP %d", url, resp.StatusCode)
	}
	f, err := os.CreateTemp("", "panel-app-*")
	if err != nil {
		return nil, 0, err
	}
	fail := func(err error) (*os.File, int64, error) {
		f.Close()
		os.Remove(f.Name())
		return nil, 0, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxArchive+1))
	if err != nil {
		return fail(fmt.Errorf("download %s: %w", url, err))
	}
	if n > maxArchive {
		return fail(fmt.Errorf("download %s: larger than expected", url))
	}
	if hex.EncodeToString(h.Sum(nil)) != strings.ToLower(want) {
		return fail(fmt.Errorf("the download of %s does not match its published checksum", url))
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return fail(err)
	}
	return f, n, nil
}

// extractTar unpacks the files under prefix ("" for all) of a tar stream
// into root (a folder of a site, see siteDir), owned by uid:gid. No entry,
// and no symlink planted in the folder, can write outside it; links in the
// archive are skipped.
func extractTar(tr *tar.Reader, root *os.Root, prefix string, uid, gid int) (int, error) {
	count := 0
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return count, nil
		}
		if err != nil {
			return count, err
		}
		name, ok := strings.CutPrefix(path.Clean(h.Name), prefix)
		if !ok || name == "" || name == "." || !fs.ValidPath(name) {
			continue
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := mkdirAllIn(root, name, uid, gid); err != nil {
				return count, err
			}
		case tar.TypeReg:
			if d := path.Dir(name); d != "." {
				if err := mkdirAllIn(root, d, uid, gid); err != nil {
					return count, err
				}
			}
			if err := writeEntry(root, name, tr, maxEntry, uid, gid); err != nil {
				return count, err
			}
			count++
		}
	}
}

// ---- running PHP as the site user ----

// siteEnv is the environment for commands run as a site's user.
func (m *Manager) siteEnv(site *store.Site) []string {
	tmp := filepath.Join(m.paths.siteRoot(site.Domain), "tmp")
	return []string{"env", "HOME=" + tmp, "COMPOSER_HOME=" + filepath.Join(tmp, ".composer"),
		"COMPOSER_NO_INTERACTION=1", "TMPDIR=" + tmp, "PATH=/usr/local/bin:/usr/bin:/bin"}
}

// phpArgs builds "runuser -u <user> -- env … php<version> -d … <args>".
func (m *Manager) phpArgs(site *store.Site, memory string, args ...string) ([]string, error) {
	return m.phpArgsINI(site, memory, nil, args...)
}

// phpArgsINI is phpArgs with extra -d settings ("max_input_vars=5000").
func (m *Manager) phpArgsINI(site *store.Site, memory string, ini []string, args ...string) ([]string, error) {
	if validate.SystemUsername(site.SysUser) != nil || validate.PHPVersion(site.PHPVersion) != nil {
		return nil, errors.New("invalid site")
	}
	// umask 027 like the rest of the site: Nginx reads files through the
	// site's group (the panel's own umask is 077). The shell only sets the
	// umask; the command comes as separate arguments.
	full := append([]string{"sh", "-c", "umask 027 && exec \"$@\"", "sh"}, m.siteEnv(site)...)
	full = append(full, "php"+site.PHPVersion, "-d", "memory_limit="+memory, "-d", "sendmail_path=/bin/true")
	for _, s := range ini {
		full = append(full, "-d", s)
	}
	return append(full, args...), nil
}

// asSiteUser is the program and arguments that run command as the site's
// user: runuser, in a scope with the bind filter when the server has it
// (bindfilter.UserCommand), so the code cannot listen on other programs'
// ports.
func asSiteUser(site *store.Site, command ...string) (string, []string) {
	return bindfilter.UserCommand(site.SysUser, command...)
}

// sitePHP runs PHP as the site's user with stdin, and returns its output.
func (m *Manager) sitePHP(ctx context.Context, site *store.Site, stdin []byte, args ...string) (string, error) {
	full, err := m.phpArgs(site, "512M", args...)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	name, argv := asSiteUser(site, full...)
	out, err := m.run.Input(ctx, stdin, name, argv...)
	if err != nil {
		return out, fmt.Errorf("%w\n%s", err, run.Tail(out, 15))
	}
	return out, nil
}

// composer runs Composer as the site's user, streaming its output: the one
// "composer" in a shell runs too (software.ComposerPath), the official
// release in /usr/local/bin after an update on the Software page, else the
// distribution's.
func (m *Manager) composer(ctx context.Context, site *store.Site, lg Logger, args ...string) error {
	bin := software.ComposerPath()
	if bin == "" {
		return errors.New("Composer is not installed")
	}
	// Composer keeps a temporary vendor folder in its working folder: the
	// panel's own (/) is not the site user's to write, so "create-project"
	// failed with "//vendor/composer does not exist and could not be
	// created". The site's tmp folder is, unless the caller names one.
	if !slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, "--working-dir=") }) {
		args = append([]string{"--working-dir=" + filepath.Join(m.paths.siteRoot(site.Domain), "tmp")}, args...)
	}
	full, err := m.phpArgs(site, "-1", append([]string{bin, "--no-interaction", "--no-progress"}, args...)...)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Minute)
	defer cancel()
	name, argv := asSiteUser(site, full...)
	return m.run.Stream(ctx, lg, name, argv...)
}

func (m *Manager) ensureComposer(ctx context.Context, lg Logger) error {
	if software.ComposerPath() != "" {
		return nil
	}
	lg.Logf("Installing Composer")
	return run.Apt(ctx, m.run, lg, "install", "-y", "--no-install-recommends", "composer")
}

// argvScript runs a PHP command-line program with arguments read as JSON
// from stdin, so they never appear in the process list.
const argvScript = `
$in = json_decode(stream_get_contents(STDIN), true);
if (!is_array($in)) { fwrite(STDERR, "bad input\n"); exit(1); }
chdir($in['dir']);
$_SERVER['argv'] = $GLOBALS['argv'] = $in['argv'];
$_SERVER['argc'] = $GLOBALS['argc'] = count($in['argv']);
require $in['script'];
`

func (m *Manager) runArgv(ctx context.Context, site *store.Site, dir, script string, argv []string) (string, error) {
	in, err := json.Marshal(map[string]any{"dir": dir, "script": script, "argv": argv})
	if err != nil {
		return "", err
	}
	return m.sitePHP(ctx, site, in, "-r", argvScript)
}

// ---- Joomla ----

func (m *Manager) installJoomla(ctx context.Context, site *store.Site, req AppRequest, uid, gid int, lg Logger) error {
	public := filepath.Join(m.paths.siteRoot(site.Domain), "public")
	pub, err := m.siteDir(site, "public")
	if err != nil {
		return err
	}
	defer pub.Close()
	removeIn(pub, "index.html")
	if err := m.fetchApp(ctx, "joomla", "", pub, uid, gid, lg); err != nil {
		return err
	}

	lg.Logf("Running the Joomla installer")
	inst := filepath.Join(public, "installation")
	out, err := m.runArgv(ctx, site, inst, filepath.Join(inst, "joomla.php"), []string{
		"joomla.php", "install", "--no-interaction",
		"--site-name=" + strings.TrimSpace(req.Title), "--admin-user=" + req.AdminUser,
		"--admin-username=" + req.AdminUser, "--admin-password=" + req.AdminPassword, "--admin-email=" + req.AdminEmail,
		"--db-type=mysqli", "--db-host=localhost", "--db-user=" + req.DB.Username, "--db-pass=" + req.DB.Password,
		"--db-name=" + req.DB.Name, "--db-prefix=jos_", "--db-encryption=0",
	})
	if err != nil {
		return fmt.Errorf("the Joomla installer failed: %w", err)
	}
	if !existsIn(pub, "configuration.php") {
		return fmt.Errorf("the Joomla installer did not finish:\n%s", run.Tail(out, 15))
	}
	// The installer must not stay reachable.
	pub.RemoveAll("installation")
	lg.Logf("Joomla is installed. Sign in at /administrator/")
	return nil
}

// ---- Nextcloud ----

func (m *Manager) installNextcloud(ctx context.Context, site *store.Site, req AppRequest, uid, gid int, lg Logger) error {
	dir := m.paths.siteRoot(site.Domain)
	public := filepath.Join(dir, "public")
	sr, err := m.siteDir(site, ".")
	if err != nil {
		return err
	}
	defer sr.Close()
	pub, err := m.siteDir(site, "public")
	if err != nil {
		return err
	}
	defer pub.Close()
	removeIn(pub, "index.html")
	if err := m.fetchApp(ctx, "nextcloud", "", pub, uid, gid, lg); err != nil {
		return err
	}

	// User files live outside the web folder. A data/ that is a link (to
	// /etc, say) is refused, never given to the site's user.
	data := filepath.Join(dir, "data")
	if err := mkdirOwned(sr, "data", 0o750, uid, gid); err != nil {
		return err
	}
	lg.Logf("Running the Nextcloud installer")
	out, err := m.runArgv(ctx, site, public, filepath.Join(public, "console.php"), []string{
		"occ", "maintenance:install", "--no-interaction",
		"--database=mysql", "--database-host=localhost", "--database-name=" + req.DB.Name,
		"--database-user=" + req.DB.Username, "--database-pass=" + req.DB.Password,
		"--admin-user=" + req.AdminUser, "--admin-pass=" + req.AdminPassword, "--admin-email=" + req.AdminEmail,
		"--data-dir=" + data,
	})
	if err != nil || !strings.Contains(out, "installed") {
		return fmt.Errorf("the Nextcloud installer failed: %v\n%s", err, run.Tail(out, 15))
	}
	// Before reading --data-dir, Nextcloud logs to its default data folder
	// inside the web folder; the real one is outside it.
	pub.RemoveAll("data")
	scheme := "http"
	if site.SSL {
		scheme = "https"
	}
	occ := func(args ...string) error {
		_, err := m.runArgv(ctx, site, public, filepath.Join(public, "console.php"), append([]string{"occ"}, args...))
		return err
	}
	for i, name := range site.Names() {
		if err := occ("config:system:set", "trusted_domains", fmt.Sprint(i+1), "--value="+name); err != nil {
			return err
		}
	}
	if err := occ("config:system:set", "overwrite.cli.url", "--value="+scheme+"://"+site.Domain); err != nil {
		return err
	}
	lg.Logf("Nextcloud is installed")
	return nil
}

// ---- Composer projects (Laravel, Drupal) ----

// moveIntoSite moves a project built in the folder build of the site's
// folder sr into it: its public folder's content into the site's public
// folder, the rest next to it. The moves are made inside sr, so a public/
// that the site's user replaced with a link cannot take them out of it.
func moveIntoSite(sr *os.Root, build string) error {
	removeIn(sr, "public/index.html")
	names, err := fsutil.ReadDirNames(sr, build)
	if err != nil {
		return err
	}
	for _, n := range names {
		if n == "public" {
			inner, err := fsutil.ReadDirNames(sr, path.Join(build, "public"))
			if err != nil {
				return err
			}
			for _, p := range inner {
				if err := sr.Rename(path.Join(build, "public", p), path.Join("public", p)); err != nil {
					return err
				}
			}
			continue
		}
		if _, err := sr.Lstat(n); err == nil {
			return fmt.Errorf("%s already exists in the website's folder", n)
		}
		if err := sr.Rename(path.Join(build, n), n); err != nil {
			return err
		}
	}
	return nil
}

// buildFolder is where Composer builds a project, in the site's folder.
const buildFolder = ".panel-build"

// buildDir makes an empty folder in the site's folder sr, owned by its
// user, for Composer to build a project in, and returns its path.
func (m *Manager) buildDir(site *store.Site, sr *os.Root, uid, gid int) (string, error) {
	if err := sr.RemoveAll(buildFolder); err != nil {
		return "", err
	}
	if err := mkdirOwned(sr, buildFolder, 0o750, uid, gid); err != nil {
		return "", err
	}
	return filepath.Join(m.paths.siteRoot(site.Domain), buildFolder), nil
}

// mkdirAllIn makes the folder name and its missing parents inside root,
// each a real folder (a link there is refused, not followed) with mode
// 0755 and the owner uid:gid (uid -1 leaves the owner).
func mkdirAllIn(root *os.Root, name string, uid, gid int) error {
	parts := strings.Split(name, "/")
	for i := range parts {
		if err := fsutil.MkdirOwned(root, strings.Join(parts[:i+1], "/"), 0o755, uid, gid); err != nil {
			return err
		}
	}
	return nil
}

// writeEntry writes at most limit bytes of r as the new file name inside
// root, mode 0644 and the owner uid:gid set through the open file. What was
// at name (a file, or a link the site's user made) is removed first, never
// written through.
func writeEntry(root *os.Root, name string, r io.Reader, limit int64, uid, gid int) error {
	if fi, err := root.Lstat(name); err == nil && !fi.IsDir() {
		if err := root.Remove(name); err != nil {
			return err
		}
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, io.LimitReader(r, limit))
	if err == nil {
		err = f.Chmod(0o644)
	}
	if err == nil && uid >= 0 {
		err = f.Chown(uid, gid)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// mkdirOwned makes a folder for the site's user inside the site's folder
// (or takes the real folder that is there): a link is refused, so a site's
// user cannot make the panel give it /etc (see fsutil.MkdirOwned).
func mkdirOwned(r *os.Root, name string, mode os.FileMode, uid, gid int) error {
	err := fsutil.MkdirOwned(r, name, mode, uid, gid)
	if errors.Is(err, fsutil.ErrLink) {
		return fmt.Errorf("%s in the website's folder is a symbolic link: the panel does not create its folder through a link (remove the link and try again)", name)
	}
	return err
}

var envLineRe = regexp.MustCompile(`^#?\s*([A-Z_][A-Z0-9_]*)=`)

// setEnv sets keys in a .env file's text: existing lines (also commented
// out ones) are replaced, missing keys are added. Values are single-quoted;
// callers pass values without quotes.
func setEnv(text string, values map[string]string) string {
	done := map[string]bool{}
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		mm := envLineRe.FindStringSubmatch(l)
		if mm == nil {
			continue
		}
		if v, ok := values[mm[1]]; ok && !done[mm[1]] {
			lines[i] = mm[1] + "='" + v + "'"
			done[mm[1]] = true
		}
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		if !done[k] {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, k := range keys {
		lines = append(lines, k+"='"+values[k]+"'")
	}
	return strings.Join(lines, "\n")
}

func (m *Manager) installLaravel(ctx context.Context, site *store.Site, req AppRequest, uid, gid int, lg Logger) error {
	root := m.paths.siteRoot(site.Domain)
	sr, err := m.siteDir(site, ".")
	if err != nil {
		return err
	}
	defer sr.Close()
	build, err := m.buildDir(site, sr, uid, gid)
	if err != nil {
		return err
	}
	defer sr.RemoveAll(buildFolder)
	lg.Logf("Creating a Laravel project with Composer (a few minutes)")
	if err := m.composer(ctx, site, lg, "create-project", "--prefer-dist", "laravel/laravel", build); err != nil {
		return err
	}
	if err := moveIntoSite(sr, buildFolder); err != nil {
		return err
	}
	scheme := "http"
	if site.SSL {
		scheme = "https"
	}
	b, err := fsutil.ReadRegular(sr, ".env", 1<<20)
	if err != nil {
		return err
	}
	driver := "mariadb"
	if req.mysqlEngine() {
		driver = "mysql"
	}
	env := setEnv(string(b), map[string]string{
		"APP_ENV": "production", "APP_DEBUG": "false", "APP_URL": scheme + "://" + site.Domain,
		"DB_CONNECTION": driver, "DB_HOST": "localhost", "DB_PORT": "3306",
		"DB_DATABASE": req.DB.Name, "DB_USERNAME": req.DB.Username, "DB_PASSWORD": req.DB.Password,
	})
	if err := writeOwned(sr, ".env", []byte(env), 0o600, uid, gid); err != nil {
		return err
	}
	lg.Logf("Creating the database tables")
	if out, err := m.sitePHP(ctx, site, nil, filepath.Join(root, "artisan"), "migrate", "--force", "--no-interaction"); err != nil {
		return fmt.Errorf("artisan migrate failed: %w\n%s", err, run.Tail(out, 10))
	}
	if _, err := m.sitePHP(ctx, site, nil, filepath.Join(root, "artisan"), "storage:link", "--no-interaction"); err != nil {
		lg.Logf("Warning: %v", err)
	}
	lg.Logf("Laravel is installed in %s; the web folder is %s/public", root, root)
	return nil
}

func (m *Manager) installDrupal(ctx context.Context, site *store.Site, req AppRequest, uid, gid int, lg Logger) error {
	root := m.paths.siteRoot(site.Domain)
	sr, err := m.siteDir(site, ".")
	if err != nil {
		return err
	}
	defer sr.Close()
	build, err := m.buildDir(site, sr, uid, gid)
	if err != nil {
		return err
	}
	defer sr.RemoveAll(buildFolder)
	lg.Logf("Creating a Drupal project with Composer (several minutes)")
	if err := m.composer(ctx, site, lg, "create-project", "--no-install", "drupal/recommended-project:^11", build); err != nil {
		return err
	}
	// The site's web folder is public/, not web/.
	cj := path.Join(buildFolder, "composer.json")
	b, err := fsutil.ReadRegular(sr, cj, 1<<20)
	if err != nil {
		return err
	}
	if err := writeOwned(sr, cj, []byte(strings.ReplaceAll(string(b), `"web/`, `"public/`)), 0o644, uid, gid); err != nil {
		return err
	}
	if err := m.composer(ctx, site, lg, "install", "--working-dir="+build); err != nil {
		return err
	}
	if err := m.composer(ctx, site, lg, "require", "--working-dir="+build, "drush/drush"); err != nil {
		return err
	}
	if err := moveIntoSite(sr, buildFolder); err != nil {
		return err
	}

	// settings.php with the database, so drush needs no password argument.
	public := filepath.Join(root, "public")
	def, err := fsutil.ReadRegular(sr, "public/sites/default/default.settings.php", 1<<20)
	if err != nil {
		return err
	}
	var hosts []string
	for _, n := range site.Names() {
		hosts = append(hosts, "'^"+strings.ReplaceAll(regexp.QuoteMeta(n), `\*`, `[^.]+`)+"$'")
	}
	settings := string(def) + fmt.Sprintf(`
// Added by %s.
$databases['default']['default'] = [
  'database' => '%s',
  'username' => '%s',
  'password' => '%s',
  'host' => 'localhost',
  'port' => '3306',
  'driver' => 'mysql',
  'prefix' => '',
  'collation' => 'utf8mb4_general_ci',
];
$settings['config_sync_directory'] = '../config/sync';
$settings['trusted_host_patterns'] = [%s];
`, version.AppName, req.DB.Name, req.DB.Username, req.DB.Password, strings.Join(hosts, ", ")) +
		// Drupal makes its compiled templates' folders world-writable
		// (appperms.go).
		drupalStorageFix
	if err := writeOwned(sr, "public/sites/default/settings.php", []byte(settings), 0o640, uid, gid); err != nil {
		return err
	}
	// vendor/bin/drush is a shell wrapper; PHP runs drush.php itself.
	drush := filepath.Join(root, "vendor", "drush", "drush", "drush.php")
	lg.Logf("Running the Drupal installer")
	if out, err := m.sitePHP(ctx, site, nil, drush, "--root="+public, "site:install", "standard", "--yes",
		"--site-name="+strings.TrimSpace(req.Title), "--account-name="+req.AdminUser,
		"--account-mail="+req.AdminEmail, "--site-mail="+req.AdminEmail); err != nil {
		return fmt.Errorf("the Drupal installer failed: %w\n%s", err, run.Tail(out, 10))
	}
	// The administrator's password, from stdin.
	in, _ := json.Marshal(map[string]string{"user": req.AdminUser, "password": req.AdminPassword})
	out, err := m.sitePHP(ctx, site, in, drush, "--root="+public, "php:eval",
		`$in = json_decode(stream_get_contents(STDIN), true); $u = user_load_by_name($in['user']); $u->setPassword($in['password']); $u->save(); echo "panel-ok";`)
	if err != nil || !strings.Contains(out, "panel-ok") {
		return fmt.Errorf("could not set the Drupal password: %v\n%s", err, run.Tail(out, 10))
	}
	fsutil.ChmodNoFollow(sr, "public/sites/default/settings.php", 0o440)
	lg.Logf("Drupal is installed. Sign in at /user/login")
	return nil
}

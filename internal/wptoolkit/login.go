package wptoolkit

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
	"github.com/nefocp/nefo/internal/validate"
)

// One-time sign-in to WP Admin.
//
// The panel keeps a small must-use plugin in each site that uses this
// (wp-content/mu-plugins/nefo-login.php, the site's user's file like the
// rest of WordPress; its source is login_plugin.php). To sign in, the panel
// makes a token of 256 random bits plus a 64-bit ID, and stores only the
// SHA-256 hash of the token, the site's domain and the user's ID, with an
// expiry 60 seconds ahead, as the option nefo_login_<ID> in the site's own
// database (through wp-cli as the site's user, so the token never reaches
// a command line). The administrator's browser then sends the token in a
// POST to <siteurl>/?nefo-login. The plugin reads the option from the
// database, checks expiry and hash (hash_equals), deletes it (only the
// request whose delete removed the row goes on, so the token works once
// even under races), checks that the user is still an administrator, sets
// WordPress's sign-in cookies and redirects to WP Admin.
//
// Why a POST: the token stays out of the web server's access logs (also a
// CDN's), the browser history, Referer headers and caches. The browser
// posts from a page of the panel (signinPage in the API), because the
// panel's own pages may only send forms to the panel.
//
// What a hacked site can do: it can already sign in to itself; it never
// sees another site's token (each lives in its own site's database, hashed
// with that site's name), and nothing here lets it reach the panel.

//go:embed login_plugin.php
var loginPluginSource string

const (
	// LoginTTL is how long a sign-in token works.
	LoginTTL = 60 * time.Second
	// LoginField is the POST field that carries the token.
	LoginField = "nefo_login"
	// LoginPlugin is the plugin's path in the site's public folder.
	LoginPlugin = "wp-content/mu-plugins/" + loginPluginFile

	loginPluginFile = "nefo-login.php"
	// loginPluginVersion changes whenever login_plugin.php does: sites
	// get the new file at the panel's next start (RefreshLoginPlugin).
	loginPluginVersion = "1"
	loginOptionPrefix  = "nefo_login_"
	loginQuery         = "nefo-login"
)

// renderLoginPlugin returns the plugin for a site.
func renderLoginPlugin(domain string) ([]byte, error) {
	// The domain goes into a PHP string: only [a-z0-9.-] get through.
	if validate.Domain(domain) != nil {
		return nil, errors.New("invalid site")
	}
	r := strings.NewReplacer("{{VERSION}}", loginPluginVersion, "{{SITE}}", domain)
	return []byte(r.Replace(loginPluginSource)), nil
}

// loginToken is "<selector>.<secret>": the selector names the option, the
// secret is what only the browser gets.
type loginToken struct{ selector, secret string }

var (
	selectorRe = regexp.MustCompile(`^[a-f0-9]{16}$`)
	secretRe   = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
)

func newLoginToken() (loginToken, error) {
	b := make([]byte, 8+32)
	if _, err := rand.Read(b); err != nil {
		return loginToken{}, err
	}
	return loginToken{selector: hex.EncodeToString(b[:8]), secret: base64.RawURLEncoding.EncodeToString(b[8:])}, nil
}

func (t loginToken) String() string { return t.selector + "." + t.secret }

// loginHash is what the site stores for a token: it binds the secret to the
// site and the user, as the plugin computes it.
func loginHash(domain string, userID int64, secret string) string {
	h := sha256.Sum256([]byte("nefo-login\n" + domain + "\n" + strconv.FormatInt(userID, 10) + "\n" + secret))
	return hex.EncodeToString(h[:])
}

// Login is a one-time sign-in for the browser: it posts Token in Field to
// URL.
type Login struct {
	URL       string `json:"url"`
	Field     string `json:"field"`
	Token     string `json:"token"`
	User      string `json:"user"`
	ExpiresIn int    `json:"expires_in"`
}

// LoginPluginState tells whether the site has the sign-in plugin, and
// whether it is this panel version's file.
func (t *Toolkit) LoginPluginState(site *store.Site) (installed, current bool) {
	if checkSite(site) != nil {
		return false, false
	}
	b, err := readSiteFile(t.root(site.Domain), "public/"+LoginPlugin, 256<<10)
	if err != nil {
		return false, false
	}
	want, err := renderLoginPlugin(site.Domain)
	return true, err == nil && string(b) == string(want)
}

// openMUPlugins opens wp-content/mu-plugins of the site, making it (owned
// by the site's user) when create is set and it is missing. No link is
// followed on the way.
func (t *Toolkit) openMUPlugins(site *store.Site, create bool) (*os.Root, error) {
	pub, err := t.openPublic(site)
	if err != nil {
		return nil, err
	}
	defer pub.Close()
	wpc, err := fsutil.OpenSubRoot(pub, "wp-content")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, usererr.New("wp_content_missing", site.Domain)
	}
	if err != nil {
		return nil, err
	}
	defer wpc.Close()
	if _, err := wpc.Lstat("mu-plugins"); errors.Is(err, fs.ErrNotExist) && create {
		uid, gid, err := t.lookupIDs(site.SysUser)
		if err != nil {
			return nil, err
		}
		if err := fsutil.MkdirOwned(wpc, "mu-plugins", 0o755, uid, gid); err != nil {
			return nil, err
		}
	}
	return fsutil.OpenSubRoot(wpc, "mu-plugins")
}

// InstallLoginPlugin writes this version's sign-in plugin into the site,
// owned by the site's user, unless it is there already. It reports whether
// it wrote the file. A site whose files are locked must be unlocked
// meanwhile (the caller does that).
func (t *Toolkit) InstallLoginPlugin(site *store.Site) (bool, error) {
	if err := checkSite(site); err != nil {
		return false, err
	}
	if _, current := t.LoginPluginState(site); current {
		return false, nil
	}
	data, err := renderLoginPlugin(site.Domain)
	if err != nil {
		return false, err
	}
	uid, gid, err := t.lookupIDs(site.SysUser)
	if err != nil {
		return false, err
	}
	mu, err := t.openMUPlugins(site, true)
	if err != nil {
		return false, err
	}
	defer mu.Close()
	if err := fsutil.WriteOwned(mu, loginPluginFile, data, 0o644, uid, gid); err != nil {
		return false, err
	}
	return true, nil
}

// RemoveLoginPlugin deletes the sign-in plugin from the site, and the
// tokens it left in the database when wp-cli can reach it.
func (t *Toolkit) RemoveLoginPlugin(ctx context.Context, site *store.Site) error {
	if err := checkSite(site); err != nil {
		return err
	}
	mu, err := t.openMUPlugins(site, false)
	if err == nil {
		err = mu.Remove(loginPluginFile)
		mu.Close()
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// Tokens are useless without the plugin and expire within a minute;
	// this only tidies up, and the database may be down.
	if t.Ensure(ctx) == nil {
		t.wp(ctx, site, []byte(loginCleanupScript), "eval-file", "-")
	}
	return nil
}

const loginCleanupScript = `<?php
global $wpdb;
foreach ((array) $wpdb->get_col($wpdb->prepare("SELECT option_name FROM {$wpdb->options} WHERE option_name LIKE %s", $wpdb->esc_like('` + loginOptionPrefix + `') . '%')) as $name) {
	delete_option($name);
}
`

// loginScript stores a token's hash for a user who must be an
// administrator, removes expired tokens and prints the user's login and the
// site's address. It checks that WordPress loaded this site's current
// plugin: a WordPress that keeps its must-use plugins elsewhere would never
// run it. Its input is base64 JSON in place of {{INPUT}} (see resetScript).
const loginScript = `<?php
$in = json_decode(base64_decode('{{INPUT}}'), true);
if (!defined('NEFO_LOGIN_VERSION') || NEFO_LOGIN_VERSION !== $in['version'] || !defined('NEFO_LOGIN_SITE') || NEFO_LOGIN_SITE !== $in['site']) {
	WP_CLI::error('The sign-in plugin did not load.');
}
$u = get_user_by('id', (int) $in['user']);
if (!$u || !in_array('administrator', (array) $u->roles, true)) {
	WP_CLI::error('This user is not an administrator.');
}
global $wpdb;
$now = time();
foreach ((array) $wpdb->get_results($wpdb->prepare("SELECT option_name, option_value FROM {$wpdb->options} WHERE option_name LIKE %s LIMIT 1000", $wpdb->esc_like('` + loginOptionPrefix + `') . '%')) as $row) {
	$t = json_decode($row->option_value, true);
	if (!is_array($t) || !isset($t['e']) || (int) $t['e'] < $now) {
		delete_option($row->option_name);
	}
}
if (!add_option('` + loginOptionPrefix + `' . $in['selector'], wp_json_encode(array('h' => $in['hash'], 'u' => (int) $u->ID, 'e' => (int) $in['expires'])), '', false)) {
	WP_CLI::error('The sign-in token could not be saved.');
}
echo 'panel-wp-ok ' . wp_json_encode(array('user' => $u->user_login, 'url' => site_url('/'))) . "\n";
`

// Login makes a one-time sign-in for an administrator of the site. The
// site must have the current plugin (InstallLoginPlugin).
func (t *Toolkit) Login(ctx context.Context, site *store.Site, userID int64) (*Login, error) {
	if err := checkSite(site); err != nil {
		return nil, err
	}
	if userID <= 0 {
		return nil, usererr.New("wp_not_admin")
	}
	if err := t.Ensure(ctx); err != nil {
		return nil, err
	}
	tok, err := newLoginToken()
	if err != nil {
		return nil, err
	}
	in, err := json.Marshal(map[string]any{
		"version": loginPluginVersion, "site": site.Domain, "user": userID, "selector": tok.selector,
		"hash": loginHash(site.Domain, userID, tok.secret), "expires": t.now().Add(LoginTTL).Unix(),
	})
	if err != nil {
		return nil, err
	}
	code := strings.Replace(loginScript, "{{INPUT}}", base64.StdEncoding.EncodeToString(in), 1)
	out, err := t.wp(ctx, site, []byte(code), "eval-file", "-")
	switch {
	case hasMessage(err, "not an administrator"):
		return nil, usererr.New("wp_not_admin")
	case hasMessage(err, "plugin did not load"):
		return nil, usererr.New("wp_login_plugin_not_loaded", site.Domain)
	case err != nil:
		return nil, err
	}
	m := okLineRe.FindStringSubmatch(out)
	if m == nil {
		return nil, errors.New("wp eval-file: no sign-in token was stored")
	}
	var res struct {
		User string `json:"user"`
		URL  string `json:"url"`
	}
	if json.Unmarshal([]byte(m[1]), &res) != nil {
		return nil, errors.New("wp eval-file: unexpected output")
	}
	target, err := loginURL(site, res.URL)
	if err != nil {
		return nil, err
	}
	return &Login{URL: target, Field: LoginField, Token: tok.String(), User: clean(res.User), ExpiresIn: int(LoginTTL / time.Second)}, nil
}

var urlPathRe = regexp.MustCompile(`^/[A-Za-z0-9._~/-]{0,200}$`)

// loginURL turns WordPress's own address (site_url('/'), which the site
// controls) into the address the browser posts the token to. Its host must
// be one of the website's names, so a hacked site cannot send its
// administrator's browser elsewhere with it. https is used when the panel
// forces HTTPS for the site: a redirect from http:// would turn the POST
// into a GET without the token.
func loginURL(site *store.Site, raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Host == "" || len(raw) > 500 {
		return "", usererr.New("wp_login_address", truncate(clean(raw), 200))
	}
	host := strings.ToLower(u.Hostname())
	if !slices.Contains(site.Names(), host) {
		return "", usererr.New("wp_login_address", host)
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return "", usererr.New("wp_login_address", u.Host)
		}
		host = net.JoinHostPort(host, p)
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	if !strings.HasSuffix(path, "/") {
		path += "/"
	}
	if !urlPathRe.MatchString(path) || strings.Contains(path, "/../") || strings.Contains(path, "/./") {
		return "", usererr.New("wp_login_address", truncate(clean(raw), 200))
	}
	scheme := u.Scheme
	if site.SSL && site.ForceHTTPS {
		scheme = "https"
	}
	return scheme + "://" + host + path + "?" + loginQuery, nil
}

// RefreshLoginPlugin brings an outdated sign-in plugin up to date (after a
// panel update changed it). It reports whether the file was rewritten.
// Sites without the plugin are left alone.
func (t *Toolkit) RefreshLoginPlugin(site *store.Site) (bool, error) {
	installed, current := t.LoginPluginState(site)
	if !installed || current {
		return false, nil
	}
	return t.InstallLoginPlugin(site)
}

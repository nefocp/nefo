package hosting

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

// Password-protected folders and redirect rules, per website (Websites →
// Block access, Websites → Redirect).
//
// A protected folder is a URL path: the path itself and everything below
// it ask for a user name and password, "/" being the whole website. Paths
// match whatever the capitals, after the web server has decoded and
// cleaned the request's path (%70, //, /./). When folders nest, the
// longest one that holds the request decides alone: its users get in,
// those of a shorter one do not. An exception is an exact path below a
// folder that it leaves to the next shorter folder (or open): WordPress's
// /wp-admin/admin-ajax.php, which the public pages call.
//
//   - Nginx: a map per website picks the password file from the path, set
//     at the server level before any location (and again after an internal
//     redirect, to index.php say), so that no location (PHP's, a proxy's)
//     can skip it. Let's Encrypt and the Git webhook have auth_basic off.
//   - Apache: a <LocationMatch> per folder, applied after the site's
//     .htaccess files, which cannot undo it (AuthMerging And, Satisfy All).
//   - OpenLiteSpeed: a context per folder with its realm. A context's rewrite
//     rules could hand a request to a script outside it (the front
//     controller, index.php), where OpenLiteSpeed would check that
//     context's password instead: inside a protected folder no rewrite
//     rule runs, and the .htaccess rules of its subfolders are not used.
//     Contexts match capitals exactly, so a path that differs from a
//     folder's only in capitals is refused (403). OpenLiteSpeed drops a
//     context whose folder is missing: a folder that does not exist (yet)
//     gets a context that only answers 404, until the .htaccess watcher's
//     next full pass (2 minutes) sees it.
//
// A redirect rule sends one path, or a path and everything below it, on
// one of the website's names or all of them, to an address or a path of
// the website (301, 302, 307 or 308), with the rest of the path and the
// query string if asked. Rules match the request's path as it was sent
// (capitals and %-encoding included), in their order: the first match
// wins. They run before the password check and the website's own rules,
// never for Let's Encrypt or the Git webhook, and not while the website is
// suspended or redirected as a whole.

const (
	maxProtectPaths  = 20
	maxProtectUsers  = 20
	maxProtectExcept = 5
	maxRedirects     = 100
	maxRulePath      = 200
	maxRedirectTo    = 1000
	// authCost is the bcrypt cost of the passwords of protected folders
	// (htpasswd -B's own). Nginx and Apache check the password on every
	// request, a file or a page alike, and cost 5 is 32 times less work than
	// 10. A hash made before (cost 10, 0.27's whole-site password) keeps
	// working as it is until the password is set again.
	authCost = 5
)

// authHash hashes a password of a protected folder.
func authHash(pw string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(pw), authCost)
	return string(h), err
}

var (
	// protectPathRe is a protected path or exception: unreserved URL
	// characters only.
	protectPathRe = regexp.MustCompile(`^/[A-Za-z0-9._~/-]*$`)
	// redirectFromRe is a redirect rule's path, which may hold
	// percent-encoded bytes (as the browser sends them).
	redirectFromRe = regexp.MustCompile(`^/(?:[A-Za-z0-9._~/-]|%[0-9A-Fa-f]{2})*$`)
	// redirectPathRe and redirectQueryRe are the path and query of a
	// redirect target: nothing a web server's configuration would read
	// (spaces, quotes, $, braces, backslashes, ;, #).
	redirectPathRe  = regexp.MustCompile(`^(?:[A-Za-z0-9._~!:@&=+,/-]|%[0-9A-Fa-f]{2})*$`)
	redirectQueryRe = regexp.MustCompile(`^(?:[A-Za-z0-9._~!:@&=+,/?-]|%[0-9A-Fa-f]{2})*$`)
	redirectHostRe  = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,62})(?:\.[a-z0-9](?:[a-z0-9-]{0,62}))*$`)
	redirectAbsRe   = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*)://([^/:?#]*)(?::([0-9]{1,5}))?([^?#]*)(?:\?([^#]*))?$`)
	pctRe           = regexp.MustCompile(`%[0-9A-Fa-f]{2}`)
	protectIDRe     = regexp.MustCompile(`^[a-z0-9]{1,16}$`)
	// bcryptHashRe is the form of the hashes the panel writes (and the
	// ones a backup may bring): nothing that ends a password file's line.
	bcryptHashRe = regexp.MustCompile(`^\$2[aby]\$[0-9]{2}\$[./A-Za-z0-9]{53}$`)
	olsRealmRe   = regexp.MustCompile(`^(?:site|p[0-9]{1,2})$`)
)

// RedirectCodes are the status codes a redirect rule may answer with.
var RedirectCodes = []int{301, 302, 307, 308}

// pathUnder reports whether p is q or below it ("/" holds everything).
func pathUnder(p, q string) bool {
	return q == "/" || p == q || strings.HasPrefix(p, q+"/")
}

// cleanPath reports whether a path has no empty, "." or ".." segment.
func cleanPath(p string) bool {
	if strings.Contains(p, "//") || strings.Contains(p, "..") {
		return false
	}
	return !slices.Contains(strings.Split(p, "/"), ".")
}

// NormalizeProtectPath checks a protected path and returns it without a
// trailing slash ("/wp-admin/" is "/wp-admin"). Paths with a hidden
// folder or file (/.well-known, the Git webhook's /.panel) are refused:
// the panel refuses them to visitors anyway, and Let's Encrypt and the
// webhook must stay open.
func NormalizeProtectPath(p string) (string, bool) {
	p = strings.TrimSpace(p)
	if len(p) > maxRulePath || !protectPathRe.MatchString(p) || !cleanPath(p) {
		return "", false
	}
	if p != "/" {
		p = strings.TrimSuffix(p, "/")
	}
	if strings.Contains(p, "/.") {
		return "", false
	}
	return p, true
}

// normalizeRedirectFrom checks a redirect rule's path. A prefix loses its
// trailing slash; an exact path keeps it. %-encoded bytes get capitals, as
// browsers send them.
func normalizeRedirectFrom(p string, prefix bool) (string, bool) {
	p = strings.TrimSpace(p)
	if len(p) > maxRulePath || !redirectFromRe.MatchString(p) || !cleanPath(p) {
		return "", false
	}
	p = pctRe.ReplaceAllStringFunc(p, strings.ToUpper)
	if prefix && p != "/" {
		p = strings.TrimSuffix(p, "/")
	}
	// Let's Encrypt and the Git webhook are never redirected: "/" is
	// written to leave them out, nothing else may name or hold them.
	for _, r := range []string{"/.well-known/acme-challenge", "/.panel"} {
		if pathUnder(p, r) || (prefix && p != "/" && pathUnder(r, p)) {
			return "", false
		}
	}
	return p, true
}

// redirectTarget is a checked redirect target: an absolute address
// (Scheme and Host set) or a path of the website.
type redirectTarget struct {
	Scheme, Host, Port string
	Path, Query        string // Query without its "?"
	HasQuery           bool
}

func (t redirectTarget) base() string {
	if t.Host == "" {
		return t.Path
	}
	s := t.Scheme + "://" + t.Host
	if t.Port != "" {
		s += ":" + t.Port
	}
	return s + t.Path
}

func (t redirectTarget) String() string {
	if t.HasQuery {
		return t.base() + "?" + t.Query
	}
	return t.base()
}

// parseRedirectTo checks a redirect target: http(s)://host[:port][/path][?query]
// or /path[?query].
func parseRedirectTo(s string) (redirectTarget, bool) {
	var t redirectTarget
	s = strings.TrimSpace(s)
	if s == "" || len(s) > maxRedirectTo {
		return t, false
	}
	rest := s
	if !strings.HasPrefix(s, "/") {
		m := redirectAbsRe.FindStringSubmatch(s)
		if m == nil {
			return t, false
		}
		t.Scheme, t.Host, t.Port = strings.ToLower(m[1]), strings.ToLower(m[2]), m[3]
		if (t.Scheme != "http" && t.Scheme != "https") || len(t.Host) > 253 || !redirectHostRe.MatchString(t.Host) {
			return t, false
		}
		if t.Port != "" {
			if n, err := strconv.Atoi(t.Port); err != nil || n < 1 || n > 65535 {
				return t, false
			}
		}
		rest = m[4]
		if i := strings.IndexByte(s, '?'); i >= 0 {
			rest += s[i:]
		}
	} else if strings.HasPrefix(s, "//") {
		return t, false // another host, without a scheme
	}
	path, query, hasQuery := strings.Cut(rest, "?")
	if (path != "" && !strings.HasPrefix(path, "/")) || !redirectPathRe.MatchString(path) || !redirectQueryRe.MatchString(query) {
		return t, false
	}
	if t.Host == "" && path == "" {
		return t, false
	}
	t.Path, t.Query, t.HasQuery = path, query, hasQuery
	return t, true
}

// checkRedirects checks and normalizes a website's redirect rules; names
// are the website's domain and aliases.
func checkRedirects(rules []store.RedirectRule, names []string) ([]store.RedirectRule, error) {
	if len(rules) > maxRedirects {
		return nil, usererr.New("redirect_too_many", strconv.Itoa(maxRedirects))
	}
	out := make([]store.RedirectRule, 0, len(rules))
	for _, r := range rules {
		r, err := checkRedirect(r, names)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func checkRedirect(r store.RedirectRule, names []string) (store.RedirectRule, error) {
	from, ok := normalizeRedirectFrom(r.From, r.Prefix)
	if !ok {
		return r, usererr.New("invalid_redirect_from", clipDetail(r.From))
	}
	r.From = from
	r.Host = normalizeName(r.Host)
	if r.Host != "" && (strings.HasPrefix(r.Host, "*.") || !slices.Contains(names, r.Host)) {
		return r, usererr.New("invalid_redirect_host", clipDetail(r.Host))
	}
	t, ok := parseRedirectTo(r.To)
	if !ok {
		return r, usererr.New("invalid_redirect_to", clipDetail(r.To))
	}
	if !r.Prefix {
		r.Rest = false
	}
	if r.Rest && strings.HasSuffix(t.Path, "/") && !rootTarget(t) {
		t.Path = strings.TrimSuffix(t.Path, "/") // the rest starts with one
	}
	r.To = t.String()
	if r.Code == 0 {
		r.Code = 301
	}
	if !slices.Contains(RedirectCodes, r.Code) {
		return r, usererr.New("invalid_redirect_code", strconv.Itoa(r.Code))
	}
	if redirectLoops(r, t, names) {
		return r, usererr.New("redirect_loop", r.From)
	}
	return r, nil
}

// rootTarget reports whether a target is the website's own "/" (with a
// query string or not). With the rest of the path, such a target is "/"
// and the rest without its leading slashes: see redirectFor.
func rootTarget(t redirectTarget) bool {
	return t.Host == "" && t.Path == "/"
}

// redirectLoops reports whether a rule would match the request it sends the
// visitor to: the same website and a path the rule holds.
func redirectLoops(r store.RedirectRule, t redirectTarget, names []string) bool {
	if t.Host != "" {
		if t.Port != "" && t.Port != "80" && t.Port != "443" {
			return false
		}
		if !slices.Contains(names, t.Host) || (r.Host != "" && r.Host != t.Host) {
			return false
		}
	}
	p := t.Path
	if p == "" {
		p = "/"
	}
	p = pctRe.ReplaceAllStringFunc(p, strings.ToUpper)
	if r.Prefix {
		return pathUnder(p, r.From)
	}
	return p == r.From
}

// clipDetail keeps an error's detail short.
func clipDetail(s string) string {
	if len(s) > 80 {
		return s[:80] + "…"
	}
	return s
}

// ---- protected folders: the API's view and input ----

// ProtectView is a protected folder as the API shows it: user names, never
// their hashes.
type ProtectView struct {
	ID     string   `json:"id"`
	Path   string   `json:"path"`
	Except []string `json:"except"`
	Users  []string `json:"users"`
}

// ProtectInput is a protected folder as the API saves it. A user without a
// password keeps the one it has in the folder with the same ID.
type ProtectInput struct {
	ID     string             `json:"id"`
	Path   string             `json:"path"`
	Except []string           `json:"except"`
	Users  []ProtectUserInput `json:"users"`
}

// ProtectUserInput is a user of a protected folder; Password is "" to keep
// the current one.
type ProtectUserInput struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}

func protectViews(prot []store.ProtectedPath) []ProtectView {
	out := []ProtectView{}
	for _, p := range sortedProtect(prot) {
		v := ProtectView{ID: p.ID, Path: p.Path, Except: append([]string{}, p.Except...), Users: []string{}}
		for _, u := range p.Users {
			v.Users = append(v.Users, u.Name)
		}
		out = append(out, v)
	}
	return out
}

// sortedProtect returns the folders in path order ("/" first).
func sortedProtect(prot []store.ProtectedPath) []store.ProtectedPath {
	out := slices.Clone(prot)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func newProtectID() string {
	b := make([]byte, 5)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// checkProtect checks the folders a request saves and hashes the new
// passwords; old are the folders saved so far, whose hashes users without
// a new password keep.
func checkProtect(in []ProtectInput, old []store.ProtectedPath) ([]store.ProtectedPath, error) {
	if len(in) > maxProtectPaths {
		return nil, usererr.New("protect_too_many", strconv.Itoa(maxProtectPaths))
	}
	byID := map[string]store.ProtectedPath{}
	for _, p := range old {
		byID[p.ID] = p
	}
	out := make([]store.ProtectedPath, 0, len(in))
	seen := map[string]bool{}
	ids := map[string]bool{}
	for _, p := range in {
		path, ok := NormalizeProtectPath(p.Path)
		if !ok {
			return nil, usererr.New("invalid_protect_path", clipDetail(p.Path))
		}
		if seen[strings.ToLower(path)] {
			return nil, usererr.New("protect_path_twice", path)
		}
		seen[strings.ToLower(path)] = true
		prev, known := byID[p.ID]
		id := p.ID
		if !known || ids[id] {
			id, known = newProtectID(), false
		}
		ids[id] = true
		pp := store.ProtectedPath{ID: id, Path: path}
		for _, e := range p.Except {
			if strings.TrimSpace(e) == "" {
				continue
			}
			ex, ok := NormalizeProtectPath(e)
			if !ok || ex == path || !pathUnder(ex, path) {
				return nil, usererr.New("invalid_protect_except", clipDetail(e))
			}
			if !slices.Contains(pp.Except, ex) {
				pp.Except = append(pp.Except, ex)
			}
		}
		if len(pp.Except) > maxProtectExcept {
			return nil, usererr.New("invalid_protect_except", strings.Join(pp.Except, " "))
		}
		if len(p.Users) == 0 {
			return nil, usererr.New("protect_no_users", path)
		}
		if len(p.Users) > maxProtectUsers {
			return nil, usererr.New("protect_too_many_users", strconv.Itoa(maxProtectUsers))
		}
		names := map[string]bool{}
		for _, u := range p.Users {
			name := strings.TrimSpace(u.Name)
			if !authUserRe.MatchString(name) {
				return nil, usererr.New("invalid_auth_user")
			}
			if names[name] {
				return nil, usererr.New("protect_user_twice", name)
			}
			names[name] = true
			hash := ""
			if u.Password != "" {
				if len(u.Password) < 8 || len(u.Password) > 72 {
					return nil, usererr.New("invalid_auth_password")
				}
				h, err := authHash(u.Password)
				if err != nil {
					return nil, err
				}
				hash = h
			} else if known {
				for _, ou := range prev.Users {
					if ou.Name == name {
						hash = ou.Hash
					}
				}
			}
			if hash == "" {
				return nil, usererr.New("protect_password_needed", name)
			}
			pp.Users = append(pp.Users, store.AuthUser{Name: name, Hash: hash})
		}
		out = append(out, pp)
	}
	return out, nil
}

// checkImportedProtect checks folders that come with their hashes (a copy,
// a backup, a server move). Folders or users that fail are left out and
// named in the returned notes.
func checkImportedProtect(prot []store.ProtectedPath) ([]store.ProtectedPath, []string) {
	var out []store.ProtectedPath
	var notes []string
	seen, ids := map[string]bool{}, map[string]bool{}
	for _, p := range prot {
		if len(out) == maxProtectPaths {
			notes = append(notes, fmt.Sprintf("more than %d protected folders: the others are left out", maxProtectPaths))
			break
		}
		path, ok := NormalizeProtectPath(p.Path)
		if !ok || seen[strings.ToLower(path)] {
			notes = append(notes, fmt.Sprintf("the protected folder %q is left out: invalid or twice", clipDetail(p.Path)))
			continue
		}
		pp := store.ProtectedPath{ID: p.ID, Path: path}
		if !protectIDRe.MatchString(pp.ID) || ids[pp.ID] {
			pp.ID = newProtectID()
		}
		for _, e := range p.Except {
			if ex, ok := NormalizeProtectPath(e); ok && ex != path && pathUnder(ex, path) && !slices.Contains(pp.Except, ex) && len(pp.Except) < maxProtectExcept {
				pp.Except = append(pp.Except, ex)
			}
		}
		names := map[string]bool{}
		for _, u := range p.Users {
			if !authUserRe.MatchString(u.Name) || !bcryptHashRe.MatchString(u.Hash) || names[u.Name] || len(pp.Users) == maxProtectUsers {
				notes = append(notes, fmt.Sprintf("a user of the protected folder %s is left out: its name or password hash has an unknown form", path))
				continue
			}
			names[u.Name] = true
			pp.Users = append(pp.Users, u)
		}
		if len(pp.Users) == 0 {
			notes = append(notes, fmt.Sprintf("the protected folder %s is left out: it has no valid user", path))
			continue
		}
		seen[strings.ToLower(path)], ids[pp.ID] = true, true
		out = append(out, pp)
	}
	return out, notes
}

// ---- password files ----

// authPathFile is the password file of a protected folder other than "/",
// whose file is authFile (the whole-site password file of older versions).
func (m *Manager) authPathFile(domain, path string) string {
	return filepath.Join(m.authDir(domain), authPathName(path))
}

// authPathName names a protected folder's password file after its path.
func authPathName(path string) string {
	sum := sha256.Sum256([]byte(path))
	return hex.EncodeToString(sum[:8]) + ".htpasswd"
}

// authDir holds a website's password files other than "/": "<domain>.d"
// next to "<domain>.htpasswd" (no domain name ends with ".d.htpasswd").
func (m *Manager) authDir(domain string) string {
	return filepath.Join(m.web().snippetDir(), "auth", domain+".d")
}

// authFiles returns the password files a website's folders need, with
// their contents.
func (m *Manager) authFiles(domain string, prot []store.ProtectedPath) map[string][]byte {
	files := map[string][]byte{}
	for _, p := range prot {
		var b bytes.Buffer
		for _, u := range p.Users {
			if authUserRe.MatchString(u.Name) && bcryptHashRe.MatchString(u.Hash) {
				b.WriteString(u.Name + ":" + u.Hash + "\n")
			}
		}
		file := m.authFile(domain)
		if p.Path != "/" {
			file = m.authPathFile(domain, p.Path)
		}
		files[file] = b.Bytes()
	}
	return files
}

// writeAuthFiles writes a website's password files and removes those it no
// longer needs. The web server's workers read them as www-data, so they
// are 0640 root:www-data. Nginx, Apache and OpenLiteSpeed all accept the
// bcrypt ($2a$) hashes.
func (m *Manager) writeAuthFiles(domain string, prot []store.ProtectedPath) error {
	files := m.authFiles(domain, prot)
	for file, data := range files {
		if old, err := os.ReadFile(file); err == nil && bytes.Equal(old, data) {
			chownWebGroup(file)
			continue
		}
		// Each folder of the path exactly 0755 (the panel's umask may be
		// 0077): the web server's workers open the files as www-data.
		for _, d := range []string{filepath.Dir(m.authDir(domain)), filepath.Dir(file)} {
			if err := mkdir(d, 0o755); err != nil {
				return err
			}
		}
		if err := writeFile(file, data, 0o640); err != nil {
			return err
		}
		chownWebGroup(file)
	}
	if _, ok := files[m.authFile(domain)]; !ok {
		if err := removeIfExists(m.authFile(domain)); err != nil {
			return err
		}
	}
	dir := m.authDir(domain)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil // none yet
	}
	left := 0
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if _, keep := files[p]; keep {
			left++
			continue
		}
		if err := os.Remove(p); err != nil {
			return err
		}
	}
	if left == 0 {
		return removeIfExists(dir)
	}
	return nil
}

// removeAuthFiles removes all of a website's password files.
func (m *Manager) removeAuthFiles(domain string) error {
	err := removeIfExists(m.authFile(domain))
	if rerr := os.RemoveAll(m.authDir(domain)); err == nil {
		err = rerr
	}
	return err
}

// chownWebGroup gives a file to root:www-data.
func chownWebGroup(path string) {
	if g, err := user.LookupGroup("www-data"); err == nil {
		if gid, err := strconv.Atoi(g.Gid); err == nil {
			os.Chown(path, 0, gid)
		}
	}
}

// ---- reading and changing a website's rules ----

// Protect returns a website's protected folders.
func (m *Manager) Protect(ctx context.Context, id int64) ([]ProtectView, error) {
	if _, err := m.store.SiteByID(ctx, id); err != nil {
		return nil, err
	}
	r, err := m.store.SiteRules(ctx, id)
	if err != nil {
		return nil, err
	}
	return protectViews(r.Protect), nil
}

// Redirects returns a website's redirect rules.
func (m *Manager) Redirects(ctx context.Context, id int64) ([]store.RedirectRule, error) {
	if _, err := m.store.SiteByID(ctx, id); err != nil {
		return nil, err
	}
	r, err := m.store.SiteRules(ctx, id)
	if err != nil {
		return nil, err
	}
	if r.Redirects == nil {
		return []store.RedirectRule{}, nil
	}
	return r.Redirects, nil
}

// SetProtect replaces a website's protected folders.
func (m *Manager) SetProtect(ctx context.Context, id int64, in []ProtectInput) (*store.Site, []ProtectView, error) {
	if !m.Supported() {
		return nil, nil, ErrUnsupported
	}
	if err := m.tryLock(); err != nil {
		return nil, nil, err
	}
	defer m.ops.Unlock()
	site, err := m.store.SiteByID(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	old, err := m.store.SiteRules(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	prot, err := checkProtect(in, old.Protect)
	if err != nil {
		return nil, nil, err
	}
	rules := &store.SiteRules{SiteID: id, Protect: prot, Redirects: old.Redirects}
	if err := m.applyRules(ctx, site, nil, old, rules); err != nil {
		return nil, nil, err
	}
	return site, protectViews(prot), nil
}

// SetRedirects replaces a website's redirect rules.
func (m *Manager) SetRedirects(ctx context.Context, id int64, in []store.RedirectRule) (*store.Site, []store.RedirectRule, error) {
	if !m.Supported() {
		return nil, nil, ErrUnsupported
	}
	if err := m.tryLock(); err != nil {
		return nil, nil, err
	}
	defer m.ops.Unlock()
	site, err := m.store.SiteByID(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	redirects, err := checkRedirects(in, site.Names())
	if err != nil {
		return nil, nil, err
	}
	old, err := m.store.SiteRules(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	rules := &store.SiteRules{SiteID: id, Protect: old.Protect, Redirects: redirects}
	if err := m.applyRules(ctx, site, nil, old, rules); err != nil {
		return nil, nil, err
	}
	return site, redirects, nil
}

// CloneRedirectTargets points the redirect rules of a copy of from at the
// copy: a full address on one of from's names (its domain or an alias)
// becomes the same address on domain, with its scheme, port, path and query.
// Relative targets and other hosts stay as they are, and so do the rules
// for one of from's aliases (the copy has none: ImportRules leaves them
// out). The notes name each change, for the copy's log.
func CloneRedirectTargets(in []store.RedirectRule, from *store.Site, domain string) ([]store.RedirectRule, []string) {
	out := slices.Clone(in)
	var notes []string
	for i, r := range out {
		if r.Host != "" && !strings.EqualFold(r.Host, from.Domain) {
			continue
		}
		t, ok := parseRedirectTo(r.To)
		if !ok || t.Host == "" || !slices.ContainsFunc(from.Names(), func(n string) bool { return strings.EqualFold(n, t.Host) }) {
			continue
		}
		t.Host = domain
		out[i].To = t.String()
		notes = append(notes, fmt.Sprintf("The redirect rule for %s now sends to %s (was %s)", clipDetail(r.From), clipDetail(out[i].To), clipDetail(r.To)))
	}
	return out, notes
}

// ImportRules gives a website the protected folders (with their users'
// hashes) and redirect rules of a copy, a backup or another server, in
// place of its own. What fails the checks is left out and named in the
// notes. host maps a rule's domain to one of this website's ("" leaves the
// rule out); nil keeps it.
func (m *Manager) ImportRules(ctx context.Context, id int64, in store.SiteRules, host func(string) string) ([]string, error) {
	if !m.Supported() {
		return nil, ErrUnsupported
	}
	if err := m.tryLock(); err != nil {
		return nil, err
	}
	defer m.ops.Unlock()
	site, err := m.store.SiteByID(ctx, id)
	if err != nil {
		return nil, err
	}
	old, err := m.store.SiteRules(ctx, id)
	if err != nil {
		return nil, err
	}
	prot, notes := checkImportedProtect(in.Protect)
	var redirects []store.RedirectRule
	for _, r := range in.Redirects {
		if len(redirects) == maxRedirects {
			notes = append(notes, fmt.Sprintf("more than %d redirect rules: the others are left out", maxRedirects))
			break
		}
		if r.Host != "" && host != nil {
			h := host(r.Host)
			if h == "" {
				notes = append(notes, fmt.Sprintf("the redirect rule for %s is left out: it was for %s, a domain this website does not have", clipDetail(r.From), clipDetail(r.Host)))
				continue
			}
			r.Host = h
		}
		one, err := checkRedirect(r, site.Names())
		if err != nil {
			notes = append(notes, fmt.Sprintf("the redirect rule for %s is left out: %v", clipDetail(r.From), err))
			continue
		}
		redirects = append(redirects, one)
	}
	rules := &store.SiteRules{SiteID: id, Protect: prot, Redirects: redirects}
	if err := m.applyRules(ctx, site, nil, old, rules); err != nil {
		return notes, err
	}
	return notes, nil
}

// RefreshRules rewrites a website's virtual host on OpenLiteSpeed when the
// folders it holds now change it: the contexts of its protected folders
// depend on the folders that exist. A copy gets its files after its
// settings; without this, its protected folders would answer 404 until the
// .htaccess watcher's next full pass. Elsewhere it does nothing.
func (m *Manager) RefreshRules(ctx context.Context, id int64) error {
	if !m.Supported() || m.serverKind() != ServerOLS {
		return nil
	}
	if err := m.tryLock(); err != nil {
		return err
	}
	defer m.ops.Unlock()
	site, err := m.store.SiteByID(ctx, id)
	if err != nil {
		return err
	}
	data, err := m.vhostBytes(ctx, site)
	if err != nil {
		return err
	}
	file := m.vhostFile(site.Domain)
	old, err := os.ReadFile(file)
	if err != nil || bytes.Equal(old, data) {
		return nil
	}
	if err := writeFile(file, data, 0o644); err != nil {
		return err
	}
	if err := m.reloadWeb(ctx); err != nil {
		writeFile(file, old, 0o644)
		m.reloadWeb(context.WithoutCancel(ctx))
		return err
	}
	return nil
}

// applyRules puts a website's rules (and, with oldSite, its changed
// settings) in place: the password files, the virtual host, the web
// server's reload, then the database. If a step fails, the old ones come
// back.
func (m *Manager) applyRules(ctx context.Context, site, oldSite *store.Site, old, rules *store.SiteRules) error {
	prev := site
	if oldSite != nil {
		prev = oldSite
	}
	savedSite := false
	restore := func() {
		bg := context.WithoutCancel(ctx)
		if err := m.writeAuthFiles(prev.Domain, old.Protect); err != nil {
			m.log.Warn("restore password files", "domain", prev.Domain, "err", err)
		}
		if m.writeVhostRules(bg, prev, old) == nil {
			m.reloadWeb(bg)
		}
		if savedSite {
			m.store.UpdateSite(bg, prev)
		}
	}
	if err := m.writeAuthFiles(site.Domain, rules.Protect); err != nil {
		restore()
		return err
	}
	if err := m.writeVhostRules(ctx, site, rules); err != nil {
		restore()
		return err
	}
	if err := m.reloadWeb(ctx); err != nil {
		restore()
		return err
	}
	if oldSite != nil {
		if err := m.store.UpdateSite(ctx, site); err != nil {
			restore()
			return err
		}
		savedSite = true
	}
	if err := m.store.SetSiteRules(ctx, rules); err != nil {
		restore()
		return err
	}
	return nil
}

// writeVhostRules writes a website's virtual host with the given rules
// (not yet saved).
func (m *Manager) writeVhostRules(ctx context.Context, site *store.Site, rules *store.SiteRules) error {
	data, err := m.vhostBytesWith(ctx, site, rules)
	if err != nil {
		return err
	}
	return writeFile(m.vhostFile(site.Domain), data, 0o644)
}

// withRootUser returns rules where the folder "/" lets u in (with only that
// user when it had at most one: the whole-site password of older
// versions), keeping the website's other folders.
func withRootUser(old *store.SiteRules, u store.AuthUser) *store.SiteRules {
	rules := &store.SiteRules{SiteID: old.SiteID, Redirects: old.Redirects}
	found := false
	for _, p := range old.Protect {
		if p.Path == "/" {
			found = true
			users := slices.Clone(p.Users)
			i := slices.IndexFunc(users, func(x store.AuthUser) bool { return x.Name == u.Name })
			switch {
			case i >= 0:
				users[i] = u
			case len(users) <= 1:
				users = []store.AuthUser{u}
			default:
				users = append(users, u)
			}
			p.Users = users
		}
		rules.Protect = append(rules.Protect, p)
	}
	if !found {
		rules.Protect = append(rules.Protect, store.ProtectedPath{ID: newProtectID(), Path: "/", Users: []store.AuthUser{u}})
	}
	return rules
}

// withoutRoot returns rules without the folder "/".
func withoutRoot(old *store.SiteRules) *store.SiteRules {
	rules := &store.SiteRules{SiteID: old.SiteID, Redirects: old.Redirects}
	for _, p := range old.Protect {
		if p.Path != "/" {
			rules.Protect = append(rules.Protect, p)
		}
	}
	return rules
}

// rootUsers returns the users of the folder "/".
func rootUsers(r *store.SiteRules) []store.AuthUser {
	for _, p := range r.Protect {
		if p.Path == "/" {
			return p.Users
		}
	}
	return nil
}

// RootAuthUser returns the first user of a website's folder "/" (the
// whole-site password of older versions, which the API still shows), or "".
func RootAuthUser(r *store.SiteRules) string {
	if u := rootUsers(r); len(u) > 0 {
		return u[0].Name
	}
	return ""
}

// setAppRootPassword lets an app's "admin" in to its whole website (for an
// app without accounts of its own: Stirling-PDF), and applies the
// website's settings changed from oldSite to site. The ops lock is held.
func (m *Manager) setAppRootPassword(ctx context.Context, site, oldSite *store.Site, hash string) error {
	old, err := m.store.SiteRules(ctx, site.ID)
	if err != nil {
		return err
	}
	rules := withRootUser(old, store.AuthUser{Name: "admin", Hash: hash})
	// The firewall's app exclusions follow the site's app (as updateSite).
	if err := m.writeWAFConf(ctx, site); err != nil {
		return err
	}
	return m.applyRules(ctx, site, oldSite, old, rules)
}

// ---- rendering ----

// protectRule is a protected folder other than the whole site, as the
// templates write it.
type protectRule struct {
	Path  string // "/wp-admin"
	File  string // its password file
	Realm string // what the browser's sign-in shows: "Restricted /wp-admin"
	// OLSRealm names its OpenLiteSpeed realm.
	OLSRealm string
	// Except are the exact paths below it that it leaves to the next
	// shorter folder that holds them: Fallback is that folder's password
	// file ("" for none), FallbackRealm and FallbackOLSRealm its names.
	Except           []string
	Fallback         string
	FallbackRealm    string
	FallbackOLSRealm string
}

// rootRealm is the sign-in's name for the folder "/", as older versions
// wrote it.
const rootRealm = "Restricted"

// rulesVhost adds a website's protected folders (longest first) and
// redirect rules to d.
func (m *Manager) rulesVhost(site *store.Site, r *store.SiteRules, d *vhostData) {
	buildRules(func(p string) string {
		if p == "/" {
			return m.authFile(site.Domain)
		}
		return m.authPathFile(site.Domain, p)
	}, site, r, d)
}

// buildRules adds the protected folders (longest first) and redirect rules
// to d; file names a folder's password file.
func buildRules(file func(path string) string, site *store.Site, r *store.SiteRules, d *vhostData) {
	d.AuthFile, d.AuthExcept, d.Protect, d.Redirects = "", nil, nil, nil
	byLen := slices.Clone(r.Protect)
	sort.SliceStable(byLen, func(i, j int) bool {
		if len(byLen[i].Path) != len(byLen[j].Path) {
			return len(byLen[i].Path) > len(byLen[j].Path)
		}
		return byLen[i].Path < byLen[j].Path
	})
	// heldByLonger reports whether a folder longer than n holds p: an
	// exception there is that folder's business.
	heldByLonger := func(p string, n int) bool {
		for _, q := range byLen {
			if len(q.Path) > n && pathUnder(p, q.Path) {
				return true
			}
		}
		return false
	}
	n := 0
	for _, p := range byLen {
		var except []string
		for _, e := range p.Except {
			if !heldByLonger(e, len(p.Path)) {
				except = append(except, e)
			}
		}
		if p.Path == "/" {
			d.AuthFile, d.AuthExcept = file("/"), except
			continue
		}
		n++
		d.Protect = append(d.Protect, protectRule{Path: p.Path, File: file(p.Path),
			Realm: rootRealm + " " + p.Path, OLSRealm: "p" + strconv.Itoa(n), Except: except})
	}
	// Each exception's fallback: the next shorter folder that holds it.
	for i := range d.Protect {
		p := &d.Protect[i]
		if len(p.Except) == 0 {
			continue
		}
		for _, q := range d.Protect[i+1:] {
			if pathUnder(p.Path, q.Path) {
				p.Fallback, p.FallbackRealm, p.FallbackOLSRealm = q.File, q.Realm, q.OLSRealm
				break
			}
		}
		if p.Fallback == "" && d.AuthFile != "" {
			p.Fallback, p.FallbackRealm, p.FallbackOLSRealm = d.AuthFile, rootRealm, "site"
		}
	}
	if !site.Disabled && site.RedirectURL == "" {
		for _, rr := range r.Redirects {
			if x, ok := redirectFor(rr); ok {
				d.Redirects = append(d.Redirects, x)
			}
		}
	}
}

// reQuote escapes a checked path (or host) for a regular expression: of
// the characters they may hold only the dot means something there.
func reQuote(s string) string { return strings.ReplaceAll(s, ".", `\.`) }

// checkProtectRules checks what the templates write of the protected
// folders and redirect rules again, so that a bug elsewhere cannot inject
// directives.
func (d *vhostData) checkProtectRules() error {
	if len(d.AuthExcept) > 0 && d.AuthFile == "" {
		return fmt.Errorf("refusing to render exceptions without a protected folder")
	}
	for _, e := range d.AuthExcept {
		if p, ok := NormalizeProtectPath(e); !ok || p != e || e == "/" {
			return fmt.Errorf("refusing to render the exception %q", e)
		}
	}
	if len(d.Protect) > maxProtectPaths {
		return fmt.Errorf("refusing to render %d protected folders", len(d.Protect))
	}
	for _, p := range d.Protect {
		if q, ok := NormalizeProtectPath(p.Path); !ok || q != p.Path || p.Path == "/" {
			return fmt.Errorf("refusing to render the protected folder %q", p.Path)
		}
		if p.File == "" || !safePath(p.File) || !safePath(p.Fallback) || p.Realm != rootRealm+" "+p.Path ||
			!olsRealmRe.MatchString(p.OLSRealm) || (p.FallbackOLSRealm != "" && !olsRealmRe.MatchString(p.FallbackOLSRealm)) {
			return fmt.Errorf("refusing to render the protected folder %q", p.Path)
		}
		if p.FallbackRealm != "" && p.FallbackRealm != rootRealm {
			q, ok := NormalizeProtectPath(strings.TrimPrefix(p.FallbackRealm, rootRealm+" "))
			if !ok || p.FallbackRealm != rootRealm+" "+q || !pathUnder(p.Path, q) {
				return fmt.Errorf("refusing to render the protected folder %q", p.Path)
			}
		}
		for _, e := range p.Except {
			if q, ok := NormalizeProtectPath(e); !ok || q != e || !pathUnder(e, p.Path) || e == p.Path {
				return fmt.Errorf("refusing to render the exception %q", e)
			}
		}
	}
	if len(d.Redirects) > maxRedirects {
		return fmt.Errorf("refusing to render %d redirect rules", len(d.Redirects))
	}
	for _, r := range d.Redirects {
		if err := r.check(); err != nil {
			return err
		}
	}
	return nil
}

// nginxAuthEntry is a line of the Nginx maps: a regular expression of the
// path, with the password file ("" for none) and the sign-in's name.
type nginxAuthEntry struct{ Re, File, Realm string }

// NginxAuthMap is the map of a website's password files by path, longest
// folder first, exceptions before their folder. It is nil for "/" alone,
// which keeps the lines older versions wrote.
func (d vhostData) NginxAuthMap() []nginxAuthEntry {
	if len(d.Protect) == 0 && len(d.AuthExcept) == 0 {
		return nil
	}
	var out []nginxAuthEntry
	for _, p := range d.Protect {
		for _, e := range p.Except {
			out = append(out, nginxAuthEntry{Re: "~*^" + reQuote(e) + "$", File: p.Fallback, Realm: p.FallbackRealm})
		}
		out = append(out, nginxAuthEntry{Re: "~*^" + reQuote(p.Path) + "(?:/|$)", File: p.File, Realm: p.Realm})
	}
	for _, e := range d.AuthExcept {
		out = append(out, nginxAuthEntry{Re: "~*^" + reQuote(e) + "$"})
	}
	return out
}

// apacheProtect is the <LocationMatch> of a protected folder.
type apacheProtect struct {
	Path, Regex, File, Realm string
}

// ApacheProtect returns the <LocationMatch> blocks of the protected
// folders, shortest first: Apache merges them in that order, so the
// longest folder's password file is the one asked for. "/" with exceptions
// is one of them; without, it stays in <Location /> (RootAuth).
func (d vhostData) ApacheProtect() []apacheProtect {
	var out []apacheProtect
	if d.AuthFile != "" && len(d.AuthExcept) > 0 {
		out = append(out, apacheProtect{Path: "/", Regex: "(?i)^/" + exceptLookahead("/", d.AuthExcept), File: d.AuthFile, Realm: rootRealm})
	}
	for i := len(d.Protect) - 1; i >= 0; i-- {
		p := d.Protect[i]
		re := "(?i)^" + reQuote(p.Path) + "(?:/|$)"
		if len(p.Except) > 0 {
			re = "(?i)^" + reQuote(p.Path) + "(?:/" + exceptLookahead(p.Path+"/", p.Except) + "|$)"
		}
		out = append(out, apacheProtect{Path: p.Path, Regex: re, File: p.File, Realm: p.Realm})
	}
	return out
}

// exceptLookahead is a negative lookahead of the exceptions, written
// after base, their common start.
func exceptLookahead(base string, except []string) string {
	alts := make([]string, len(except))
	for i, e := range except {
		alts[i] = reQuote(strings.TrimPrefix(e, base))
	}
	return "(?!(?:" + strings.Join(alts, "|") + ")$)"
}

// RootAuth is the password file of Apache's <Location />: "/" without
// exceptions.
func (d vhostData) RootAuth() string {
	if len(d.AuthExcept) > 0 {
		return ""
	}
	return d.AuthFile
}

// redirectRule is a redirect rule as the templates write it.
type redirectRule struct {
	Code int
	From string // for the comment
	// Nginx: NginxRe matches "$host $request_uri"; NginxTarget is the
	// Location, with $1 (the rest of the path) and the query string.
	NginxRe, NginxTarget string
	// NginxArgs: NginxTarget uses $panel_redirect_args ("&" and the query).
	NginxArgs bool
	// Apache and OpenLiteSpeed: HostRe matches %{HTTP_HOST} ("" for every
	// name), PathRe THE_REQUEST after the method; the targets are escaped
	// for each server (%1 is the rest of the path); QSA adds the request's
	// query string to the target's.
	HostRe, PathRe          string
	ApacheTarget, OLSTarget string
	QSA                     bool
}

// redirectFor turns a stored rule into what the templates write; a rule
// that fails the checks is left out.
func redirectFor(r store.RedirectRule) (redirectRule, bool) {
	from, ok := normalizeRedirectFrom(r.From, r.Prefix)
	t, ok2 := parseRedirectTo(r.To)
	if !ok || !ok2 || from != r.From || !slices.Contains(RedirectCodes, r.Code) ||
		(r.Host != "" && (len(r.Host) > 253 || !redirectHostRe.MatchString(r.Host))) {
		return redirectRule{}, false
	}
	x := redirectRule{Code: r.Code, From: r.From}
	rest := r.Prefix && r.Rest
	// To "/" with the rest: "/" and the rest without the slash it starts
	// with. A request's path may hold more slashes (/go//evil.example) or
	// backslashes (/go/\evil.example), which would make the Location
	// "//evil.example": another website for browsers. They are left out
	// of the rest, so the Location stays on the website (/evil.example).
	root := rest && rootTarget(t)
	if root && from == "/" {
		return redirectRule{}, false // a loop (checkRedirect refuses it)
	}
	if rest && !root && strings.HasSuffix(t.Path, "/") {
		t.Path = strings.TrimSuffix(t.Path, "/")
	}
	// The path: exact, or a prefix with what follows it (captured for the
	// rest). Nginx matches "host /path?query", Apache and OpenLiteSpeed
	// "/path?query HTTP/1.1" after the method.
	var nx, ap string
	switch {
	case !r.Prefix:
		nx, ap = reQuote(from)+`(?:\?|$)`, reQuote(from)+`(?:[\s?]|$)`
	case root:
		// \x5c is the backslash, written so that no configuration
		// format reads it as an escape.
		nx, ap = reQuote(from)+`(?:/[/\x5c]*([^?]*))?(?:\?|$)`, reQuote(from)+`(?:/[/\x5c]*([^\s?]*))?(?:[\s?]|$)`
	case from == "/" && rest:
		nx, ap = `(/[^?]*)`, `(/[^\s?]*)`
	case from == "/":
		nx, ap = `/`, `/`
	case rest:
		nx, ap = reQuote(from)+`(/[^?]*)?(?:\?|$)`, reQuote(from)+`(/[^\s?]*)?(?:[\s?]|$)`
	default:
		nx, ap = reQuote(from)+`(?:/[^?]*)?(?:\?|$)`, reQuote(from)+`(?:/[^\s?]*)?(?:[\s?]|$)`
	}
	host := `\S+`
	if r.Host != "" {
		host, x.HostRe = reQuote(r.Host), reQuote(r.Host)
	}
	x.NginxRe = "^" + host + " " + nx
	x.PathRe = ap
	b := t.base()
	// Nginx.
	nt := b
	if rest {
		nt += "$1"
	}
	switch {
	case t.HasQuery && r.KeepQuery:
		nt += "?" + t.Query + "$panel_redirect_args"
		x.NginxArgs = true
	case t.HasQuery:
		nt += "?" + t.Query
	case r.KeepQuery:
		nt += "$is_args$args"
	}
	x.NginxTarget = nt
	// Apache and OpenLiteSpeed: without a "?" the request's query string
	// follows; a "?" at the end drops it; QSA adds it to the target's.
	sub := func(esc func(string) string) string {
		s := esc(b)
		if rest {
			s += "%1"
		}
		switch {
		case t.HasQuery:
			s += "?" + esc(t.Query)
		case !r.KeepQuery:
			s += "?"
		}
		return s
	}
	x.ApacheTarget = sub(apacheRewriteEscape)
	x.OLSTarget = sub(olsRewriteEscape)
	x.QSA = t.HasQuery && r.KeepQuery
	return x, true
}

func apacheRewriteEscape(s string) string {
	return strings.NewReplacer("%", `\%`, "$", `\$`).Replace(s)
}

func olsRewriteEscape(s string) string {
	return strings.NewReplacer("%", `\%25`, "$", `\$`).Replace(s)
}

// nginxVarRe are the variables a rendered Nginx target may use.
var nginxVarRe = regexp.MustCompile(`\$(?:1|is_args\$args|panel_redirect_args)`)

func (x redirectRule) check() error {
	bad := fmt.Errorf("refusing to render the redirect rule for %q", x.From)
	for _, s := range []string{x.NginxRe, x.NginxTarget, x.HostRe, x.PathRe, x.ApacheTarget, x.OLSTarget, x.From} {
		if strings.ContainsAny(s, "\t\r\n\"'`;{}#<>") || strings.ContainsRune(s, 0) {
			return bad
		}
	}
	// One space in the Nginx expression (between the host and the path),
	// none elsewhere.
	if strings.Count(x.NginxRe, " ") != 1 || strings.ContainsRune(x.NginxTarget+x.HostRe+x.PathRe+x.ApacheTarget+x.OLSTarget+x.From, ' ') {
		return bad
	}
	if strings.Contains(nginxVarRe.ReplaceAllString(x.NginxTarget, ""), "$") || strings.Contains(x.NginxTarget, `\`) {
		return bad
	}
	if x.HostRe != "" && !redirectHostRe.MatchString(strings.ReplaceAll(x.HostRe, `\.`, ".")) {
		return bad
	}
	if !slices.Contains(RedirectCodes, x.Code) {
		return fmt.Errorf("refusing to render the redirect code %d", x.Code)
	}
	return nil
}

// RedirectArgs reports whether a Nginx rule needs $panel_redirect_args.
func (d vhostData) RedirectArgs() bool {
	for _, r := range d.Redirects {
		if r.NginxArgs {
			return true
		}
	}
	return false
}

// ---- OpenLiteSpeed ----

// olsProtect is a protected folder's context on OpenLiteSpeed.
type olsProtect struct {
	Path     string
	URI      string // "/p/", "/p" (a file) or "exp:^/p(?:/|$)"
	Location string
	Realm    string // the realm's name
	AuthName string
	// Proxy: the context forwards to the app ("app") or the address
	// ("upstream") instead of serving files.
	Proxy string
}

// olsExcept is an exception's context on OpenLiteSpeed: a regular
// expression of its exact path, where the realms of the folders around it
// do not reach (Realm: the next shorter folder's, if any).
type olsExcept struct {
	Path, Re, Location string
	Realm, AuthName    string
}

// olsRules works out the contexts of a website's protected folders on
// OpenLiteSpeed, from what its public folder holds now: an existing folder
// gets a context for that folder, a file one for the file, anything else
// (missing, or reached through a link) a context that asks for the
// password and then answers 404. Apps and reverse proxies get contexts
// that forward. Exceptions exist for existing files of existing folders
// only (a context whose file is missing breaks the virtual host).
func (m *Manager) olsRules(v *olsVhost) {
	var root *os.Root
	if v.Files && len(v.Protect)+len(v.AuthExcept) > 0 {
		if r, err := m.openDocRoot(v.Public); err == nil {
			root = r
			defer r.Close()
		}
	}
	// kind returns "dir", "file" or "" for a path below the public folder,
	// through real folders only.
	olsContexts(v, func(p string) string {
		if root == nil {
			return ""
		}
		parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
		for i := range parts {
			fi, err := root.Lstat(strings.Join(parts[:i+1], "/"))
			if err != nil {
				return ""
			}
			last := i == len(parts)-1
			switch {
			case fi.IsDir():
				if last {
					return "dir"
				}
			case last && fi.Mode().IsRegular():
				return "file"
			default:
				return ""
			}
		}
		return ""
	})
}

// olsContexts works out the contexts of olsRules; kind tells what a path
// is in the public folder ("dir", "file" or "").
func olsContexts(v *olsVhost, kind func(string) string) {
	v.OLSProtect, v.OLSExcept, v.OLSCaseGuard = nil, nil, nil
	if v.Disabled || v.RedirectURL != "" {
		return
	}
	for _, p := range v.Protect {
		c := olsProtect{Path: p.Path, Realm: p.OLSRealm, AuthName: p.Realm}
		switch {
		case v.ProxyPort != 0:
			c.Proxy = "app"
		case v.Upstream != nil:
			c.Proxy = "upstream"
		}
		k := ""
		if c.Proxy == "" {
			k = kind(p.Path)
		}
		switch k {
		case "dir":
			c.URI, c.Location = p.Path+"/", v.Public+p.Path+"/"
		case "file":
			c.URI, c.Location = p.Path, v.Public+p.Path
		default:
			c.URI, c.Location = "exp:^"+reQuote(p.Path)+"(?:/|$)", v.EmptyRoot+"/"
		}
		v.OLSProtect = append(v.OLSProtect, c)
		v.OLSCaseGuard = append(v.OLSCaseGuard, reQuote(p.Path))
		if k == "dir" {
			for _, e := range p.Except {
				if kind(e) == "file" {
					v.OLSExcept = append(v.OLSExcept, olsExcept{Path: e, Re: "^" + reQuote(e) + "$", Location: v.Public + e,
						Realm: p.FallbackOLSRealm, AuthName: p.FallbackRealm})
				}
			}
		}
	}
	if v.Files {
		for _, e := range v.AuthExcept {
			if kind(e) == "file" {
				v.OLSExcept = append(v.OLSExcept, olsExcept{Path: e, Re: "^" + reQuote(e) + "$", Location: v.Public + e})
			}
		}
	}
}

// checkOLSRules checks the contexts olsRules wrote.
func (v *olsVhost) checkOLSRules() error {
	for _, c := range v.OLSProtect {
		if q, ok := NormalizeProtectPath(c.Path); !ok || q != c.Path || c.Path == "/" {
			return fmt.Errorf("refusing to render the protected folder %q", c.Path)
		}
		uriOK := c.URI == c.Path+"/" || c.URI == c.Path || c.URI == "exp:^"+reQuote(c.Path)+"(?:/|$)"
		if !uriOK || c.Location == "" || !safePath(c.Location) || !olsRealmRe.MatchString(c.Realm) ||
			c.AuthName != rootRealm+" "+c.Path || (c.Proxy != "" && c.Proxy != "app" && c.Proxy != "upstream") {
			return fmt.Errorf("refusing to render the protected folder %q", c.Path)
		}
	}
	for _, e := range v.OLSExcept {
		if q, ok := NormalizeProtectPath(e.Path); !ok || q != e.Path || e.Re != "^"+reQuote(e.Path)+"$" ||
			e.Location != v.Public+e.Path || !safePath(e.Location) ||
			(e.Realm != "" && !olsRealmRe.MatchString(e.Realm)) || (e.Realm == "") != (e.AuthName == "") {
			return fmt.Errorf("refusing to render the exception %q", e.Path)
		}
		if e.AuthName != "" && e.AuthName != rootRealm {
			if q, ok := NormalizeProtectPath(strings.TrimPrefix(e.AuthName, rootRealm+" ")); !ok || e.AuthName != rootRealm+" "+q {
				return fmt.Errorf("refusing to render the exception %q", e.Path)
			}
		}
	}
	for _, g := range v.OLSCaseGuard {
		if q, ok := NormalizeProtectPath(strings.ReplaceAll(g, `\.`, ".")); !ok || reQuote(q) != g {
			return fmt.Errorf("refusing to render the folder %q", g)
		}
	}
	return nil
}

// olsUnderProtected reports whether a .htaccess context's folder is in a
// protected folder (other than "/"), where rewrite rules are off.
func olsUnderProtected(uri string, prot []protectRule) bool {
	p := strings.TrimSuffix(uri, "/")
	for _, f := range prot {
		if pathUnder(p, f.Path) {
			return true
		}
	}
	return false
}

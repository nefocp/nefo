package hosting

import (
	"context"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

// redirectRe allows absolute http(s) URLs without characters Nginx would
// interpret (quotes, spaces, semicolons, $, braces).
var redirectRe = regexp.MustCompile(`^https?://[a-z0-9.-]{1,253}(:[0-9]{1,5})?(/[A-Za-z0-9._~%/-]*)?$`)

var authUserRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// authFile is the password file of a website's folder "/" (before 0.28,
// the whole-site password's).
func (m *Manager) authFile(domain string) string {
	return filepath.Join(m.web().snippetDir(), "auth", domain+".htpasswd")
}

// Access are a site's access settings.
type Access struct {
	Disabled    bool
	RedirectURL string
	// AuthUser and AuthPassword are the whole-site password of older
	// versions, now the folder "/" (see webrules.go): nil leaves the
	// protected folders alone, "" removes "/", a name lets that user in to
	// "/" (the only user, if "/" had at most one) with AuthPassword, ""
	// keeping the user's current password.
	AuthUser     *string
	AuthPassword string
}

// SetAccess suspends or resumes a site, redirects it, or (for the API of
// older versions) protects it with a password. If the web server rejects
// the result, the old configuration is put back.
func (m *Manager) SetAccess(ctx context.Context, id int64, a Access) (*store.Site, error) {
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
	old := *site
	old.Aliases = slices.Clone(site.Aliases)

	a.RedirectURL = strings.TrimRight(strings.TrimSpace(a.RedirectURL), "/")
	if a.RedirectURL != "" && !redirectRe.MatchString(a.RedirectURL) {
		return nil, usererr.New("invalid_redirect")
	}
	site.Disabled, site.RedirectURL = a.Disabled, a.RedirectURL

	oldRules, err := m.store.SiteRules(ctx, id)
	if err != nil {
		return nil, err
	}
	rules := oldRules
	if a.AuthUser != nil {
		if rules, err = legacyRootAuth(oldRules, *a.AuthUser, a.AuthPassword); err != nil {
			return nil, err
		}
	}
	if err := m.applyRules(ctx, site, &old, oldRules, rules); err != nil {
		return nil, err
	}
	return site, nil
}

// legacyRootAuth applies the whole-site password of the API of older
// versions to the folder "/".
func legacyRootAuth(old *store.SiteRules, name, password string) (*store.SiteRules, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return withoutRoot(old), nil
	}
	if !authUserRe.MatchString(name) {
		return nil, usererr.New("invalid_auth_user")
	}
	users := rootUsers(old)
	if password == "" {
		for _, u := range users {
			if u.Name == name {
				return old, nil // unchanged
			}
		}
		// A new name for the only user keeps its password (as before 0.28).
		if len(users) == 1 {
			return withRootUser(old, store.AuthUser{Name: name, Hash: users[0].Hash}), nil
		}
		return nil, usererr.New("invalid_auth_password")
	}
	if len(password) < 8 || len(password) > 72 {
		return nil, usererr.New("invalid_auth_password")
	}
	h, err := authHash(password)
	if err != nil {
		return nil, err
	}
	return withRootUser(old, store.AuthUser{Name: name, Hash: h}), nil
}

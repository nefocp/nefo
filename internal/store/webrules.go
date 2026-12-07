package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// SiteRules are a website's password-protected folders and its redirect
// rules (see hosting/webrules.go, which checks them).
type SiteRules struct {
	SiteID    int64
	Protect   []ProtectedPath
	Redirects []RedirectRule
}

// ProtectedPath is a URL path that asks for a password: Path itself and
// everything below it ("/" is the whole website). Except are exact paths
// below it that stay open (WordPress's admin-ajax.php). Users hold bcrypt
// hashes, never a password. ID names the path for the API (a new path gets
// one), so that a renamed path keeps its users' passwords.
type ProtectedPath struct {
	ID     string     `json:"id"`
	Path   string     `json:"path"`
	Except []string   `json:"except,omitempty"`
	Users  []AuthUser `json:"users"`
}

// AuthUser is a user name with its bcrypt hash.
type AuthUser struct {
	Name string `json:"name"`
	Hash string `json:"hash"`
}

// RedirectRule sends the requests for one path (Prefix: and everything
// below it), on one of the website's names (Host, "" for all), to To: an
// http(s):// address or a path of the same website. Rest appends what
// follows a prefix; KeepQuery appends the request's query string. Code is
// 301, 302, 307 or 308.
type RedirectRule struct {
	From      string `json:"from"`
	Prefix    bool   `json:"prefix,omitempty"`
	Host      string `json:"host,omitempty"`
	To        string `json:"to"`
	Code      int    `json:"code"`
	KeepQuery bool   `json:"keep_query"`
	Rest      bool   `json:"rest,omitempty"`
}

// SiteRules returns a site's rules, none when it has none.
func (s *Store) SiteRules(ctx context.Context, siteID int64) (*SiteRules, error) {
	var prot, redir string
	err := s.db.QueryRowContext(ctx, `SELECT protect, redirects FROM site_rules WHERE site_id = ?`, siteID).Scan(&prot, &redir)
	if errors.Is(err, sql.ErrNoRows) {
		return &SiteRules{SiteID: siteID}, nil
	}
	if err != nil {
		return nil, err
	}
	r := &SiteRules{SiteID: siteID}
	if prot != "" {
		if err := json.Unmarshal([]byte(prot), &r.Protect); err != nil {
			return nil, fmt.Errorf("site %d: protected folders: %w", siteID, err)
		}
	}
	if redir != "" {
		if err := json.Unmarshal([]byte(redir), &r.Redirects); err != nil {
			return nil, fmt.Errorf("site %d: redirect rules: %w", siteID, err)
		}
	}
	return r, nil
}

// SetSiteRules saves a site's rules; a site without any loses its row.
func (s *Store) SetSiteRules(ctx context.Context, r *SiteRules) error {
	if len(r.Protect) == 0 && len(r.Redirects) == 0 {
		_, err := s.db.ExecContext(ctx, `DELETE FROM site_rules WHERE site_id = ?`, r.SiteID)
		return err
	}
	prot, redir := "", ""
	if len(r.Protect) > 0 {
		b, err := json.Marshal(r.Protect)
		if err != nil {
			return err
		}
		prot = string(b)
	}
	if len(r.Redirects) > 0 {
		b, err := json.Marshal(r.Redirects)
		if err != nil {
			return err
		}
		redir = string(b)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO site_rules (site_id, protect, redirects) VALUES (?, ?, ?)
		ON CONFLICT (site_id) DO UPDATE SET protect = excluded.protect, redirects = excluded.redirects`,
		r.SiteID, prot, redir)
	return err
}

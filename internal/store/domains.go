package store

import (
	"context"
	"strings"
	"time"
)

// DomainExpiry is the registration expiry of a registrable domain (such as
// example.com for www.example.com), looked up by RDAP (monitor/domains.go).
type DomainExpiry struct {
	Domain  string
	Expires time.Time // zero when unknown
	// Status is "ok" (Expires is set), "no_rdap" (the domain's registry has
	// no RDAP service), "not_found" (the registry does not know the
	// domain), "no_date" (it answered without an expiry date) or "error"
	// (the lookup failed: Error says why).
	Status    string
	Error     string
	CheckedAt time.Time
	// WarnedLevel is the last alert sent for this expiry: 30, 14, 7 or 1
	// days before it, -1 once expired, 0 for none; WarnedExpires the expiry
	// it was for (a renewed domain gets its alerts again for the new date).
	WarnedLevel   int
	WarnedExpires time.Time
}

// DomainExpiries returns every looked-up domain, by name.
func (s *Store) DomainExpiries(ctx context.Context) ([]*DomainExpiry, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT domain, expires, status, error, checked_at, warned_level, warned_expires FROM domain_expiry ORDER BY domain`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*DomainExpiry
	for rows.Next() {
		var d DomainExpiry
		var exp, checked, warnedExp int64
		if err := rows.Scan(&d.Domain, &exp, &d.Status, &d.Error, &checked, &d.WarnedLevel, &warnedExp); err != nil {
			return nil, err
		}
		d.Expires, d.CheckedAt, d.WarnedExpires = unixOrZero(exp), unixOrZero(checked), unixOrZero(warnedExp)
		out = append(out, &d)
	}
	return out, rows.Err()
}

// SaveDomainExpiry adds or replaces a domain's row.
func (s *Store) SaveDomainExpiry(ctx context.Context, d *DomainExpiry) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO domain_expiry (domain, expires, status, error, checked_at, warned_level, warned_expires)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		d.Domain, zeroOrUnix(d.Expires), d.Status, d.Error, zeroOrUnix(d.CheckedAt), d.WarnedLevel, zeroOrUnix(d.WarnedExpires))
	return err
}

// KeepDomainExpiries removes the rows of the domains not in keep (no
// website uses them any more, or they are all ignored).
func (s *Store) KeepDomainExpiries(ctx context.Context, keep []string) error {
	if len(keep) == 0 {
		_, err := s.db.ExecContext(ctx, `DELETE FROM domain_expiry`)
		return err
	}
	args := make([]any, len(keep))
	for i, d := range keep {
		args[i] = d
	}
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM domain_expiry WHERE domain NOT IN (?`+strings.Repeat(", ?", len(keep)-1)+`)`, args...)
	return err
}

// DomainIgnored returns the websites whose domains are not looked up.
func (s *Store) DomainIgnored(ctx context.Context) (map[int64]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT site_id FROM domain_ignore`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// SetDomainIgnored stops (or starts again) the lookups of a website's
// domains.
func (s *Store) SetDomainIgnored(ctx context.Context, siteID int64, ignore bool) error {
	var err error
	if ignore {
		_, err = s.db.ExecContext(ctx, `INSERT OR IGNORE INTO domain_ignore (site_id) VALUES (?)`, siteID)
	} else {
		_, err = s.db.ExecContext(ctx, `DELETE FROM domain_ignore WHERE site_id = ?`, siteID)
	}
	return err
}

// AuditSince returns the audit entries since t whose action is one of
// actions, newest first, at most limit.
func (s *Store) AuditSince(ctx context.Context, since time.Time, limit int, actions ...string) ([]AuditEntry, error) {
	if len(actions) == 0 {
		return nil, nil
	}
	args := []any{since.Unix()}
	for _, a := range actions {
		args = append(args, a)
	}
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, ts, username, action, ip, detail FROM audit_log WHERE ts >= ? AND action IN (?`+
			strings.Repeat(", ?", len(actions)-1)+`) ORDER BY ts DESC, id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		var ts int64
		if err := rows.Scan(&e.ID, &ts, &e.Username, &e.Action, &e.IP, &e.Detail); err != nil {
			return nil, err
		}
		e.Time = time.Unix(ts, 0)
		out = append(out, e)
	}
	return out, rows.Err()
}

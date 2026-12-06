package store

import (
	"context"
	"database/sql"
	"errors"
)

// SitePHP is a website's PHP-FPM timing settings (see hosting/phpslow.go).
type SitePHP struct {
	SiteID int64
	// SlowLog is request_slowlog_timeout in seconds: requests that run
	// longer get their stack trace in the website's slow log. 0 is off.
	SlowLog int
	// Terminate is request_terminate_timeout in seconds: PHP-FPM ends a
	// request that runs longer, whatever PHP's max_execution_time says
	// (that one does not count time spent waiting). 0 is no limit.
	Terminate int
}

// SitePHP returns a website's PHP-FPM timing settings (zero when it has
// none).
func (s *Store) SitePHP(ctx context.Context, siteID int64) (*SitePHP, error) {
	p := &SitePHP{SiteID: siteID}
	err := s.db.QueryRowContext(ctx, `SELECT slowlog, terminate FROM site_php WHERE site_id = ?`, siteID).
		Scan(&p.SlowLog, &p.Terminate)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	return p, nil
}

// SetSitePHP saves a website's PHP-FPM timing settings.
func (s *Store) SetSitePHP(ctx context.Context, p *SitePHP) error {
	if p.SlowLog == 0 && p.Terminate == 0 {
		_, err := s.db.ExecContext(ctx, `DELETE FROM site_php WHERE site_id = ?`, p.SiteID)
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO site_php (site_id, slowlog, terminate) VALUES (?, ?, ?)
		ON CONFLICT(site_id) DO UPDATE SET slowlog = excluded.slowlog, terminate = excluded.terminate`,
		p.SiteID, p.SlowLog, p.Terminate)
	return err
}

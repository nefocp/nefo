package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Daemon is a background program the panel keeps running as a website's
// Linux user, such as a queue worker ("php artisan queue:work").
type Daemon struct {
	ID      int64
	Name    string
	SiteID  int64
	Command string
	// Dir is the working folder, relative to the site's folder; "" is the
	// site's folder itself.
	Dir string
	// Env holds KEY=value lines.
	Env []string
	// Ports are the TCP ports it may listen on; it may listen on no other
	// (see internal/bindfilter).
	Ports []int
	// BindFilter is false for a program made before the panel had the
	// filter (0.26 and older) while the ports it listens on are not known:
	// it runs without the filter until the panel sees it running and
	// learns them (daemons.LearnPorts) or the administrator saves it.
	BindFilter bool
	Enabled    bool
	CreatedAt  time.Time
}

const daemonCols = `id, name, site_id, command, dir, env, enabled, created_at, ports`

func scanDaemon(row scanner) (*Daemon, error) {
	var d Daemon
	var env string
	var ports sql.NullString
	var created int64
	err := row.Scan(&d.ID, &d.Name, &d.SiteID, &d.Command, &d.Dir, &env, &d.Enabled, &created, &ports)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	d.Env = splitLines(env)
	d.Ports = splitPorts(ports.String)
	d.BindFilter = ports.Valid
	d.CreatedAt = time.Unix(created, 0)
	return &d, nil
}

// splitPorts reads "8080,8081".
func splitPorts(s string) []int {
	out := []int{}
	for _, f := range strings.Split(s, ",") {
		if p, err := strconv.Atoi(strings.TrimSpace(f)); err == nil && p > 0 && p <= 65535 {
			out = append(out, p)
		}
	}
	return out
}

// portsValue is the ports column: NULL while BindFilter is false.
func (d *Daemon) portsValue() any {
	if !d.BindFilter {
		return nil
	}
	return joinPorts(d.Ports)
}

func joinPorts(ports []int) string {
	s := make([]string, len(ports))
	for i, p := range ports {
		s[i] = strconv.Itoa(p)
	}
	return strings.Join(s, ",")
}

func splitLines(s string) []string {
	out := []string{}
	for _, l := range strings.Split(s, "\n") {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

func (s *Store) queryDaemons(ctx context.Context, where string, args ...any) ([]*Daemon, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+daemonCols+` FROM daemons `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Daemon{}
	for rows.Next() {
		d, err := scanDaemon(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ListDaemons returns all background programs.
func (s *Store) ListDaemons(ctx context.Context) ([]*Daemon, error) {
	return s.queryDaemons(ctx, "")
}

// DaemonsForSite returns the background programs of one website.
func (s *Store) DaemonsForSite(ctx context.Context, siteID int64) ([]*Daemon, error) {
	return s.queryDaemons(ctx, "WHERE site_id = ?", siteID)
}

// DaemonByID returns one background program.
func (s *Store) DaemonByID(ctx context.Context, id int64) (*Daemon, error) {
	return scanDaemon(s.db.QueryRowContext(ctx, `SELECT `+daemonCols+` FROM daemons WHERE id = ?`, id))
}

// SaveDaemon inserts (ID 0) or updates a background program.
func (s *Store) SaveDaemon(ctx context.Context, d *Daemon) error {
	env := strings.Join(d.Env, "\n")
	if d.ID == 0 {
		d.CreatedAt = time.Now()
		res, err := s.db.ExecContext(ctx,
			`INSERT INTO daemons (name, site_id, command, dir, env, enabled, created_at, ports) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			d.Name, d.SiteID, d.Command, d.Dir, env, boolInt(d.Enabled), d.CreatedAt.Unix(), d.portsValue())
		if err != nil {
			return err
		}
		d.ID, err = res.LastInsertId()
		return err
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE daemons SET name = ?, site_id = ?, command = ?, dir = ?, env = ?, enabled = ?, ports = ? WHERE id = ?`,
		d.Name, d.SiteID, d.Command, d.Dir, env, boolInt(d.Enabled), d.portsValue(), d.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteDaemon removes a background program.
func (s *Store) DeleteDaemon(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM daemons WHERE id = ?`, id)
	return err
}

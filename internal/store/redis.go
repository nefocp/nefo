package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// RedisUser is a website's own Redis account (see software/redissecure.go):
// a Redis ACL user that may only touch the keys starting with Prefix, in
// its own database DB. The row goes with its website (ON DELETE CASCADE).
type RedisUser struct {
	ID       int64
	SiteID   int64
	Username string
	// Password is kept so the administrator can look it up again, like a
	// database user's. Redis itself only gets its SHA-256.
	Password  string
	Prefix    string
	DB        int
	CreatedAt time.Time
}

const redisUserCols = `id, site_id, username, password, prefix, db, created_at`

func scanRedisUser(row scanner) (*RedisUser, error) {
	var u RedisUser
	var created int64
	err := row.Scan(&u.ID, &u.SiteID, &u.Username, &u.Password, &u.Prefix, &u.DB, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.CreatedAt = time.Unix(created, 0)
	return &u, nil
}

// CreateRedisUser stores a website's Redis account and sets its ID. It
// returns ErrConflict when the site, the name or the database already has
// one.
func (s *Store) CreateRedisUser(ctx context.Context, u *RedisUser) error {
	if u.CreatedAt.IsZero() {
		u.CreatedAt = time.Now()
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO redis_users (site_id, username, password, prefix, db, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		u.SiteID, u.Username, u.Password, u.Prefix, u.DB, u.CreatedAt.Unix())
	if isUniqueViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	u.ID, err = res.LastInsertId()
	return err
}

// ListRedisUsers returns every website's Redis account, by database.
func (s *Store) ListRedisUsers(ctx context.Context) ([]*RedisUser, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+redisUserCols+` FROM redis_users ORDER BY db, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*RedisUser{}
	for rows.Next() {
		u, err := scanRedisUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// RedisUserByID returns one account, or ErrNotFound.
func (s *Store) RedisUserByID(ctx context.Context, id int64) (*RedisUser, error) {
	return scanRedisUser(s.db.QueryRowContext(ctx, `SELECT `+redisUserCols+` FROM redis_users WHERE id = ?`, id))
}

// DeleteRedisUser removes an account's record.
func (s *Store) DeleteRedisUser(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM redis_users WHERE id = ?`, id)
	return err
}

package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// DockerRegistry is the credentials of a private Docker registry (see
// docker/registry.go): its host[:port], a user name and a password or
// token. Like the panel's other secrets, the secret is kept in the
// database file, which only root can read; the API answers its last
// characters only.
type DockerRegistry struct {
	ID        int64
	Host      string
	Username  string
	Secret    string
	CreatedAt time.Time
}

const registryCols = `id, host, username, secret, created_at`

func scanRegistry(row scanner) (*DockerRegistry, error) {
	var r DockerRegistry
	var created int64
	err := row.Scan(&r.ID, &r.Host, &r.Username, &r.Secret, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	r.CreatedAt = time.Unix(created, 0)
	return &r, nil
}

// DockerRegistries lists the registries, by host.
func (s *Store) DockerRegistries(ctx context.Context) ([]*DockerRegistry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+registryCols+` FROM docker_registries ORDER BY host`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*DockerRegistry{}
	for rows.Next() {
		r, err := scanRegistry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DockerRegistryByID returns one registry.
func (s *Store) DockerRegistryByID(ctx context.Context, id int64) (*DockerRegistry, error) {
	return scanRegistry(s.db.QueryRowContext(ctx, `SELECT `+registryCols+` FROM docker_registries WHERE id = ?`, id))
}

// CreateDockerRegistry adds a registry and sets its ID. A host that has
// credentials already is refused by the database (UNIQUE).
func (s *Store) CreateDockerRegistry(ctx context.Context, r *DockerRegistry) error {
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now()
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO docker_registries (host, username, secret, created_at) VALUES (?, ?, ?, ?)`,
		r.Host, r.Username, r.Secret, r.CreatedAt.Unix())
	if err != nil {
		return err
	}
	r.ID, err = res.LastInsertId()
	return err
}

// UpdateDockerRegistry saves a registry's host, user name and secret.
func (s *Store) UpdateDockerRegistry(ctx context.Context, r *DockerRegistry) error {
	res, err := s.db.ExecContext(ctx, `UPDATE docker_registries SET host = ?, username = ?, secret = ? WHERE id = ?`,
		r.Host, r.Username, r.Secret, r.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteDockerRegistry removes a registry's credentials.
func (s *Store) DeleteDockerRegistry(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM docker_registries WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

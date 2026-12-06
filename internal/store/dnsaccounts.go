package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// DNSAccount is an account at a DNS hosting provider (see internal/dnsprov
// and hosting/dnsaccounts.go): the provider's kind, a label the
// administrator chose, and the credentials, keyed as the provider names
// them. Like the panel's other secrets, the credentials are kept in the
// database file, which only root can read; the API never returns them.
type DNSAccount struct {
	ID          int64
	Provider    string
	Label       string
	Credentials map[string]string
	CreatedAt   time.Time
}

const dnsAccountCols = `id, provider, label, credentials, created_at`

// legacyCloudflareKey is the setting where versions before DNS provider
// accounts kept the Cloudflare API token. The migration copies it into the
// first account and leaves it, so that an older version started on this
// database (a downgrade) still finds the token. The account whose token it
// holds keeps it current: a new token is copied there, and removing the
// account removes the setting. Nothing else reads or writes it: the
// accounts are the only source of truth.
const legacyCloudflareKey = "cloudflare_token"

func scanDNSAccount(row scanner) (*DNSAccount, error) {
	var a DNSAccount
	var creds string
	var created int64
	err := row.Scan(&a.ID, &a.Provider, &a.Label, &creds, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(creds), &a.Credentials); err != nil {
		return nil, fmt.Errorf("DNS account %d: unreadable credentials: %w", a.ID, err)
	}
	a.CreatedAt = time.Unix(created, 0)
	return &a, nil
}

// DNSAccounts lists the DNS provider accounts, oldest first.
func (s *Store) DNSAccounts(ctx context.Context) ([]*DNSAccount, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+dnsAccountCols+` FROM dns_accounts ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*DNSAccount{}
	for rows.Next() {
		a, err := scanDNSAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// DNSAccountByID returns one account.
func (s *Store) DNSAccountByID(ctx context.Context, id int64) (*DNSAccount, error) {
	return scanDNSAccount(s.db.QueryRowContext(ctx, `SELECT `+dnsAccountCols+` FROM dns_accounts WHERE id = ?`, id))
}

// CreateDNSAccount adds an account and sets its ID.
func (s *Store) CreateDNSAccount(ctx context.Context, a *DNSAccount) error {
	creds, err := json.Marshal(a.Credentials)
	if err != nil {
		return err
	}
	if a.CreatedAt.IsZero() {
		a.CreatedAt = time.Now()
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO dns_accounts (provider, label, credentials, created_at) VALUES (?, ?, ?, ?)`,
		a.Provider, a.Label, string(creds), a.CreatedAt.Unix())
	if err != nil {
		return err
	}
	a.ID, err = res.LastInsertId()
	return err
}

// UpdateDNSAccount saves an account's label and credentials. When the
// account holds the token of the legacy setting, the setting gets the new
// token too.
func (s *Store) UpdateDNSAccount(ctx context.Context, a *DNSAccount) error {
	creds, err := json.Marshal(a.Credentials)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	old, err := scanDNSAccount(tx.QueryRowContext(ctx, `SELECT `+dnsAccountCols+` FROM dns_accounts WHERE id = ?`, a.ID))
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE dns_accounts SET label = ?, credentials = ? WHERE id = ?`, a.Label, string(creds), a.ID); err != nil {
		return err
	}
	if prev, next := old.Credentials["token"], a.Credentials["token"]; old.Provider == "cloudflare" && prev != "" && next != "" && next != prev {
		if _, err := tx.ExecContext(ctx, `UPDATE settings SET value = ? WHERE key = ? AND value = ?`, next, legacyCloudflareKey, prev); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteDNSAccount removes an account, and the legacy setting when it
// holds the account's token.
func (s *Store) DeleteDNSAccount(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	old, err := scanDNSAccount(tx.QueryRowContext(ctx, `SELECT `+dnsAccountCols+` FROM dns_accounts WHERE id = ?`, id))
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM dns_accounts WHERE id = ?`, id); err != nil {
		return err
	}
	if tok := old.Credentials["token"]; old.Provider == "cloudflare" && tok != "" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE key = ? AND value = ?`, legacyCloudflareKey, tok); err != nil {
			return err
		}
	}
	return tx.Commit()
}

package store

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
)

// A database from 0.26.0 with a Cloudflare API token: the token becomes
// the first DNS account, and the old setting stays for a downgrade.
func TestDNSAccountsMigration(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	i := migrationIndex(t, "IF NOT EXISTS dns_accounts")
	// The later migrations run again below: the schedules' every_hours and
	// the daemons' ports are undone here with it, and the site_php,
	// docker_registries and site_rules tables are created IF NOT EXISTS.
	if i != len(migrations)-6 || migrationIndex(t, "ADD COLUMN every_hours") != i+1 ||
		!strings.Contains(migrations[i+2], "IF NOT EXISTS site_php") || migrationIndex(t, "daemons ADD COLUMN ports") != i+3 ||
		!strings.Contains(migrations[i+4], "IF NOT EXISTS docker_registries") || !strings.Contains(migrations[i+5], "IF NOT EXISTS site_rules") {
		t.Fatalf("migration %d is not the last but five: undo the later ones in this test", i+1)
	}
	if _, err := st.db.Exec(`DROP TABLE dns_accounts;` + undoScheduleOptions + undoDaemonPorts + ` PRAGMA user_version = ` + strconv.Itoa(i)); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, "cloudflare_token", `tok"en-123`); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if st, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	accts, err := st.DNSAccounts(ctx)
	if err != nil || len(accts) != 1 {
		t.Fatalf("accounts %+v, %v", accts, err)
	}
	if a := accts[0]; a.Provider != "cloudflare" || a.Credentials["token"] != `tok"en-123` || a.Label != "" || a.CreatedAt.IsZero() {
		t.Fatalf("account %+v", a)
	}
	if v, _ := st.Setting(ctx, "cloudflare_token"); v != `tok"en-123` {
		t.Fatalf("setting: %q", v)
	}

	// Without a token: no account.
	dir2 := t.TempDir()
	st2, err := Open(dir2)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	if accts, err := st2.DNSAccounts(ctx); err != nil || len(accts) != 0 {
		t.Fatalf("fresh: %+v, %v", accts, err)
	}
}

// The legacy setting follows the account that holds its token, and only
// that account: a new token is copied, removing the account removes it.
func TestDNSAccountsLegacySetting(t *testing.T) {
	ctx := context.Background()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	setting := func() string { v, _ := st.Setting(ctx, "cloudflare_token"); return v }
	st.SetSetting(ctx, "cloudflare_token", "old-token")
	migrated := &DNSAccount{Provider: "cloudflare", Credentials: map[string]string{"token": "old-token"}}
	other := &DNSAccount{Provider: "cloudflare", Label: "Shop", Credentials: map[string]string{"token": "shop-token"}}
	do := &DNSAccount{Provider: "digitalocean", Credentials: map[string]string{"token": "old-token"}}
	for _, a := range []*DNSAccount{migrated, other, do} {
		if err := st.CreateDNSAccount(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	// A label change, another account's new token, a provider that is not
	// Cloudflare with the same token: the setting stays.
	migrated.Label = "Main"
	other.Credentials = map[string]string{"token": "shop-token-2"}
	do.Credentials = map[string]string{"token": "do-token"}
	for _, a := range []*DNSAccount{migrated, other, do} {
		if err := st.UpdateDNSAccount(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	if v := setting(); v != "old-token" {
		t.Fatalf("after other changes: %q", v)
	}
	// The migrated account's new token reaches the setting.
	migrated.Credentials = map[string]string{"token": "new-token"}
	if err := st.UpdateDNSAccount(ctx, migrated); err != nil || setting() != "new-token" {
		t.Fatalf("new token: %q %v", setting(), err)
	}
	// Removing another account leaves it; removing this one removes it.
	if err := st.DeleteDNSAccount(ctx, other.ID); err != nil || setting() != "new-token" {
		t.Fatalf("other removed: %q %v", setting(), err)
	}
	if err := st.DeleteDNSAccount(ctx, migrated.ID); err != nil || setting() != "" {
		t.Fatalf("migrated removed: %q %v", setting(), err)
	}
	// No setting (a new install): nothing is written.
	a := &DNSAccount{Provider: "cloudflare", Credentials: map[string]string{"token": "t1"}}
	st.CreateDNSAccount(ctx, a)
	a.Credentials = map[string]string{"token": "t2"}
	if err := st.UpdateDNSAccount(ctx, a); err != nil || setting() != "" {
		t.Fatalf("new install: %q %v", setting(), err)
	}
}

func TestDNSAccounts(t *testing.T) {
	ctx := context.Background()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a := &DNSAccount{Provider: "hetzner", Label: "Main", Credentials: map[string]string{"token": "abc"}}
	if err := st.CreateDNSAccount(ctx, a); err != nil || a.ID == 0 {
		t.Fatal(a, err)
	}
	a.Label, a.Credentials = "Other", map[string]string{"token": "def"}
	if err := st.UpdateDNSAccount(ctx, a); err != nil {
		t.Fatal(err)
	}
	got, err := st.DNSAccountByID(ctx, a.ID)
	if err != nil || got.Label != "Other" || got.Credentials["token"] != "def" || got.Provider != "hetzner" {
		t.Fatalf("%+v %v", got, err)
	}
	if err := st.DeleteDNSAccount(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DNSAccountByID(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := st.DeleteDNSAccount(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := st.UpdateDNSAccount(ctx, a); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if v, _ := st.Setting(ctx, "cloudflare_token"); v != "" {
		t.Fatalf("a Hetzner account wrote the legacy setting: %q", v)
	}
	// Unreadable credentials are an error, not an empty map.
	st.db.Exec(`INSERT INTO dns_accounts (provider, credentials, created_at) VALUES ('x', 'not json', 1)`)
	if _, err := st.DNSAccounts(ctx); err == nil || !strings.Contains(err.Error(), "unreadable") {
		t.Fatal(err)
	}
}

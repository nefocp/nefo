package store

import (
	"context"
	"reflect"
	"strconv"
	"testing"
)

const testHash = "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"

// A database from 0.27: the whole-site password becomes the protected
// folder "/" with its one user, and the old columns are emptied.
func TestSiteRulesMigration(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	i := migrationIndex(t, "IF NOT EXISTS site_rules")
	if i != len(migrations)-1 {
		t.Fatalf("migration %d is not the last: undo the later ones in this test", i+1)
	}
	locked := &Site{Domain: "locked.example.com", SysUser: "locked_example_com"}
	open := &Site{Domain: "open.example.com", SysUser: "open_example_com"}
	half := &Site{Domain: "half.example.com", SysUser: "half_example_com"}
	for _, s := range []*Site{locked, open, half} {
		if err := st.CreateSite(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.db.Exec(`DROP TABLE site_rules;
		UPDATE sites SET auth_user = 'guest', auth_hash = ? WHERE id = ?;
		UPDATE sites SET auth_user = 'nohash' WHERE id = ?;
		PRAGMA user_version = `+strconv.Itoa(i), testHash, locked.ID, half.ID); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if st, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	r, err := st.SiteRules(ctx, locked.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Protect) != 1 || len(r.Redirects) != 0 {
		t.Fatalf("rules %+v", r)
	}
	p := r.Protect[0]
	if p.Path != "/" || len(p.ID) != 8 || len(p.Except) != 0 || !reflect.DeepEqual(p.Users, []AuthUser{{Name: "guest", Hash: testHash}}) {
		t.Fatalf("folder %+v", p)
	}
	for _, s := range []*Site{open, half} {
		if r, err := st.SiteRules(ctx, s.ID); err != nil || len(r.Protect)+len(r.Redirects) != 0 {
			t.Fatalf("%s: %+v %v", s.Domain, r, err)
		}
	}
	var n int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM sites WHERE auth_user <> '' OR auth_hash <> ''`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("old columns kept: %d %v", n, err)
	}
}

func TestSiteRulesSaveAndDelete(t *testing.T) {
	ctx := context.Background()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	site := &Site{Domain: "r.example.com", SysUser: "r_example_com"}
	if err := st.CreateSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	want := &SiteRules{SiteID: site.ID,
		Protect: []ProtectedPath{{ID: "abc", Path: "/wp-admin", Except: []string{"/wp-admin/admin-ajax.php"},
			Users: []AuthUser{{Name: "a", Hash: testHash}, {Name: "b", Hash: testHash}}}},
		Redirects: []RedirectRule{{From: "/old", To: "/new", Code: 301, KeepQuery: true},
			{From: "/blog", Prefix: true, Rest: true, Host: "www.r.example.com", To: "https://blog.example.org", Code: 308}}}
	if err := st.SetSiteRules(ctx, want); err != nil {
		t.Fatal(err)
	}
	got, err := st.SiteRules(ctx, site.ID)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
	// Only redirects: the folders go.
	want.Protect = nil
	if err := st.SetSiteRules(ctx, want); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.SiteRules(ctx, site.ID); got.Protect != nil || len(got.Redirects) != 2 {
		t.Fatalf("got %+v", got)
	}
	// Nothing left: no row.
	if err := st.SetSiteRules(ctx, &SiteRules{SiteID: site.ID}); err != nil {
		t.Fatal(err)
	}
	var n int
	st.db.QueryRow(`SELECT COUNT(*) FROM site_rules`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d rows", n)
	}
	// Deleting the website deletes its rules.
	st.SetSiteRules(ctx, &SiteRules{SiteID: site.ID, Redirects: []RedirectRule{{From: "/x", To: "/y", Code: 302}}})
	if err := st.DeleteSite(ctx, site.ID); err != nil {
		t.Fatal(err)
	}
	st.db.QueryRow(`SELECT COUNT(*) FROM site_rules`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d rows after the website's deletion", n)
	}
}

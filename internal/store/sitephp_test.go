package store

import (
	"context"
	"testing"
)

func TestSitePHP(t *testing.T) {
	ctx := context.Background()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	site := &Site{Domain: "example.com", SysUser: "example_com", PHPVersion: "8.3"}
	if err := st.CreateSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	if p, err := st.SitePHP(ctx, site.ID); err != nil || p.SlowLog != 0 || p.Terminate != 0 {
		t.Fatalf("default %+v %v", p, err)
	}
	if err := st.SetSitePHP(ctx, &SitePHP{SiteID: site.ID, SlowLog: 5, Terminate: 120}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSitePHP(ctx, &SitePHP{SiteID: site.ID, SlowLog: 3, Terminate: 120}); err != nil {
		t.Fatal(err)
	}
	if p, _ := st.SitePHP(ctx, site.ID); p.SlowLog != 3 || p.Terminate != 120 {
		t.Fatalf("saved %+v", p)
	}
	var n int
	// Both off: no row left.
	st.SetSitePHP(ctx, &SitePHP{SiteID: site.ID})
	st.db.QueryRow(`SELECT COUNT(*) FROM site_php`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d rows", n)
	}
	// The row goes with its site.
	st.SetSitePHP(ctx, &SitePHP{SiteID: site.ID, SlowLog: 5})
	if err := st.DeleteSite(ctx, site.ID); err != nil {
		t.Fatal(err)
	}
	st.db.QueryRow(`SELECT COUNT(*) FROM site_php`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d rows after the site went", n)
	}
	// A site that does not exist gets none.
	if err := st.SetSitePHP(ctx, &SitePHP{SiteID: 999, SlowLog: 5}); err == nil {
		t.Fatal("saved for a missing site")
	}
}

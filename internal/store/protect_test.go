package store

import (
	"context"
	"testing"
)

// The Cloudflare setting is saved with the other protection settings, and
// saving those keeps it.
func TestSiteProtectCFRealIP(t *testing.T) {
	ctx := context.Background()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	site := &Site{Domain: "example.com", SysUser: "example_com"}
	if err := st.CreateSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	if p, err := st.SiteProtect(ctx, site.ID); err != nil || p.CFRealIP {
		t.Fatalf("default: %+v, %v", p, err)
	}
	if err := st.SetSiteProtect(ctx, &SiteProtect{SiteID: site.ID, CFRealIP: true}); err != nil {
		t.Fatal(err)
	}
	p, err := st.SiteProtect(ctx, site.ID)
	if err != nil || !p.CFRealIP {
		t.Fatalf("saved: %+v, %v", p, err)
	}
	p.GeoMode, p.GeoCountries = "block", []string{"CN"}
	if err := st.SetSiteProtect(ctx, p); err != nil {
		t.Fatal(err)
	}
	all, err := st.SiteProtects(ctx)
	if err != nil || len(all) != 1 || !all[0].CFRealIP || !all[0].GeoOn() {
		t.Fatalf("all: %+v, %v", all, err)
	}
	p.CFRealIP = false
	if err := st.SetSiteProtect(ctx, p); err != nil {
		t.Fatal(err)
	}
	if p, err := st.SiteProtect(ctx, site.ID); err != nil || p.CFRealIP || p.GeoMode != "block" {
		t.Fatalf("off: %+v, %v", p, err)
	}
}

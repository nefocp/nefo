package api

import (
	"context"
	"strconv"
	"testing"

	"github.com/nefocp/nefo/internal/store"
)

// The visitor's address from Cloudflare's proxy: the site JSON has the
// setting, and the route refuses before changing anything on a test machine
// (the panel cannot manage websites there, or no web server is set up).
func TestCloudflareIPRoute(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	site := &store.Site{Domain: "cf.example", SysUser: "cf_example"}
	if err := e.store.CreateSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	res, out := e.do(t, "GET", "/api/sites", nil, nil)
	sites, _ := out["sites"].([]any)
	if res.StatusCode != 200 || len(sites) != 1 {
		t.Fatalf("list: %d %v", res.StatusCode, out)
	}
	if v, ok := sites[0].(map[string]any)["cf_real_ip"]; !ok || v != false {
		t.Fatalf("cf_real_ip = %v (present %v)", v, ok)
	}
	if err := e.store.SetSiteProtect(ctx, &store.SiteProtect{SiteID: site.ID, CFRealIP: true}); err != nil {
		t.Fatal(err)
	}
	_, out = e.do(t, "GET", "/api/sites", nil, nil)
	sites, _ = out["sites"].([]any)
	if v := sites[0].(map[string]any)["cf_real_ip"]; v != true {
		t.Fatalf("cf_real_ip = %v after saving it", v)
	}

	path := "/api/sites/" + strconv.FormatInt(site.ID, 10) + "/cloudflare-ip"
	res, out = e.do(t, "PUT", path, map[string]bool{"enabled": false}, nil)
	if res.StatusCode != 409 || (out["error"] != "unsupported" && out["error"] != "stack_not_ready") {
		t.Fatalf("PUT: %d %v", res.StatusCode, out)
	}
	if p, _ := e.store.SiteProtect(ctx, site.ID); !p.CFRealIP {
		t.Fatal("changed by a refused request")
	}
	for _, p := range []string{"/api/sites/x/cloudflare-ip", "/api/sites/0/cloudflare-ip"} {
		if res, _ := e.do(t, "PUT", p, map[string]bool{"enabled": true}, nil); res.StatusCode != 404 {
			t.Errorf("PUT %s: %d, want 404", p, res.StatusCode)
		}
	}
}

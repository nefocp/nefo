package seccheck

import (
	"context"
	"testing"
)

func TestDefiners(t *testing.T) {
	dir := t.TempDir()
	env := goodEnv(t, dir)
	f := goodFacts(dir)
	f.Definers = []Definer{
		{DB: "shop", Kind: "procedure", Name: "grab", Definer: "root@localhost"},
		{DB: "shop", Kind: "trigger", Name: "t1", Definer: "root@localhost", Manual: true},
		{DB: "blog", Kind: "view", Name: "v", Definer: "shop@localhost"},
	}
	rep := Run(context.Background(), f, env)
	by := map[string]Finding{}
	for _, x := range rep.Findings {
		by[x.ID] = x
	}
	shop, blog := by["db_foreign_definer:shop"], by["db_foreign_definer:blog"]
	if len(rep.Findings) != 2 || shop.Severity != Warning || blog.Severity != Warning {
		t.Fatalf("findings %v", ids(rep))
	}
	if p := shop.Params; p["db"] != "shop" || p["n"] != "2" || p["objects"] != "procedure grab (root@localhost), trigger t1 (root@localhost)" {
		t.Errorf("params %v", p)
	}
	if shop.Extra["manual"] != "1" || shop.Fix == nil || shop.Fix.Page != "databases" || shop.Fix.Query["definers"] != "1" {
		t.Errorf("extra %v, fix %+v", shop.Extra, shop.Fix)
	}
	if Title(shop) != "2 stored programs or views of database shop run as another account" {
		t.Errorf("title %q", Title(shop))
	}
	// Another object changes the hash, so an accepted finding comes back.
	before := shop.Hash
	f.Definers = append(f.Definers, Definer{DB: "shop", Kind: "event", Name: "e", Definer: "root@localhost"})
	rep = Run(context.Background(), f, env)
	for _, x := range rep.Findings {
		if x.ID == "db_foreign_definer:shop" && x.Hash == before {
			t.Error("same hash with another object")
		}
	}

	// None: passed; no database server: skipped.
	f.Definers = []Definer{}
	rep = Run(context.Background(), f, env)
	if len(rep.Findings) != 0 || !contains(rep.Passed, "db_definers") {
		t.Errorf("passed %v, findings %v", rep.Passed, ids(rep))
	}
	f.Definers = nil
	rep = Run(context.Background(), f, env)
	if !contains(rep.Skipped, "db_definers") {
		t.Errorf("skipped %v", rep.Skipped)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

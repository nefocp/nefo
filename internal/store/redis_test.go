package store

import (
	"context"
	"errors"
	"testing"
)

func TestRedisUsers(t *testing.T) {
	ctx := context.Background()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a := &Site{Domain: "a.test", SysUser: "a_test", PHPVersion: "8.3"}
	b := &Site{Domain: "b.test", SysUser: "b_test", PHPVersion: "8.3"}
	for _, s := range []*Site{a, b} {
		if err := st.CreateSite(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	ua := &RedisUser{SiteID: a.ID, Username: "a_test", Password: "pa", Prefix: "a_test:", DB: 5}
	ub := &RedisUser{SiteID: b.ID, Username: "b_test", Password: "pb", Prefix: "b_test:", DB: 2}
	for _, u := range []*RedisUser{ua, ub} {
		if err := st.CreateRedisUser(ctx, u); err != nil || u.ID == 0 {
			t.Fatal(u, err)
		}
	}
	// One account per website, per name and per database.
	for _, u := range []*RedisUser{
		{SiteID: a.ID, Username: "x", Password: "p", Prefix: "x:", DB: 7},
		{SiteID: 999, Username: "a_test", Password: "p", Prefix: "x:", DB: 8},
		{SiteID: 999, Username: "y", Password: "p", Prefix: "y:", DB: 2},
	} {
		if err := st.CreateRedisUser(ctx, u); !errors.Is(err, ErrConflict) {
			t.Errorf("%+v: %v", u, err)
		}
	}
	list, err := st.ListRedisUsers(ctx)
	if err != nil || len(list) != 2 || list[0].Username != "b_test" || list[1].DB != 5 || list[1].Password != "pa" {
		t.Fatalf("list: %+v %v", list, err)
	}
	if got, err := st.RedisUserByID(ctx, ua.ID); err != nil || got.Prefix != "a_test:" || got.SiteID != a.ID || got.CreatedAt.IsZero() {
		t.Fatalf("by id: %+v %v", got, err)
	}
	if _, err := st.RedisUserByID(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	// The account goes with its website.
	if err := st.DeleteSite(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := st.ListRedisUsers(ctx); len(list) != 1 || list[0].ID != ub.ID {
		t.Fatalf("after deleting the site: %+v", list)
	}
	if err := st.DeleteRedisUser(ctx, ub.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := st.ListRedisUsers(ctx); len(list) != 0 {
		t.Fatalf("after delete: %+v", list)
	}
}

package main

import (
	"context"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/auth"
	"github.com/nefocp/nefo/internal/store"
)

// "nefo reset-password" revokes the account's API keys unless
// -keep-api-keys, and signs out every session.
func TestResetPasswordRevokesKeys(t *testing.T) {
	auth.UseFastHashesForTests()
	ctx := context.Background()
	for _, keep := range []bool{false, true} {
		st, err := store.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		h, _ := auth.HashPassword("an old long password")
		id, err := st.CreateUser(ctx, "admin", h)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"one", "two"} {
			if err := st.CreateAPIKey(ctx, &store.APIKey{UserID: id, Name: name, Prefix: name, Hash: name, Access: store.APIKeyFull}, 20); err != nil {
				t.Fatal(err)
			}
		}
		now := time.Now()
		if err := st.CreateSession(ctx, &store.Session{TokenHash: "s", UserID: id, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		res, err := resetPassword(ctx, st, "admin", false, keep)
		if err != nil {
			t.Fatal(err)
		}
		keys, _ := st.APIKeys(ctx)
		u, _ := st.UserByName(ctx, "admin")
		switch {
		case !auth.CheckPassword(u.PasswordHash, res.password):
			t.Errorf("keep=%v: the new password does not work", keep)
		case keep && (len(keys) != 2 || res.revoked != 0):
			t.Errorf("-keep-api-keys: %d keys left, %d revoked", len(keys), res.revoked)
		case !keep && (len(keys) != 0 || res.revoked != 2):
			t.Errorf("default: %d keys left, %d revoked", len(keys), res.revoked)
		}
		if _, err := st.ValidSession(ctx, "s", now); err == nil {
			t.Errorf("keep=%v: the session is still valid", keep)
		}
		entries, _ := st.RecentAudit(ctx, 5)
		if len(entries) == 0 || entries[0].Action != "password_reset" || (!keep && entries[0].Detail != "all sessions signed out; 2 API keys revoked") {
			t.Errorf("keep=%v: audit %+v", keep, entries)
		}
	}
	if _, err := resetPassword(ctx, mustStore(t), "nobody", false, false); err == nil {
		t.Error("an unknown account was reset")
	}
}

func mustStore(t *testing.T) *store.Store {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

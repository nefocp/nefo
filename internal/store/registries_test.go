package store

import (
	"context"
	"errors"
	"testing"
)

func TestDockerRegistries(t *testing.T) {
	ctx := context.Background()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if list, err := st.DockerRegistries(ctx); err != nil || len(list) != 0 {
		t.Fatalf("empty: %v %v", list, err)
	}
	a := &DockerRegistry{Host: "ghcr.io", Username: "me", Secret: "ghp_secret"}
	b := &DockerRegistry{Host: "docker.io", Username: "you", Secret: "dckr_pat_x"}
	for _, r := range []*DockerRegistry{a, b} {
		if err := st.CreateDockerRegistry(ctx, r); err != nil || r.ID == 0 {
			t.Fatal(r, err)
		}
	}
	if err := st.CreateDockerRegistry(ctx, &DockerRegistry{Host: "ghcr.io", Username: "x", Secret: "y"}); err == nil {
		t.Error("a second entry for the same host")
	}
	list, err := st.DockerRegistries(ctx)
	if err != nil || len(list) != 2 || list[0].Host != "docker.io" || list[1].Secret != "ghp_secret" {
		t.Fatalf("list: %+v %v", list, err)
	}
	a.Username, a.Secret = "me2", "new"
	if err := st.UpdateDockerRegistry(ctx, a); err != nil {
		t.Fatal(err)
	}
	if got, err := st.DockerRegistryByID(ctx, a.ID); err != nil || got.Username != "me2" || got.Secret != "new" || got.CreatedAt.IsZero() {
		t.Fatalf("updated: %+v %v", got, err)
	}
	if err := st.DeleteDockerRegistry(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DockerRegistryByID(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted: %v", err)
	}
	if err := st.DeleteDockerRegistry(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted twice: %v", err)
	}
	if err := st.UpdateDockerRegistry(ctx, a); !errors.Is(err, ErrNotFound) {
		t.Errorf("update of a deleted one: %v", err)
	}
}

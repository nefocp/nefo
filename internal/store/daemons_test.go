package store

import (
	"context"
	"slices"
	"testing"
)

// A background program's ports, and whether it has the bind filter: NULL
// (BindFilter false) for one made before migration 34, "" for none.
func TestDaemonPorts(t *testing.T) {
	ctx := context.Background()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	site := &Site{Domain: "q.example.com", SysUser: "q_example_com"}
	if err := st.CreateSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	// As 0.26 left it: no ports column value.
	if _, err := st.db.ExecContext(ctx, `INSERT INTO daemons (name, site_id, command, created_at) VALUES ('old', ?, 'x', 1)`, site.ID); err != nil {
		t.Fatal(err)
	}
	list, err := st.ListDaemons(ctx)
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	old := list[0]
	if old.BindFilter || len(old.Ports) != 0 {
		t.Fatalf("old program: %+v", old)
	}
	none := &Daemon{Name: "worker", SiteID: site.ID, Command: "x", BindFilter: true, Enabled: true}
	ws := &Daemon{Name: "ws", SiteID: site.ID, Command: "x", BindFilter: true, Ports: []int{8080, 6001}, Enabled: true}
	for _, d := range []*Daemon{none, ws} {
		if err := st.SaveDaemon(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := st.DaemonByID(ctx, none.ID)
	if !got.BindFilter || len(got.Ports) != 0 {
		t.Fatalf("no ports: %+v", got)
	}
	got, _ = st.DaemonByID(ctx, ws.ID)
	if !got.BindFilter || !slices.Equal(got.Ports, []int{8080, 6001}) {
		t.Fatalf("ports: %+v", got)
	}
	old.BindFilter, old.Ports = true, []int{3001}
	if err := st.SaveDaemon(ctx, old); err != nil {
		t.Fatal(err)
	}
	got, _ = st.DaemonByID(ctx, old.ID)
	if !got.BindFilter || !slices.Equal(got.Ports, []int{3001}) {
		t.Fatalf("learned: %+v", got)
	}
}

package daemons

import (
	"context"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/bindfilter"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

func withFilter(t *testing.T, s bindfilter.Status) {
	t.Helper()
	old := bindfilter.Current()
	bindfilter.Set(s)
	t.Cleanup(func() { bindfilter.Set(old) })
	bindfilter.SetExe("/usr/local/bin/nefo")
}

// A program may listen on the ports it was given, and on no other: its
// unit attaches the filter allowing them before it starts.
func TestPortsAndFilter(t *testing.T) {
	m, _, st := newTest(t)
	ctx := context.Background()
	withFilter(t, bindfilter.Status{Working: true})
	var checked []int64
	m.SetPortCheck(func(_ context.Context, port int, id int64) error {
		checked = append(checked, id)
		if port == 3000 {
			return usererr.New("app_port_taken", "node.example")
		}
		return nil
	})
	d, err := m.Create(ctx, Request{Name: "ws", SiteID: 1, Command: "php artisan reverb:start", Ports: []int{8080, 8080, 6001}})
	if err != nil {
		t.Fatal(err)
	}
	if got := st.daemons[d.ID]; !got.BindFilter || !slices.Equal(got.Ports, []int{6001, 8080}) {
		t.Fatalf("stored %+v", got)
	}
	unit := read(t, m.unitPath(d.ID))
	if !strings.Contains(unit, "\nExecStartPre=-+/usr/local/bin/nefo bindfilter attach 6001 8080\nExecStart=") {
		t.Fatalf("unit:\n%s", unit)
	}
	if !slices.Equal(checked, []int64{0, 0}) {
		t.Fatalf("checked for %v", checked)
	}
	// A queue worker: no port at all.
	q, err := m.Create(ctx, Request{Name: "queue", SiteID: 1, Command: "php artisan queue:work"})
	if err != nil {
		t.Fatal(err)
	}
	if unit := read(t, m.unitPath(q.ID)); !strings.Contains(unit, "\nExecStartPre=-+/usr/local/bin/nefo bindfilter attach\nExecStart=") {
		t.Fatalf("unit:\n%s", unit)
	}
	for _, c := range []struct {
		ports []int
		want  string
	}{
		{[]int{80}, "invalid_daemon_port"},
		{[]int{0}, "invalid_daemon_port"},
		{[]int{70000}, "invalid_daemon_port"},
		{[]int{3000}, "app_port_taken"},
		{[]int{2001, 2002, 2003, 2004, 2005, 2006, 2007, 2008, 2009}, "too_many_daemon_ports"},
	} {
		if _, err := m.Create(ctx, Request{Name: "x", SiteID: 1, Command: "x", Ports: c.ports}); code(err) != c.want {
			t.Errorf("%v: %v, want %s", c.ports, err, c.want)
		}
	}
	checked = nil
	if _, err := m.Update(ctx, d.ID, Request{Name: "ws", SiteID: 1, Command: "x", Ports: []int{6002}}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(checked, []int64{d.ID}) {
		t.Fatalf("checked for %v", checked)
	}
	list, _ := m.List(ctx)
	if len(list) != 2 || !slices.Equal(list[0].Ports, []int{6002}) || list[0].PortsPending {
		t.Fatalf("%+v", list)
	}
	// Without the filter on this server: no line, the program runs as before.
	withFilter(t, bindfilter.Status{Reason: bindfilter.ReasonSystemd})
	if changed, err := m.Refresh(ctx); err != nil || !changed {
		t.Fatal(changed, err)
	}
	if unit := read(t, m.unitPath(d.ID)); strings.Contains(unit, "ExecStartPre") {
		t.Fatalf("unit:\n%s", unit)
	}
	units, _ := m.BindUnits(ctx)
	if len(units) != 2 || !slices.Equal(units[Unit(d.ID)], []int{6002}) {
		t.Fatal(units)
	}
}

const runningLong = "ActiveState=active\nSubState=running\nControlGroup=/system.slice/panel-daemon-1.service\nActiveEnterTimestampMonotonic=5000000\n"

// A program made before the filter keeps running without it until the
// panel has seen it run for a while; then it may keep the ports it
// listens on, those that no other program has.
func TestLearnPorts(t *testing.T) {
	m, r, st := newTest(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	withFilter(t, bindfilter.Status{Working: true})
	m.SetPortCheck(func(_ context.Context, port int, _ int64) error {
		if port == 3000 {
			return usererr.New("app_port_taken", "node.example")
		}
		return nil
	})
	m.listening = func(cg string) ([]int, error) {
		if cg != "/system.slice/panel-daemon-1.service" {
			t.Errorf("control group %q", cg)
		}
		return []int{22, 3000, 6001}, nil
	}
	up := 10 * time.Second
	m.uptime = func() (time.Duration, error) { return up, nil }

	// As 0.26 left it: installed, no ports, no filter.
	old := &store.Daemon{Name: "reverb", SiteID: 1, Command: "php artisan reverb:start", Enabled: true}
	st.SaveDaemon(ctx, old)
	os.WriteFile(m.unitPath(old.ID), []byte(m.unit(old, st.sites[1])), 0o644)
	if strings.Contains(read(t, m.unitPath(old.ID)), "ExecStartPre") {
		t.Fatal("a program without known ports got the filter")
	}
	if p, _ := m.Pending(ctx); !slices.Equal(p, []string{"reverb"}) {
		t.Fatal(p)
	}
	if units, _ := m.BindUnits(ctx); len(units) != 0 {
		t.Fatal(units)
	}

	for _, c := range []struct {
		show string
		up   time.Duration
	}{
		{"ActiveState=inactive\nSubState=dead\nControlGroup=\nActiveEnterTimestampMonotonic=0\n", time.Hour},
		{"ActiveState=activating\nSubState=auto-restart\nControlGroup=/system.slice/panel-daemon-1.service\nActiveEnterTimestampMonotonic=5000000\n", time.Hour},
		{runningLong, 10 * time.Second}, // started 5 s ago: may not listen yet
	} {
		r.outputs["systemctl show"], up = c.show, c.up
		if n, err := m.LearnPorts(ctx, log); err != nil || n != 0 || st.daemons[old.ID].BindFilter {
			t.Fatalf("%q: learned %d %v", c.show, n, err)
		}
	}
	r.outputs["systemctl show"], up = runningLong, 2*time.Minute
	if n, err := m.LearnPorts(ctx, log); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	got := st.daemons[old.ID]
	if !got.BindFilter || !slices.Equal(got.Ports, []int{6001}) {
		t.Fatalf("%+v", got)
	}
	if p, _ := m.Pending(ctx); len(p) != 0 {
		t.Fatal(p)
	}
	if changed, err := m.Refresh(ctx); err != nil || !changed {
		t.Fatal(changed, err)
	}
	if unit := read(t, m.unitPath(old.ID)); !strings.Contains(unit, "ExecStartPre=-+/usr/local/bin/nefo bindfilter attach 6001\n") {
		t.Fatalf("unit:\n%s", unit)
	}
	if n, _ := m.LearnPorts(ctx, log); n != 0 {
		t.Fatal("learned twice")
	}
}

// Saving a program made before the filter keeps the ports it listens on.
func TestUpdateKeepsListeningPorts(t *testing.T) {
	m, r, st := newTest(t)
	ctx := context.Background()
	withFilter(t, bindfilter.Status{Working: true})
	m.listening = func(string) ([]int, error) { return []int{6001}, nil }
	m.uptime = func() (time.Duration, error) { return time.Hour, nil }
	r.outputs["systemctl show"] = runningLong
	old := &store.Daemon{Name: "reverb", SiteID: 1, Command: "x", Enabled: true}
	st.SaveDaemon(ctx, old)
	d, err := m.Update(ctx, old.ID, Request{Name: "reverb", SiteID: 1, Command: "x", Ports: []int{8080}})
	if err != nil {
		t.Fatal(err)
	}
	if !d.BindFilter || !slices.Equal(d.Ports, []int{6001, 8080}) {
		t.Fatalf("%+v", d)
	}
}

// A program made before the filter, stopped, changed without ports (the
// form leaves them out while the field is empty): it stays without the
// filter until the panel sees it run; changed with ports, it gets them.
func TestUpdateLegacyStopped(t *testing.T) {
	m, r, st := newTest(t)
	ctx := context.Background()
	withFilter(t, bindfilter.Status{Working: true})
	m.listening = func(string) ([]int, error) { return nil, nil }
	m.uptime = func() (time.Duration, error) { return time.Hour, nil }
	r.outputs["systemctl show"] = "ActiveState=inactive\nSubState=dead\nControlGroup=\nActiveEnterTimestampMonotonic=0\n"
	old := &store.Daemon{Name: "reverb", SiteID: 1, Command: "x", Enabled: false}
	st.SaveDaemon(ctx, old)
	off := false
	d, err := m.Update(ctx, old.ID, Request{Name: "reverb", SiteID: 1, Command: "y", Enabled: &off})
	if err != nil || d.BindFilter || d.Ports != nil {
		t.Fatalf("%+v %v", d, err)
	}
	if got := st.daemons[old.ID]; got.BindFilter || got.Ports != nil || got.Command != "y" {
		t.Fatalf("stored %+v", got)
	}
	if strings.Contains(read(t, m.unitPath(old.ID)), "ExecStartPre") {
		t.Fatal("the unit got the filter")
	}
	d, err = m.Update(ctx, old.ID, Request{Name: "reverb", SiteID: 1, Command: "y", Ports: []int{8080}, Enabled: &off})
	if err != nil || !d.BindFilter || !slices.Equal(d.Ports, []int{8080}) {
		t.Fatalf("%+v %v", d, err)
	}
}

// An API client that leaves the ports out of a change keeps them.
func TestUpdateWithoutPorts(t *testing.T) {
	m, _, _ := newTest(t)
	ctx := context.Background()
	withFilter(t, bindfilter.Status{Working: true})
	d, err := m.Create(ctx, Request{Name: "ws", SiteID: 1, Command: "x", Ports: []int{6001}})
	if err != nil {
		t.Fatal(err)
	}
	if d, err = m.Update(ctx, d.ID, Request{Name: "ws", SiteID: 1, Command: "y"}); err != nil || !slices.Equal(d.Ports, []int{6001}) {
		t.Fatal(d, err)
	}
	if d, err = m.Update(ctx, d.ID, Request{Name: "ws", SiteID: 1, Command: "y", Ports: []int{}}); err != nil || len(d.Ports) != 0 {
		t.Fatal(d, err)
	}
}

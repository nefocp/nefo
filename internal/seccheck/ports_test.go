package seccheck

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func findingsOf(rep *Report, check string) []Finding {
	var out []Finding
	for _, f := range rep.Findings {
		if f.Check == check {
			out = append(out, f)
		}
	}
	return out
}

// The bind filter: a warning when it does not work on this server (with
// the reason), or when units that run website code run without it; a
// note for background programs that still wait for their ports.
func TestSitePorts(t *testing.T) {
	dir := t.TempDir()
	env := goodEnv(t, dir)

	f := goodFacts(dir)
	f.BindFilter = &BindFilter{Reason: "bpf", Detail: "load the bind filter: operation not permitted"}
	rep := Run(context.Background(), f, env)
	off := findingsOf(rep, "bind_filter_off")
	if len(off) != 1 || off[0].Severity != Warning || off[0].Params["reason"] != "bpf" || off[0].Extra["detail"] == "" {
		t.Fatalf("filter off: %+v", rep.Findings)
	}
	if got := Title(off[0]); got != "website code can listen on other programs' ports (bpf)" {
		t.Fatalf("title %q", got)
	}

	f = goodFacts(dir)
	f.BindFilter = &BindFilter{Working: true, Unfiltered: []string{"atd.service", "php8.3-fpm.service"}, Pending: []string{"reverb"}}
	rep = Run(context.Background(), f, env)
	units := findingsOf(rep, "bind_filter_units")
	if len(units) != 1 || units[0].Severity != Warning || units[0].Extra["units"] != "atd.service, php8.3-fpm.service" || units[0].Fix.Page != "services" {
		t.Fatalf("units: %+v", rep.Findings)
	}
	pending := findingsOf(rep, "bind_filter_pending")
	if len(pending) != 1 || pending[0].Severity != Info || pending[0].Extra["programs"] != "reverb" || pending[0].Fix.Page != "daemons" {
		t.Fatalf("pending: %+v", rep.Findings)
	}
	// Another unit without it is a new finding (its hash changes).
	f.BindFilter.Unfiltered = append(f.BindFilter.Unfiltered, "cron.service")
	rep2 := Run(context.Background(), f, env)
	if findingsOf(rep2, "bind_filter_units")[0].Hash == units[0].Hash {
		t.Fatal("hash did not change with the units")
	}

	// The slice of website users' cron jobs every few seconds is reported
	// with the units (the same finding, the check count stays).
	f = goodFacts(dir)
	f.BindFilter = &BindFilter{Working: true, Unfiltered: []string{"system-panelcron.slice"}}
	rep = Run(context.Background(), f, env)
	if u := findingsOf(rep, "bind_filter_units"); len(u) != 1 || u[0].Extra["units"] != "system-panelcron.slice" || u[0].Params["n"] != "1" {
		t.Fatalf("slice: %+v", rep.Findings)
	}

	// A website without PHP or an app whose user has cron jobs every few
	// seconds: still looked at.
	f = goodFacts(dir)
	f.Sites[0].PHP = false
	f.BindFilter = &BindFilter{Working: true, CronJobs: true, Unfiltered: []string{"system-panelcron.slice"}}
	rep = Run(context.Background(), f, env)
	if u := findingsOf(rep, "bind_filter_units"); len(u) != 1 || slices.Contains(rep.Skipped, "site_ports") {
		t.Fatalf("static site with jobs: %+v, skipped %v", rep.Findings, rep.Skipped)
	}

	// No website runs code: nothing to keep apart.
	f = goodFacts(dir)
	f.BindFilter = &BindFilter{Reason: "systemd"}
	f.Sites[0].PHP = false
	rep = Run(context.Background(), f, env)
	if len(findingsOf(rep, "bind_filter_off")) != 0 || !slices.Contains(rep.Skipped, "site_ports") {
		t.Fatalf("static sites: %+v, skipped %v", rep.Findings, rep.Skipped)
	}
	// Not looked at (not a systemd server).
	f = goodFacts(dir)
	f.BindFilter = nil
	rep = Run(context.Background(), f, env)
	if !slices.Contains(rep.Skipped, "site_ports") {
		t.Fatalf("skipped %v", rep.Skipped)
	}
}

// net.ipv4.ip_unprivileged_port_start below 1024: a warning, or a note
// when the bind filter keeps website code off those ports anyway.
func TestUnprivilegedPorts(t *testing.T) {
	dir := t.TempDir()
	env := goodEnv(t, dir)
	for _, c := range []struct {
		value   string
		working bool
		check   string
		sev     string
	}{
		{"1024\n", false, "", ""},
		{"2048\n", false, "", ""},
		{"80\n", false, "unpriv_ports", Warning},
		{"0\n", true, "unpriv_ports_filtered", Info},
	} {
		if err := os.WriteFile(env.UnprivPorts, []byte(c.value), 0o644); err != nil {
			t.Fatal(err)
		}
		f := goodFacts(dir)
		f.BindFilter.Working = c.working
		if !c.working {
			f.BindFilter.Reason = "systemd"
		}
		rep := Run(context.Background(), f, env)
		var got []Finding
		for _, fd := range rep.Findings {
			if fd.ID == "unpriv_ports" {
				got = append(got, fd)
			}
		}
		if c.check == "" {
			if len(got) != 0 || !slices.Contains(rep.Passed, "unprivileged_ports") {
				t.Fatalf("%q: %+v", c.value, got)
			}
			continue
		}
		if len(got) != 1 || got[0].Check != c.check || got[0].Severity != c.sev || got[0].Params["start"] == "" {
			t.Fatalf("%q: %+v", c.value, got)
		}
	}
	// Units without the filter: website code could take them after all.
	if err := os.WriteFile(env.UnprivPorts, []byte("0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := goodFacts(dir)
	f.BindFilter.Unfiltered = []string{"php8.3-fpm.service"}
	rep := Run(context.Background(), f, env)
	if g := findingsOf(rep, "unpriv_ports"); len(g) != 1 || g[0].Severity != Warning {
		t.Fatalf("unfiltered units: %+v", rep.Findings)
	}
	// A kernel without the setting.
	env.UnprivPorts = filepath.Join(dir, "missing")
	rep = Run(context.Background(), goodFacts(dir), env)
	if !slices.Contains(rep.Skipped, "unprivileged_ports") {
		t.Fatalf("skipped %v", rep.Skipped)
	}
}

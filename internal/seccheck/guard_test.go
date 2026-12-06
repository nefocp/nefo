package seccheck

import (
	"context"
	"slices"
	"testing"

	"github.com/nefocp/nefo/internal/security"
)

// Country blocking that is on but not in the kernel is a warning; off, the
// check does not apply.
func TestCountryBlockLoaded(t *testing.T) {
	dir := t.TempDir()
	env := goodEnv(t, dir)

	f := goodFacts(dir)
	f.Guard.CountryLoaded = false
	rep := Run(context.Background(), f, env)
	got := findingsOf(rep, "country_block_unloaded")
	if len(got) != 1 || got[0].Severity != Warning || got[0].Fix.Page != "firewall" || got[0].Fix.Query["tab"] != "country" {
		t.Fatalf("not loaded: %+v", rep.Findings)
	}
	if Title(got[0]) != "country blocking is on, but its rules are not loaded" {
		t.Fatalf("title %q", Title(got[0]))
	}

	f.Guard = &Guard{CountryOn: false}
	rep = Run(context.Background(), f, env)
	if len(rep.Findings) != 0 || !slices.Contains(rep.Skipped, "country_block") || !slices.Contains(rep.Skipped, "port_forwards") {
		t.Fatalf("off: findings %v, skipped %v", ids(rep), rep.Skipped)
	}
}

// A forward to a database, a cache or a similar service is a warning, one
// for each forward; forwards to other ports are fine.
func TestForwardTargets(t *testing.T) {
	dir := t.TempDir()
	env := goodEnv(t, dir)

	f := goodFacts(dir)
	f.Guard.Forwards = []security.Forward{
		{ID: 1, Proto: "tcp", Port: 2223, ToAddr: "10.0.0.5", ToPort: 22},
		{ID: 2, Proto: "tcp", Port: 13306, ToPort: 3306},
		{ID: 3, Proto: "tcp", Port: 6380, ToAddr: "10.0.0.7", ToPort: 6379},
		{ID: 4, Proto: "udp", Port: 11211, ToAddr: "10.0.0.8", ToPort: 11211},
		{ID: 5, Proto: "tcp", Port: 8080, ToPort: 80},
	}
	for _, p := range []int{3306, 5432, 6379, 11211, 27017, 9200, 9000} {
		if security.ServiceName(p) == "" {
			t.Fatalf("port %d is not a sensitive service", p)
		}
	}
	rep := Run(context.Background(), f, env)
	want := []string{"forward_service:11211/udp=warning", "forward_service:13306/tcp=warning", "forward_service:6380/tcp=warning"}
	if got := ids(rep); !slices.Equal(got, want) {
		t.Fatalf("findings %v, want %v", got, want)
	}
	by := map[string]Finding{}
	for _, x := range rep.Findings {
		by[x.ID] = x
	}
	local, remote := by["forward_service:13306/tcp"], by["forward_service:6380/tcp"]
	if local.Params["service"] != "MySQL/MariaDB" || local.Params["to_addr"] != "" || local.Params["to_port"] != "3306" ||
		local.Fix.Page != "firewall" || local.Fix.Query["tab"] != "fwd" {
		t.Fatalf("local: %+v", local)
	}
	if remote.Params["to_addr"] != "10.0.0.7" || Title(remote) != "port 6380/tcp is forwarded to Redis (port 6379)" {
		t.Fatalf("remote: %+v %q", remote, Title(remote))
	}
	// Another target is a new finding (an accepted one comes back).
	f.Guard.Forwards[2].ToAddr = "10.0.0.9"
	rep2 := Run(context.Background(), f, env)
	for _, x := range rep2.Findings {
		if x.ID == remote.ID && x.Hash == remote.Hash {
			t.Fatal("hash did not change with the target")
		}
	}

	// No forwards: the check does not apply.
	f.Guard.Forwards = nil
	rep = Run(context.Background(), f, env)
	if len(rep.Findings) != 0 || !slices.Contains(rep.Skipped, "port_forwards") || slices.Contains(rep.Skipped, "country_block") {
		t.Fatalf("none: findings %v, skipped %v", ids(rep), rep.Skipped)
	}
}

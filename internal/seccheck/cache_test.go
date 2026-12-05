package seccheck

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nefocp/nefo/internal/procs"
)

func noACL(string) (string, error) { return "", errors.New("no aclfile") }

func TestRedisPasswordACLFile(t *testing.T) {
	acl := func(content string) func(string) (string, error) {
		return func(p string) (string, error) {
			if p != "/etc/redis/users.acl" {
				t.Errorf("read %s", p)
			}
			return content, nil
		}
	}
	panel := "user default on #" + "aa" + " ~* &* +@all -@admin -@dangerous\nuser panel on #bb ~* &* +@all\n"
	for _, tc := range []struct {
		conf, acl string
		want      bool
	}{
		// The panel's users file: the default user has a password.
		{"aclfile /etc/redis/users.acl\n", panel, true},
		// requirepass is ignored once there is an aclfile.
		{"requirepass x\naclfile /etc/redis/users.acl\n", "user site on #cc ~site:* +@all\n", false},
		{"aclfile \"/etc/redis/users.acl\"\n", "user default on nopass ~* +@all\n", false},
		{"aclfile /etc/redis/users.acl\n", "user default off ~* +@all\n", true},
		{"aclfile /etc/redis/users.acl\n", "user default on >pw ~* +@all\n", true},
		// 0.25.0's CONFIG REWRITE line.
		{"user default on nopass sanitize-payload ~* &* +@all\n", "", false},
		{"user default on nopass ~* +@all\nrequirepass later\n", "", true},
		{"user default reset on nopass ~* +@all\n", "", false},
		{"user default reset\n", "", true},
	} {
		if got := redisPassword(tc.conf, acl(tc.acl)); got != tc.want {
			t.Errorf("%q + %q: %v", tc.conf, tc.acl, got)
		}
	}
	// An aclfile that can't be read: Redis would not start; no finding.
	if !redisPassword("aclfile /etc/redis/users.acl\n", noACL) {
		t.Error("unreadable aclfile")
	}
}

// sharedFacts is a server with Redis (no password) and Memcached on
// 127.0.0.1, and the given websites.
func sharedFacts(dir string, sites ...Site) *Facts {
	f := goodFacts(dir)
	f.Sites = sites
	return f
}

func TestCachesSharedByWebsites(t *testing.T) {
	dir := t.TempDir()
	env := goodEnv(t, dir)
	write(t, env.RedisConf, "bind 127.0.0.1 ::1\nuser default on nopass ~* &* +@all\n", 0o640)
	site := func(id int64, domain string, php, proxy bool) Site {
		return Site{ID: id, Domain: domain, Dir: filepath.Join(dir, "www", domain), PHP: php, Proxy: proxy}
	}
	find := func(rep *Report, id string) *Finding {
		for i := range rep.Findings {
			if rep.Findings[i].ID == id {
				return &rep.Findings[i]
			}
		}
		return nil
	}
	// One website that runs PHP, two static ones: a note for Redis,
	// nothing for Memcached.
	rep := Run(context.Background(), sharedFacts(dir, site(1, "a.test", true, false), site(2, "b.test", false, false), site(3, "c.test", false, false)), env)
	if f := find(rep, "redis_no_password"); f == nil || f.Severity != Info || f.Params["where"] != "local" || f.Extra != nil {
		t.Fatalf("one site: %+v", f)
	}
	if find(rep, "memcached_shared") != nil || !slices.Contains(rep.Passed, "memcached_shared") {
		t.Fatalf("memcached with one site: %v %v", ids(rep), rep.Passed)
	}
	info := find(rep, "redis_no_password").Hash

	// A PHP site and an app site: both warn, with the number of websites.
	rep = Run(context.Background(), sharedFacts(dir, site(1, "a.test", true, false), site(2, "app.test", false, true)), env)
	f := find(rep, "redis_no_password")
	if f == nil || f.Severity != Warning || f.Extra["sites"] != "2" || f.Params["where"] != "local" {
		t.Fatalf("two sites: %+v", f)
	}
	if f.Hash == info {
		t.Error("an accepted note must come back as a warning")
	}
	m := find(rep, "memcached_shared")
	if m == nil || m.Severity != Warning || m.Extra["sites"] != "2" || m.Fix.Page != "databases" || m.Fix.Query["tab"] != "memcached" {
		t.Fatalf("memcached: %+v", m)
	}
	if got := Title(*m); got != "Memcached is shared by 2 websites" {
		t.Errorf("title %q", got)
	}
	// The number of websites is not part of the hash: an accepted warning
	// stays accepted when a website is added.
	rep3 := Run(context.Background(), sharedFacts(dir, site(1, "a.test", true, false), site(2, "app.test", false, true), site(3, "c.test", true, false)), env)
	if find(rep3, "memcached_shared").Hash != m.Hash || find(rep3, "redis_no_password").Hash != f.Hash {
		t.Error("hash changed with the number of websites")
	}

	// With the panel's users file, Redis passes.
	write(t, filepath.Join(dir, "users.acl"), "user default on #aa ~* +@all\n", 0o640)
	write(t, env.RedisConf, "bind 127.0.0.1 ::1\naclfile "+filepath.Join(dir, "users.acl")+"\n", 0o640)
	rep = Run(context.Background(), sharedFacts(dir, site(1, "a.test", true, false), site(2, "b.test", true, false)), env)
	if find(rep, "redis_no_password") != nil || !slices.Contains(rep.Passed, "redis_password") {
		t.Fatalf("secured: %v", ids(rep))
	}

	// No Memcached running: the check does not apply.
	facts := sharedFacts(dir, site(1, "a.test", true, false), site(2, "b.test", true, false))
	facts.Ports = slices.DeleteFunc(facts.Ports, func(p procs.Port) bool { return p.Process == "memcached" })
	rep = Run(context.Background(), facts, env)
	if !slices.Contains(rep.Skipped, "memcached_shared") {
		t.Fatalf("no memcached: skipped %v", rep.Skipped)
	}

	// A public Redis without a password stays as it was (warning or critical).
	facts = sharedFacts(dir, site(1, "a.test", true, false), site(2, "b.test", true, false))
	facts.Ports = append(facts.Ports, procs.Port{Proto: "tcp", Address: "0.0.0.0", Port: 6379, Process: "redis-server"})
	write(t, env.RedisConf, "bind 0.0.0.0\n", 0o640)
	rep = Run(context.Background(), facts, env)
	if f := find(rep, "redis_no_password"); f == nil || f.Params["where"] != "public" || f.Extra != nil {
		t.Fatalf("public: %+v", f)
	}
}

// Two app sites and Redis without a password on 127.0.0.1: a warning
// (0.25.0 gave a note). Written with 0.25.0's types only, to run against it.
func TestRedisSharedByApps(t *testing.T) {
	dir := t.TempDir()
	env := goodEnv(t, dir)
	write(t, env.RedisConf, "bind 127.0.0.1 ::1\n", 0o640)
	f := goodFacts(dir)
	f.Sites = []Site{{ID: 1, Domain: "a.test", Dir: filepath.Join(dir, "a"), Proxy: true}, {ID: 2, Domain: "b.test", Dir: filepath.Join(dir, "b"), Proxy: true}}
	rep := Run(context.Background(), f, env)
	for _, x := range rep.Findings {
		if x.ID == "redis_no_password" {
			if x.Severity != Warning {
				t.Fatalf("severity %v, want a warning", x.Severity)
			}
			return
		}
	}
	t.Fatalf("no finding: %v", ids(rep))
}

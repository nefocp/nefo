package software

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/redisui"
	"github.com/nefocp/nefo/internal/store"
)

func TestRedisRulesPerVersion(t *testing.T) {
	site := &store.RedisUser{Username: "shop_test", Password: "pw", Prefix: "shop_test:", DB: 3}
	h := sha256Hex("pw")
	for _, tc := range []struct {
		v                   redisVersion
		dflt, panel, siteRl string
	}{
		{redisVersion{6, 0},
			"on #H ~* +@all -@admin -@dangerous +flushdb +flushall +info +keys +sort +client|setname +client|getname +client|id",
			"on #H ~* +@all",
			"on #H ~shop_test:* +@all -@admin -@dangerous -@pubsub -select +select|3 +flushdb +info +client|setname +client|getname +client|id"},
		{redisVersion{7, 0},
			"on #H ~* &* +@all -@admin -@dangerous +flushdb +flushall +info +keys +sort +sort_ro +client|setname +client|getname +client|id",
			"on #H ~* &* +@all",
			"on #H ~shop_test:* resetchannels +@all -@admin -@dangerous -@pubsub -function -select +select|3 +flushdb +info +client|setname +client|getname +client|id"},
		{redisVersion{8, 0},
			"on #H ~* &* +@all -@admin -@dangerous +flushdb +flushall +info +keys +sort +sort_ro +client|setname +client|getname +client|id",
			"on #H ~* &* +@all",
			"on #H ~shop_test:* resetchannels +@all -@admin -@dangerous -@pubsub -function -select +select|3 +flushdb +info +client|setname +client|getname +client|id"},
		// A later Redis may drop "+select|3": no FLUSHDB then.
		{redisVersion{9, 0},
			"on #H ~* &* +@all -@admin -@dangerous +flushdb +flushall +info +keys +sort +sort_ro +client|setname +client|getname +client|id",
			"on #H ~* &* +@all",
			"on #H ~shop_test:* resetchannels +@all -@admin -@dangerous -@pubsub -function +info +client|setname +client|getname +client|id"},
	} {
		r := func(s string) string { return strings.ReplaceAll(s, "#H", "#"+h) }
		if got := strings.Join(redisDefaultRules(tc.v, h), " "); got != r(tc.dflt) {
			t.Errorf("%v default:\n%s\nwant\n%s", tc.v, got, r(tc.dflt))
		}
		if got := strings.Join(redisPanelRules(tc.v, h), " "); got != r(tc.panel) {
			t.Errorf("%v panel: %s", tc.v, got)
		}
		if got := strings.Join(redisSiteRules(tc.v, site), " "); got != r(tc.siteRl) {
			t.Errorf("%v site:\n%s\nwant\n%s", tc.v, got, r(tc.siteRl))
		}
	}
	file := string(redisUsersFile(redisVersion{7, 0}, "aa", "bb", []*store.RedisUser{site}))
	lines := strings.Split(strings.TrimSpace(file), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "user default on #aa ~* &* ") || lines[1] != "user panel on #bb ~* &* +@all" ||
		!strings.HasPrefix(lines[2], "user shop_test on #"+h+" ~shop_test:* ") {
		t.Fatalf("users file:\n%s", file)
	}
	if redisGlob("a*b?[c]\\") != `a\*b\?\[c\]\\` {
		t.Error(redisGlob("a*b?[c]\\"))
	}
	for s, want := range map[string]redisVersion{"Redis server v=6.0.16 sha=00000000:0": {6, 0}, "Redis server v=8.0.5 sha=0": {8, 0},
		"Valkey server v=8.1.1 sha=0": {8, 1}} {
		if v, ok := parseRedisVersion(s); !ok || v != want {
			t.Errorf("%q: %v", s, v)
		}
	}
}

// The end of Debian's redis.conf on a server installed by 0.25.0: CONFIG
// REWRITE added the memory limit and the default user without a password.
const redisConf025 = `bind 127.0.0.1 -::1
port 6379
# requirepass foobared
# unixsocket /run/redis/redis-server.sock
# unixsocketperm 700
supervised systemd
maxmemory 64mb
maxmemory-policy allkeys-lru
user default on nopass sanitize-payload ~* &* +@all
`

func TestSecuredRedisConf(t *testing.T) {
	sandbox(t)
	acl := redisACLPath()
	out := string(securedRedisConf([]byte(redisConf025), true, nil))
	want := strings.Replace(redisConf025, "user default on nopass", redisOff+"user default on nopass", 1) +
		"\n" + redisBlockStart + "\naclfile " + acl + "\nunixsocket " + redisSocket + "\nunixsocketperm 770\n" + redisBlockEnd + "\n"
	if out != want {
		t.Fatalf("secured:\n%s\nwant\n%s", out, want)
	}
	st := parseRedisConf([]byte(out))
	if !st.block || st.aclFile != acl || st.defaultUser != nil || st.unixSocket != "" || st.blocker() != nil || st.requirePass != "" {
		t.Fatalf("parsed: %+v", st)
	}
	// Securing again changes nothing.
	if again := string(securedRedisConf([]byte(out), true, nil)); again != out {
		t.Fatalf("not idempotent:\n%s", again)
	}
	// A new installation's memory limit replaces Debian's line; an
	// administrator's own socket is kept; requirepass becomes a comment.
	in := "requirepass \"old pw\"\nmaxmemory 1gb\nunixsocket /var/run/redis/redis.sock\n"
	out = string(securedRedisConf([]byte(in), false, []string{"maxmemory 64mb", "maxmemory-policy allkeys-lru"}))
	want = redisOff + "requirepass \"old pw\"\n" + redisOff + "maxmemory 1gb\nunixsocket /var/run/redis/redis.sock\n\nmaxmemory 64mb\nmaxmemory-policy allkeys-lru\n\n" +
		redisBlockStart + "\naclfile " + acl + "\n" + redisBlockEnd + "\n"
	if out != want {
		t.Fatalf("with extra:\n%s\nwant\n%s", out, want)
	}
	if st := parseRedisConf([]byte(out)); st.unixSocket != "/var/run/redis/redis.sock" || st.requirePass != "" {
		t.Fatalf("parsed: %+v", st)
	}
	// Installing again: the same lines stay, nothing is added twice.
	if again := string(securedRedisConf([]byte(out), false, []string{"maxmemory 64mb", "maxmemory-policy allkeys-lru"})); again != out {
		t.Fatalf("installing again:\n%s", again)
	}
	// Another memory limit replaces the panel's.
	if other := string(securedRedisConf([]byte(out), false, []string{"maxmemory 128mb", "maxmemory-policy allkeys-lru"})); !strings.Contains(other,
		redisOff+"maxmemory 64mb\nmaxmemory-policy allkeys-lru\n\nmaxmemory 128mb\n\n"+redisBlockStart) {
		t.Fatalf("new limit:\n%s", other)
	}

	// Users of the administrator's own, or another aclfile: left alone.
	for conf, detail := range map[string]string{
		"user alice on >x ~* +@all\n":            "alice",
		"aclfile /etc/redis/mine.acl\n":          "/etc/redis/mine.acl",
		"user default off\n":                     "default off",
		"user default on nopass\nuser bob off\n": "bob",
	} {
		if err := parseRedisConf([]byte(conf)).blocker(); code(err) != "redis_acl_custom:"+detail {
			t.Errorf("%q: %v", conf, err)
		}
	}
	for conf, want := range map[string]bool{"requirepass x\n": true, redisConf025: false, "user default on >pw ~*\n": true,
		"user default on #" + strings.Repeat("a", 64) + "\n": true, "requirepass x\nuser default on nopass\n": false} {
		if got := parseRedisConf([]byte(conf)).password(); got != want {
			t.Errorf("password %q: %v", conf, got)
		}
	}
}

// fakeRedisACL is a Redis on a Unix socket that knows its users from the
// users file the panel writes: AUTH, PING, ACL LOAD, INFO keyspace,
// SELECT and FLUSHDB.
type fakeRedisACL struct {
	ln   net.Listener
	mu   sync.Mutex
	cmds []string
	keys map[int]int // keys per database
}

func newFakeRedisACL(t *testing.T, sock string) *fakeRedisACL {
	t.Helper()
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skipf("no Unix sockets here: %v", err)
	}
	f := &fakeRedisACL{ln: ln, keys: map[int]int{}}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f
}

func (f *fakeRedisACL) commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.cmds...)
}

// users reads the users file: name -> password hash.
func fakeUsers() map[string]string {
	b, _ := os.ReadFile(redisACLPath())
	out := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		for _, r := range f {
			if len(f) > 2 && strings.HasPrefix(r, "#") {
				out[f[1]] = r[1:]
			}
		}
	}
	return out
}

func (f *fakeRedisACL) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	authed, db := false, 0
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		n, _ := strconv.Atoi(strings.TrimSpace(line[1:]))
		var args []string
		for range n {
			r.ReadString('\n')
			a, _ := r.ReadString('\n')
			args = append(args, strings.TrimRight(a, "\r\n"))
		}
		f.mu.Lock()
		if strings.ToUpper(args[0]) == "AUTH" {
			f.cmds = append(f.cmds, "AUTH "+args[1])
		} else {
			f.cmds = append(f.cmds, strings.Join(args, " "))
		}
		f.mu.Unlock()
		reply := "+OK\r\n"
		switch cmd := strings.ToUpper(args[0]); {
		case cmd == "AUTH":
			if len(args) == 3 && fakeUsers()[args[1]] == sha256Hex(args[2]) {
				authed = true
			} else {
				reply = "-WRONGPASS invalid username-password pair or user is disabled.\r\n"
			}
		case !authed:
			reply = "-NOAUTH Authentication required.\r\n"
		case cmd == "PING":
			reply = "+PONG\r\n"
		case cmd == "SELECT":
			db, _ = strconv.Atoi(args[1])
		case cmd == "FLUSHDB":
			f.mu.Lock()
			delete(f.keys, db)
			f.mu.Unlock()
		case cmd == "INFO":
			var b strings.Builder
			b.WriteString("# Keyspace\r\n")
			f.mu.Lock()
			for d, k := range f.keys {
				fmt.Fprintf(&b, "db%d:keys=%d,expires=0,avg_ttl=0\r\n", d, k)
			}
			f.mu.Unlock()
			reply = fmt.Sprintf("$%d\r\n%s\r\n", b.Len(), b.String())
		}
		c.Write([]byte(reply))
	}
}

// redisSandbox is sandbox() with an installed Redis 7.0 whose redis.conf is
// conf, and a fake Redis on the socket the panel will configure.
func redisSandbox(t *testing.T, conf string) (*Manager, *fakeRunner, *store.Store, *fakeRedisACL) {
	t.Helper()
	sandbox(t)
	m, f, st := newTestManager(t)
	touch(t, redisBin)
	f.answers[redisBin+" --version"] = "Redis server v=7.0.15 sha=00000000:0 malloc=jemalloc-5.3.0 bits=64\n"
	os.MkdirAll(filepath.Dir(redisConfPath), 0o750)
	if err := os.WriteFile(redisConfPath, []byte(conf), 0o640); err != nil {
		t.Fatal(err)
	}
	// A short path: Unix socket names are limited to about 100 bytes.
	dir, err := os.MkdirTemp("", "rs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	oldSock, oldWait := redisSocket, redisWait
	redisSocket, redisWait = filepath.Join(dir, "r.sock"), 2*time.Second
	redisTestChecks = func(c *redisui.Client) {
		c.SetChecks(func(string) error { return nil }, func(net.Conn) error { return nil })
	}
	t.Cleanup(func() { redisSocket, redisWait, redisTestChecks = oldSock, oldWait, nil })
	return m, f, st, newFakeRedisACL(t, redisSocket)
}

type recLog struct{ lines []string }

func (l *recLog) Write(p []byte) (int, error) { return len(p), nil }
func (l *recLog) Logf(format string, args ...any) {
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

func TestSecureRedisAndWebsiteAccess(t *testing.T) {
	m, f, st, fake := redisSandbox(t, redisConf025)
	ctx := context.Background()

	// Before: Redis without a password, not managed, the browser signs in
	// as nobody.
	s0, err := m.RedisStatus(ctx)
	if err != nil || !s0.Installed || s0.Managed || s0.Password || s0.Blocked != "" || s0.Version != "7.0" || !s0.OwnDB {
		t.Fatalf("before: %+v %v", s0, err)
	}
	if _, err := m.CreateRedisAccess(ctx, 1); code(err) != "redis_not_secured:" {
		t.Fatalf("access before securing: %v", err)
	}

	lg := &recLog{}
	if err := m.SecureRedis(ctx, lg); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(f.cmds, "|"), "systemctl restart redis-server") {
		t.Fatalf("no restart: %q", f.cmds)
	}
	if !strings.Contains(strings.Join(lg.lines, "\n"), "must now sign in") {
		t.Errorf("log: %q", lg.lines)
	}
	panelPW, _ := st.Setting(ctx, setRedisPanel)
	shared, _ := st.Setting(ctx, setRedisShared)
	hash, _ := st.Setting(ctx, setRedisSharedHash)
	if len(panelPW) != 40 || len(shared) != 32 || hash != sha256Hex(shared) {
		t.Fatalf("settings: %q %q %q", panelPW, shared, hash)
	}
	users := fakeUsers()
	if users["default"] != hash || users[RedisPanelUser] != sha256Hex(panelPW) || len(users) != 2 {
		t.Fatalf("users file: %v", users)
	}
	acl, _ := os.ReadFile(redisACLPath())
	if strings.Contains(string(acl), shared) || strings.Contains(string(acl), panelPW) {
		t.Fatal("a password in clear in the users file")
	}
	if fi, _ := os.Stat(redisACLPath()); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o640 {
		t.Errorf("users file mode %v", fi.Mode())
	}
	conf, _ := os.ReadFile(redisConfPath)
	if !strings.Contains(string(conf), "aclfile "+redisACLPath()) || !strings.Contains(string(conf), "unixsocket "+redisSocket) ||
		!strings.Contains(string(conf), redisOff+"user default on nopass") {
		t.Fatalf("redis.conf:\n%s", conf)
	}
	if cmds := fake.commands(); len(cmds) == 0 || cmds[0] != "AUTH panel" {
		t.Fatalf("the panel signed in as %q", cmds)
	}
	s1, _ := m.RedisStatus(ctx)
	if !s1.Managed || !s1.Password || !s1.SharedKnown || s1.Socket != redisSocket {
		t.Fatalf("after: %+v", s1)
	}
	if pw, err := m.RedisSharedPassword(ctx); err != nil || pw != shared {
		t.Fatalf("shared password %q %v", pw, err)
	}

	// Two websites; database 1 holds keys (someone else's), so the first
	// access gets database 2.
	a := &store.Site{Domain: "a.test", SysUser: "a_test", PHPVersion: "8.3"}
	b := &store.Site{Domain: "b.test", SysUser: "b_test", PHPVersion: "8.3"}
	for _, s := range []*store.Site{a, b} {
		if err := st.CreateSite(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	fake.mu.Lock()
	fake.keys[1] = 5
	fake.mu.Unlock()
	accA, err := m.CreateRedisAccess(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if accA.Username != "a_test" || accA.Prefix != "a_test:" || accA.DB != 2 || len(accA.Password) != 32 || accA.Domain != "a.test" {
		t.Fatalf("access: %+v", accA)
	}
	if _, err := m.CreateRedisAccess(ctx, a.ID); code(err) != "redis_access_exists:a.test" {
		t.Fatalf("second access: %v", err)
	}
	accB, err := m.CreateRedisAccess(ctx, b.ID)
	if err != nil || accB.DB != 3 {
		t.Fatalf("b: %+v %v", accB, err)
	}
	acl, _ = os.ReadFile(redisACLPath())
	if !strings.Contains(string(acl), "user a_test on #"+sha256Hex(accA.Password)+" ~a_test:* resetchannels") ||
		!strings.Contains(string(acl), "-select +select|2 +flushdb") || !strings.Contains(string(acl), "+select|3") {
		t.Fatalf("users file:\n%s", acl)
	}
	if n := strings.Count(strings.Join(fake.commands(), "|"), "ACL LOAD"); n != 2 {
		t.Fatalf("ACL LOAD %d times: %q", n, fake.commands())
	}
	list, _ := m.RedisStatus(ctx)
	if len(list.Accesses) != 2 || list.Accesses[0].Password != "" || list.Accesses[0].Domain != "a.test" {
		t.Fatalf("list: %+v", list.Accesses)
	}
	if got, err := m.RedisAccessByID(ctx, accB.ID); err != nil || got.Password != accB.Password {
		t.Fatalf("by id: %+v %v", got, err)
	}

	// Removing B's access empties its database and drops its user.
	fake.mu.Lock()
	fake.keys[3] = 7
	fake.mu.Unlock()
	if _, err := m.RemoveRedisAccess(ctx, accB.ID); err != nil {
		t.Fatal(err)
	}
	if u := fakeUsers(); u["b_test"] != "" || u["a_test"] == "" {
		t.Fatalf("after removal: %v", u)
	}
	cmds := strings.Join(fake.commands(), "|")
	fake.mu.Lock()
	left := fake.keys[3]
	fake.mu.Unlock()
	if !strings.Contains(cmds, "SELECT 3|FLUSHDB") || left != 0 {
		t.Fatalf("database 3 not emptied: %q", cmds)
	}
	if _, err := m.RemoveRedisAccess(ctx, accB.ID); code(err) != "redis_access_not_found:" {
		t.Fatalf("removed twice: %v", err)
	}

	// Deleting website A: its account goes at the next sync.
	if err := st.DeleteSite(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.SyncRedisUsers(ctx); err != nil {
		t.Fatal(err)
	}
	if u := fakeUsers(); u["a_test"] != "" || len(u) != 2 {
		t.Fatalf("after the site went: %v", u)
	}

	// Securing again keeps every password: websites keep working.
	if err := m.SecureRedis(ctx, &recLog{}); err != nil {
		t.Fatal(err)
	}
	if p2, _ := st.Setting(ctx, setRedisPanel); p2 != panelPW {
		t.Error("the panel's password changed")
	}
	if s2, _ := st.Setting(ctx, setRedisShared); s2 != shared {
		t.Error("the shared password changed")
	}
	conf2, _ := os.ReadFile(redisConfPath)
	if string(conf2) != string(conf) {
		t.Fatalf("redis.conf changed:\n%s", conf2)
	}

	// Uninstalling removes the users file; the panel keeps its passwords
	// for a new installation.
	forgetRedisFiles()
	if _, err := os.Stat(redisACLPath()); !os.IsNotExist(err) {
		t.Fatal("users file kept")
	}
}

func TestSecureRedisKeepsPasswordAndRollsBack(t *testing.T) {
	conf := "port 6379\nrequirepass \"old secret\"\n"
	m, _, st, fake := redisSandbox(t, conf)
	ctx := context.Background()
	if err := m.SecureRedis(ctx, &recLog{}); err != nil {
		t.Fatal(err)
	}
	if shared, _ := st.Setting(ctx, setRedisShared); shared != "old secret" {
		t.Fatalf("shared %q", shared)
	}
	if fakeUsers()["default"] != sha256Hex("old secret") {
		t.Fatal("default user without the old password")
	}

	// Redis that does not come back: the old files return.
	fake.ln.Close()
	redisWait = 500 * time.Millisecond
	for _, k := range []string{setRedisPanel, setRedisShared, setRedisSharedHash} {
		st.SetSetting(ctx, k, "")
	}
	os.Remove(redisACLPath())
	os.WriteFile(redisConfPath, []byte(redisConf025), 0o640)
	err := m.SecureRedis(ctx, &recLog{})
	if err == nil || !strings.Contains(err.Error(), "old ones are back") {
		t.Fatalf("no rollback: %v", err)
	}
	if b, _ := os.ReadFile(redisConfPath); string(b) != redisConf025 {
		t.Fatalf("redis.conf not restored:\n%s", b)
	}
	if _, err := os.Stat(redisACLPath()); !os.IsNotExist(err) {
		t.Fatal("users file left behind")
	}
	// The passwords it made are forgotten: Redis still has none.
	for _, k := range []string{setRedisPanel, setRedisShared, setRedisSharedHash} {
		if v, _ := st.Setting(ctx, k); v != "" {
			t.Fatalf("setting %s kept after the rollback", k)
		}
	}

	// The administrator's own users: refused before anything changes.
	os.WriteFile(redisConfPath, []byte("user alice on >x ~* +@all\n"), 0o640)
	if err := m.SecureRedis(ctx, &recLog{}); code(err) != "redis_acl_custom:alice" {
		t.Fatalf("custom users: %v", err)
	}
}

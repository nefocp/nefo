package software

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/redisui"
	"github.com/nefocp/nefo/internal/secure"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
	"github.com/nefocp/nefo/internal/validate"
)

// Who may use Redis. Redis 6 and newer have users (ACL), and every
// supported system ships one (Ubuntu 22.04: 6.0, Ubuntu 24.04 and Debian
// 12: 7.0, Debian 13 and Ubuntu 26.04: 8.0). The panel keeps them in
// /etc/redis/users.acl (the aclfile of redis.conf), which it writes whole:
//
//   - default: the shared password, for websites set up by hand. It may do
//     what caches need, but none of the administration commands (CONFIG,
//     MODULE, DEBUG, REPLICAOF, SHUTDOWN, ACL, MONITOR, MIGRATE, RESTORE…).
//   - panel: the panel's own account, which may do everything. Its password
//     is only in the panel's database, and the panel only uses it over the
//     Unix socket (root and the redis group only), never over TCP.
//   - one account per website (store.RedisUser), named after the website's
//     Linux user: it may only touch keys that start with its prefix
//     ("<user>:"), may only select its own database (1 to 15), where
//     FLUSHDB empties nothing but its own data, and has no administration,
//     publish/subscribe or function commands.
//
// New installations get all this. An existing Redis without a password is
// not changed silently (its websites would lose their cache settings):
// the Redis tab offers to secure it (SecureRedis), and the security check
// warns while it is open to several websites.

// Where Redis's files are; tests point redisConfPath elsewhere. The users
// file is next to redis.conf.
var (
	redisConfPath = "/etc/redis/redis.conf"
	redisSocket   = "/run/redis/redis-server.sock"
	redisLogPath  = "/var/log/redis/redis-server.log"
	// redisWait is how long a restarted Redis has to answer.
	redisWait = 20 * time.Second
)

func redisACLPath() string { return filepath.Join(filepath.Dir(redisConfPath), "users.acl") }

const (
	// RedisPanelUser is the panel's own Redis account.
	RedisPanelUser = "panel"
	// RedisMaxAccesses is how many websites can have their own access:
	// databases 1 to 15 (0 is where websites without one keep their data).
	RedisMaxAccesses = redisui.Databases - 1

	redisBlockStart = "# BEGIN Nefo: the panel manages these lines (Databases page, Redis tab)."
	redisBlockEnd   = "# END Nefo"
	redisOff        = "# Nefo turned this off: "

	setRedisPanel      = "redis_panel_password"
	setRedisShared     = "redis_password"      // the default user's password, "" when not known
	setRedisSharedHash = "redis_password_hash" // its SHA-256 in hex
)

// redisMu orders the changes to Redis's users. It is taken after m.mu
// (installing Redis secures it), never before.
var redisMu sync.Mutex

// ---- versions and rules ----

type redisVersion struct{ major, minor int }

var redisVersionRe = regexp.MustCompile(`v=([0-9]+)\.([0-9]+)`)

// parseRedisVersion reads "Redis server v=7.0.15 sha=…" (or Valkey's).
func parseRedisVersion(s string) (redisVersion, bool) {
	m := redisVersionRe.FindStringSubmatch(s)
	if m == nil {
		return redisVersion{}, false
	}
	a, _ := strconv.Atoi(m[1])
	b, _ := strconv.Atoi(m[2])
	return redisVersion{a, b}, true
}

func (v redisVersion) atLeast(major, minor int) bool {
	return v.major > major || (v.major == major && v.minor >= minor)
}

func (v redisVersion) String() string { return strconv.Itoa(v.major) + "." + strconv.Itoa(v.minor) }

// redisSelectRule: "+select|3" (a first argument of a refused command) works
// from Redis 6.0 to 8; Redis 7 calls it deprecated. A later major version
// may drop it, so it is only used up to 8: after that, a website's account
// may select any database and cannot use FLUSHDB (its keys stay out of
// reach either way, and the WordPress plugin empties its cache key by key).
func redisSelectRule(v redisVersion) bool { return v.major < 9 }

// redisCacheCommands are commands that Redis files under @dangerous but
// that caches and their plugins use (FLUSHDB/FLUSHALL to empty the cache,
// INFO for the version, KEYS and SORT in older code, CLIENT SETNAME…).
func redisCacheCommands(v redisVersion) []string {
	c := []string{"+flushdb", "+flushall", "+info", "+keys", "+sort"}
	if v.atLeast(7, 0) {
		c = append(c, "+sort_ro")
	}
	return append(c, redisClientCommands...)
}

// In Redis 6.0, CLIENT is one administration command; from 7.0 its
// subcommands have their own categories.
var redisClientCommands = []string{"+client|setname", "+client|getname", "+client|id"}

func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// redisDefaultRules are the rules of the default user (the shared password).
func redisDefaultRules(v redisVersion, hash string) []string {
	r := []string{"on", "#" + hash, "~*"}
	if v.atLeast(6, 2) {
		r = append(r, "&*")
	}
	r = append(r, "+@all", "-@admin", "-@dangerous")
	return append(r, redisCacheCommands(v)...)
}

// redisPanelRules are the rules of the panel's own account.
func redisPanelRules(v redisVersion, hash string) []string {
	r := []string{"on", "#" + hash, "~*"}
	if v.atLeast(6, 2) {
		r = append(r, "&*")
	}
	return append(r, "+@all")
}

// redisGlob escapes the characters of a Redis glob pattern.
func redisGlob(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(`*?[]\`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// redisSiteRules are the rules of a website's account: its own keys, its
// own database, no administration, publish/subscribe or functions (a
// function another website loaded would run with the caller's rights).
func redisSiteRules(v redisVersion, u *store.RedisUser) []string {
	r := []string{"on", "#" + sha256Hex(u.Password), "~" + redisGlob(u.Prefix) + "*"}
	if v.atLeast(6, 2) {
		r = append(r, "resetchannels")
	}
	r = append(r, "+@all", "-@admin", "-@dangerous", "-@pubsub")
	if v.atLeast(7, 0) {
		r = append(r, "-function")
	}
	if redisSelectRule(v) {
		r = append(r, "-select", "+select|"+strconv.Itoa(u.DB), "+flushdb")
	}
	r = append(r, "+info")
	return append(r, redisClientCommands...)
}

// redisUsersFile is the whole users file.
func redisUsersFile(v redisVersion, sharedHash, panelHash string, users []*store.RedisUser) []byte {
	var b bytes.Buffer
	line := func(name string, rules []string) {
		b.WriteString("user " + name + " " + strings.Join(rules, " ") + "\n")
	}
	line("default", redisDefaultRules(v, sharedHash))
	line(RedisPanelUser, redisPanelRules(v, panelHash))
	for _, u := range users {
		line(u.Username, redisSiteRules(v, u))
	}
	return b.Bytes()
}

// ---- redis.conf ----

// redisConfState is what redis.conf says about users and the socket.
type redisConfState struct {
	requirePass string   // the last active requirepass
	defaultUser []string // the rules of an active "user default" line
	otherUsers  []string // other users defined in redis.conf
	aclFile     string
	unixSocket  string // set outside the panel's block
	block       bool   // the panel's block is there
}

func parseRedisConf(b []byte) redisConfState {
	var st redisConfState
	inBlock := false
	for _, line := range strings.Split(string(b), "\n") {
		t := strings.TrimSpace(line)
		switch t {
		case redisBlockStart:
			inBlock, st.block = true, true
			continue
		case redisBlockEnd:
			inBlock = false
			continue
		}
		if t == "" || t[0] == '#' {
			continue
		}
		f := redisui.ConfArgs(t)
		if len(f) < 2 {
			continue
		}
		switch strings.ToLower(f[0]) {
		case "requirepass":
			st.requirePass = f[1]
		case "user":
			if f[1] == "default" {
				st.defaultUser = f[2:]
			} else if !slices.Contains(st.otherUsers, f[1]) {
				st.otherUsers = append(st.otherUsers, f[1])
			}
		case "aclfile":
			st.aclFile = f[1]
		case "unixsocket":
			if !inBlock {
				st.unixSocket = f[1]
			}
		}
	}
	return st
}

// blocker is why the panel leaves Redis's users alone: someone set up
// users of their own.
func (st redisConfState) blocker() error {
	if len(st.otherUsers) > 0 {
		return usererr.New("redis_acl_custom", strings.Join(st.otherUsers, ", "))
	}
	if st.aclFile != "" && st.aclFile != redisACLPath() {
		return usererr.New("redis_acl_custom", st.aclFile)
	}
	if slices.Contains(st.defaultUser, "off") {
		return usererr.New("redis_acl_custom", "default off")
	}
	return nil
}

// password reports whether redis.conf alone makes clients sign in.
func (st redisConfState) password() bool {
	pw := st.requirePass != ""
	for _, r := range st.defaultUser {
		switch {
		case r == "nopass" || r == "resetpass" || r == "reset":
			pw = false
		case strings.HasPrefix(r, ">") || strings.HasPrefix(r, "#"):
			pw = true
		}
	}
	return pw
}

// defaultSecret returns the password (or only its hash) that a "user
// default" rule list sets.
func defaultSecret(rules []string) (plain, hash string) {
	for _, r := range rules {
		switch {
		case r == "nopass" || r == "resetpass" || r == "reset":
			plain, hash = "", ""
		case strings.HasPrefix(r, ">"):
			plain, hash = r[1:], sha256Hex(r[1:])
		case strings.HasPrefix(r, "#") && len(r) == 65:
			plain, hash = "", strings.ToLower(r[1:])
		}
	}
	return plain, hash
}

// securedRedisConf returns redis.conf with the panel's block at the end:
// the aclfile and, unless Redis already has one, the Unix socket. extra
// lines (the memory limit of a new installation) go before it, as the
// administrator's own, and replace the lines that set the same option.
// requirepass and a "user default" line become comments: Redis ignores
// requirepass when it has an aclfile, and refuses to start with users in
// both places.
func securedRedisConf(b []byte, socket bool, extra []string) []byte {
	var out []string
	kept := map[string]bool{} // extra lines already there
	inBlock := false
	for _, line := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		t := strings.TrimSpace(line)
		switch {
		case t == redisBlockStart:
			inBlock = true
			continue
		case inBlock:
			if t == redisBlockEnd {
				inBlock = false
			}
			continue
		}
		if t != "" && t[0] != '#' {
			f := redisui.ConfArgs(t)
			if len(f) >= 1 {
				name := strings.ToLower(f[0])
				if name == "requirepass" || (name == "user" && len(f) > 1 && f[1] == "default") ||
					(name == "aclfile" && len(f) > 1 && f[1] == redisACLPath()) {
					line = redisOff + t
				}
				for _, e := range extra {
					ef := strings.Fields(e)
					if len(ef) == 0 || !strings.EqualFold(ef[0], name) {
						continue
					}
					// The same line from an earlier run stays as it is.
					if strings.Join(f, " ") == strings.Join(ef, " ") && !kept[e] {
						kept[e] = true
					} else {
						line = redisOff + t
					}
				}
			}
		}
		out = append(out, line)
	}
	// The blank line before the block is the panel's too: securing again
	// gives the same file.
	for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	var add []string
	for _, e := range extra {
		if !kept[e] {
			add = append(add, e)
		}
	}
	if len(add) > 0 {
		out = append(out, "")
		out = append(out, add...)
	}
	out = append(out, "", redisBlockStart, "aclfile "+redisACLPath())
	if socket {
		out = append(out, "unixsocket "+redisSocket, "unixsocketperm 770")
	}
	out = append(out, redisBlockEnd, "")
	return []byte(strings.Join(out, "\n"))
}

// ---- state ----

// RedisAccess is a website's own Redis account, as the Redis tab lists it.
type RedisAccess struct {
	ID        int64     `json:"id"`
	SiteID    int64     `json:"site_id"`
	Domain    string    `json:"domain"`
	Username  string    `json:"username"`
	Prefix    string    `json:"prefix"`
	DB        int       `json:"db"`
	CreatedAt time.Time `json:"created_at"`
	// Password is only in the answers that show the access's settings.
	Password string `json:"password,omitempty"`
}

// RedisStatus is who may use Redis, for the Redis tab.
type RedisStatus struct {
	Installed bool   `json:"installed"`
	Version   string `json:"version,omitempty"`
	// Managed: the panel keeps Redis's users (see the top of this file).
	Managed bool `json:"managed"`
	// Password: clients must sign in.
	Password bool `json:"password"`
	// Socket is the Unix socket the panel connects through ("" for TCP).
	Socket string `json:"socket,omitempty"`
	// Blocked is why the panel can't secure Redis (an error code), with
	// BlockedDetail.
	Blocked       string `json:"blocked,omitempty"`
	BlockedDetail string `json:"blocked_detail,omitempty"`
	// SharedKnown: the panel can show the shared password.
	SharedKnown bool `json:"shared_known"`
	// OwnDB: websites' accounts are limited to their own database (Redis
	// 6 to 8, see redisSelectRule).
	OwnDB    bool          `json:"own_db"`
	Accesses []RedisAccess `json:"accesses"`
	Max      int           `json:"max"`
}

func (m *Manager) redisVersion(ctx context.Context) (redisVersion, error) {
	out, err := m.run.Output(ctx, redisBin, "--version")
	if err != nil {
		return redisVersion{}, fmt.Errorf("redis-server --version: %w", err)
	}
	v, ok := parseRedisVersion(out)
	if !ok {
		return redisVersion{}, fmt.Errorf("redis-server --version said %q", strings.TrimSpace(out))
	}
	return v, nil
}

// redisManaged reads redis.conf and reports whether the panel manages
// Redis's users.
func redisManaged() (redisConfState, bool) {
	b, err := os.ReadFile(redisConfPath)
	if err != nil {
		return redisConfState{}, false
	}
	st := parseRedisConf(b)
	return st, st.block && st.aclFile == redisACLPath()
}

// RedisClient returns a client for the Redis UI and the panel's own
// account: it signs in as the panel's account when the panel manages
// Redis's users, and with requirepass otherwise.
func (m *Manager) RedisClient() *redisui.Client {
	c := redisui.New()
	c.ConfPath, c.Binary = redisConfPath, redisBin
	c.Account = m.redisAccount
	if redisTestChecks != nil {
		redisTestChecks(c)
	}
	return c
}

// redisTestChecks, in tests, lets the client talk to a fake Redis.
var redisTestChecks func(*redisui.Client)

func (m *Manager) redisAccount(ctx context.Context) (redisui.Account, error) {
	if _, ok := redisManaged(); !ok {
		return redisui.Account{}, nil
	}
	pw, err := m.store.Setting(ctx, setRedisPanel)
	if err != nil {
		return redisui.Account{}, err
	}
	// Without its password the panel can't sign in: securing Redis again
	// makes a new one.
	if pw == "" {
		return redisui.Account{Managed: true}, nil
	}
	return redisui.Account{User: RedisPanelUser, Password: pw, Managed: true}, nil
}

// RedisStatus describes who may use Redis.
func (m *Manager) RedisStatus(ctx context.Context) (*RedisStatus, error) {
	st := &RedisStatus{Installed: RedisInstalled(), Accesses: []RedisAccess{}, Max: RedisMaxAccesses}
	if !st.Installed {
		return st, nil
	}
	if v, err := m.redisVersion(ctx); err == nil {
		st.Version = v.String()
		st.OwnDB = redisSelectRule(v)
		if !v.atLeast(6, 0) {
			st.Blocked, st.BlockedDetail = "redis_too_old", v.String()
		}
	}
	conf, managed := redisManaged()
	st.Managed = managed
	st.Password = managed || conf.password()
	if managed {
		st.Socket = redisSocket
	}
	if conf.unixSocket != "" {
		st.Socket = conf.unixSocket
	}
	if st.Blocked == "" {
		var ue *usererr.Error
		if errors.As(conf.blocker(), &ue) {
			st.Blocked, st.BlockedDetail = ue.Code, ue.Detail
		}
	}
	if managed {
		pw, err := m.store.Setting(ctx, setRedisShared)
		if err != nil {
			return nil, err
		}
		st.SharedKnown = pw != ""
	}
	list, err := m.RedisAccesses(ctx, false)
	if err != nil {
		return nil, err
	}
	st.Accesses = list
	return st, nil
}

// RedisAccesses lists the websites' accounts, with their passwords when
// secrets is set.
func (m *Manager) RedisAccesses(ctx context.Context, secrets bool) ([]RedisAccess, error) {
	users, err := m.store.ListRedisUsers(ctx)
	if err != nil {
		return nil, err
	}
	sites, err := m.store.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	domains := map[int64]string{}
	for _, s := range sites {
		domains[s.ID] = s.Domain
	}
	out := []RedisAccess{}
	for _, u := range users {
		a := RedisAccess{ID: u.ID, SiteID: u.SiteID, Domain: domains[u.SiteID], Username: u.Username,
			Prefix: u.Prefix, DB: u.DB, CreatedAt: u.CreatedAt}
		if secrets {
			a.Password = u.Password
		}
		out = append(out, a)
	}
	return out, nil
}

// RedisSharedPassword returns the default user's password, or "" when the
// panel does not know it (it kept a password set before as its hash only).
func (m *Manager) RedisSharedPassword(ctx context.Context) (string, error) {
	if _, ok := redisManaged(); !ok {
		return "", usererr.New("redis_not_secured")
	}
	return m.store.Setting(ctx, setRedisShared)
}

// ---- securing ----

// SecureRedis gives Redis its users: a password for the default user
// without the administration commands, the panel's own account, and the
// websites' accounts, with the Unix socket for the panel. A password set
// before is kept, so websites that use it keep working. Redis restarts;
// when it does not come back, the old settings are put back.
func (m *Manager) SecureRedis(ctx context.Context, lg Logger) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.secureRedis(ctx, lg, nil)
}

func (m *Manager) secureRedis(ctx context.Context, lg Logger, extra []string) error {
	redisMu.Lock()
	defer redisMu.Unlock()
	if !RedisInstalled() {
		return usererr.New("software_not_installed", "Redis")
	}
	v, err := m.redisVersion(ctx)
	if err != nil {
		return err
	}
	if !v.atLeast(6, 0) {
		return usererr.New("redis_too_old", v.String())
	}
	oldConf, err := os.ReadFile(redisConfPath)
	if err != nil {
		return err
	}
	conf := parseRedisConf(oldConf)
	if err := conf.blocker(); err != nil {
		return err
	}
	shared, sharedHash, kept, err := m.currentSharedPassword(ctx, conf)
	if err != nil {
		return err
	}
	if sharedHash == "" {
		shared = secure.String(32, secure.PasswordChars)
		sharedHash = sha256Hex(shared)
	}
	panelPW, err := m.store.Setting(ctx, setRedisPanel)
	if err != nil {
		return err
	}
	if panelPW == "" {
		panelPW = secure.String(40, secure.PasswordChars)
	}
	users, err := m.store.ListRedisUsers(ctx)
	if err != nil {
		return err
	}
	// The settings as they were, put back with the old files.
	before := map[string]string{}
	for k, val := range map[string]string{setRedisPanel: panelPW, setRedisShared: shared, setRedisSharedHash: sharedHash} {
		if before[k], err = m.store.Setting(ctx, k); err != nil {
			return err
		}
		if err := m.store.SetSetting(ctx, k, val); err != nil {
			return err
		}
	}
	oldACL, aclErr := os.ReadFile(redisACLPath())
	newConf := securedRedisConf(oldConf, conf.unixSocket == "", extra)
	if err := writeRedisFiles(newConf, redisUsersFile(v, sharedHash, sha256Hex(panelPW), users)); err != nil {
		return err
	}
	lg.Logf("Restarting Redis %s with a password, without the administration commands for websites, and with its Unix socket for the panel", v)
	if err := m.restartRedis(ctx); err != nil {
		lg.Logf("Redis did not start with these settings: putting the old ones back")
		var acl []byte
		if aclErr == nil {
			acl = oldACL
		}
		if werr := writeRedisFiles(oldConf, acl); werr != nil {
			lg.Logf("Warning: %v", werr)
		}
		for k, val := range before {
			m.store.SetSetting(ctx, k, val)
		}
		m.run.Output(ctx, "systemctl", "restart", "redis-server")
		return fmt.Errorf("Redis did not start with the new settings, so the old ones are back (%v). Redis's log: %s", err, redisLogTail())
	}
	switch {
	case kept && shared == "":
		lg.Logf("Websites keep the password Redis had (the panel only knows its hash).")
	case kept:
		lg.Logf("Websites keep the password Redis had. The Redis tab shows it.")
	default:
		lg.Logf("Websites that use Redis without a password must now sign in: give each its own access on the Redis tab, or use the shared password shown there.")
	}
	if len(users) > 0 {
		lg.Logf("%d websites keep their own access.", len(users))
	}
	return nil
}

// currentSharedPassword finds the default user's password to keep: the one
// the panel stored, requirepass, the "user default" line of redis.conf, or
// the users file. kept is false when there is none.
func (m *Manager) currentSharedPassword(ctx context.Context, conf redisConfState) (plain, hash string, kept bool, err error) {
	if plain, err = m.store.Setting(ctx, setRedisShared); err != nil {
		return
	}
	if hash, err = m.store.Setting(ctx, setRedisSharedHash); err != nil {
		return
	}
	if plain != "" {
		return plain, sha256Hex(plain), true, nil
	}
	if hash != "" {
		return "", hash, true, nil
	}
	if !conf.block && conf.requirePass != "" {
		return conf.requirePass, sha256Hex(conf.requirePass), true, nil
	}
	if p, h := defaultSecret(conf.defaultUser); h != "" {
		return p, h, true, nil
	}
	if b, rerr := os.ReadFile(redisACLPath()); rerr == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if f := redisui.ConfArgs(strings.TrimSpace(line)); len(f) > 2 && f[0] == "user" && f[1] == "default" {
				if p, h := defaultSecret(f[2:]); h != "" {
					return p, h, true, nil
				}
			}
		}
	}
	return "", "", false, nil
}

// writeRedisFiles writes redis.conf (when conf is not nil) and the users
// file (removed when acl is nil) as the owner of redis.conf, which Redis
// reads as its own user. /etc/redis is Redis's to write, so the files are
// replaced through an os.Root, never written through a link.
func writeRedisFiles(conf, acl []byte) error {
	dir := filepath.Dir(redisConfPath)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	fi, err := root.Stat(filepath.Base(redisConfPath))
	if err != nil {
		return err
	}
	uid, gid := fsutil.Owner(fi)
	if acl == nil {
		if err := root.Remove(filepath.Base(redisACLPath())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	} else if err := fsutil.WriteOwned(root, filepath.Base(redisACLPath()), acl, 0o640, uid, gid); err != nil {
		return err
	}
	if conf == nil {
		return nil
	}
	return fsutil.WriteOwned(root, filepath.Base(redisConfPath), conf, fi.Mode().Perm(), uid, gid)
}

// restartRedis restarts Redis and waits until the panel's account can sign
// in over the socket.
func (m *Manager) restartRedis(ctx context.Context) error {
	if out, err := m.run.Output(ctx, "systemctl", "restart", "redis-server"); err != nil {
		return fmt.Errorf("systemctl restart redis-server: %s", strings.TrimSpace(out))
	}
	return m.waitRedis(ctx)
}

func (m *Manager) waitRedis(ctx context.Context) error {
	c := m.RedisClient()
	deadline := time.Now().Add(redisWait)
	for {
		err := c.Ping(ctx)
		if err == nil || time.Now().After(deadline) || ctx.Err() != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// redisLogTail returns the end of Redis's log, where it says why it did
// not start (an error in the users file, for example).
func redisLogTail() string {
	f, err := os.Open(redisLogPath)
	if err != nil {
		return "(no log)"
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.Size() > 4096 {
		f.Seek(fi.Size()-4096, io.SeekStart)
	}
	b, _ := io.ReadAll(io.LimitReader(f, 4096))
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) > 5 {
		lines = lines[len(lines)-5:]
	}
	return strings.Join(lines, " | ")
}

// ---- websites' accounts ----

// applyRedisUsers writes the users file for users and makes Redis load it.
// When Redis refuses it, the old file is put back; when Redis is not
// running, the file waits for its next start.
func (m *Manager) applyRedisUsers(ctx context.Context, users []*store.RedisUser) error {
	v, err := m.redisVersion(ctx)
	if err != nil {
		return err
	}
	hash, err := m.store.Setting(ctx, setRedisSharedHash)
	if err != nil {
		return err
	}
	panelPW, err := m.store.Setting(ctx, setRedisPanel)
	if err != nil {
		return err
	}
	if hash == "" || panelPW == "" {
		return usererr.New("redis_not_secured")
	}
	data := redisUsersFile(v, hash, sha256Hex(panelPW), users)
	old, err := os.ReadFile(redisACLPath())
	if err == nil && bytes.Equal(old, data) {
		return nil
	}
	if err := writeRedisFiles(nil, data); err != nil {
		return err
	}
	err = m.RedisClient().LoadUsers(ctx)
	var ue *usererr.Error
	if err == nil || (errors.As(err, &ue) && ue.Code == "redis_not_running") {
		return nil
	}
	if old != nil {
		writeRedisFiles(nil, old)
	}
	var re *redisui.Error
	if errors.As(err, &re) {
		return fmt.Errorf("Redis refused its new users file: %s", re.Msg)
	}
	return err
}

// CreateRedisAccess gives a website its own Redis account: named after its
// Linux user, with a new password, the prefix "<user>:" and the first free
// database that holds no keys.
func (m *Manager) CreateRedisAccess(ctx context.Context, siteID int64) (*RedisAccess, error) {
	redisMu.Lock()
	defer redisMu.Unlock()
	if _, ok := redisManaged(); !ok {
		return nil, usererr.New("redis_not_secured")
	}
	site, err := m.store.SiteByID(ctx, siteID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, usererr.New("site_not_found")
	}
	if err != nil {
		return nil, err
	}
	users, err := m.store.ListRedisUsers(ctx)
	if err != nil {
		return nil, err
	}
	name := site.SysUser
	if validate.SystemUsername(name) != nil || name == "default" || name == RedisPanelUser {
		return nil, usererr.New("redis_name_reserved", name)
	}
	taken := map[int]bool{0: true}
	for _, u := range users {
		if u.SiteID == siteID || u.Username == name {
			return nil, usererr.New("redis_access_exists", site.Domain)
		}
		taken[u.DB] = true
	}
	keys, err := m.RedisClient().KeysPerDB(ctx)
	if err != nil {
		return nil, err
	}
	db := 0
	for d := 1; d < redisui.Databases; d++ {
		if !taken[d] && keys[d] == 0 {
			db = d
			break
		}
	}
	if db == 0 {
		return nil, usererr.New("redis_no_free_db", strconv.Itoa(RedisMaxAccesses))
	}
	u := &store.RedisUser{SiteID: siteID, Username: name, Password: secure.String(32, secure.PasswordChars),
		Prefix: name + ":", DB: db}
	if err := m.store.CreateRedisUser(ctx, u); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, usererr.New("redis_access_exists", site.Domain)
		}
		return nil, err
	}
	if err := m.applyRedisUsers(ctx, append(users, u)); err != nil {
		m.store.DeleteRedisUser(ctx, u.ID)
		return nil, err
	}
	return &RedisAccess{ID: u.ID, SiteID: siteID, Domain: site.Domain, Username: u.Username, Prefix: u.Prefix,
		DB: u.DB, CreatedAt: u.CreatedAt, Password: u.Password}, nil
}

// RedisAccessByID returns one website's account with its password.
func (m *Manager) RedisAccessByID(ctx context.Context, id int64) (*RedisAccess, error) {
	list, err := m.RedisAccesses(ctx, true)
	if err != nil {
		return nil, err
	}
	for _, a := range list {
		if a.ID == id {
			return &a, nil
		}
	}
	return nil, usererr.New("redis_access_not_found")
}

// RemoveRedisAccess deletes a website's account and empties its database.
func (m *Manager) RemoveRedisAccess(ctx context.Context, id int64) (*RedisAccess, error) {
	redisMu.Lock()
	defer redisMu.Unlock()
	a, err := m.RedisAccessByID(ctx, id)
	if err != nil {
		return nil, err
	}
	users, err := m.store.ListRedisUsers(ctx)
	if err != nil {
		return nil, err
	}
	users = slices.DeleteFunc(users, func(u *store.RedisUser) bool { return u.ID == id })
	if err := m.applyRedisUsers(ctx, users); err != nil {
		return nil, err
	}
	if err := m.store.DeleteRedisUser(ctx, id); err != nil {
		return nil, err
	}
	// Its keys are a cache nobody can use any more, and the database is
	// only given to another website when it is empty.
	m.RedisClient().EmptyDB(ctx, a.DB)
	return a, nil
}

// SyncRedisUsers brings the users file in line with the websites' accounts
// (a deleted website's account goes with it) and with the installed
// Redis version, when the panel manages Redis's users. It runs at start
// and after a website is deleted.
func (m *Manager) SyncRedisUsers(ctx context.Context) error {
	redisMu.Lock()
	defer redisMu.Unlock()
	if !RedisInstalled() {
		return nil
	}
	if _, ok := redisManaged(); !ok {
		return nil
	}
	users, err := m.store.ListRedisUsers(ctx)
	if err != nil {
		return err
	}
	before, _ := os.ReadFile(redisACLPath())
	if err := m.applyRedisUsers(ctx, users); err != nil {
		return err
	}
	// A Redis that failed to start (its users file was for another
	// version) gets another chance with the new file.
	if after, _ := os.ReadFile(redisACLPath()); !bytes.Equal(before, after) {
		if out, _ := m.run.Output(ctx, "systemctl", "is-failed", "redis-server"); strings.TrimSpace(out) == "failed" {
			m.run.Output(ctx, "systemctl", "restart", "redis-server")
		}
	}
	return nil
}

// forgetRedisFiles removes the users file once Redis is uninstalled. The
// panel keeps its passwords and the websites' accounts: installing Redis
// again gives them back, so the websites' settings keep working.
func forgetRedisFiles() {
	os.Remove(redisACLPath())
	os.Remove(filepath.Dir(redisConfPath)) // only when empty
}

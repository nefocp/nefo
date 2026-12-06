package redisui

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestParseProcAddr(t *testing.T) {
	for s, want := range map[string]string{
		"0100007F:18EB":                         "127.0.0.1:6379",
		"00000000:0000":                         "0.0.0.0:0",
		"00000000000000000000000001000000:18EB": "[::1]:6379",
		"0000000000000000FFFF00000100007F:C350": "127.0.0.1:50000", // ::ffff:127.0.0.1
	} {
		got, ok := parseProcAddr(s)
		if !ok || got.String() != want {
			t.Errorf("%s: %v %v, want %s", s, got, ok, want)
		}
	}
	for _, s := range []string{"", "0100007F", "0100007F:XYZ", "01007F:18EB", "zz00007F:18EB"} {
		if _, ok := parseProcAddr(s); ok {
			t.Errorf("%q parsed", s)
		}
	}
}

// procTCP is /proc/net/tcp on a server where a website's PHP (uid 1001)
// listens on 127.0.0.1:6379 and the panel (root) is connected to it.
const procTCP = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:18EB 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1001        0 1 1 0000000000000000 100 0 0 10 0
   1: 0100007F:C350 0100007F:18EB 01 00000000:00000000 00:00000000 00000000     0        0 2 1 0000000000000000 20 4 30 10 -1
   2: 0100007F:18EB 0100007F:C350 01 00000000:00000000 00:00000000 00000000  1001        0 3 1 0000000000000000 20 4 30 10 -1
`

func TestPeerUID(t *testing.T) {
	dir := t.TempDir()
	tcp, tcp6 := filepath.Join(dir, "tcp"), filepath.Join(dir, "tcp6")
	os.WriteFile(tcp, []byte(procTCP), 0o600)
	os.WriteFile(tcp6, []byte("  sl  local_address remote_address st\n"), 0o600)
	server, client := netip.MustParseAddrPort("127.0.0.1:6379"), netip.MustParseAddrPort("127.0.0.1:50000")
	// The server's end of the connection, not the panel's own end.
	if uid, err := peerUID([]string{tcp6, tcp}, server, client); err != nil || uid != 1001 {
		t.Fatalf("uid %d %v", uid, err)
	}
	// An IPv4 connection that Go shows as ::ffff:127.0.0.1.
	mapped := netip.MustParseAddrPort("[::ffff:127.0.0.1]:6379")
	if uid, err := peerUID([]string{tcp}, mapped, client); err != nil || uid != 1001 {
		t.Fatalf("mapped: %d %v", uid, err)
	}
	if _, err := peerUID([]string{tcp, filepath.Join(dir, "missing")}, server, netip.MustParseAddrPort("127.0.0.1:50001")); err == nil {
		t.Fatal("found a connection that is not there")
	}
}

// An old connection with the same address pair, in TIME_WAIT (06) or
// FIN_WAIT2 (05), is listed with user ID 0 before the live one. Its 0 must
// not be taken: it would make the website's listener look like root's.
func TestPeerUIDSkipsClosedSockets(t *testing.T) {
	const closed = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:18EB 0100007F:C350 06 00000000:00000000 03:00000F9B 00000000     0        0 0 3 0000000000000000
   1: 0100007F:18EB 0100007F:C350 05 00000000:00000000 03:00000F9B 00000000     0        0 0 3 0000000000000000
`
	dir := t.TempDir()
	tcp := filepath.Join(dir, "tcp")
	server, client := netip.MustParseAddrPort("127.0.0.1:6379"), netip.MustParseAddrPort("127.0.0.1:50000")
	os.WriteFile(tcp, []byte(closed+strings.SplitN(procTCP, "\n", 2)[1]), 0o600)
	if uid, err := peerUID([]string{tcp}, server, client); err != nil || uid != 1001 {
		t.Fatalf("uid %d %v, want 1001 from the ESTABLISHED line", uid, err)
	}
	// Only the closed sockets: not found, so nothing is trusted.
	os.WriteFile(tcp, []byte(closed), 0o600)
	if uid, err := peerUID([]string{tcp}, server, client); err == nil {
		t.Fatalf("uid %d from a socket in TIME_WAIT", uid)
	}
}

func TestTrustSocket(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "redis.sock")
	os.WriteFile(plain, nil, 0o600)
	if err := trustSocket(plain); err == nil || !strings.Contains(err.Error(), "not a socket") {
		t.Fatalf("a file: %v", err)
	}
	if err := trustSocket(filepath.Join(dir, "missing.sock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing: %v", err)
	}
	if runtime.GOOS != "linux" {
		return
	}
	// A real socket, made by this test's user, in a folder only it can
	// write to, and then in one that everyone can write to.
	sock := filepath.Join(dir, "r.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	os.Chmod(dir, 0o755)
	err = trustSocket(sock)
	if mine := trustedUID(os.Getuid()); (err == nil) != mine {
		t.Fatalf("own socket (trusted user %v): %v", mine, err)
	}
	if os.Getuid() == 0 {
		os.Chmod(dir, 0o1777)
		if err := trustSocket(sock); err == nil || !strings.Contains(err.Error(), "other users can make files") {
			t.Fatalf("world-writable folder: %v", err)
		}
	}
}

// On Linux, trustPeer finds the owner of a real connection: this test's own
// listener.
func TestTrustPeerReal(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs /proc/net/tcp")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		if c, err := ln.Accept(); err == nil {
			time.Sleep(time.Second)
			c.Close()
		}
	}()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	local := c.LocalAddr().(*net.TCPAddr).AddrPort()
	remote := c.RemoteAddr().(*net.TCPAddr).AddrPort()
	uid, err := peerUID(procNetTCP, remote, local)
	if err != nil || uid != os.Getuid() {
		t.Fatalf("uid %d %v, want %d", uid, err, os.Getuid())
	}
	if err := trustPeer(c); (err == nil) != trustedUID(os.Getuid()) {
		t.Fatalf("trustPeer: %v", err)
	}
}

// A password goes only to a Redis the checks trust, and the panel's own
// account only through the socket.
func TestNoPasswordToStrangers(t *testing.T) {
	ctx := context.Background()
	f := newFake(t)
	f.password = "secret"
	c := f.client(t)
	os.WriteFile(c.ConfPath, []byte("requirepass secret\n"), 0o600)

	// Something else listens on 6379.
	c.checkPeer = func(net.Conn) error { return errors.New("user ID 1001") }
	if _, err := c.Info(ctx); !isCode(err, "redis_untrusted") {
		t.Fatalf("info: %v", err)
	}
	if _, err := c.Scan(ctx, 0, "*", "0"); !isCode(err, "redis_untrusted") {
		t.Fatalf("untrusted peer: %v", err)
	}
	if cmds := f.commands(); len(cmds) != 0 {
		t.Fatalf("sent %q to a stranger", cmds)
	}
	// Without a password there is nothing to protect: TCP as before.
	os.WriteFile(c.ConfPath, []byte("# no password\n"), 0o600)
	f.mu.Lock()
	f.password = ""
	f.mu.Unlock()
	if _, err := c.Scan(ctx, 0, "*", "0"); err != nil {
		t.Fatalf("no password: %v", err)
	}

	// A socket the checks don't trust: no fallback to TCP.
	sock := filepath.Join(t.TempDir(), "r.sock")
	os.WriteFile(sock, nil, 0o600)
	c = f.client(t)
	c.Socket = sock
	c.checkSocket = trustSocket
	if _, err := c.Scan(ctx, 0, "*", "0"); !isCode(err, "redis_untrusted") {
		t.Fatalf("untrusted socket: %v", err)
	}

	// The panel's own account: never over TCP, even when the socket is
	// missing and Redis answers on 6379.
	f.mu.Lock()
	f.cmds = nil
	f.mu.Unlock()
	c = f.client(t)
	c.Socket = filepath.Join(t.TempDir(), "missing.sock")
	c.Account = func(context.Context) (Account, error) {
		return Account{User: "panel", Password: "p", Managed: true}, nil
	}
	if err := c.Ping(ctx); !isCode(err, "redis_not_running") {
		t.Fatalf("managed without socket: %v", err)
	}
	c.Socket = ""
	if _, err := c.Scan(ctx, 0, "*", "0"); !isCode(err, "redis_not_running") {
		t.Fatalf("managed without unixsocket: %v", err)
	}
	if cmds := f.commands(); len(cmds) != 0 {
		t.Fatalf("the panel's account went over TCP: %q", cmds)
	}
}

// listenUnix makes the fake answer on a Unix socket too.
func (f *fakeRedis) listenUnix(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ru")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "r.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skipf("no Unix sockets: %v", err)
	}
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
	return sock
}

func TestPanelAccount(t *testing.T) {
	ctx := context.Background()
	f := newFake(t)
	f.user, f.password = "panel", "panel-pw"
	f.data[0]["x"], f.data[4]["a"], f.data[4]["b"] = "1", "2", "3"
	c := f.client(t)
	c.Socket = f.listenUnix(t)
	acct := Account{User: "panel", Password: "panel-pw", Managed: true}
	c.Account = func(context.Context) (Account, error) { return acct, nil }

	if err := c.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.LoadUsers(ctx); err != nil {
		t.Fatal(err)
	}
	keys, err := c.KeysPerDB(ctx)
	if err != nil || len(keys) != 2 || keys[0] != 1 || keys[4] != 2 {
		t.Fatalf("keys %v %v", keys, err)
	}
	if err := c.EmptyDB(ctx, 4); err != nil || len(f.data[4]) != 0 || len(f.data[0]) != 1 {
		t.Fatalf("empty: %v %v", err, f.data)
	}
	if err := c.EmptyDB(ctx, 16); !isCode(err, "redis_invalid_db") {
		t.Fatalf("db 16: %v", err)
	}
	cmds := strings.Join(f.commands(), "|")
	if !strings.HasPrefix(cmds, "AUTH panel panel-pw|PING|AUTH panel panel-pw|ACL LOAD|") || !strings.Contains(cmds, "SELECT 4|FLUSHDB") {
		t.Fatalf("commands %q", cmds)
	}
	// The browser uses the same account.
	if res, err := c.Scan(ctx, 0, "*", "0"); err != nil || len(res.Keys) != 1 {
		t.Fatalf("scan: %+v %v", res, err)
	}

	// A wrong password of the panel's own account.
	acct.Password = "old"
	if err := c.Ping(ctx); !isCode(err, "redis_panel_auth_failed") {
		t.Fatalf("wrong panel password: %v", err)
	}
	// Not managed: no administration.
	acct = Account{}
	if err := c.LoadUsers(ctx); !isCode(err, "redis_not_secured") {
		t.Fatalf("not managed: %v", err)
	}

	// The administration connection sends nothing else.
	cn, err := dial(ctx, "unix", c.Socket, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer cn.Close()
	cn.allow = adminAllowed
	for _, cmd := range [][]string{{"CONFIG", "SET", "dir", "/tmp"}, {"MODULE", "LOAD", "x"}, {"DEBUG", "SLEEP", "1"}, {"EVAL", "return 1", "0"}, {"SCAN", "0"}} {
		if _, err := cn.do(ctx, cmd...); err == nil {
			t.Errorf("%q was sent", cmd)
		}
	}
}

// The browser reaches Redis through the unixsocket of redis.conf, never
// sending the password over TCP (0.25.0 always used 127.0.0.1:6379).
// Written with 0.25.0's types only. Linux as root: the socket must belong
// to root or Redis.
func TestUsesUnixSocket(t *testing.T) {
	if runtime.GOOS != "linux" || os.Getuid() != 0 {
		t.Skip("needs Linux and root")
	}
	f := newFake(t)
	f.password = "secret"
	f.data[1]["k"] = "v"
	dir, _ := os.MkdirTemp("", "ru")
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "r.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	tcp, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := tcp.Addr().String()
	tcp.Close() // nothing on TCP
	bin := filepath.Join(dir, "redis-server")
	os.WriteFile(bin, nil, 0o600)
	cf := filepath.Join(dir, "redis.conf")
	os.WriteFile(cf, []byte("requirepass secret\nunixsocket "+sock+"\n"), 0o600)
	c := &Client{Addr: addr, ConfPath: cf, Binary: bin, Timeout: 2 * time.Second}
	info, err := c.Info(context.Background())
	if err != nil || !info.Running || info.Databases[1].Keys != 1 {
		t.Fatalf("info %+v %v", info, err)
	}
}

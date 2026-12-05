package hosting

import (
	"context"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// AUTH-4: the database tools' internal servers never listen on a TCP port
// that a website's user could open while the web server restarts (they
// would get the token and the database passwords): Nginx's is a unix
// socket, Apache's a virtual host of port 80, OpenLiteSpeed's a port below
// 1024. Before 0.26 they listened on 127.0.0.1:<40000-59999>.
func TestDBToolAddrs(t *testing.T) {
	m := newTestManager(t)
	ctx := context.Background()
	want := map[string][2]string{
		ServerNginx:  {"unix:/run/nefo-dbtools/adminer.sock", "unix:/run/nefo-dbtools/phpmyadmin.sock"},
		ServerApache: {"127.0.0.2:80", "127.0.0.3:80"},
		ServerOLS:    {"", ""}, // until prepareDBTool gives them a port
	}
	// Ports from 0.25.0 are never used again.
	m.store.SetSetting(ctx, adminerPortKey, "46000")
	m.store.SetSetting(ctx, phpMyAdminPortKey, "51234")
	m.store.SetSetting(ctx, adminerTokenKey, "0123456789abcdef0123456789abcdef")
	for kind, w := range want {
		if err := m.setServerKind(ctx, kind); err != nil {
			t.Fatal(err)
		}
		for i, tool := range dbTools {
			if got := m.dbToolAddr(ctx, tool); got != w[i] {
				t.Errorf("%s %s: %q, want %q", kind, tool.name, got, w[i])
			}
		}
		addr, token := m.dbToolTarget(ctx, adminerTool, true)
		if addr != w[0] || (addr == "") != (token == "") {
			t.Errorf("%s: target %q %q", kind, addr, token)
		}
		if addr, token := m.dbToolTarget(ctx, adminerTool, false); addr != "" || token != "" {
			t.Errorf("%s: target when not installed %q %q", kind, addr, token)
		}
	}
	m.setServerKind(ctx, ServerOLS)
	m.store.SetSetting(ctx, adminerPortKey, "225")
	if got := m.dbToolAddr(ctx, adminerTool); got != "127.0.0.1:225" {
		t.Errorf("openlitespeed: %q", got)
	}
	for _, p := range []string{"1023", "80", "0", "-1", "225 ", "0225"} {
		m.store.SetSetting(ctx, adminerPortKey, p)
		if got := m.dbToolAddr(ctx, adminerTool); got != "" {
			t.Errorf("openlitespeed with port %q: %q", p, got)
		}
	}
}

// No web server renders a database tool's internal server on a port above
// 1023, nor on an address of another web server's kind.
func TestDBToolServersNotOnHighPorts(t *testing.T) {
	m := newTestManager(t)
	const token = "0123456789abcdef0123456789abcdef"
	servers := []webServer{nginxServer{m}, apacheServer{m}, olsServer{m}}
	for _, ws := range servers {
		for _, addr := range []string{"46000", "127.0.0.1:46000", "127.0.0.1:1024", "0.0.0.0:225", "[::1]:225", "localhost:225",
			"unix:/tmp/adminer.sock", "unix:/run/nefo-dbtools/../adminer.sock", "unix:/run/nefo-dbtools/a b.sock", "127.0.0.2:80;"} {
			if ws.adminerConf(addr, token, "8.3") != nil || ws.phpMyAdminConf(addr, token, "8.3") != nil {
				t.Errorf("%s rendered %q", ws.kind(), addr)
			}
		}
	}
	nginx := string(nginxServer{m}.adminerConf("unix:/run/nefo-dbtools/adminer.sock", token, "8.3"))
	mustContain(t, nginx, "listen unix:/run/nefo-dbtools/adminer.sock;", "location = /.nefo-check {\n        return 410;")
	mustNotContain(t, nginx, "127.0.0.1")
}

// freeDBToolPort never hands out a port that something listens on.
func TestFreeDBToolPort(t *testing.T) {
	saved := dbToolPorts
	t.Cleanup(func() { dbToolPorts = saved })
	var held []net.Listener
	for range 2 {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, l)
		defer l.Close()
	}
	port := func(l net.Listener) int { return l.Addr().(*net.TCPAddr).Port }
	dbToolPorts = []int{port(held[0]), port(held[1])}
	if p, err := freeDBToolPort(nil); err == nil {
		t.Fatalf("got %d with every port taken", p)
	}
	held[1].Close()
	if p, err := freeDBToolPort(nil); err != nil || p != dbToolPorts[1] {
		t.Fatalf("got %d, %v", p, err)
	}
	if p, err := freeDBToolPort([]int{dbToolPorts[1]}); err == nil {
		t.Fatalf("got %d, which the other tool has", p)
	}
}

// Under OpenLiteSpeed each tool gets a free port of its own from
// dbToolPorts, once; the 0.25.0 port is replaced. Under Apache it is
// forgotten.
func TestPrepareDBToolPorts(t *testing.T) {
	saved := dbToolPorts
	t.Cleanup(func() { dbToolPorts = saved })
	// Ports this test may open: a few free ones above 1024.
	dbToolPorts = nil
	for range 3 {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		dbToolPorts = append(dbToolPorts, l.Addr().(*net.TCPAddr).Port)
		l.Close()
	}
	m := newTestManager(t)
	ctx := context.Background()
	m.setServerKind(ctx, ServerOLS)
	m.store.SetSetting(ctx, adminerPortKey, "46000")
	for _, tool := range dbTools {
		if err := m.prepareDBTool(ctx, tool); err != nil {
			t.Fatal(err)
		}
	}
	a, p := settingOf(ctx, m, adminerPortKey), settingOf(ctx, m, phpMyAdminPortKey)
	if a != strconv.Itoa(dbToolPorts[0]) || p != strconv.Itoa(dbToolPorts[1]) {
		t.Fatalf("ports %q %q, want %v", a, p, dbToolPorts[:2])
	}
	if got := m.dbToolAddr(ctx, phpMyAdminTool); got != "127.0.0.1:"+p {
		t.Fatalf("address %q", got)
	}
	// Kept as they are.
	if err := m.prepareDBTool(ctx, adminerTool); err != nil || settingOf(ctx, m, adminerPortKey) != a {
		t.Fatalf("port changed: %v", err)
	}
	m.setServerKind(ctx, ServerApache)
	if err := m.prepareDBTool(ctx, adminerTool); err != nil || settingOf(ctx, m, adminerPortKey) != "" {
		t.Fatalf("apache: %v, port %q", err, settingOf(ctx, m, adminerPortKey))
	}
}

func TestSplitDBToolAddr(t *testing.T) {
	for addr, want := range map[string]string{
		"unix:/run/nefo-dbtools/adminer.sock": "unix /run/nefo-dbtools/adminer.sock 0",
		"127.0.0.2:80":                        "tcp 127.0.0.2:80 80",
		"127.0.0.1:225":                       "tcp 127.0.0.1:225 225",
		"127.0.0.1:1023":                      "tcp 127.0.0.1:1023 1023",
	} {
		n, target, port, err := splitDBToolAddr(addr)
		if got := fmt.Sprint(n, " ", target, " ", port); err != nil || got != want {
			t.Errorf("%q: %q %v", addr, got, err)
		}
	}
	for _, addr := range []string{"127.0.0.1:1024", "127.0.0.1:46000", "127.0.0.1:0", "10.0.0.1:80", "0.0.0.0:80", "[::1]:80",
		"localhost:80", "127.0.0.1:080", "unix:/tmp/adminer.sock", "unix:/run/nefo-dbtools/x/adminer.sock",
		"unix:/run/nefo-dbtools/Adminer.sock", "unix:/run/nefo-dbtools/adminer", "", "unix:"} {
		if _, _, _, err := splitDBToolAddr(addr); err == nil {
			t.Errorf("%q accepted", addr)
		}
	}
}

// DialDBTool refuses an address that is not one of the tools' before it
// connects.
func TestDialDBToolRefusesOtherAddresses(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	accepted := make(chan struct{}, 1)
	go func() {
		if c, err := l.Accept(); err == nil {
			accepted <- struct{}{}
			c.Close()
		}
	}()
	if c, err := DialDBTool(context.Background(), l.Addr().String()); err == nil {
		c.Close()
		t.Fatalf("connected to %s, a port anyone may open", l.Addr())
	}
	select {
	case <-accepted:
		t.Fatal("the refused address got a connection")
	case <-time.After(100 * time.Millisecond):
	}
}

// The sockets listening for an address, as /proc/net/tcp and tcp6 list
// them: on the address itself or on every address (IPv4 or IPv6), not
// connections, other ports or other addresses.
func TestTCPListeners(t *testing.T) {
	const tcp4 = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:00E1 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 41001 1 0000000000000000 100 0 0 10 0
   1: 0100007F:00E1 0100007F:A1B2 01 00000000:00000000 00:00000000 00000000     0        0 41002 1 0000000000000000 20 4 30 10 -1
   2: 0100007F:A1B2 0100007F:00E1 01 00000000:00000000 00:00000000 00000000  1000        0 41003 1 0000000000000000 20 4 30 10 -1
   3: 00000000:0050 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 41004 1 0000000000000000 100 0 0 10 0
   4: 0200007F:00E2 00000000:0000 0A 00000000:00000000 00:00000000 00000000    33        0 41005 1 0000000000000000 100 0 0 10 0
`
	const tcp6 = `  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000000000000000000000000000:0050 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 51001 1 0000000000000000 100 0 0 10 0
   1: 0000000000000000FFFF00000100007F:00E3 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 51002 1 0000000000000000 100 0 0 10 0
`
	lo, lo2 := net.ParseIP("127.0.0.1"), net.ParseIP("127.0.0.2")
	for _, c := range []struct {
		ip   net.IP
		port int
		want map[string]int
	}{
		{lo, 225, map[string]int{"41001": 1000}},          // not the connection (41002, user 0 until accepted)
		{lo2, 80, map[string]int{"41004": 0, "51001": 0}}, // every address, IPv4 and IPv6
		{lo, 226, map[string]int{}},                       // 127.0.0.2:226 is another address
		{lo2, 226, map[string]int{"41005": 33}},           //
		{lo, 227, map[string]int{"51002": 1000}},          // ::ffff:127.0.0.1
		{lo, 41394, map[string]int{}},                     // a connection only
	} {
		if got := tcpListeners(c.ip, c.port, []byte(tcp4), []byte(tcp6)); !maps.Equal(got, c.want) {
			t.Errorf("%s:%d: %v, want %v", c.ip, c.port, got, c.want)
		}
	}
}

// awaitReload: a reload took effect once new workers accept connections;
// old ones that are slow to stop only delay it; without new workers it
// did not take effect, and a failure the server reports ends the wait.
func TestAwaitReload(t *testing.T) {
	seq := func(states ...[2]bool) func() (bool, bool) {
		var mu sync.Mutex
		i := 0
		return func() (bool, bool) {
			mu.Lock()
			defer mu.Unlock()
			s := states[min(i, len(states)-1)]
			i++
			return s[0], s[1]
		}
	}
	cases := []struct {
		name         string
		check        func() (bool, bool)
		failed       func() bool
		fresh, stale bool
		atLeast      time.Duration
		atMost       time.Duration
	}{
		{"took", seq([2]bool{false, true}, [2]bool{true, false}), nil, true, false, 0, 200 * time.Millisecond},
		{"draining", seq([2]bool{true, true}), nil, true, true, 300 * time.Millisecond, 600 * time.Millisecond},
		{"not taken", seq([2]bool{false, true}), nil, false, true, 800 * time.Millisecond, 1200 * time.Millisecond},
		{"given up", seq([2]bool{false, true}), func() bool { return true }, false, true, 0, 300 * time.Millisecond},
		{"slow but took", seq([2]bool{false, true}, [2]bool{false, true}, [2]bool{false, true}, [2]bool{true, false}), nil, true, false, 0, 300 * time.Millisecond},
	}
	for _, c := range cases {
		start := time.Now()
		fresh, stale := awaitReload(c.check, c.failed, 300*time.Millisecond, 800*time.Millisecond)
		took := time.Since(start)
		if fresh != c.fresh || stale != c.stale || took < c.atLeast || took > c.atMost {
			t.Errorf("%s: fresh %v stale %v after %v", c.name, fresh, stale, took)
		}
	}
}

func TestLogSince(t *testing.T) {
	path := filepath.Join(t.TempDir(), "error.log")
	os.WriteFile(path, []byte("2026/12/05 [emerg] old\n"), 0o644)
	mark := logMark(path)
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	io.WriteString(f, "2026/12/05 [notice] signal\n2026/12/05 [emerg] bind() to unix:/run/x.sock failed (98: Address already in use)\n2026/12/05 [emerg] still could not bind()\n")
	f.Close()
	got := logSince(path, mark, "[emerg]")
	if len(got) != 2 || !strings.Contains(got[1], "still could not bind()") {
		t.Fatalf("got %q", got)
	}
	// A rotated log is read from its start.
	os.WriteFile(path, []byte("[emerg] new\n"), 0o644)
	if got := logSince(path, mark, "[emerg]"); len(got) != 1 || got[0] != "[emerg] new" {
		t.Fatalf("rotated: %q", got)
	}
	if got := logSince(filepath.Join(t.TempDir(), "none"), 0, "[emerg]"); got != nil {
		t.Fatalf("missing log: %q", got)
	}
}

// reloadRunner answers the commands of a reload; reloading appends to the
// web server's error log what the server would.
type reloadRunner struct {
	fakeRunner
	log, onReload string
	calls         []string
}

func (r *reloadRunner) Output(ctx context.Context, name string, args ...string) (string, error) {
	r.calls = append(r.calls, strings.TrimSpace(name+" "+strings.Join(args, " ")))
	if name == "systemctl" && len(args) > 0 && args[0] == "reload" && r.onReload != "" {
		f, err := os.OpenFile(r.log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return "", err
		}
		io.WriteString(f, r.onReload)
		f.Close()
	}
	return r.fakeRunner.Output(ctx, name, args...)
}

func shortReloads(t *testing.T) {
	saved := reloadTimes
	reloadTimes.settle, reloadTimes.limit = 200*time.Millisecond, 2*time.Second
	t.Cleanup(func() { reloadTimes = saved })
}

// A reload Nginx could not apply (a listener it could not open: "nginx -t"
// passes, Nginx logs [emerg] and keeps its old workers) is an error, and
// the error says why; old workers draining are not.
func TestNginxReloadNotTaken(t *testing.T) {
	shortReloads(t)
	savedW, savedL := nginxWorkers, nginxErrorLog
	t.Cleanup(func() { nginxWorkers, nginxErrorLog = savedW, savedL })
	logPath := filepath.Join(t.TempDir(), "error.log")
	nginxErrorLog = func(nginxServer) string { return logPath }
	m := newTestManager(t)
	m.paths.Nginx = t.TempDir()
	r := &reloadRunner{log: logPath}
	m.run = r
	n := nginxServer{m}

	// The old workers stay: the reload did not take effect.
	nginxWorkers = func() map[int]bool { return map[int]bool{101: true, 102: true} }
	r.onReload = "2026/12/05 11:02:16 [emerg] 12279#12279: bind() to 127.0.0.1:46000 failed (98: Address already in use)\n" +
		"2026/12/05 11:02:16 [emerg] 12279#12279: still could not bind()\n"
	start := time.Now()
	err := n.reload(context.Background())
	if err == nil || !strings.Contains(err.Error(), "did not apply") || !strings.Contains(err.Error(), "still could not bind()") {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > time.Second {
		t.Errorf("took %v: the [emerg] line should end the wait", time.Since(start))
	}
	// Nothing in the log: the wait ends at the limit.
	r.onReload = ""
	start = time.Now()
	if err := n.reload(context.Background()); err == nil {
		t.Fatal("a reload without new workers succeeded")
	}
	if time.Since(start) < reloadTimes.limit {
		t.Errorf("took only %v", time.Since(start))
	}
	// Nginx still tries the address again: its reload is not over yet.
	r.onReload = "2026/12/05 11:02:17 [emerg] 12280#12280: bind() to unix:/run/nefo-dbtools/adminer.sock failed (98: Address already in use)\n"
	start = time.Now()
	if err := n.reload(context.Background()); err == nil {
		t.Fatal("a reload without new workers succeeded")
	}
	if time.Since(start) < reloadTimes.limit {
		t.Errorf("took only %v: Nginx was still trying", time.Since(start))
	}

	// New workers, the old ones draining: fine.
	gen := 0
	nginxWorkers = func() map[int]bool {
		if slicesContainCall(r.calls, "systemctl reload nginx", gen) {
			return map[int]bool{201: true}
		}
		return map[int]bool{101: true}
	}
	gen = len(r.calls)
	if err := n.reload(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// slicesContainCall reports whether call was made after the first skip
// calls.
func slicesContainCall(calls []string, call string, skip int) bool {
	for i := skip; i < len(calls); i++ {
		if calls[i] == call {
			return true
		}
	}
	return false
}

// Apache stops when its graceful reload cannot open a listener: an error.
func TestApacheReloadStopped(t *testing.T) {
	shortReloads(t)
	savedW, savedM := apacheWorkers, apacheMain
	t.Cleanup(func() { apacheWorkers, apacheMain = savedW, savedM })
	m := newTestManager(t)
	m.paths.ApacheLogs = t.TempDir()
	r := &reloadRunner{log: filepath.Join(m.paths.ApacheLogs, "error.log"),
		onReload: "(98)Address already in use: AH00072: make_sock: could not bind to address 127.0.0.1:46000\n" +
			"[Sat Dec 05 11:06:40.962508 2026] [mpm_event:alert] [pid 20523] no listening sockets available, shutting down\n"}
	m.run = r
	reloaded := func() bool { return slicesContainCall(r.calls, "systemctl reload apache2", 0) }
	apacheWorkers = func() map[int]bool {
		if reloaded() {
			return nil
		}
		return map[int]bool{11: true}
	}
	apacheMain = func() int {
		if reloaded() {
			return 0
		}
		return 10
	}
	start := time.Now()
	err := apacheServer{m}.reload(context.Background())
	if err == nil || !strings.Contains(err.Error(), "apache stopped") || !strings.Contains(err.Error(), "AH00072") {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > time.Second {
		t.Errorf("took %v", time.Since(start))
	}
}

func TestNginxDropIn(t *testing.T) {
	b := string(nginxDropInBytes())
	mustContain(t, b, "[Service]\n", "RuntimeDirectory=nefo-dbtools\n", "RuntimeDirectoryMode=0700\n", "RuntimeDirectoryPreserve=yes\n",
		"ExecStartPre=-/bin/rm -f /run/nefo-dbtools/adminer.sock /run/nefo-dbtools/phpmyadmin.sock\n")
}

func TestNginxReloadGivenUp(t *testing.T) {
	retry := "[emerg] 1#1: bind() to unix:/run/nefo-dbtools/adminer.sock failed (98: Address already in use)"
	for _, c := range []struct {
		lines []string
		want  bool
	}{
		{nil, false},
		{[]string{retry}, false},
		{[]string{retry, retry, "[emerg] 1#1: still could not bind()"}, true},
		{[]string{"[emerg] 1#1: bind() to 127.0.0.1:80 failed (13: Permission denied)"}, true},
		{[]string{`[emerg] 1#1: unknown directive "x"`}, true},
	} {
		if got := nginxReloadGivenUp(c.lines); got != c.want {
			t.Errorf("%q: %v", c.lines, got)
		}
	}
}

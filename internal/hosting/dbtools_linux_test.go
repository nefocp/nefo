//go:build linux

package hosting

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// testRunDir points the sockets' folder and Nginx's drop-in at a
// temporary folder owned by the user running the tests.
func testRunDir(t *testing.T) string {
	t.Helper()
	savedDir, savedOwner, savedDropIn := dbToolRunDir, dbToolOwner, nginxDropIn
	t.Cleanup(func() { dbToolRunDir, dbToolOwner, nginxDropIn = savedDir, savedOwner, savedDropIn })
	dir := t.TempDir()
	dbToolRunDir = filepath.Join(dir, "run", "nefo-dbtools")
	nginxDropIn = filepath.Join(dir, "systemd", "nginx.service.d", "nefo-dbtools.conf")
	dbToolOwner = os.Getuid()
	os.MkdirAll(filepath.Dir(dbToolRunDir), 0o755) // /run
	return dbToolRunDir
}

// serveDBTool runs a stand-in internal server on a unix socket: 410 for
// /.nefo-check with the token, 404 otherwise.
func serveDBTool(t *testing.T, sock, header, token string) {
	t.Helper()
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(header) == token && r.URL.Path == "/.nefo-check" {
			w.WriteHeader(http.StatusGone)
			return
		}
		http.NotFound(w, r)
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
}

// DialDBTool connects to a socket only in the folder that only root (here:
// the user running the tests) may write to, and only if root listens there.
func TestDialDBToolUnix(t *testing.T) {
	dir := testRunDir(t)
	if err := makeDBToolRunDir(); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("folder: %v %v", fi.Mode(), err)
	}
	sock := adminerTool.socket()
	serveDBTool(t, sock, AdminerTokenHeader, "tok")
	ctx := context.Background()
	c, err := DialDBTool(ctx, "unix:"+sock)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()

	// Someone else listening: refused, before anything is sent.
	dbToolOwner = os.Getuid() + 1
	if c, err := DialDBTool(ctx, "unix:"+sock); err == nil {
		c.Close()
		t.Fatal("connected although the folder and the listener are another user's")
	}
	dbToolOwner = os.Getuid()

	// A folder others may write to: refused.
	os.Chmod(dir, 0o777)
	if c, err := DialDBTool(ctx, "unix:"+sock); err == nil {
		c.Close()
		t.Fatal("connected through a folder anyone may write to")
	}
	os.Chmod(dir, 0o700)

	// A socket outside the folder: refused.
	other := filepath.Join(t.TempDir(), "adminer.sock")
	serveDBTool(t, other, AdminerTokenHeader, "tok")
	if c, err := DialDBTool(ctx, "unix:"+other); err == nil {
		c.Close()
		t.Fatal("connected to a socket outside the folder")
	}
}

// A low port that every user may open (net.ipv4.ip_unprivileged_port_start
// lowered: the default in Docker containers) is used only if root's socket
// listens there. Who accepted the connection does not matter (the socket
// of a connection is user 0's until accepted). Skipped where the test
// cannot open a port below 1024.
func TestDialDBToolLowPortOwner(t *testing.T) {
	var l net.Listener
	for _, p := range dbToolPorts {
		var err error
		if l, err = net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(p)); err == nil {
			break
		}
	}
	if l == nil {
		t.Skip("cannot open a port below 1024 here")
	}
	defer l.Close() // never accepts: the connections wait in its queue
	savedOwner, savedFile := dbToolOwner, unprivilegedPortFile
	t.Cleanup(func() { dbToolOwner, unprivilegedPortFile = savedOwner, savedFile })
	unprivilegedPortFile = filepath.Join(t.TempDir(), "start")
	os.WriteFile(unprivilegedPortFile, []byte("0\n"), 0o644)
	addr := l.Addr().String()
	ctx := context.Background()

	dbToolOwner = os.Getuid() + 1 // "root" is someone else: the listener is not root's
	if c, err := DialDBTool(ctx, addr); err == nil {
		c.Close()
		t.Fatalf("connected to %s, held by user %d", addr, os.Getuid())
	} else if !strings.Contains(err.Error(), "listens on") {
		t.Fatalf("err = %v", err)
	}
	dbToolOwner = os.Getuid()
	c, err := DialDBTool(ctx, addr)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	// Nothing listens: refused before connecting.
	free := 0
	for _, p := range dbToolPorts {
		if q, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(p)); err == nil {
			q.Close()
			free = p
			break
		}
	}
	if free != 0 {
		if _, err := DialDBTool(ctx, "127.0.0.1:"+strconv.Itoa(free)); err == nil || !strings.Contains(err.Error(), "nothing listens") {
			t.Errorf("err = %v", err)
		}
	}
	// Ports below 1024 are root's alone (the default): no question asked.
	os.WriteFile(unprivilegedPortFile, []byte("1024\n"), 0o644)
	dbToolOwner = os.Getuid() + 1
	if c, err := DialDBTool(ctx, addr); err != nil {
		t.Fatal(err)
	} else {
		c.Close()
	}
}

// Nginx's sockets' folder: the drop-in is written, systemd must use it (or
// the tools stay off), and the folder is root's alone.
func TestEnsureNginxRunDir(t *testing.T) {
	dir := testRunDir(t)
	m := newTestManager(t)
	r := &reloadRunner{}
	m.run = r
	ctx := context.Background()
	if err := m.ensureNginxRunDir(ctx); err == nil || !strings.Contains(err.Error(), "does not make") {
		t.Fatalf("err = %v without systemd using the drop-in", err)
	}
	if b, err := os.ReadFile(nginxDropIn); err != nil || !strings.Contains(string(b), "RuntimeDirectory=nefo-dbtools") {
		t.Fatalf("drop-in: %q %v", b, err)
	}
	if !slicesContainCall(r.calls, "systemctl daemon-reload", 0) {
		t.Fatalf("calls %q", r.calls)
	}
	if fileExists(dir) {
		t.Fatal("folder made although Nginx would not have it after a reboot")
	}
	r.outputs = map[string]fakeResult{"systemctl": {out: "RuntimeDirectory=nginx nefo-dbtools\n"}}
	r.calls = nil
	if err := m.ensureNginxRunDir(ctx); err != nil {
		t.Fatal(err)
	}
	if slicesContainCall(r.calls, "systemctl daemon-reload", 0) {
		t.Errorf("daemon-reload again: %q", r.calls)
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Fatalf("folder: %v", err)
	}
	// A folder of someone else's is not used.
	dbToolOwner = os.Getuid() + 1
	if err := m.ensureNginxRunDir(ctx); err == nil {
		t.Fatal("used a folder of another user's")
	}
}

// A socket that a crash left behind goes before Nginx reads its
// configuration (it could not open it again); a live one stays.
func TestRemoveStaleSocket(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, "stale.sock")
	l, err := net.Listen("unix", stale)
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	l.Close()
	live := filepath.Join(dir, "live.sock")
	l2, err := net.Listen("unix", live)
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Close()
	plain := filepath.Join(dir, "file.sock")
	os.WriteFile(plain, nil, 0o600)
	for _, p := range []string{stale, live, plain} {
		removeStaleSocket(p)
	}
	if fileExists(stale) || !fileExists(live) || !fileExists(plain) {
		t.Fatalf("stale %v live %v plain %v", fileExists(stale), fileExists(live), fileExists(plain))
	}
}

// Nginx's test makes the folder (a reboot empties /run) and removes stale
// sockets, when a tool is set up.
func TestNginxDBToolsReady(t *testing.T) {
	dir := testRunDir(t)
	m := newTestManager(t)
	m.paths.Nginx = t.TempDir()
	m.run = &reloadRunner{}
	n := nginxServer{m}
	n.test(context.Background())
	if fileExists(dir) {
		t.Fatal("folder made without a database tool")
	}
	os.MkdirAll(n.sitesDir(), 0o755)
	os.WriteFile(filepath.Join(n.sitesDir(), "_phpmyadmin.conf"), []byte("server {}\n"), 0o600)
	n.test(context.Background())
	if !fileExists(dir) {
		t.Fatal("no folder")
	}
	l, err := net.Listen("unix", phpMyAdminTool.socket())
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	l.Close()
	n.test(context.Background())
	if fileExists(phpMyAdminTool.socket()) {
		t.Fatal("stale socket kept")
	}
}

// checkDBTool: the internal server must answer 410 at /.nefo-check with
// the token; one that does not (another server, the old configuration) is
// reported.
func TestCheckDBTool(t *testing.T) {
	testRunDir(t)
	if err := makeDBToolRunDir(); err != nil {
		t.Fatal(err)
	}
	m := newTestManager(t)
	m.paths.Nginx = t.TempDir()
	ctx := context.Background()
	m.setServerKind(ctx, ServerNginx)
	m.store.SetSetting(ctx, phpMyAdminTokenKey, "0123456789abcdef0123456789abcdef")
	conf := m.dbToolConf(phpMyAdminTool)
	if err := m.checkDBTool(ctx, phpMyAdminTool); err == nil {
		t.Fatal("checked a tool that is not set up")
	}
	os.MkdirAll(filepath.Dir(conf), 0o755)
	os.WriteFile(conf, []byte("server {}\n"), 0o600)
	serveDBTool(t, phpMyAdminTool.socket(), PhpMyAdminTokenHeader, "0123456789abcdef0123456789abcdef")
	if err := m.checkDBTool(ctx, phpMyAdminTool); err != nil {
		t.Fatal(err)
	}
	// The old token (another configuration): 404.
	m.store.SetSetting(ctx, phpMyAdminTokenKey, "fedcba9876543210fedcba9876543210")
	if err := m.checkDBTool(ctx, phpMyAdminTool); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("err = %v", err)
	}
	// Someone else's listener: refused at once.
	dbToolOwner = os.Getuid() + 1
	if err := m.checkDBTool(ctx, phpMyAdminTool); err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("err = %v", err)
	}
}

package hosting

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/nefocp/nefo/internal/version"
)

// The internal servers of phpMyAdmin and Adminer (phpmyadmin.go,
// adminer.go) answer the panel only. The panel sends them a secret token
// and the database passwords the administrator types, and shows their pages
// on its own address: whoever listens where the panel connects gets all of
// it. So they listen only where a website's user (who runs PHP, apps and
// cron jobs) can never listen, even while the web server restarts:
//
//   - Nginx: a unix socket in dbToolRunDir, a folder only root may write
//     to. systemd makes it before Nginx starts (also after a reboot, when
//     /run is empty), keeps it while Nginx is stopped (so "nginx -t" works)
//     and removes a socket that a crash left behind before Nginx starts
//     (nginxDropIn): Nginx would not start otherwise.
//   - Apache cannot listen on a unix socket. Its internal servers are
//     virtual hosts of their own loopback addresses (127.0.0.2, 127.0.0.3)
//     on port 80, which Apache already listens on for the websites: no
//     listener of their own, so nothing that could fail to open and stop
//     Apache from starting (a Listen it cannot open stops Apache, even on a
//     graceful reload).
//   - OpenLiteSpeed cannot listen on a unix socket either (it refuses the
//     address). Its internal servers listen on a free 127.0.0.1 port below
//     1024 (dbToolPorts), which only root may open. A listener it cannot
//     open is only logged: the websites go on.
//
// DialDBTool makes sure the web server is at the other end before the
// panel sends anything, also where the kernel lets every user open ports
// below 1024 (net.ipv4.ip_unprivileged_port_start lowered, as in containers).

// dbTool is one of the database tools.
type dbTool struct {
	name     string // its socket's name and its file in the sites folder
	title    string
	portKey  string // OpenLiteSpeed's port (a setting)
	tokenKey string
	header   string // the request header with the token
	apacheIP string // its address under Apache
}

var (
	adminerTool    = dbTool{"adminer", "Adminer", adminerPortKey, adminerTokenKey, AdminerTokenHeader, "127.0.0.2"}
	phpMyAdminTool = dbTool{"phpmyadmin", "phpMyAdmin", phpMyAdminPortKey, phpMyAdminTokenKey, PhpMyAdminTokenHeader, "127.0.0.3"}
	dbTools        = []dbTool{adminerTool, phpMyAdminTool}
)

// dbToolConf is the file of the tool's internal server in the managed web
// server's sites folder.
func (m *Manager) dbToolConf(t dbTool) string {
	return filepath.Join(m.web().sitesDir(), "_"+t.name+".conf")
}

var (
	// dbToolRunDir holds the sockets of the internal servers under Nginx.
	dbToolRunDir = "/run/nefo-dbtools"
	// nginxDropIn sets the folder up for Nginx's unit (see above).
	nginxDropIn = "/etc/systemd/system/nginx.service.d/nefo-dbtools.conf"
	// dbToolOwner is the owner of the folder and of the process at the
	// other end of a connection (tests change it).
	dbToolOwner = 0
	// unprivilegedPortFile is the lowest port users other than root may
	// open (per network namespace, Linux 4.11 and later).
	unprivilegedPortFile = "/proc/sys/net/ipv4/ip_unprivileged_port_start"
)

// dbToolPorts are the ports OpenLiteSpeed's internal servers may get: below
// 1024, so only root can open them, unassigned by IANA, and below 600, so
// no RPC program (rpc.statd, NFS) picks them at random.
var dbToolPorts = func() []int {
	var out []int
	for p := 225; p <= 241; p++ {
		out = append(out, p)
	}
	return out
}()

func (t dbTool) socket() string { return path.Join(dbToolRunDir, t.name+".sock") }

// dbToolAddr returns where a tool's internal server listens under the
// managed web server, as DialDBTool takes it: "unix:<socket>" (Nginx),
// "127.0.0.2:80" (Apache) or "127.0.0.1:<port>" (OpenLiteSpeed), or "" when
// OpenLiteSpeed has no port below 1024 for it yet (a panel from before
// 0.26 until its next start: the old port is never used again).
func (m *Manager) dbToolAddr(ctx context.Context, t dbTool) string {
	switch m.serverKind() {
	case ServerApache:
		return t.apacheIP + ":80"
	case ServerOLS:
		p, _ := m.store.Setting(ctx, t.portKey)
		if n, err := strconv.Atoi(p); err == nil && strconv.Itoa(n) == p && slices.Contains(dbToolPorts, n) {
			return "127.0.0.1:" + p
		}
		return ""
	}
	return "unix:" + t.socket()
}

// dbToolTarget returns the address and the token the panel sends a tool's
// requests to, or empty strings if it is not installed.
func (m *Manager) dbToolTarget(ctx context.Context, t dbTool, installed bool) (addr, token string) {
	if !installed {
		return "", ""
	}
	token, _ = m.store.Setting(ctx, t.tokenKey)
	addr = m.dbToolAddr(ctx, t)
	if addr == "" || token == "" {
		return "", ""
	}
	return addr, token
}

// prepareDBTool gets a tool's address ready under the managed web server,
// before its internal server is written: the sockets' folder for Nginx, a
// free port below 1024 for OpenLiteSpeed. The caller holds the lock. Under
// Nginx and Apache the port of earlier versions is forgotten.
func (m *Manager) prepareDBTool(ctx context.Context, t dbTool) error {
	switch m.serverKind() {
	case ServerOLS:
		if m.dbToolAddr(ctx, t) != "" {
			return nil
		}
		var taken []int
		for _, o := range dbTools {
			if o != t {
				if p, err := strconv.Atoi(settingOf(ctx, m, o.portKey)); err == nil {
					taken = append(taken, p)
				}
			}
		}
		p, err := freeDBToolPort(taken)
		if err != nil {
			return err
		}
		return m.store.SetSetting(ctx, t.portKey, strconv.Itoa(p))
	case ServerApache:
	default:
		if err := m.ensureNginxRunDir(ctx); err != nil {
			return err
		}
	}
	if settingOf(ctx, m, t.portKey) != "" {
		return m.store.SetSetting(ctx, t.portKey, "")
	}
	return nil
}

func settingOf(ctx context.Context, m *Manager, key string) string {
	v, _ := m.store.Setting(ctx, key)
	return v
}

// freeDBToolPort returns the first of dbToolPorts, other than those in
// taken, that nothing listens on (127.0.0.1 or every address).
func freeDBToolPort(taken []int) (int, error) {
	for _, p := range dbToolPorts {
		if slices.Contains(taken, p) {
			continue
		}
		l, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(p))
		if err != nil {
			continue
		}
		l.Close()
		return p, nil
	}
	return 0, fmt.Errorf("no free port for the database tools between %d and %d on 127.0.0.1: other programs listen on all of them",
		dbToolPorts[0], dbToolPorts[len(dbToolPorts)-1])
}

// nginxDropInBytes is the drop-in of Nginx's unit for the sockets' folder.
func nginxDropInBytes() []byte {
	var socks []string
	for _, t := range dbTools {
		socks = append(socks, t.socket())
	}
	return []byte(fmt.Sprintf(`# Managed by %s. The folder of phpMyAdmin's and Adminer's internal
# servers, which only root may write to: made before Nginx starts, also
# after a reboot, and kept while Nginx is stopped. A socket that a crash
# left behind is removed before Nginx starts, or Nginx could not start.
[Service]
RuntimeDirectory=%s
RuntimeDirectoryMode=0700
RuntimeDirectoryPreserve=yes
ExecStartPre=-/bin/rm -f %s
`, version.AppName, filepath.Base(dbToolRunDir), strings.Join(socks, " ")))
}

// ensureNginxRunDir writes Nginx's drop-in, checks that systemd uses it (or
// Nginx would not start after the next reboot) and makes the folder.
func (m *Manager) ensureNginxRunDir(ctx context.Context) error {
	want := nginxDropInBytes()
	if old, err := os.ReadFile(nginxDropIn); err != nil || !bytes.Equal(old, want) {
		if err := mkdir(filepath.Dir(nginxDropIn), 0o755); err != nil {
			return err
		}
		if err := writeFile(nginxDropIn, want, 0o644); err != nil {
			return err
		}
		if _, err := m.run.Output(ctx, "systemctl", "daemon-reload"); err != nil {
			return fmt.Errorf("systemctl daemon-reload: %w", err)
		}
	}
	out, err := m.run.Output(ctx, "systemctl", "show", "--property=RuntimeDirectory", "nginx.service")
	if err != nil || !slices.Contains(strings.Fields(strings.TrimPrefix(strings.TrimSpace(out), "RuntimeDirectory=")), filepath.Base(dbToolRunDir)) {
		return fmt.Errorf("systemd does not make %s for Nginx (%s): the database tools stay off, or Nginx could not start after a reboot", dbToolRunDir, nginxDropIn)
	}
	return makeDBToolRunDir()
}

// makeDBToolRunDir makes the sockets' folder, owned by root and closed to
// everyone else. One that is not root's is not used.
func makeDBToolRunDir() error {
	fi, err := os.Lstat(dbToolRunDir)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.Mkdir(dbToolRunDir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		fi, err = os.Lstat(dbToolRunDir)
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() || !ownedBy(fi, dbToolOwner) {
		return fmt.Errorf("%s is not a folder of root's: the database tools stay off", dbToolRunDir)
	}
	if fi.Mode().Perm() != 0o700 {
		return os.Chmod(dbToolRunDir, 0o700)
	}
	return nil
}

// nginxDBToolsReady runs before Nginx reads its configuration (test,
// reload, restart) when a tool's internal server is set up: the sockets'
// folder must exist ("nginx -t" fails without it), and a socket nothing
// listens on any more (a crash) must go, or the reload could not open it.
func (n nginxServer) dbToolsReady() {
	used := false
	for _, t := range dbTools {
		if fileExists(filepath.Join(n.sitesDir(), "_"+t.name+".conf")) {
			used = true
		}
	}
	if !used {
		return
	}
	if err := makeDBToolRunDir(); err != nil {
		n.m.log.Warn("database tools", "err", err)
		return
	}
	for _, t := range dbTools {
		removeStaleSocket(t.socket())
	}
}

// removeStaleSocket deletes a unix socket that nobody listens on.
func removeStaleSocket(path string) {
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode().Type() != os.ModeSocket {
		return
	}
	c, err := net.DialTimeout("unix", path, time.Second)
	if err == nil {
		c.Close()
		return
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		os.Remove(path)
	}
}

// ---- reaching an internal server ----

var dbToolSockRe = regexp.MustCompile(`^[a-z]+\.sock$`)

// splitDBToolAddr checks an address as dbToolAddr makes it. network is
// "unix" (addr is then the socket) or "tcp"; port is 0 for a socket.
func splitDBToolAddr(addr string) (network, target string, port int, err error) {
	if sock, ok := strings.CutPrefix(addr, "unix:"); ok {
		if path.Dir(sock) != path.Clean(dbToolRunDir) || !dbToolSockRe.MatchString(path.Base(sock)) {
			return "", "", 0, fmt.Errorf("refusing to connect to %q: not a socket in %s", sock, dbToolRunDir)
		}
		return "unix", sock, 0, nil
	}
	host, p, err := net.SplitHostPort(addr)
	if err != nil {
		return "", "", 0, err
	}
	ip := net.ParseIP(host)
	n, _ := strconv.Atoi(p)
	if ip == nil || ip.To4() == nil || !ip.IsLoopback() || strconv.Itoa(n) != p || n < 1 || n > 1023 {
		return "", "", 0, fmt.Errorf("refusing to connect to %q: not a loopback address with a port below 1024", addr)
	}
	return "tcp", net.JoinHostPort(ip.String(), p), n, nil
}

// nginxDBToolListen returns the socket of an address for Nginx.
func nginxDBToolListen(addr string) (string, bool) {
	network, sock, _, err := splitDBToolAddr(addr)
	return sock, err == nil && network == "unix" && dbToolPathRe.MatchString(sock)
}

var dbToolPathRe = regexp.MustCompile(`^/[A-Za-z0-9/_.-]+$`)

// apacheDBToolAddr reports whether addr is one for Apache: a loopback
// address of its own (not 127.0.0.1, which other programs use) on port 80.
func apacheDBToolAddr(addr string) bool {
	network, target, port, err := splitDBToolAddr(addr)
	return err == nil && network == "tcp" && port == 80 && !strings.HasPrefix(target, "127.0.0.1:")
}

// olsDBToolAddr reports whether addr is one for OpenLiteSpeed.
func olsDBToolAddr(addr string) bool {
	network, target, port, err := splitDBToolAddr(addr)
	return err == nil && network == "tcp" && slices.Contains(dbToolPorts, port) && target == "127.0.0.1:"+strconv.Itoa(port)
}

// DialDBTool connects to a database tool's internal server at addr (as
// AdminerTarget and PhpMyAdminTarget return it: "unix:<socket>" or a
// loopback address with a port below 1024), and makes sure that the web
// server is at the other end, not a program of a website's user that took
// the address while the web server was restarting. A socket must be in a
// folder of root's alone, and root's process must listen on it
// (SO_PEERCRED). A port below 1024 is root's alone, unless the kernel lets
// every user open it (net.ipv4.ip_unprivileged_port_start lowered): then
// every socket listening for the address must be root's, the same ones
// before and after connecting (/proc/net/tcp, tcp6). Only one owner can
// listen for an address at a time, so the connection went to root's.
func DialDBTool(ctx context.Context, addr string) (net.Conn, error) {
	network, target, port, err := splitDBToolAddr(addr)
	if err != nil {
		return nil, err
	}
	refuse := func(err error) error { return fmt.Errorf("refusing to send the database tool's requests: %w", err) }
	var d net.Dialer
	if network == "unix" {
		fi, err := os.Lstat(path.Dir(target))
		if err != nil {
			return nil, err
		}
		if !fi.IsDir() || !ownedBy(fi, dbToolOwner) || fi.Mode().Perm()&0o022 != 0 {
			return nil, refuse(fmt.Errorf("the folder of %s is not root's alone", target))
		}
		conn, err := d.DialContext(ctx, network, target)
		if err != nil {
			return nil, err
		}
		uid, err := peerUID(conn)
		if err == nil && uid != dbToolOwner {
			err = fmt.Errorf("a process of user %d, not the web server, listens on %s", uid, addr)
		}
		if err != nil {
			conn.Close()
			return nil, refuse(err)
		}
		return conn, nil
	}
	if port < unprivilegedPortStart() {
		return d.DialContext(ctx, network, target) // only root can listen there
	}
	host, _, _ := net.SplitHostPort(target)
	before, err := tcpListenerOwners(net.ParseIP(host), port)
	if err != nil {
		return nil, refuse(err)
	}
	conn, err := d.DialContext(ctx, network, target)
	if err != nil {
		return nil, err
	}
	after, err := tcpListenerOwners(net.ParseIP(host), port)
	if err == nil && !maps.Equal(before, after) {
		err = fmt.Errorf("the sockets listening on %s changed while connecting", addr)
	}
	if err != nil {
		conn.Close()
		return nil, refuse(err)
	}
	return conn, nil
}

// unprivilegedPortStart returns the lowest port anyone may listen on, and 0
// (every port) when it cannot tell.
func unprivilegedPortStart() int {
	b, err := os.ReadFile(unprivilegedPortFile)
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return 0
	}
	return n
}

// tcpListeners returns the sockets of the /proc/net/tcp and tcp6 tables
// that listen for connections to ip:port (on ip itself or on every
// address): inode → owner. The owner of a listening socket is the user that
// made it; that of a connection is not reliable (0 until the server accepts
// it, then the user of the process that did, such as the web server's
// workers).
func tcpListeners(ip net.IP, port int, tables ...[]byte) map[string]int {
	out := map[string]int{}
	for _, table := range tables {
		for _, line := range strings.Split(string(table), "\n") {
			// sl local_address rem_address st tx:rx tr:when retrnsmt uid timeout inode
			f := strings.Fields(line)
			if len(f) < 10 || f[3] != "0A" {
				continue
			}
			lip, lport, ok := procNetHostPort(f[1])
			if !ok || lport != port || !(lip.Equal(ip) || lip.IsUnspecified()) {
				continue
			}
			uid, err := strconv.Atoi(f[7])
			if err != nil {
				uid = -1
			}
			out[f[9]] = uid
		}
	}
	return out
}

// procNetHostPort reads an address of /proc/net/tcp or tcp6
// ("0100007F:00E1").
func procNetHostPort(s string) (net.IP, int, bool) {
	host, port, ok := strings.Cut(s, ":")
	if !ok {
		return nil, 0, false
	}
	p, err := strconv.ParseUint(port, 16, 16)
	if err != nil {
		return nil, 0, false
	}
	raw, err := hex.DecodeString(host)
	if err != nil || (len(raw) != 4 && len(raw) != 16) {
		return nil, 0, false
	}
	// The kernel prints each 32-bit word in host order (little endian).
	for i := 0; i+4 <= len(raw); i += 4 {
		raw[i], raw[i+1], raw[i+2], raw[i+3] = raw[i+3], raw[i+2], raw[i+1], raw[i]
	}
	return net.IP(raw), int(p), true
}

// tcpListenerOwners reads the sockets listening for ip:port (see
// tcpListeners) and checks that there are some, all of them root's.
func tcpListenerOwners(ip net.IP, port int) (map[string]int, error) {
	var tables [][]byte
	for _, name := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		b, err := os.ReadFile(name)
		if err != nil && !(name == "/proc/net/tcp6" && errors.Is(err, os.ErrNotExist)) {
			return nil, err
		}
		tables = append(tables, b)
	}
	owners := tcpListeners(ip, port, tables...)
	if len(owners) == 0 {
		return nil, fmt.Errorf("nothing listens on %s", net.JoinHostPort(ip.String(), strconv.Itoa(port)))
	}
	for _, uid := range owners {
		if uid != dbToolOwner {
			return nil, fmt.Errorf("a process of user %d, not the web server, listens on %s", uid, net.JoinHostPort(ip.String(), strconv.Itoa(port)))
		}
	}
	return owners, nil
}

// checkDBTool asks a tool's internal server, after a reload that set it up
// or changed it, for /.nefo-check: it answers 410 itself, with the right
// token only. So the web server listens at the tool's address (DialDBTool),
// with this configuration.
func (m *Manager) checkDBTool(ctx context.Context, t dbTool) error {
	addr, token := m.dbToolTarget(ctx, t, fileExists(m.dbToolConf(t)))
	if addr == "" {
		return fmt.Errorf("%s has no internal address", t.title)
	}
	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			DialContext:       func(ctx context.Context, _, _ string) (net.Conn, error) { return DialDBTool(ctx, addr) },
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	var last error
	for i := 0; i < 10; i++ {
		if i > 0 {
			time.Sleep(300 * time.Millisecond)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost/.nefo-check", nil)
		if err != nil {
			return err
		}
		req.Header.Set(t.header, token)
		resp, err := client.Do(req)
		if err != nil {
			last = err
			if strings.Contains(err.Error(), "refusing") {
				break // someone else listens there: no point in waiting
			}
			continue
		}
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		if resp.StatusCode == http.StatusGone {
			return nil
		}
		last = fmt.Errorf("HTTP %d instead of 410", resp.StatusCode)
	}
	return fmt.Errorf("%s's internal server does not answer at %s: %w", t.title, addr, last)
}

package redisui

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nefocp/nefo/internal/fsutil"
)

// Before the panel sends a password, it makes sure Redis is at the other
// end. While Redis is stopped, any program on the server (a website's PHP)
// can listen on 127.0.0.1:6379, or make a file where the socket should be,
// and collect what the panel sends. So:
//
//   - the Unix socket must be a socket owned by root or Redis's user, in a
//     folder that only they can write to (/run/redis);
//   - over TCP, the panel looks up its own connection in /proc/net/tcp:
//     the other end must belong to root or Redis's user.

// redisUsers are the accounts Redis (or Valkey) runs as.
var redisUsers = []string{"redis", "valkey"}

// procNetTCP lists the kernel's TCP sockets; tests point it elsewhere.
var procNetTCP = []string{"/proc/net/tcp", "/proc/net/tcp6"}

// tcpEstablished is the st column of an ESTABLISHED socket in /proc/net/tcp.
const tcpEstablished = "01"

// trustedUID reports whether uid is root or the account Redis runs as.
func trustedUID(uid int) bool {
	if uid == 0 {
		return true
	}
	for _, name := range redisUsers {
		if u, err := user.Lookup(name); err == nil && u.Uid == strconv.Itoa(uid) {
			return true
		}
	}
	return false
}

// trustSocket checks Redis's Unix socket and its folder. A missing socket
// gives an error that wraps os.ErrNotExist (Redis is not running).
func trustSocket(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("%s is not a socket", path)
	}
	if uid, _ := fsutil.Owner(fi); !trustedUID(uid) {
		return fmt.Errorf("%s belongs to user ID %d, not to Redis", path, uid)
	}
	dir := filepath.Dir(path)
	di, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !di.IsDir() {
		return fmt.Errorf("%s is not a folder", dir)
	}
	if uid, _ := fsutil.Owner(di); !trustedUID(uid) || di.Mode().Perm()&0o002 != 0 {
		return fmt.Errorf("other users can make files in %s", dir)
	}
	return nil
}

// trustPeer checks who owns the other end of a TCP connection to Redis.
func trustPeer(c net.Conn) error {
	local, ok1 := c.LocalAddr().(*net.TCPAddr)
	remote, ok2 := c.RemoteAddr().(*net.TCPAddr)
	if !ok1 || !ok2 {
		return errors.New("not a TCP connection")
	}
	uid, err := peerUID(procNetTCP, remote.AddrPort(), local.AddrPort())
	if err != nil {
		return err
	}
	if !trustedUID(uid) {
		return fmt.Errorf("the program listening on %s runs as user ID %d, not as Redis", remote, uid)
	}
	return nil
}

// peerUID finds the socket whose local address is server and remote
// address is client (the server's end of the panel's connection) in the
// /proc/net/tcp files, and returns the user ID that owns it.
func peerUID(files []string, server, client netip.AddrPort) (int, error) {
	server = netip.AddrPortFrom(server.Addr().Unmap(), server.Port())
	client = netip.AddrPortFrom(client.Addr().Unmap(), client.Port())
	for _, name := range files {
		f, err := os.Open(name)
		if err != nil {
			continue
		}
		uid, found, err := findSocket(io.LimitReader(f, 16<<20), server, client)
		f.Close()
		if err != nil {
			return 0, err
		}
		if found {
			return uid, nil
		}
	}
	return 0, fmt.Errorf("could not find who listens on %s", server)
}

// findSocket returns the owner of the ESTABLISHED socket with this address
// pair. Other states are skipped: the kernel shows user ID 0 for a socket in
// TIME_WAIT (or FIN_WAIT2 after close), and an old connection with the same
// address pair can still be listed before the live one. Taking its 0 would
// make a website's listener look like root's, so it would be trusted.
func findSocket(r io.Reader, server, client netip.AddrPort) (int, bool, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 4096), 4096)
	for sc.Scan() {
		// sl local_address rem_address st tx_queue:rx_queue tr:tm->when retrnsmt uid ...
		f := strings.Fields(sc.Text())
		if len(f) < 8 || f[0] == "sl" || f[3] != tcpEstablished {
			continue
		}
		l, ok1 := parseProcAddr(f[1])
		rem, ok2 := parseProcAddr(f[2])
		if !ok1 || !ok2 || l != server || rem != client {
			continue
		}
		uid, err := strconv.Atoi(f[7])
		if err != nil {
			return 0, false, err
		}
		return uid, true, nil
	}
	return 0, false, sc.Err()
}

// parseProcAddr reads an address of /proc/net/tcp ("0100007F:18EB") or
// /proc/net/tcp6: the address in 32-bit words of the machine's byte order
// (little-endian on amd64 and arm64), the port in hexadecimal.
func parseProcAddr(s string) (netip.AddrPort, bool) {
	host, port, ok := strings.Cut(s, ":")
	if !ok {
		return netip.AddrPort{}, false
	}
	p, err := strconv.ParseUint(port, 16, 16)
	if err != nil {
		return netip.AddrPort{}, false
	}
	b, err := hex.DecodeString(host)
	if err != nil || (len(b) != 4 && len(b) != 16) {
		return netip.AddrPort{}, false
	}
	for i := 0; i < len(b); i += 4 {
		b[i], b[i+1], b[i+2], b[i+3] = b[i+3], b[i+2], b[i+1], b[i]
	}
	var a netip.Addr
	if len(b) == 4 {
		a = netip.AddrFrom4([4]byte(b))
	} else {
		a = netip.AddrFrom16([16]byte(b))
	}
	return netip.AddrPortFrom(a.Unmap(), uint16(p)), true
}

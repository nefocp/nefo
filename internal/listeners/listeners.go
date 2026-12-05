// Package listeners gives the panel its listening sockets.
//
// On a server, systemd holds the panel's ports (socket activation): the
// socket units nefo.socket (the panel) and nefo-tools.socket (the
// database tools) listen, and pass their sockets to nefo.service each time
// it starts. While the panel restarts (an update, Restart in Settings,
// systemctl restart nefo), the ports stay taken by systemd, so no other
// program on the server, such as a website's code, can listen on them and
// show a sign-in page of its own.
//
// When systemd passes no socket (development, no socket units yet, a socket
// unit that failed), the panel listens itself, as before. The panel writes
// the socket units (units.go) and moves to them without a moment where a
// port is free (Switch).
package listeners

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
)

// Names of the sockets systemd passes (FileDescriptorName= in the units).
const (
	NamePanel = "panel"
	NameTools = "tools"
)

// Named is a listening socket with the name systemd gave it.
type Named struct {
	Name string
	net.Listener
}

// Port returns the TCP port the socket listens on (0 if unknown).
func (n Named) Port() int { return portOf(n.Addr()) }

func portOf(a net.Addr) int {
	if t, ok := a.(*net.TCPAddr); ok {
		return t.Port
	}
	return 0
}

// listenFDsStart is SD_LISTEN_FDS_START: the first socket systemd passes.
const listenFDsStart = 3

// maxFDs bounds LISTEN_FDS: the panel's units pass two sockets.
const maxFDs = 16

// parseEnv reads systemd's socket activation variables, as
// sd_listen_fds_with_names does: n sockets from file descriptor 3 on, for
// the process pid only (LISTEN_PID), named by LISTEN_FDNAMES (colon
// separated). A missing or wrong variable means none. Names are "unknown"
// when LISTEN_FDNAMES does not name each socket.
func parseEnv(pid int, listenPID, listenFDs, fdNames string) []string {
	if listenPID == "" || listenFDs == "" {
		return nil
	}
	if p, err := strconv.Atoi(listenPID); err != nil || p != pid {
		return nil
	}
	n, err := strconv.Atoi(listenFDs)
	if err != nil || n <= 0 || n > maxFDs {
		return nil
	}
	given := strings.Split(fdNames, ":")
	names := make([]string, n)
	for i := range names {
		names[i] = "unknown"
		if fdNames != "" && len(given) == n && given[i] != "" {
			names[i] = given[i]
		}
	}
	return names
}

// unsetEnv removes the activation variables, so the programs the panel
// starts do not think the sockets are theirs.
func unsetEnv() {
	for _, k := range []string{"LISTEN_PID", "LISTEN_FDS", "LISTEN_FDNAMES"} {
		os.Unsetenv(k)
	}
}

// Inherited returns the TCP sockets systemd passed to this process, and
// removes the variables. A passed file that is not a listening TCP socket
// is closed and left out.
func Inherited() []Named {
	names := parseEnv(os.Getpid(), os.Getenv("LISTEN_PID"), os.Getenv("LISTEN_FDS"), os.Getenv("LISTEN_FDNAMES"))
	unsetEnv()
	var out []Named
	for i, name := range names {
		fd := listenFDsStart + i
		f := os.NewFile(uintptr(fd), "listen-"+name)
		if f == nil {
			continue
		}
		closeOnExec(fd)
		ln, err := net.FileListener(f)
		f.Close() // FileListener has its own copy
		if err != nil {
			continue
		}
		if _, ok := ln.(*net.TCPListener); !ok {
			ln.Close()
			continue
		}
		out = append(out, Named{Name: name, Listener: ln})
	}
	return out
}

// Sorted are the inherited sockets the panel serves on.
type Sorted struct {
	Panel []Named // the panel's sockets on the configured port
	Tools []Named // the database tools' sockets on the configured port
	// OldPanel and OldTools are sockets of the same name on another port:
	// the port in config.json changed since systemd opened them.
	OldPanel []Named
	OldTools []Named
}

// Sort assigns inherited sockets by name and port. A socket without a
// known name goes by its port alone; one that fits nothing is closed.
func Sort(in []Named, panelPort, toolsPort int) Sorted {
	var s Sorted
	for _, n := range in {
		p := n.Port()
		switch {
		case n.Name == NamePanel && p == panelPort:
			s.Panel = append(s.Panel, n)
		case n.Name == NameTools && toolsPort != 0 && p == toolsPort:
			s.Tools = append(s.Tools, n)
		case n.Name == NamePanel:
			s.OldPanel = append(s.OldPanel, n)
		case n.Name == NameTools:
			s.OldTools = append(s.OldTools, n)
		case p == panelPort:
			s.Panel = append(s.Panel, n)
		case toolsPort != 0 && p == toolsPort:
			s.Tools = append(s.Tools, n)
		default:
			n.Close()
		}
	}
	return s
}

// ErrNotActivatable is returned by ListenStream for an address systemd
// cannot listen on for the panel (a host name, an IPv6 zone): the panel
// then listens itself.
var ErrNotActivatable = errors.New("not an address a socket unit can listen on")

// ListenStream returns the ListenStream= value of a socket unit that
// listens on exactly the addresses Go's net.Listen("tcp", listen) does:
//   - ":PORT", "0.0.0.0:PORT" and "[::]:PORT": every IPv4 and IPv6
//     address (Go opens one IPv6 socket that also takes IPv4, even for
//     0.0.0.0), which is "PORT" with BindIPv6Only=both;
//   - an IPv4 or IPv6 address: that address, "1.2.3.4:PORT" or "[::1]:PORT";
//   - "localhost": 127.0.0.1, the address Go picks for it.
func ListenStream(listen string) (string, error) {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", err
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 {
		return "", fmt.Errorf("port %q: %w", port, ErrNotActivatable)
	}
	if host == "" {
		return strconv.Itoa(p), nil
	}
	if strings.EqualFold(host, "localhost") {
		host = "127.0.0.1"
	}
	a, err := netip.ParseAddr(host)
	if err != nil || a.Zone() != "" {
		return "", fmt.Errorf("host %q: %w", host, ErrNotActivatable)
	}
	a = a.Unmap()
	switch {
	case a.IsUnspecified():
		return strconv.Itoa(p), nil
	case a.Is4():
		return a.String() + ":" + strconv.Itoa(p), nil
	default:
		return "[" + a.String() + "]:" + strconv.Itoa(p), nil
	}
}

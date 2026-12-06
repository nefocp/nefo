//go:build linux

package bindfilter

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// ProbeMain is "nefo bindfilter probe", which Probe runs in a transient
// service and in a scope; with attach, it attaches the filter to its own
// control group first, as a unit's ExecStartPre does. Then it becomes
// nobody (the filter lets root through), tries to bind a TCP and a UDP
// port on 127.0.0.1 and a TCP port on ::1 (when the server has IPv6), and
// prints "blocked" when the filter refused each of them, or "open" and
// those it did not. The filter answers before the kernel looks at the
// port, so any port tells.
func ProbeMain(attach bool) int {
	if attach {
		if err := AttachSelf(nil); err != nil {
			fmt.Println("error:", err)
			return 2
		}
	}
	if os.Getuid() == 0 {
		// syscall's Setgid and Setuid change every thread of the process.
		if err := errors.Join(syscall.Setgroups(nil), syscall.Setgid(65534), syscall.Setuid(65534)); err != nil {
			fmt.Println("error: become nobody:", err)
			return 2
		}
	}
	port := 20000 + rand.IntN(10000)
	var open []string
	tried := 0
	for _, t := range []struct {
		name   string
		family int
		typ    int
	}{{"tcp4", unix.AF_INET, unix.SOCK_STREAM}, {"udp4", unix.AF_INET, unix.SOCK_DGRAM}, {"tcp6", unix.AF_INET6, unix.SOCK_STREAM}} {
		err := tryBind(t.family, t.typ, port)
		switch {
		case errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES):
			tried++
		case errors.Is(err, syscall.EAFNOSUPPORT) || errors.Is(err, syscall.EADDRNOTAVAIL):
			// no IPv6 on this server
		default: // bound, or in use: the filter let it through
			tried++
			open = append(open, t.name)
		}
	}
	if tried == 0 {
		fmt.Println("error: no socket could be made")
		return 2
	}
	if len(open) > 0 {
		fmt.Println("open " + strings.Join(open, " "))
		return 3
	}
	fmt.Println("blocked")
	return 0
}

func tryBind(family, typ, port int) error {
	fd, err := unix.Socket(family, typ|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if family == unix.AF_INET6 {
		return unix.Bind(fd, &unix.SockaddrInet6{Port: port, Addr: [16]byte{15: 1}})
	}
	return unix.Bind(fd, &unix.SockaddrInet4{Port: port, Addr: [4]byte{127, 0, 0, 1}})
}

// ExecMain is "nefo bindfilter exec <program> [args]", which UserCommand
// runs in a new scope: it attaches the filter to the scope, then replaces
// itself with the program (runuser), which keeps the scope. If the filter
// cannot be attached, the command does not run.
func ExecMain(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: nefo bindfilter exec <program> [args]")
	}
	if err := AttachSelf(nil); err != nil {
		return err
	}
	path, err := exec.LookPath(args[0])
	if err != nil {
		return err
	}
	return syscall.Exec(path, args, os.Environ())
}

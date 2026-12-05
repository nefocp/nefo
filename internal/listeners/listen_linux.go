//go:build linux

package listeners

import (
	"context"
	"net"
	"syscall"
)

func closeOnExec(fd int) { syscall.CloseOnExec(fd) }

// soReusePort is SO_REUSEPORT on Linux.
const soReusePort = 0xf

// Listen opens a TCP listener on addr as net.Listen does. With reusePort
// it sets SO_REUSEPORT first, so that systemd (ReusePort=yes in the
// panel's socket units) and Switch can open the same port while the panel
// still listens: the port is never free in between. Linux lets only
// sockets of the same user (root) share a port this way, so a website's
// user still cannot listen on it.
func Listen(addr string, reusePort bool) (net.Listener, error) {
	lc := net.ListenConfig{}
	if reusePort {
		lc.Control = func(_, _ string, c syscall.RawConn) error {
			var serr error
			err := c.Control(func(fd uintptr) {
				serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, soReusePort, 1)
			})
			if err != nil {
				return err
			}
			return serr
		}
	}
	return lc.Listen(context.Background(), "tcp", addr)
}

// hold opens a socket on addr like Listen with reusePort, but with an
// accept queue of one: it only keeps the port taken while Switch moves the
// panel to systemd's sockets. A new connection that the kernel gives to
// this socket rather than to the panel's waits in it (and is reset when
// Switch closes it); with the queue full, the next ones are dropped and
// the browser sends them again a second later, to the panel.
func hold(addr string) (net.Listener, error) {
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var serr error
		err := c.Control(func(fd uintptr) {
			serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, soReusePort, 1)
		})
		if err != nil {
			return err
		}
		return serr
	}}
	ln, err := lc.Listen(context.Background(), "tcp", addr)
	if err != nil {
		return nil, err
	}
	// listen(2) again only changes the queue length.
	if raw, err := ln.(*net.TCPListener).SyscallConn(); err == nil {
		raw.Control(func(fd uintptr) { syscall.Listen(int(fd), 0) })
	}
	return ln, nil
}

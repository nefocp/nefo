//go:build !linux

package listeners

import "net"

func closeOnExec(int) {}

// Listen opens a TCP listener on addr. Systems other than Linux have no
// socket activation for the panel: reusePort is ignored.
func Listen(addr string, reusePort bool) (net.Listener, error) {
	return net.Listen("tcp", addr)
}

func hold(addr string) (net.Listener, error) { return net.Listen("tcp", addr) }

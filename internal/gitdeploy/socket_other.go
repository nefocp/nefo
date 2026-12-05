//go:build !unix

package gitdeploy

import (
	"errors"
	"net"
)

// SocketGroup returns -1: the listener runs on Linux only.
func SocketGroup() int { return -1 }

// ListenSocket fails: the webhook listener runs on Linux only.
func ListenSocket(path string, gid int) (net.Listener, error) {
	return nil, errors.New("the Git webhook listener needs a Unix system")
}

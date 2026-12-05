//go:build !linux

package hosting

import (
	"errors"
	"net"
	"os"
)

// The database tools' internal servers run on Linux only (see dbtools.go).

func ownedBy(fi os.FileInfo, uid int) bool { return false }

func peerUID(conn net.Conn) (int, error) {
	return 0, errors.New("cannot tell who listens on this system")
}

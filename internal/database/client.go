package database

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// The mariadb and mysql clients run SQL files as the panel feeds them on
// stdin, for an import (Import) and for a switch of the server
// (importSwitchDump). Besides SQL, such a file may hold the client's own
// commands: \! (system) runs a shell command, \. (source) reads another
// file, \T (tee) writes one, and LOAD DATA LOCAL INFILE copies a file of
// this server into a table. The client runs as root, so a dump from
// another server, a website import or a backup found on a storage could
// do anything with them. These options turn all of that off:
//
//   - --binary-mode: no client command but DELIMITER and \C (character
//     set), in both clients when the input is not a terminal. It also
//     keeps a \r before a line end and NUL bytes as they are, instead of
//     dropping the \r and stopping at a NUL; a dump made by mysqldump or
//     mariadb-dump has neither outside strings, where they change nothing.
//   - --local-infile=0: LOAD DATA LOCAL INFILE is refused.
//   - --sandbox (MariaDB 10.5.25, 10.6.18, 10.11.8, 11.0.6, 11.1.5, 11.2.4,
//     11.4.2 and later) and --skip-system-command (MySQL 8.0.40, 8.4.3, 9.1
//     and later), where the client has them, refuse the commands again, in
//     case one got through.
//
// MariaDB's newer dumps start with the line /*M!999999\- enable the sandbox
// mode */, which turns sandbox mode on in clients that know it and stops
// older ones (and MySQL's) with "Unknown command '\-'": the panel leaves it
// out (skipSandboxLine) and passes --sandbox itself where it can.

// clientSafety returns the options that keep engine e's client from doing
// anything but sending SQL (see above).
func (m *Manager) clientSafety(ctx context.Context, e Engine) []string {
	args := []string{"--binary-mode", "--local-infile=0"}
	if f := m.clientLockdown(ctx, e); f != "" {
		args = append(args, f)
	}
	return args
}

// lockdown is the client option that refuses the system command, and how
// its --help names it.
func (e Engine) lockdown() (option, help string) {
	if e == MySQL {
		return "--skip-system-command", "--system-command"
	}
	return "--sandbox", "--sandbox"
}

// clientID identifies the installed client of engine e, so that a new
// version (an upgrade, a switch) is asked again; "" when it can't be found.
// Tests replace it.
var clientID = func(e Engine) string {
	p, err := exec.LookPath(e.client())
	if err != nil {
		return ""
	}
	fi, err := os.Stat(p)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s %d %d", p, fi.Size(), fi.ModTime().UnixNano())
}

// clientLockdown returns the client's lockdown option (see lockdown), or
// "" for a client too old to have it. It asks the client's --help once per
// version of the client.
func (m *Manager) clientLockdown(ctx context.Context, e Engine) string {
	id := clientID(e)
	m.clientMu.Lock()
	defer m.clientMu.Unlock()
	if c, ok := m.clientOpts[e]; ok && id != "" && c.id == id {
		return c.option
	}
	option, help := e.lockdown()
	out, err := m.run.Output(ctx, e.client(), "--no-defaults", "--help")
	if err != nil {
		// Not cached: the next import asks again.
		m.log.Warn("could not ask the database client for its options", "client", e.client(), "err", err)
		return ""
	}
	if !strings.Contains(out, help) {
		option = ""
	}
	if m.clientOpts == nil {
		m.clientOpts = map[Engine]clientOption{}
	}
	m.clientOpts[e] = clientOption{id: id, option: option}
	return option
}

// clientOption is what clientLockdown found for a client.
type clientOption struct {
	id     string // see clientID
	option string
}

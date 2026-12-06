package bindfilter

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// procRoot and cgroupRoot are /proc and /sys/fs/cgroup; tests replace them.
var (
	procRoot   = "/proc"
	cgroupRoot = "/sys/fs/cgroup"
)

// ListeningPorts returns the TCP ports that the processes of a control
// group ("/system.slice/panel-daemon-3.service") listen on, from /proc:
// the sockets each process holds, matched with the listening sockets of
// /proc/net/tcp and tcp6. The panel uses it once, to keep the ports of
// background programs that listened before they got the filter.
func ListeningPorts(controlGroup string) ([]int, error) {
	b, err := os.ReadFile(filepath.Join(cgroupRoot, filepath.Clean("/"+controlGroup), "cgroup.procs"))
	if err != nil {
		return nil, err
	}
	inodes := map[string]bool{}
	for _, pid := range strings.Fields(string(b)) {
		if _, err := strconv.Atoi(pid); err != nil {
			continue
		}
		fds, _ := os.ReadDir(filepath.Join(procRoot, pid, "fd"))
		for _, fd := range fds {
			link, err := os.Readlink(filepath.Join(procRoot, pid, "fd", fd.Name()))
			if err != nil {
				continue
			}
			if ino, ok := strings.CutPrefix(link, "socket:["); ok {
				inodes[strings.TrimSuffix(ino, "]")] = true
			}
		}
	}
	var ports []int
	for _, f := range []string{"tcp", "tcp6"} {
		text, err := os.ReadFile(filepath.Join(procRoot, "net", f))
		if err == nil {
			ports = append(ports, listeningIn(string(text), inodes)...)
		}
	}
	slices.Sort(ports)
	return slices.Compact(ports), nil
}

// listeningIn reads /proc/net/tcp (or tcp6): the local ports of the
// listening sockets (state 0A) whose inode is in inodes.
func listeningIn(text string, inodes map[string]bool) []int {
	var out []int
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		// sl local_address rem_address st tx_queue:rx_queue tr:tm->when retrnsmt uid timeout inode
		if len(f) < 10 || f[3] != "0A" || !inodes[f[9]] {
			continue
		}
		i := strings.LastIndexByte(f[1], ':')
		if i < 0 {
			continue
		}
		if p, err := strconv.ParseUint(f[1][i+1:], 16, 16); err == nil && p > 0 {
			out = append(out, int(p))
		}
	}
	return out
}

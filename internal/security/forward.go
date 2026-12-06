package security

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/run"
	"github.com/nefocp/nefo/internal/usererr"
)

// Port forwarding: a port of the server passes its connections on to
// another port of the server (2222 → 22) or to a port of another host
// (8080 → 10.0.0.5:80), through ufw's iptables.
//
// ufw reads the *nat sections of before.rules on each start but never
// clears the nat table's own chains, so rules written there pile up with
// every "ufw reload" and stay after they are removed from the file. The
// panel uses ufw's hook instead: ufw runs /etc/ufw/after.init (when it is
// executable) with "start" once its own rules are loaded and with "stop"
// when it stops; a reload is a stop and a start. A marked block in
// after.init runs the panel's script, nefo-forward.init, which removes its
// chains and loads them again from nefo-forward.rules (and
// nefo-forward6.rules for IPv6) with iptables-restore --noflush:
//
//   - nat: "nefo-forward", from PREROUTING: DNAT. A local target keeps the
//     address the client connected to and changes the port only
//     ("--to-destination :22"), which does what REDIRECT does without its
//     kernel module. A program that listens on 127.0.0.1 alone can't be
//     reached that way (the kernel drops outside packets sent to loopback
//     unless route_localnet is on, which would expose every such program):
//     the panel refuses those targets.
//   - nat: "nefo-forward-post", from POSTROUTING: MASQUERADE for a remote
//     target, which then answers the server, not the client directly.
//   - filter: "nefo-forward-in" from ufw-before-input and "nefo-forward-fwd"
//     from ufw-before-forward accept the connections that came in on a
//     forwarded port (conntrack's original port), so the target's own port
//     stays closed to direct connections.
//
// A remote target needs net.ipv4.ip_forward, which the panel turns on
// (/etc/sysctl.d/60-nefo-forward.conf) while such a forward exists and
// turns off again when the last one goes, if it was off before and Docker,
// which needs it too, isn't running. Bans of the sshd and panel jails and
// country blocking still apply: fail2ban sees the target port after DNAT,
// country blocking the outside port before it (and covers a forward whose
// target port it covers).

// Forward is one port forward.
type Forward struct {
	ID      int    `json:"id"`
	Proto   string `json:"proto"` // tcp or udp
	Port    int    `json:"port"`  // the outside port
	ToAddr  string `json:"to_addr"`
	ToPort  int    `json:"to_port"`
	Comment string `json:"comment"`
}

// Remote reports whether the target is another host.
func (f Forward) Remote() bool { return f.ToAddr != "" }

// Forward warnings, which the administrator confirms before the forward is
// added.
const (
	WarnTargetLimited      = "target_limited"       // the firewall limits or closes the target port
	WarnTargetService      = "target_service"       // a database, cache or similar service
	WarnTargetSSH          = "target_ssh"           // SSH on one more port
	WarnTargetNotListening = "target_not_listening" // nothing listens on the target port now
	WarnRemote             = "remote"               // ip_forward, and the target sees the server's address
)

// sensitivePorts are services that should rarely face the internet.
var sensitivePorts = map[int]string{3306: "MySQL/MariaDB", 5432: "PostgreSQL", 6379: "Redis", 11211: "Memcached",
	27017: "MongoDB", 9200: "Elasticsearch", 5984: "CouchDB", 2379: "etcd", 9000: "PHP-FPM", 8983: "Solr"}

// maxForwards is how many forwards the panel keeps.
const maxForwards = 50

// The files, replaceable in tests.
type forwardPaths struct {
	ufwDir   string // /etc/ufw
	sysctlD  string // /etc/sysctl.d
	procFwd  string // /proc/sys/net/ipv4/ip_forward
	procUDP  []string
	procTCPL []string
}

func (m *Manager) fwd() forwardPaths {
	p := m.fwdPaths
	if p.ufwDir == "" {
		p.ufwDir = "/etc/ufw"
	}
	if p.sysctlD == "" {
		p.sysctlD = "/etc/sysctl.d"
	}
	if p.procFwd == "" {
		p.procFwd = "/proc/sys/net/ipv4/ip_forward"
	}
	if p.procUDP == nil {
		p.procUDP = []string{"/proc/net/udp", "/proc/net/udp6"}
	}
	if p.procTCPL == nil {
		p.procTCPL = m.procNet
		if p.procTCPL == nil {
			p.procTCPL = []string{"/proc/net/tcp", "/proc/net/tcp6"}
		}
	}
	return p
}

// listeners returns the local addresses that listen on a port: TCP sockets
// in LISTEN, or bound UDP sockets.
func listeners(files []string, port int, udp bool) []netip.Addr {
	var out []netip.Addr
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n")[1:] {
			fields := strings.Fields(line)
			if len(fields) < 4 || (!udp && fields[3] != "0A") || (udp && fields[3] != "07") {
				continue
			}
			a, p, ok := procAddr(fields[1])
			if ok && p == port {
				out = append(out, a)
			}
		}
	}
	return out
}

// CheckForward validates a new forward against the ones there are and the
// server, and returns the warnings the administrator must confirm. own
// tells whether an address is one of the server's.
func (m *Manager) CheckForward(ctx context.Context, f Forward, existing []Forward, own func(netip.Addr) bool) (Forward, []string, error) {
	f.Proto = strings.ToLower(strings.TrimSpace(f.Proto))
	f.ToAddr = strings.TrimSpace(f.ToAddr)
	f.Comment = strings.TrimSpace(f.Comment)
	if f.Proto != "tcp" && f.Proto != "udp" {
		return f, nil, usererr.New("invalid_rule")
	}
	if f.Port < 1 || f.Port > 65535 {
		return f, nil, usererr.New("invalid_port", strconv.Itoa(f.Port))
	}
	if f.ToPort < 1 || f.ToPort > 65535 {
		return f, nil, usererr.New("invalid_port", strconv.Itoa(f.ToPort))
	}
	if len(f.Comment) > 60 || strings.ContainsAny(f.Comment, "'\"\n\r\\`$") {
		return f, nil, usererr.New("invalid_comment")
	}
	if len(existing) >= maxForwards {
		return f, nil, usererr.New("too_many_forwards", strconv.Itoa(maxForwards))
	}
	ssh := m.sshPort(ctx)
	if f.Port == ssh || f.Port == m.panelPort || m.isToolsPort(f.Port) {
		return f, nil, usererr.New("forward_port_reserved", strconv.Itoa(f.Port))
	}
	for _, e := range existing {
		if e.Proto == f.Proto && e.Port == f.Port {
			return f, nil, usererr.New("forward_exists", strconv.Itoa(f.Port))
		}
	}
	p := m.fwd()
	files := p.procTCPL
	if f.Proto == "udp" {
		files = p.procUDP
	}
	// The forward would take the port from the program that has it.
	if len(listeners(files, f.Port, f.Proto == "udp")) > 0 {
		return f, nil, usererr.New("port_in_use", strconv.Itoa(f.Port))
	}
	var warn []string
	if f.ToAddr != "" {
		a, err := netip.ParseAddr(f.ToAddr)
		if err != nil || a.Zone() != "" {
			return f, nil, usererr.New("invalid_ip", f.ToAddr)
		}
		a = a.Unmap()
		switch {
		case a.IsUnspecified() || a.IsMulticast() || a.IsLinkLocalUnicast():
			return f, nil, usererr.New("invalid_ip", f.ToAddr)
		case a.IsLoopback() || (own != nil && own(a)):
			f.ToAddr = "" // this server
		case !a.Is4():
			return f, nil, usererr.New("forward_remote_ipv6")
		default:
			f.ToAddr = a.String()
		}
	}
	if f.ToAddr == "" {
		if f.ToPort == m.panelPort || m.isToolsPort(f.ToPort) {
			return f, nil, usererr.New("forward_to_panel", strconv.Itoa(f.ToPort))
		}
		if f.ToPort == f.Port {
			return f, nil, usererr.New("invalid_port", strconv.Itoa(f.ToPort))
		}
		ls := listeners(files, f.ToPort, f.Proto == "udp")
		if len(ls) == 0 {
			warn = append(warn, WarnTargetNotListening)
		} else if !slices.ContainsFunc(ls, func(a netip.Addr) bool { return !a.IsLoopback() }) {
			return f, nil, usererr.New("forward_loopback_only", strconv.Itoa(f.ToPort))
		}
		if f.ToPort == ssh {
			warn = append(warn, WarnTargetSSH)
		}
		if f.Proto == "tcp" {
			if e := m.firewall(ctx, netip.Addr{}).Exposure(f.ToPort); e != ExposureOpen {
				warn = append(warn, WarnTargetLimited)
			}
		}
	} else {
		warn = append(warn, WarnRemote)
	}
	if _, ok := sensitivePorts[f.ToPort]; ok {
		warn = append(warn, WarnTargetService)
	}
	return f, warn, nil
}

const (
	forwardInit      = "nefo-forward.init"
	forwardRules     = "nefo-forward.rules"
	forwardRules6    = "nefo-forward6.rules"
	afterInitBegin   = "# BEGIN Nefo port forwarding"
	afterInitEnd     = "# END Nefo port forwarding"
	forwardSysctl    = "60-nefo-forward.conf"
	forwardSysctlWas = "# ip_forward before: "
)

// forwardInitScript is the script ufw's after.init runs: it removes the
// panel's chains and, on start, loads them again. Its failures never stop
// ufw (after.init would report them, and ufw would say it failed).
const forwardInitScript = `#!/bin/sh
# Managed by the panel. Do not edit: the panel rewrites this file.
# Port forwarding (Firewall & SSH, Port forwarding): ufw's after.init runs
# this with "start" once ufw's rules are loaded and with "stop" when ufw
# stops. The rules are in nefo-forward.rules and nefo-forward6.rules.
PATH=/usr/sbin:/usr/bin:/sbin:/bin
dir=$(dirname "$0")
nefo_clear() {
	for t in iptables ip6tables; do
		command -v "$t" >/dev/null 2>&1 || continue
		v=""
		[ "$t" = ip6tables ] && v=6
		while $t -w -t nat -D PREROUTING -j nefo-forward 2>/dev/null; do :; done
		while $t -w -t nat -D POSTROUTING -j nefo-forward-post 2>/dev/null; do :; done
		while $t -w -D ufw$v-before-input -j nefo-forward-in 2>/dev/null; do :; done
		while $t -w -D ufw$v-before-forward -j nefo-forward-fwd 2>/dev/null; do :; done
		for c in nefo-forward nefo-forward-post; do
			$t -w -t nat -F $c 2>/dev/null; $t -w -t nat -X $c 2>/dev/null
		done
		for c in nefo-forward-in nefo-forward-fwd; do
			$t -w -F $c 2>/dev/null; $t -w -X $c 2>/dev/null
		done
	done
	return 0
}
case "$1" in
start)
	nefo_clear
	[ -f "$dir/nefo-forward.rules" ] && iptables-restore -w -n < "$dir/nefo-forward.rules"
	[ -f "$dir/nefo-forward6.rules" ] && command -v ip6tables-restore >/dev/null 2>&1 &&
		ip6tables -L ufw6-before-input -n >/dev/null 2>&1 && ip6tables-restore -w -n < "$dir/nefo-forward6.rules"
	;;
stop|flush-all)
	nefo_clear
	;;
esac
exit 0
`

// renderForwards writes the iptables-restore files for IPv4 and IPv6 (""
// when a family has no forward).
func renderForwards(fs []Forward) (v4, v6 string) {
	head := "# Managed by the panel. Do not edit: the panel rewrites this file.\n# Port forwarding (Firewall & SSH, Port forwarding), loaded by nefo-forward.init.\n"
	build := func(six bool) string {
		var nat, post, in, fwd []string
		for _, f := range fs {
			if six && f.Remote() {
				continue // remote targets are IPv4
			}
			if f.Remote() {
				nat = append(nat, fmt.Sprintf("-A nefo-forward -p %s --dport %d -j DNAT --to-destination %s:%d", f.Proto, f.Port, f.ToAddr, f.ToPort))
				post = append(post, fmt.Sprintf("-A nefo-forward-post -p %s -d %s --dport %d -m conntrack --ctstate DNAT --ctorigdstport %d -j MASQUERADE", f.Proto, f.ToAddr, f.ToPort, f.Port))
				fwd = append(fwd, fmt.Sprintf("-A nefo-forward-fwd -p %s -d %s --dport %d -m conntrack --ctstate DNAT --ctorigdstport %d -j ACCEPT", f.Proto, f.ToAddr, f.ToPort, f.Port))
			} else {
				nat = append(nat, fmt.Sprintf("-A nefo-forward -p %s --dport %d -j DNAT --to-destination :%d", f.Proto, f.Port, f.ToPort))
				in = append(in, fmt.Sprintf("-A nefo-forward-in -p %s --dport %d -m conntrack --ctstate DNAT --ctorigdstport %d -j ACCEPT", f.Proto, f.ToPort, f.Port))
			}
		}
		if len(nat) == 0 {
			return ""
		}
		v := ""
		if six {
			v = "6"
		}
		var b strings.Builder
		b.WriteString(head)
		b.WriteString("*nat\n:nefo-forward - [0:0]\n:nefo-forward-post - [0:0]\n-I PREROUTING 1 -j nefo-forward\n-A POSTROUTING -j nefo-forward-post\n")
		for _, l := range append(nat, post...) {
			b.WriteString(l + "\n")
		}
		b.WriteString("COMMIT\n*filter\n:nefo-forward-in - [0:0]\n:nefo-forward-fwd - [0:0]\n")
		fmt.Fprintf(&b, "-I ufw%s-before-input 1 -j nefo-forward-in\n-I ufw%s-before-forward 1 -j nefo-forward-fwd\n", v, v)
		for _, l := range append(in, fwd...) {
			b.WriteString(l + "\n")
		}
		b.WriteString("COMMIT\n")
		return b.String()
	}
	return build(false), build(true)
}

// afterInitBlock is the block the panel puts into ufw's after.init; mode is
// the file's mode before the panel made it executable.
func afterInitBlock(mode os.FileMode) string {
	return fmt.Sprintf("%s (managed by the panel; after.init was mode %04o)\n[ -x /etc/ufw/%s ] && /etc/ufw/%s \"$1\" || true\n%s\n",
		afterInitBegin, mode.Perm(), forwardInit, forwardInit, afterInitEnd)
}

// cutAfterInitBlock removes the panel's block from after.init's text and
// returns the mode it noted.
func cutAfterInitBlock(text string) (string, os.FileMode, bool) {
	i := strings.Index(text, afterInitBegin)
	if i < 0 {
		return text, 0, false
	}
	j := strings.Index(text[i:], afterInitEnd)
	if j < 0 {
		return text, 0, false
	}
	end := i + j + len(afterInitEnd)
	if end < len(text) && text[end] == '\n' {
		end++
	}
	// The blank line insertAfterInitBlock added after the block.
	if end < len(text) && text[end] == '\n' && strings.HasSuffix(text[:i], "\n\n") {
		end++
	}
	var mode os.FileMode = 0o640
	if _, rest, ok := strings.Cut(text[i:end], "after.init was mode "); ok && len(rest) >= 4 {
		if v, err := strconv.ParseUint(rest[:4], 8, 32); err == nil {
			mode = os.FileMode(v)
		}
	}
	return text[:i] + text[end:], mode, true
}

// insertAfterInitBlock puts the block before the script's case statement
// (or at its end).
func insertAfterInitBlock(text string, mode os.FileMode) string {
	block := afterInitBlock(mode)
	if i := strings.Index(text, "\ncase "); i >= 0 {
		return text[:i+1] + block + "\n" + text[i+1:]
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return text + block
}

// ApplyForwards writes the forwards' files and, while ufw is on, loads
// them. With no forward it removes everything the feature added.
func (m *Manager) ApplyForwards(ctx context.Context, fs []Forward) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.fwd()
	initPath := filepath.Join(p.ufwDir, forwardInit)
	if _, err := os.Stat(filepath.Join(p.ufwDir, "before.rules")); err != nil {
		return usererr.New("ufw_missing")
	}
	active := m.ufwActive(ctx)
	if len(fs) == 0 {
		if active {
			m.run.Output(ctx, initPath, "stop")
		}
		for _, f := range []string{initPath, filepath.Join(p.ufwDir, forwardRules), filepath.Join(p.ufwDir, forwardRules6)} {
			if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		if err := m.unhookAfterInit(); err != nil {
			return err
		}
		return m.setIPForward(ctx, false)
	}
	v4, v6 := renderForwards(fs)
	files := map[string]string{filepath.Join(p.ufwDir, forwardRules): v4, filepath.Join(p.ufwDir, forwardRules6): v6}
	changed, err := writeFiles(files)
	if err != nil {
		return err
	}
	for f := range files {
		if _, err := os.Stat(f); err == nil {
			os.Chmod(f, 0o640)
		}
	}
	if old, err := os.ReadFile(initPath); err != nil || string(old) != forwardInitScript {
		changed = true
	}
	if err := fsutil.WriteFileAtomic(initPath, []byte(forwardInitScript), 0o750); err != nil {
		return err
	}
	if err := m.hookAfterInit(); err != nil {
		return err
	}
	if err := m.setIPForward(ctx, slices.ContainsFunc(fs, Forward.Remote)); err != nil {
		return err
	}
	// Loading clears the chains first: forwarded ports refuse new
	// connections for a moment. Every start of the panel applies the
	// forwards, so rules that are loaded and unchanged stay as they are.
	if active && (changed || !m.forwardsLoaded(ctx)) {
		if out, err := m.run.Output(ctx, initPath, "start"); err != nil {
			return fmt.Errorf("the forwarding rules could not be loaded: %s", run.Tail(out, 5))
		}
		if !m.forwardsLoaded(ctx) {
			return fmt.Errorf("the forwarding rules could not be loaded")
		}
	}
	return nil
}

// forwardsLoaded reports whether the nat chain is in place.
func (m *Manager) forwardsLoaded(ctx context.Context) bool {
	out, err := m.run.Output(ctx, "iptables", "-w", "-t", "nat", "-S", "PREROUTING")
	return err == nil && strings.Contains(out, "-j nefo-forward")
}

func (m *Manager) ufwActive(ctx context.Context) bool {
	out, err := m.run.Output(ctx, "ufw", "status")
	return err == nil && strings.Contains(out, "Status: active")
}

// hookAfterInit adds the panel's block to after.init and makes it
// executable.
func (m *Manager) hookAfterInit() error {
	path := filepath.Join(m.fwd().ufwDir, "after.init")
	st, err := os.Stat(path)
	var text string
	var mode os.FileMode = 0o640
	switch {
	case err == nil:
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text, mode = string(b), st.Mode().Perm()
	case os.IsNotExist(err):
		text = "#!/bin/sh\n"
		mode = 0
	default:
		return err
	}
	if strings.Contains(text, afterInitBegin) {
		if mode&0o100 == 0 {
			return os.Chmod(path, mode|0o750)
		}
		return nil
	}
	return fsutil.WriteFileAtomic(path, []byte(insertAfterInitBlock(text, mode)), mode|0o750)
}

// unhookAfterInit takes the panel's block out of after.init and gives the
// file its mode back (or removes it, if the panel made it).
func (m *Manager) unhookAfterInit() error {
	path := filepath.Join(m.fwd().ufwDir, "after.init")
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	text, mode, ok := cutAfterInitBlock(string(b))
	if !ok {
		return nil
	}
	if mode == 0 && strings.TrimSpace(text) == "#!/bin/sh" {
		return os.Remove(path)
	}
	if mode == 0 {
		mode = 0o640
	}
	if err := fsutil.WriteFileAtomic(path, []byte(text), mode); err != nil {
		return err
	}
	return os.Chmod(path, mode)
}

// setIPForward turns IPv4 forwarding on for remote targets, or back off
// (if the panel turned it on, it was off before, and Docker isn't running).
func (m *Manager) setIPForward(ctx context.Context, on bool) error {
	p := m.fwd()
	conf := filepath.Join(p.sysctlD, forwardSysctl)
	old, confErr := os.ReadFile(conf)
	cur := "0"
	if b, err := os.ReadFile(p.procFwd); err == nil {
		cur = strings.TrimSpace(string(b))
	}
	if on {
		if confErr == nil {
			if cur != "1" {
				m.run.Output(ctx, "sysctl", "-q", "-w", "net.ipv4.ip_forward=1")
			}
			return nil
		}
		text := "# Managed by the panel: port forwarding to another host (Firewall & SSH, Port forwarding).\n" +
			forwardSysctlWas + cur + "\nnet.ipv4.ip_forward = 1\n"
		if err := fsutil.WriteFileAtomic(conf, []byte(text), 0o644); err != nil {
			return err
		}
		if cur != "1" {
			if out, err := m.run.Output(ctx, "sysctl", "-q", "-w", "net.ipv4.ip_forward=1"); err != nil {
				return fmt.Errorf("could not turn on IPv4 forwarding: %s", run.Tail(out, 3))
			}
		}
		return nil
	}
	if confErr != nil {
		return nil
	}
	was := ""
	if _, rest, ok := strings.Cut(string(old), forwardSysctlWas); ok {
		was, _, _ = strings.Cut(rest, "\n")
	}
	if err := os.Remove(conf); err != nil && !os.IsNotExist(err) {
		return err
	}
	if was == "0" && cur == "1" {
		if out, _ := m.run.Output(ctx, "systemctl", "is-active", "docker"); strings.TrimSpace(out) != "active" {
			m.run.Output(ctx, "sysctl", "-q", "-w", "net.ipv4.ip_forward=0")
		}
	}
	return nil
}

// ForwardsActive reports whether the forwarding rules are loaded now, and
// whether ufw is on.
func (m *Manager) ForwardsActive(ctx context.Context) (loaded, ufwOn bool) {
	return m.forwardsLoaded(ctx), m.ufwActive(ctx)
}

// ServiceName names a sensitive target port ("" for others).
func ServiceName(port int) string { return sensitivePorts[port] }

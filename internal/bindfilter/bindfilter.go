// Package bindfilter keeps website code from listening on the local ports
// of other programs.
//
// Any program may listen on a free TCP port from 1024 up on 127.0.0.1. The
// web server forwards visitors to app sites, and the panel and websites
// talk to Redis, MariaDB, PostgreSQL and Memcached, on such ports: while
// one of them restarts, another website's code (a hacked plugin) could
// take its port and receive what was meant for it (cookies, passwords,
// database queries).
//
// The filter is a tiny cgroup BPF program for the kernel's bind hooks
// (cgroup/bind4 and cgroup/bind6): it refuses every bind() to a port other
// than 0 (0 lets the kernel pick a free one, as clients do for outgoing
// connections), except, for an app site or a background program, the TCP
// ports it is meant to listen on. It applies to every process of the
// control group it is attached to but root's (PHP-FPM's master process
// opens its pools' sockets, root's own cron jobs may start servers; root
// could take the filter away anyway), and costs nothing at rest: the
// kernel runs a few instructions on each bind() of those processes.
//
// The units that run website code (PHP-FPM, cron, at, app sites and
// background programs) get "ExecStartPre=-+<nefo> bindfilter attach
// [ports]" (UnitLines): before the unit's own program starts, the panel's
// binary attaches the program to the unit's control group (AttachSelf).
// The commands the panel itself runs as a website's user (wp-cli,
// Composer, npm, Git deploy scripts, a cron job's "Run now") go into a
// scope of their own, where the panel's binary attaches the program the
// same way before it runs the command (UserCommand). The programs are
// pinned under /sys/fs/bpf/nefo, loaded on first use.
//
// Two systemd features would seem to do this by themselves, and do not
// here: SocketBindDeny= needs systemd built with its BPF framework, which
// Ubuntu leaves out (systemctl --version shows -BPF_FRAMEWORK), so it is
// silently ignored there; BPFProgram= on a service is attached when the
// unit starts fresh or systemd reloads, but not when it restarts
// (systemctl restart, Restart=always): systemd 255 logs "Foreign BPF
// program already exists, ignoring" and the new control group runs
// without it; and systemd 249 (Ubuntu 22.04) ignores it on a scope.
package bindfilter

import (
	"encoding/binary"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// PinDir is where the programs are pinned (in memory: after a restart of
// the server the first unit that needs one loads it again).
const PinDir = "/sys/fs/bpf/nefo"

// ErrNoBPFFS: the BPF file system is not mounted at /sys/fs/bpf, where
// systemd mounts it at boot; a container (LXC, Docker) may not have it.
var ErrNoBPFFS = errors.New("the BPF file system is not mounted")

// pinPrefix names the programs of this version of the filter: a program
// that behaves differently gets a new name, so a unit never gets an older
// program pinned under the same name.
const pinPrefix = "v1-"

// MaxPorts is how many ports one unit may be allowed.
const MaxPorts = 16

// progName is the kernel's name of the panel's programs (bpftool prog
// shows it), which tells them from other programs on a control group.
const progName = "nefo_bind"

// normalize sorts ports, drops duplicates and anything outside 1-65535.
func normalize(ports []int) []int {
	out := make([]int, 0, len(ports))
	for _, p := range ports {
		if p > 0 && p <= 65535 {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// pinName is the file name of the program for an IP family (4 or 6) that
// allows the TCP ports given and nothing else: "v1-bind4-deny",
// "v1-bind6-tcp-3000-3001".
func pinName(family int, ports []int) string {
	var b strings.Builder
	b.WriteString(pinPrefix + "bind" + strconv.Itoa(family) + "-")
	ports = normalize(ports)
	if len(ports) == 0 {
		b.WriteString("deny")
		return b.String()
	}
	b.WriteString("tcp")
	for _, p := range ports {
		b.WriteString("-" + strconv.Itoa(p))
	}
	return b.String()
}

// parsePin reads a pin name back. Names that are not the panel's (or are
// of another version of the filter) return ok false.
func parsePin(name string) (family int, ports []int, ok bool) {
	rest, ok := strings.CutPrefix(name, pinPrefix+"bind")
	if !ok || len(rest) < 2 || (rest[0] != '4' && rest[0] != '6') || rest[1] != '-' {
		return 0, nil, false
	}
	family = int(rest[0] - '0')
	rest = rest[2:]
	if rest == "deny" {
		return family, nil, true
	}
	rest, ok = strings.CutPrefix(rest, "tcp-")
	if !ok {
		return 0, nil, false
	}
	for _, s := range strings.Split(rest, "-") {
		p, err := strconv.Atoi(s)
		if err != nil || p <= 0 || p > 65535 || strconv.Itoa(p) != s {
			return 0, nil, false
		}
		ports = append(ports, p)
	}
	if len(ports) > MaxPorts || !slices.Equal(ports, normalize(ports)) {
		return 0, nil, false
	}
	return family, ports, true
}

// PinPath is where the program for family (4 or 6) and ports is pinned.
func PinPath(family int, ports []int) string { return PinDir + "/" + pinName(family, ports) }

// exe is the panel's binary, which units run to attach the filter.
var exe atomic.Pointer[string]

// SetExe records the panel's binary (os.Executable at start).
func SetExe(path string) { exe.Store(&path) }

func exePath() string {
	if p := exe.Load(); p != nil && *p != "" {
		return *p
	}
	return "/usr/local/bin/nefo"
}

// UnitLines are the lines of a unit's [Service] section that attach the
// filter allowing ports (none: every port is refused) before the unit's
// program starts, or "" when the filter does not work on this server.
// "-" lets the unit start if attaching fails (the security check reports
// a unit without the filter); "+" runs the step as root, whatever the
// unit's user and sandboxing.
func UnitLines(ports []int) string {
	if !Enabled() {
		return ""
	}
	return "# Website code may not listen on other programs' ports (Nefo's bind filter).\n" +
		"ExecStartPre=" + AttachCommand(ports) + "\n"
}

// AttachCommand is the ExecStartPre= value of UnitLines.
func AttachCommand(ports []int) string {
	c := "-+" + exePath() + " bindfilter attach"
	for _, p := range normalize(ports) {
		c += " " + strconv.Itoa(p)
	}
	return c
}

// SliceAttachCommand is the ExecStart= value of a unit that attaches the
// filter allowing no port to the slice it runs in (AttachParent), with
// the same "-+" as AttachCommand.
func SliceAttachCommand() string { return "-+" + exePath() + " bindfilter attach-slice" }

// sliceOf is the slice of a unit's control group that AttachParent may
// filter: "/system.slice/system-<name>.slice", nothing above or beside it.
func sliceOf(controlGroup string) (string, error) {
	parent := path.Dir(controlGroup)
	name, ok := strings.CutPrefix(parent, "/system.slice/system-")
	if !ok || !strings.HasSuffix(name, ".slice") || strings.ContainsAny(name, "/") || name == ".slice" {
		return "", fmt.Errorf("refusing to filter %s: not a slice of its own below system.slice", parent)
	}
	return parent, nil
}

// ---- the program ----

// eBPF instructions (include/uapi/linux/bpf.h, bpf_common.h).
const (
	opLdxW  = 0x61 // BPF_LDX | BPF_MEM | BPF_W: dst = *(u32 *)(src + off)
	opMovK  = 0xb7 // BPF_ALU64 | BPF_MOV | BPF_K: dst = imm
	opMovX  = 0xbf // BPF_ALU64 | BPF_MOV | BPF_X: dst = src
	opLshK  = 0x67 // BPF_ALU64 | BPF_LSH | BPF_K: dst <<= imm
	opRshK  = 0x77 // BPF_ALU64 | BPF_RSH | BPF_K: dst >>= imm
	opJeqK  = 0x15 // BPF_JMP | BPF_JEQ | BPF_K: if dst == imm goto +off
	opJneK  = 0x55 // BPF_JMP | BPF_JNE | BPF_K: if dst != imm goto +off
	opCall  = 0x85 // BPF_JMP | BPF_CALL: r0 = helper imm (r1-r5 are lost)
	opExit  = 0x95 // BPF_JMP | BPF_EXIT
	ctxPort = 24   // offsetof(struct bpf_sock_addr, user_port)
	ctxProt = 36   // offsetof(struct bpf_sock_addr, protocol)
	tcp     = 6    // IPPROTO_TCP
	// BPF_FUNC_get_current_uid_gid: gid << 32 | uid, as the first user
	// namespace sees them. The bind hooks have had it since they exist
	// (Linux 4.17).
	helperUIDGID = 15
)

type insn struct {
	code     uint8
	dst, src uint8
	off      int16
	imm      int32
}

// netPort is how the program sees a port: user_port holds it in network
// byte order, which a 32-bit load reads in the machine's byte order.
func netPort(p int) int32 {
	var b [4]byte
	binary.BigEndian.PutUint16(b[:2], uint16(p))
	return int32(binary.NativeEndian.Uint32(b[:]))
}

// program is the filter for one of the bind hooks:
//
//	r6 = ctx                      // kept across the call
//	r0 = get_current_uid_gid()
//	r0 <<= 32; r0 >>= 32          // the uid
//	r7 = r0
//	r0 = 1                        // allow
//	if r7 == 0 goto out           // root
//	r2 = ctx->user_port
//	if r2 == 0 goto out           // the kernel picks the port
//	r3 = ctx->protocol            // (with allowed ports only)
//	if r3 != IPPROTO_TCP goto deny
//	if r2 == port1 goto out ...
//	deny: r0 = 0                  // EPERM
//	out: exit
func program(ports []int) []insn {
	ports = normalize(ports)
	p := []insn{
		{code: opMovX, dst: 6, src: 1},
		{code: opCall, imm: helperUIDGID},
		{code: opLshK, dst: 0, imm: 32},
		{code: opRshK, dst: 0, imm: 32},
		{code: opMovX, dst: 7, src: 0},
		{code: opMovK, dst: 0, imm: 1},
		{code: opJeqK, dst: 7}, // off set below
		{code: opLdxW, dst: 2, src: 6, off: ctxPort},
		{code: opJeqK, dst: 2},
	}
	toOut := []int{6, 8}
	if len(ports) > 0 {
		p = append(p, insn{code: opLdxW, dst: 3, src: 6, off: ctxProt},
			insn{code: opJneK, dst: 3, imm: tcp, off: int16(len(ports))})
		for _, port := range ports {
			toOut = append(toOut, len(p))
			p = append(p, insn{code: opJeqK, dst: 2, imm: netPort(port)})
		}
	}
	p = append(p, insn{code: opMovK, dst: 0, imm: 0}, insn{code: opExit})
	out := len(p) - 1
	for _, i := range toOut {
		p[i].off = int16(out - i - 1)
	}
	return p
}

// encode lays out instructions as the kernel reads them (struct bpf_insn,
// in the machine's byte order).
func encode(prog []insn) []byte {
	b := make([]byte, 0, 8*len(prog))
	for _, in := range prog {
		var regs uint8
		if binary.NativeEndian.Uint16([]byte{1, 0}) == 1 { // little-endian: dst in the low bits
			regs = in.dst&0xf | in.src<<4
		} else {
			regs = in.dst<<4 | in.src&0xf
		}
		b = append(b, in.code, regs)
		b = binary.NativeEndian.AppendUint16(b, uint16(in.off))
		b = binary.NativeEndian.AppendUint32(b, uint32(in.imm))
	}
	return b
}

// ---- state ----

// Reasons the filter does not work, for the security check.
const (
	ReasonSystemd = "systemd" // no systemd, or older than 249
	ReasonCgroup  = "cgroup"  // not the unified cgroup hierarchy (v2)
	ReasonBPF     = "bpf"     // the kernel refused the program (old kernel, container)
	ReasonBPFFS   = "bpffs"   // no BPF file system at /sys/fs/bpf (ErrNoBPFFS)
	ReasonIgnored = "ignored" // the probe could bind a port with the program attached
	ReasonProbe   = "probe"   // the probe itself failed
)

// Status is what the last probe found.
type Status struct {
	// Working: units get the filter (UnitLines); Scopes: the commands the
	// panel runs as a website's user too (UserCommand).
	Working   bool      `json:"working"`
	Scopes    bool      `json:"scopes"`
	Reason    string    `json:"reason,omitempty"`
	Detail    string    `json:"detail,omitempty"`
	CheckedAt time.Time `json:"checked_at"`
}

var current atomic.Pointer[Status]

// Current returns the last probe's result; CheckedAt is zero before the
// first probe.
func Current() Status {
	if s := current.Load(); s != nil {
		return *s
	}
	return Status{}
}

// Enabled reports whether the filter works on this server, as the last
// probe found.
func Enabled() bool { return Current().Working }

// Set records a probe's result (tests use it too).
func Set(s Status) { current.Store(&s) }

// ---- commands run as a website's user ----

// UserCommand returns the program and arguments that run args as a
// website's user: "runuser -u <user> -- args", and with the filter, that
// inside "systemd-run --scope", through "<nefo> bindfilter exec", which
// attaches the filter to the scope first (ExecMain). The command and what
// it leaves running stay in that scope, out of the panel's own unit. The
// environment is the panel's, with HOME, SHELL, USER and LOGNAME set by
// runuser, as before.
func UserCommand(user string, args ...string) (string, []string) {
	ru := append([]string{"-u", user, "--"}, args...)
	if !Current().Scopes || user == "root" {
		return "runuser", ru
	}
	return "systemd-run", append(ScopeArgs(), append([]string{exePath(), "bindfilter", "exec", "runuser"}, ru...)...)
}

// ScopeArgs are the arguments of systemd-run that run a command in a new
// scope, up to "--".
func ScopeArgs() []string {
	return []string{"--scope", "--quiet", "--collect", "--description=Command of a website (Nefo)", "--"}
}

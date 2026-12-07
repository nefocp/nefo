package bindfilter

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// execProgram runs a program the way the kernel would, for the few
// instructions it uses, on a bind of port with protocol by a process of
// uid (gid 1000), and returns r0 (1 allow, 0 refuse).
func execProgram(t *testing.T, code []byte, port int, protocol uint32) int64 {
	return execAs(t, code, 33, port, protocol) // www-data
}

func execAs(t *testing.T, code []byte, uid uint32, port int, protocol uint32) int64 {
	t.Helper()
	ctx := make([]byte, 64)
	binary.BigEndian.PutUint16(ctx[ctxPort:], uint16(port)) // user_port: network byte order
	binary.NativeEndian.PutUint32(ctx[ctxProt:], protocol)
	var reg [11]int64
	var isCtx [11]bool
	isCtx[1] = true
	little := binary.NativeEndian.Uint16([]byte{1, 0}) == 1
	for pc, steps := 0, 0; ; pc, steps = pc+1, steps+1 {
		if pc < 0 || pc*8 >= len(code) || steps > 1000 {
			t.Fatalf("pc %d out of the program", pc)
		}
		in := code[pc*8 : pc*8+8]
		op := in[0]
		dst, src := in[1]&0xf, in[1]>>4
		if !little {
			dst, src = in[1]>>4, in[1]&0xf
		}
		off := int16(binary.NativeEndian.Uint16(in[2:]))
		imm := int32(binary.NativeEndian.Uint32(in[4:]))
		switch op {
		case opLdxW:
			if !isCtx[src] || off < 0 || int(off)+4 > len(ctx) {
				t.Fatalf("load from r%d%+d", src, off)
			}
			reg[dst] = int64(binary.NativeEndian.Uint32(ctx[off:]))
			isCtx[dst] = false
		case opMovK:
			reg[dst], isCtx[dst] = int64(imm), false
		case opMovX:
			reg[dst], isCtx[dst] = reg[src], isCtx[src]
		case opLshK:
			reg[dst] = int64(uint64(reg[dst]) << uint(imm))
		case opRshK:
			reg[dst] = int64(uint64(reg[dst]) >> uint(imm))
		case opCall:
			if imm != helperUIDGID {
				t.Fatalf("call of helper %d", imm)
			}
			reg[0] = int64(1000)<<32 | int64(uid)
			for r := 1; r <= 5; r++ { // the kernel does not keep them
				reg[r], isCtx[r] = -1, false
			}
		case opJeqK:
			if reg[dst] == int64(imm) {
				pc += int(off)
			}
		case opJneK:
			if reg[dst] != int64(imm) {
				pc += int(off)
			}
		case opExit:
			return reg[0]
		default:
			t.Fatalf("unknown instruction %#x", op)
		}
	}
}

const udp = 17

func TestProgram(t *testing.T) {
	deny := encode(program(nil))
	for _, c := range []struct {
		port  int
		proto uint32
		want  int64
	}{
		{0, tcp, 1}, {0, udp, 1}, // the kernel picks a port: clients, DNS
		{80, tcp, 0}, {3306, tcp, 0}, {6379, tcp, 0}, {8080, tcp, 0}, {53, udp, 0}, {65535, tcp, 0},
	} {
		if got := execProgram(t, deny, c.port, c.proto); got != c.want {
			t.Errorf("deny: port %d/%d: got %d, want %d", c.port, c.proto, got, c.want)
		}
	}
	app := encode(program([]int{8080, 3000, 3000}))
	for _, c := range []struct {
		port  int
		proto uint32
		want  int64
	}{
		{0, tcp, 1}, {3000, tcp, 1}, {8080, tcp, 1},
		{3001, tcp, 0}, {6379, tcp, 0}, {3000, udp, 0}, {8080, udp, 0}, {0, udp, 1},
	} {
		if got := execProgram(t, app, c.port, c.proto); got != c.want {
			t.Errorf("app: port %d/%d: got %d, want %d", c.port, c.proto, got, c.want)
		}
	}
	// The most ports a unit may have: every one is allowed, no other.
	var many []int
	for i := range MaxPorts {
		many = append(many, 20000+i)
	}
	code := encode(program(many))
	for _, p := range many {
		if execProgram(t, code, p, tcp) != 1 {
			t.Errorf("port %d of %d refused", p, MaxPorts)
		}
	}
	if execProgram(t, code, 20000+MaxPorts, tcp) != 0 {
		t.Error("a port after the list allowed")
	}
	if len(code)%8 != 0 || code[len(code)-8] != opExit {
		t.Fatal("the program does not end with exit")
	}
	// Root may listen anywhere: PHP-FPM's master process opens its pools'
	// sockets, root's own cron jobs may start servers.
	for _, c := range [][]byte{deny, app, code} {
		for _, port := range []int{80, 3306, 6379, 9000, 3001} {
			if execAs(t, c, 0, port, tcp) != 1 || execAs(t, c, 0, port, udp) != 1 {
				t.Errorf("root refused port %d", port)
			}
		}
		if execAs(t, c, 65534, 6379, tcp) != 0 || execAs(t, c, 1<<31, 6379, tcp) != 0 {
			t.Error("another user may listen on 6379")
		}
	}
}

func TestPinNames(t *testing.T) {
	for _, c := range []struct {
		family int
		ports  []int
		name   string
	}{
		{4, nil, "v1-bind4-deny"},
		{6, []int{}, "v1-bind6-deny"},
		{4, []int{3001, 3000, 3000, 0, 70000}, "v1-bind4-tcp-3000-3001"},
		{6, []int{8080}, "v1-bind6-tcp-8080"},
	} {
		if got := pinName(c.family, c.ports); got != c.name {
			t.Errorf("pinName(%d, %v) = %q, want %q", c.family, c.ports, got, c.name)
		}
		f, p, ok := parsePin(c.name)
		if !ok || f != c.family || !slices.Equal(p, normalize(c.ports)) {
			t.Errorf("parsePin(%q) = %d %v %v", c.name, f, p, ok)
		}
	}
	for _, bad := range []string{"v0-bind4-deny", "v1-bind5-deny", "v1-bind4-tcp-", "v1-bind4-tcp-03000", "v1-bind4-tcp-3001-3000",
		"v1-bind4-tcp-3000-3000", "v1-bind4-tcp-0", "v1-bind4-tcp-70000", "v1-bind4-allow", "other"} {
		if _, _, ok := parsePin(bad); ok {
			t.Errorf("parsePin(%q) accepted", bad)
		}
	}
	if PinPath(4, nil) != "/sys/fs/bpf/nefo/v1-bind4-deny" {
		t.Error(PinPath(4, nil))
	}
}

// with sets the filter's state for a test.
func with(t *testing.T, s Status) {
	t.Helper()
	old := Current()
	Set(s)
	t.Cleanup(func() { Set(old) })
}

func TestUnitLines(t *testing.T) {
	SetExe("/usr/local/bin/nefo")
	with(t, Status{})
	if UnitLines([]int{3000}) != "" {
		t.Fatal("lines without the filter")
	}
	with(t, Status{Working: true})
	got := UnitLines([]int{8080, 3000, 3000})
	if !strings.HasSuffix(got, "\nExecStartPre=-+/usr/local/bin/nefo bindfilter attach 3000 8080\n") || !strings.HasPrefix(got, "#") {
		t.Fatalf("lines %q", got)
	}
	if AttachCommand(nil) != "-+/usr/local/bin/nefo bindfilter attach" {
		t.Fatal(AttachCommand(nil))
	}
}

func TestDropIn(t *testing.T) {
	old := UnitDir
	UnitDir = t.TempDir()
	t.Cleanup(func() { UnitDir = old })
	SetExe("/usr/local/bin/nefo")
	with(t, Status{Working: true})

	changed, err := WriteDropIn("php8.3-fpm.service", nil)
	if err != nil || !changed {
		t.Fatal(changed, err)
	}
	path := filepath.Join(UnitDir, "php8.3-fpm.service.d", DropInName)
	b, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(b), "[Service]\n") || !strings.Contains(string(b), "ExecStartPre=-+/usr/local/bin/nefo bindfilter attach\n") {
		t.Fatalf("%q %v", b, err)
	}
	if changed, err := WriteDropIn("php8.3-fpm.service", nil); err != nil || changed {
		t.Fatal("rewritten without a change", changed, err)
	}
	if changed, _ := WriteDropIn("php8.3-fpm.service", []int{9000}); !changed {
		t.Fatal("ports not written")
	}
	WriteDropIn("cron.service", nil)
	if got := DropInUnits(); !slices.Equal(got, []string{"cron.service", "php8.3-fpm.service"}) {
		t.Fatal(got)
	}
	// Without the filter the drop-in goes, with its folder.
	with(t, Status{Reason: ReasonSystemd})
	if changed, err := WriteDropIn("php8.3-fpm.service", nil); err != nil || !changed {
		t.Fatal(changed, err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("folder left", err)
	}
	if changed, err := RemoveDropIn("php8.3-fpm.service"); err != nil || changed {
		t.Fatal(changed, err)
	}
	// A folder with the administrator's own override stays.
	os.WriteFile(filepath.Join(UnitDir, "cron.service.d", "override.conf"), []byte("[Service]\n"), 0o644)
	if changed, _ := RemoveDropIn("cron.service"); !changed {
		t.Fatal("not removed")
	}
	if _, err := os.Stat(filepath.Join(UnitDir, "cron.service.d", "override.conf")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"../x.service", "x", "a b.service", "x.socket"} {
		if _, err := WriteDropIn(bad, nil); err == nil {
			t.Errorf("unit %q accepted", bad)
		}
	}
}

func TestUserCommand(t *testing.T) {
	SetExe("/usr/local/bin/nefo")
	with(t, Status{Working: true})
	name, args := UserCommand("site_user", "sh", "-c", "id")
	if name != "runuser" || !slices.Equal(args, []string{"-u", "site_user", "--", "sh", "-c", "id"}) {
		t.Fatal(name, args)
	}
	with(t, Status{Working: true, Scopes: true})
	name, args = UserCommand("site_user", "sh", "-c", "id")
	want := append(ScopeArgs(), "/usr/local/bin/nefo", "bindfilter", "exec", "runuser", "-u", "site_user", "--", "sh", "-c", "id")
	if name != "systemd-run" || !slices.Equal(args, want) {
		t.Fatalf("%s %q", name, args)
	}
	// root's cron jobs: not website code.
	if name, _ := UserCommand("root", "true"); name != "runuser" {
		t.Fatal(name)
	}
}

type showRunner struct {
	out   string
	calls [][]string
}

func (r *showRunner) Output(_ context.Context, name string, args ...string) (string, error) {
	r.calls = append(r.calls, append([]string{name}, args...))
	return r.out, nil
}
func (r *showRunner) Stream(context.Context, io.Writer, string, ...string) error { return nil }
func (r *showRunner) Input(context.Context, []byte, string, ...string) (string, error) {
	return "", nil
}
func (r *showRunner) Pipe(context.Context, io.Reader, io.Writer, string, ...string) error { return nil }

const showOut = `Id=php8.3-fpm.service
ActiveState=active
ControlGroup=/system.slice/php8.3-fpm.service

Id=cron.service
ActiveState=inactive
ControlGroup=

Id=panel-app-a.service
ActiveState=active
ControlGroup=/system.slice/panel-app-a.service
`

// Apply attaches the filter to the running units, each with its ports,
// and to no stopped one; Unfiltered lists the running ones without it.
func TestApply(t *testing.T) {
	type call struct {
		cg    string
		ports []int
	}
	var calls []call
	oldAttach, oldEnsure, oldAttached := attachNow, ensure, attached
	t.Cleanup(func() { attachNow, ensure, attached = oldAttach, oldEnsure, oldAttached })
	attachNow = func(cg string, ports []int) error { calls = append(calls, call{cg, ports}); return nil }
	ensure = func([]int) error { return nil }
	units := map[string][]int{"php8.3-fpm.service": nil, "cron.service": nil, "panel-app-a.service": {3000}}

	with(t, Status{})
	r := &showRunner{out: showOut}
	if n, _ := Apply(context.Background(), r, units); n != 0 || len(r.calls) != 0 {
		t.Fatal("applied without the filter")
	}
	with(t, Status{Working: true})
	n, err := Apply(context.Background(), r, units)
	if err != nil || n != 2 {
		t.Fatal(n, err)
	}
	if len(calls) != 2 || calls[0].cg != "/system.slice/panel-app-a.service" || !slices.Equal(calls[0].ports, []int{3000}) ||
		calls[1].cg != "/system.slice/php8.3-fpm.service" || calls[1].ports != nil {
		t.Fatalf("%+v", calls)
	}
	if c := r.calls[0]; c[0] != "systemctl" || c[1] != "show" {
		t.Fatal(c)
	}
	attachNow = func(string, []int) error { return errors.New("no") }
	if _, err := Apply(context.Background(), r, units); err == nil {
		t.Fatal("no error")
	}

	attached = func(cg string) (bool, error) { return cg == "/system.slice/panel-app-a.service", nil }
	got := Unfiltered(context.Background(), r, []string{"php8.3-fpm.service", "cron.service", "panel-app-a.service"})
	if !slices.Equal(got, []string{"php8.3-fpm.service"}) {
		t.Fatal(got)
	}
}

func TestListeningIn(t *testing.T) {
	text := `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:0BB8 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1001        0 4242 1 0000000000000000 100 0 0 10 0
   1: 0100007F:18EB 00000000:0000 0A 00000000:00000000 00:00000000 00000000   999        0 5555 1 0000000000000000 100 0 0 10 0
   2: 0100007F:0BB8 0100007F:D431 01 00000000:00000000 00:00000000 00000000  1001        0 4243 1 0000000000000000 20 4 30 10 -1
`
	got := listeningIn(text, map[string]bool{"4242": true, "4243": true})
	if !slices.Equal(got, []int{3000}) {
		t.Fatal(got)
	}
}

func TestListeningPorts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links")
	}
	dir := t.TempDir()
	oldProc, oldCg := procRoot, cgroupRoot
	procRoot, cgroupRoot = filepath.Join(dir, "proc"), filepath.Join(dir, "cg")
	t.Cleanup(func() { procRoot, cgroupRoot = oldProc, oldCg })
	os.MkdirAll(filepath.Join(cgroupRoot, "system.slice", "panel-daemon-1.service"), 0o755)
	os.WriteFile(filepath.Join(cgroupRoot, "system.slice", "panel-daemon-1.service", "cgroup.procs"), []byte("42\n"), 0o644)
	os.MkdirAll(filepath.Join(procRoot, "42", "fd"), 0o755)
	os.MkdirAll(filepath.Join(procRoot, "net"), 0o755)
	os.Symlink("socket:[777]", filepath.Join(procRoot, "42", "fd", "3"))
	os.Symlink("/dev/null", filepath.Join(procRoot, "42", "fd", "0"))
	os.WriteFile(filepath.Join(procRoot, "net", "tcp6"), []byte(
		"  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"+
			"   0: 00000000000000000000000000000000:1771 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1001        0 777 1 0 100 0 0 10 0\n"+
			"   1: 00000000000000000000000000000000:0016 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 888 1 0 100 0 0 10 0\n"), 0o644)
	got, err := ListeningPorts("/system.slice/panel-daemon-1.service")
	if err != nil || !slices.Equal(got, []int{6001}) {
		t.Fatal(got, err)
	}
}

func TestProbeResult(t *testing.T) {
	for _, c := range []struct {
		out    string
		err    error
		reason string
	}{
		{"blocked\n", nil, ""},
		{"open tcp4 127.0.0.1:23456\n", errors.New("exit status 3"), ReasonIgnored},
		{"error: attach: operation not permitted\n", errors.New("exit status 2"), ReasonBPF},
		{"Failed to start transient service unit\n", errors.New("exit status 1"), ReasonProbe},
		{"", errors.New("exit status 1"), ReasonProbe},
	} {
		if r, _ := probeResult(c.out, c.err); r != c.reason {
			t.Errorf("%q: %q, want %q", c.out, r, c.reason)
		}
	}
	for out, v := range map[string]int{
		"systemd 255 (255.4-1ubuntu8.6)\n+PAM +AUDIT": 255,
		"systemd 249 (249.11-0ubuntu3.12)":            249,
		"systemd 245":                                 245,
		"":                                            0,
		"something":                                   0,
	} {
		if got := systemdVersion(out); got != v {
			t.Errorf("%q: %d", out, got)
		}
	}
}

func TestSliceOf(t *testing.T) {
	for cg, want := range map[string]string{
		"/system.slice/system-panelcron.slice/panel-cron-filter.service": "/system.slice/system-panelcron.slice",
		"/system.slice/system-a.slice/x.service":                         "/system.slice/system-a.slice",
		"/system.slice/panel-cron-filter.service":                        "",
		"/system.slice/system-.slice/x.service":                          "",
		"/system.slice/system-a.slice/b.slice/x.service":                 "",
		"/user.slice/system-a.slice/x.service":                           "",
		"/system-a.slice/x.service":                                      "",
		"/init.scope":                                                    "",
		"/":                                                              "",
		"/system.slice/system-a.service/x.service":                       "",
	} {
		got, err := sliceOf(cg)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("sliceOf(%q) = %q, %v; want %q", cg, got, err, want)
		}
	}
}

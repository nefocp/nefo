package listeners

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseEnv(t *testing.T) {
	for _, c := range []struct {
		pid, fds, names string
		want            []string
	}{
		{"100", "2", "panel:tools", []string{"panel", "tools"}},
		{"100", "2", "tools:panel", []string{"tools", "panel"}}, // systemd's order is not fixed
		{"100", "1", "panel", []string{"panel"}},
		{"100", "2", "", []string{"unknown", "unknown"}},
		{"100", "2", "panel", []string{"unknown", "unknown"}}, // not one name each
		{"100", "2", "panel:", []string{"panel", "unknown"}},
		{"101", "2", "panel:tools", nil}, // for another process
		{"", "2", "panel:tools", nil},
		{"100", "", "panel", nil},
		{"100", "0", "", nil},
		{"100", "-1", "", nil},
		{"100", "x", "", nil},
		{"x", "1", "", nil},
		{"100", "17", "", nil}, // more than the panel's units pass
	} {
		got := parseEnv(100, c.pid, c.fds, c.names)
		if fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("LISTEN_PID=%q LISTEN_FDS=%q LISTEN_FDNAMES=%q: %v, want %v", c.pid, c.fds, c.names, got, c.want)
		}
	}
}

// Without the variables (the panel started by hand, in development, or
// with the socket units off), nothing is inherited.
func TestInheritedNone(t *testing.T) {
	t.Setenv("LISTEN_PID", "")
	t.Setenv("LISTEN_FDS", "")
	if got := Inherited(); len(got) != 0 {
		t.Fatalf("inherited %v", got)
	}
	t.Setenv("LISTEN_PID", "1") // another process's
	t.Setenv("LISTEN_FDS", "1")
	if got := Inherited(); len(got) != 0 || os.Getenv("LISTEN_FDS") != "" {
		t.Fatalf("inherited %v, LISTEN_FDS %q", got, os.Getenv("LISTEN_FDS"))
	}
}

type fakeLn struct {
	port   int
	closed bool
}

func (f *fakeLn) Accept() (net.Conn, error) { return nil, errors.New("fake") }
func (f *fakeLn) Close() error              { f.closed = true; return nil }
func (f *fakeLn) Addr() net.Addr            { return &net.TCPAddr{IP: net.IPv6unspecified, Port: f.port} }

func TestSort(t *testing.T) {
	mk := func(name string, port int) Named { return Named{Name: name, Listener: &fakeLn{port: port}} }
	stray := mk("other", 9999)
	in := []Named{mk("tools", 8444), mk("panel", 8443), mk("unknown", 8443), mk("panel", 7000), mk("tools", 7001), stray, mk("unknown", 8444)}
	s := Sort(in, 8443, 8444)
	ports := func(ns []Named) string {
		var out []string
		for _, n := range ns {
			out = append(out, fmt.Sprintf("%s:%d", n.Name, n.Port()))
		}
		return strings.Join(out, ",")
	}
	for name, c := range map[string][2]string{
		"panel":     {ports(s.Panel), "panel:8443,unknown:8443"},
		"tools":     {ports(s.Tools), "tools:8444,unknown:8444"},
		"old panel": {ports(s.OldPanel), "panel:7000"},
		"old tools": {ports(s.OldTools), "tools:7001"},
	} {
		if c[0] != c[1] {
			t.Errorf("%s: %s, want %s", name, c[0], c[1])
		}
	}
	if !stray.Listener.(*fakeLn).closed {
		t.Error("a socket that fits nothing stays open")
	}
	// No tools port: a tools socket is an old one.
	s = Sort([]Named{mk("tools", 8444)}, 8443, 0)
	if len(s.Tools) != 0 || len(s.OldTools) != 1 {
		t.Errorf("no tools port: %+v", s)
	}
}

func TestListenStream(t *testing.T) {
	for listen, want := range map[string]string{
		":8443":                   "8443",
		"0.0.0.0:8443":            "8443",
		"[::]:8443":               "8443",
		"127.0.0.1:8443":          "127.0.0.1:8443",
		"localhost:8443":          "127.0.0.1:8443",
		"203.0.113.7:8443":        "203.0.113.7:8443",
		"[::1]:8443":              "[::1]:8443",
		"[2001:db8::1]:8443":      "[2001:db8::1]:8443",
		"[::ffff:192.0.2.1]:8443": "192.0.2.1:8443",
		"panel.example.com:8443":  "",
		"[fe80::1%eth0]:8443":     "",
		"127.0.0.1:0":             "",
		"127.0.0.1:x":             "",
		"127.0.0.1":               "",
	} {
		got, err := ListenStream(listen)
		if got != want || (want == "") != (err != nil) {
			t.Errorf("%s: %q, %v; want %q", listen, got, err, want)
		}
	}
	if _, err := ListenStream("panel.example.com:8443"); !errors.Is(err, ErrNotActivatable) {
		t.Errorf("host name: %v", err)
	}
}

func TestSocketUnit(t *testing.T) {
	u, err := SocketUnit(NamePanel, "0.0.0.0:46949")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"\nListenStream=46949\n", "\nBindIPv6Only=both\n", "\nReusePort=yes\n",
		"\nFileDescriptorName=panel\n", "\nService=nefo.service\n", "\n[Install]\nWantedBy=sockets.target\n"} {
		if !strings.Contains(u, want) {
			t.Errorf("no %q in\n%s", want, u)
		}
	}
	u, _ = SocketUnit(NameTools, "[::1]:46950")
	if !strings.Contains(u, "\nListenStream=[::1]:46950\n") || !strings.Contains(u, "\nFileDescriptorName=tools\n") ||
		!strings.Contains(u, "database tools") {
		t.Errorf("tools unit:\n%s", u)
	}
	if _, err := SocketUnit(NamePanel, "panel.example:1"); !errors.Is(err, ErrNotActivatable) {
		t.Errorf("host name: %v", err)
	}
}

type fakeRun struct {
	mu      sync.Mutex
	calls   []string
	answers map[string]string // call -> output
	fail    map[string]bool   // call -> error
	active  func(unit string) bool
}

func (f *fakeRun) Output(ctx context.Context, name string, args ...string) (string, error) {
	call := name + " " + strings.Join(args, " ")
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.mu.Unlock()
	if strings.HasPrefix(call, "systemctl is-active ") && f.active != nil {
		if f.active(strings.TrimPrefix(call, "systemctl is-active ")) {
			return "active\n", nil
		}
		return "inactive\n", errors.New("exit status 3")
	}
	if f.fail[call] {
		return "failed", errors.New("exit status 1")
	}
	return f.answers[call], nil
}
func (f *fakeRun) Stream(context.Context, io.Writer, string, ...string) error { return nil }
func (f *fakeRun) Input(context.Context, []byte, string, ...string) (string, error) {
	return "", nil
}
func (f *fakeRun) Pipe(context.Context, io.Reader, io.Writer, string, ...string) error { return nil }

func (f *fakeRun) take() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := strings.Join(f.calls, "\n")
	f.calls = nil
	return s
}

func TestWrite(t *testing.T) {
	ctx := context.Background()
	old := UnitDir
	UnitDir = t.TempDir()
	defer func() { UnitDir = old }()
	r := &fakeRun{}

	// New units: written, reloaded, enabled.
	changed, err := Write(ctx, r, Want{Panel: "0.0.0.0:46949", Tools: "0.0.0.0:46950"})
	if err != nil || !changed {
		t.Fatalf("first write: %v %v", changed, err)
	}
	if got := r.take(); got != "systemctl daemon-reload\nsystemctl enable nefo.socket nefo-tools.socket" {
		t.Errorf("ran\n%s", got)
	}
	if p := Present(); !p.Panel || !p.Tools {
		t.Errorf("present %+v", p)
	}
	b, _ := os.ReadFile(filepath.Join(UnitDir, "nefo.service.d", "10-nefo-sockets.conf"))
	if !strings.Contains(string(b), "\nStartLimitIntervalSec=0\n") {
		t.Errorf("drop-in:\n%s", b)
	}
	b, _ = os.ReadFile(filepath.Join(UnitDir, "nefo-tools.socket"))
	if !strings.Contains(string(b), "\nListenStream=46950\n") {
		t.Errorf("tools unit:\n%s", b)
	}

	// The same again: nothing runs (a unit the administrator disabled
	// stays disabled).
	if changed, err := Write(ctx, r, Want{Panel: "0.0.0.0:46949", Tools: "0.0.0.0:46950"}); err != nil || changed {
		t.Fatalf("same: %v %v", changed, err)
	}
	if got := r.take(); got != "" {
		t.Errorf("ran %q", got)
	}

	// A new panel port: rewritten and reloaded, not enabled again.
	if _, err := Write(ctx, r, Want{Panel: "0.0.0.0:2083", Tools: "0.0.0.0:46950"}); err != nil {
		t.Fatal(err)
	}
	if got := r.take(); got != "systemctl daemon-reload" {
		t.Errorf("ran %q", got)
	}
	b, _ = os.ReadFile(filepath.Join(UnitDir, "nefo.socket"))
	if !strings.Contains(string(b), "\nListenStream=2083\n") {
		t.Errorf("panel unit:\n%s", b)
	}

	// Keep: the panel could not open the new address, its unit stays.
	if _, err := Write(ctx, r, Want{Panel: "0.0.0.0:9", Tools: "0.0.0.0:46950", KeepPanel: true}); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(filepath.Join(UnitDir, "nefo.socket"))
	if !strings.Contains(string(b), "\nListenStream=2083\n") || r.take() != "" {
		t.Errorf("kept unit changed:\n%s", b)
	}

	// No tools port, and a host name for the panel: both units go.
	if _, err := Write(ctx, r, Want{Panel: "panel.example:2083"}); err != nil {
		t.Fatal(err)
	}
	got := r.take()
	if !strings.Contains(got, "systemctl disable nefo.socket") || !strings.Contains(got, "systemctl disable nefo-tools.socket") ||
		!strings.HasSuffix(got, "systemctl daemon-reload") {
		t.Errorf("ran\n%s", got)
	}
	if p := Present(); p.Panel || p.Tools {
		t.Errorf("present %+v", p)
	}
	// Nothing wanted: the drop-in goes too.
	Write(ctx, r, Want{})
	if _, err := os.Stat(filepath.Join(UnitDir, "nefo.service.d", "10-nefo-sockets.conf")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("drop-in left: %v", err)
	}
}

type logBuf struct {
	mu  sync.Mutex
	out []string
}

func (l *logBuf) Logf(format string, args ...any) {
	l.mu.Lock()
	l.out = append(l.out, fmt.Sprintf(format, args...))
	l.mu.Unlock()
}

func fakeHold(fail map[string]bool, opened *[]string, closed *int) func(string) (net.Listener, error) {
	return func(addr string) (net.Listener, error) {
		if fail[addr] {
			return nil, errors.New("address already in use")
		}
		*opened = append(*opened, addr)
		return &countClose{closed: closed}, nil
	}
}

type countClose struct {
	fakeLn
	closed *int
}

func (c *countClose) Close() error { *c.closed++; return nil }

func TestSwitch(t *testing.T) {
	ctx := context.Background()
	defer func(h func(string) (net.Listener, error), w, g time.Duration, s func(time.Duration)) {
		holdFn, switchWait, switchGrace, switchSleep = h, w, g, s
	}(holdFn, switchWait, switchGrace, switchSleep)
	switchWait, switchGrace = 50*time.Millisecond, 0
	switchSleep = func(time.Duration) { time.Sleep(time.Millisecond) }
	both := []Socket{{Unit: PanelSocket, Addr: "0.0.0.0:46949"}, {Unit: ToolsSocket, Addr: "0.0.0.0:46950", Optional: true}}

	// The ports are held from before the panel stops until after it starts.
	var opened []string
	closed := 0
	holdFn = fakeHold(nil, &opened, &closed)
	r := &fakeRun{active: func(string) bool { return true }}
	if err := Switch(ctx, r, both, &logBuf{}); err != nil {
		t.Fatal(err)
	}
	if got := r.take(); got != "systemctl stop nefo.service nefo.socket nefo-tools.socket\n"+
		"systemctl start nefo.socket nefo-tools.socket nefo.service\n"+
		"systemctl is-active nefo.service\nsystemctl is-active nefo.socket\nsystemctl is-active nefo-tools.socket" {
		t.Errorf("ran\n%s", got)
	}
	if len(opened) != 2 || closed != 2 {
		t.Errorf("held %v, closed %d", opened, closed)
	}

	// Someone else has the panel's port: nothing changes.
	opened, closed = nil, 0
	holdFn = fakeHold(map[string]bool{"0.0.0.0:46949": true}, &opened, &closed)
	if err := Switch(ctx, r, both, &logBuf{}); err == nil || r.take() != "" {
		t.Errorf("panel port taken: %v", err)
	}

	// The tools port cannot be held: the panel's moves alone.
	opened, closed = nil, 0
	holdFn = fakeHold(map[string]bool{"0.0.0.0:46950": true}, &opened, &closed)
	if err := Switch(ctx, r, both, &logBuf{}); err != nil {
		t.Fatal(err)
	}
	if got := r.take(); !strings.HasPrefix(got, "systemctl stop nefo.service nefo.socket\nsystemctl start nefo.socket nefo.service\n") {
		t.Errorf("ran\n%s", got)
	}

	// The units fail to start: the panel starts anyway (it listens
	// itself), and the ports are held until it runs.
	opened, closed = nil, 0
	holdFn = fakeHold(nil, &opened, &closed)
	r = &fakeRun{fail: map[string]bool{"systemctl start nefo.socket nefo-tools.socket nefo.service": true},
		active: func(u string) bool { return u == ServiceUnit }}
	log := &logBuf{}
	if err := Switch(ctx, r, both, log); err != nil {
		t.Fatal(err)
	}
	if got := r.take(); !strings.Contains(got, "systemctl start nefo.socket nefo-tools.socket nefo.service\nsystemctl start nefo.service\n") {
		t.Errorf("ran\n%s", got)
	}
	if !strings.Contains(strings.Join(log.out, "\n"), "the panel listens itself") {
		t.Errorf("log %v", log.out)
	}
}

func TestLaunch(t *testing.T) {
	r := &fakeRun{}
	if err := Launch(context.Background(), r, "/usr/local/bin/nefo", "/etc/nefo/config.json"); err != nil {
		t.Fatal(err)
	}
	got := r.take()
	if !strings.HasPrefix(got, "systemd-run --unit=nefo-switch-sockets.service --collect --no-block") ||
		!strings.HasSuffix(got, " /usr/local/bin/nefo sockets switch --config /etc/nefo/config.json") {
		t.Errorf("ran %q", got)
	}
}

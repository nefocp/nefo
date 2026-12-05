//go:build linux

package listeners

import (
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

// The panel, systemd's socket and Switch's hold share the port with
// SO_REUSEPORT; a socket without it cannot take the port meanwhile.
func TestListenReusePort(t *testing.T) {
	a, err := Listen("127.0.0.1:0", true)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	addr := a.Addr().String()
	b, err := Listen(addr, true)
	if err != nil {
		t.Fatalf("second socket with SO_REUSEPORT: %v", err)
	}
	defer b.Close()
	h, err := hold(addr)
	if err != nil {
		t.Fatalf("hold: %v", err)
	}
	defer h.Close()
	if ln, err := net.Listen("tcp", addr); err == nil {
		ln.Close()
		t.Fatal("a socket without SO_REUSEPORT took the port")
	}
	if ln, err := Listen(addr, false); err == nil {
		ln.Close()
		t.Fatal("Listen without reusePort took the port")
	}
}

// Inherited takes the sockets systemd passes from file descriptor 3 on: the
// test runs itself again with two listening sockets as fd 3 and 4.
func TestInheritedFromSystemd(t *testing.T) {
	if os.Getenv("NEFO_TEST_INHERIT") == "1" {
		os.Setenv("LISTEN_PID", strconv.Itoa(os.Getpid())) // systemd sets it after the fork
		var out []string
		for _, n := range Inherited() {
			out = append(out, n.Name+"="+strconv.Itoa(n.Port()))
			n.Close()
		}
		os.Stdout.WriteString("INHERITED " + strings.Join(out, ",") + " ENV " + os.Getenv("LISTEN_FDS") + "\n")
		return
	}
	var files []*os.File
	var ports []string
	for i := 0; i < 2; i++ {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		f, err := ln.(*net.TCPListener).File()
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		files = append(files, f)
		ports = append(ports, strconv.Itoa(ln.Addr().(*net.TCPAddr).Port))
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestInheritedFromSystemd$")
	cmd.ExtraFiles = files
	cmd.Env = append(os.Environ(), "NEFO_TEST_INHERIT=1", "LISTEN_FDS=2", "LISTEN_FDNAMES=tools:panel")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := "INHERITED tools=" + ports[0] + ",panel=" + ports[1] + " ENV \n"
	if !strings.Contains(string(out), want) {
		t.Errorf("got %s, want %q", out, want)
	}
}

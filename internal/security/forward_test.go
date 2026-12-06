package security

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// Ubuntu 24.04's /etc/ufw/after.init (mode 0640).
const stockAfterInit = `#!/bin/sh
#
# after.init: if executable, called by ufw-init. See 'man ufw-framework' for
#             details. Note that output from these scripts is not seen via the
#             the ufw command, but instead via ufw-init.
#
# Copyright 2013 Canonical Ltd.
#
#    This program is free software: you can redistribute it and/or modify
#    it under the terms of the GNU General Public License version 3,
#    as published by the Free Software Foundation.
#
set -e

case "$1" in
start)
    # typically required
    ;;
stop)
    # typically required
    ;;
status)
    # optional
    ;;
flush-all)
    # optional
    ;;
*)
    echo "'$1' not supported"
    echo "Usage: after.init {start|stop|flush-all|status}"
    ;;
esac
`

// newForwardTest gives a manager whose ufw folder, sysctl folder and
// /proc files are in a temporary folder: TCP 0.0.0.0:8000, 127.0.0.1:8001,
// 0.0.0.0:3306, 0.0.0.0:7000 and :22 listen, UDP 0.0.0.0:5353 is bound.
func newForwardTest(t *testing.T) (*Manager, *fake, string) {
	m, f := newTest(t)
	m.SetToolsPort(46950)
	dir := t.TempDir()
	tcp, udp := filepath.Join(dir, "tcp"), filepath.Join(dir, "udp")
	os.WriteFile(tcp, []byte(`  sl  local_address rem_address   st
   0: 00000000:1F40 00000000:0000 0A
   1: 0100007F:1F41 00000000:0000 0A
   2: 00000000:0CEA 00000000:0000 0A
   3: 00000000:1B58 00000000:0000 0A
   4: 00000000:0016 00000000:0000 0A
   5: 0A0200C0:0016 097100CB:B5F0 01
`), 0o644)
	os.WriteFile(udp, []byte(`  sl  local_address rem_address   st
   0: 00000000:14E9 00000000:0000 07
`), 0o644)
	ufw := filepath.Join(dir, "ufw")
	os.MkdirAll(ufw, 0o755)
	os.WriteFile(filepath.Join(ufw, "before.rules"), []byte("*filter\nCOMMIT\n"), 0o640)
	os.WriteFile(filepath.Join(ufw, "after.init"), []byte(stockAfterInit), 0o640)
	sysctl := filepath.Join(dir, "sysctl.d")
	os.MkdirAll(sysctl, 0o755)
	fwd := filepath.Join(dir, "ip_forward")
	os.WriteFile(fwd, []byte("0\n"), 0o644)
	m.fwdPaths = forwardPaths{ufwDir: ufw, sysctlD: sysctl, procFwd: fwd, procUDP: []string{udp}, procTCPL: []string{tcp}}
	return m, f, dir
}

func TestCheckForward(t *testing.T) {
	m, _, _ := newForwardTest(t)
	ctx := context.Background()
	own := func(a netip.Addr) bool { return a == netip.MustParseAddr("192.0.2.10") }
	existing := []Forward{{ID: 1, Proto: "tcp", Port: 2222, ToPort: 22}}
	for _, tc := range []struct {
		f    Forward
		code string
	}{
		{Forward{Proto: "icmp", Port: 2223, ToPort: 22}, "invalid_rule"},
		{Forward{Proto: "tcp", Port: 0, ToPort: 22}, "invalid_port"},
		{Forward{Proto: "tcp", Port: 2223, ToPort: 70000}, "invalid_port"},
		{Forward{Proto: "tcp", Port: 2223, ToPort: 22, Comment: `a"b`}, "invalid_comment"},
		{Forward{Proto: "tcp", Port: 22, ToPort: 8000}, "forward_port_reserved"},
		{Forward{Proto: "tcp", Port: 46949, ToPort: 8000}, "forward_port_reserved"},
		{Forward{Proto: "tcp", Port: 46950, ToPort: 8000}, "forward_port_reserved"},
		{Forward{Proto: "tcp", Port: 2222, ToPort: 8000}, "forward_exists"},
		{Forward{Proto: "tcp", Port: 7000, ToPort: 8000}, "port_in_use"},
		{Forward{Proto: "udp", Port: 5353, ToPort: 53}, "port_in_use"},
		{Forward{Proto: "tcp", Port: 2223, ToAddr: "fe80::1", ToPort: 22}, "invalid_ip"},
		{Forward{Proto: "tcp", Port: 2223, ToAddr: "0.0.0.0", ToPort: 22}, "invalid_ip"},
		{Forward{Proto: "tcp", Port: 2223, ToAddr: "example.com", ToPort: 22}, "invalid_ip"},
		{Forward{Proto: "tcp", Port: 2223, ToAddr: "2001:db8::1", ToPort: 22}, "forward_remote_ipv6"},
		{Forward{Proto: "tcp", Port: 2223, ToPort: 46949}, "forward_to_panel"},
		{Forward{Proto: "tcp", Port: 2223, ToAddr: "127.0.0.1", ToPort: 46950}, "forward_to_panel"},
		{Forward{Proto: "tcp", Port: 2223, ToAddr: "192.0.2.10", ToPort: 46949}, "forward_to_panel"},
		{Forward{Proto: "tcp", Port: 2223, ToPort: 2223}, "invalid_port"},
		{Forward{Proto: "tcp", Port: 2223, ToPort: 8001}, "forward_loopback_only"},
	} {
		if _, _, err := m.CheckForward(ctx, tc.f, existing, own); code(err) != tc.code {
			t.Errorf("%+v: %v, want %s", tc.f, err, tc.code)
		}
	}
	many := make([]Forward, maxForwards)
	if _, _, err := m.CheckForward(ctx, Forward{Proto: "tcp", Port: 2223, ToPort: 22}, many, own); code(err) != "too_many_forwards" {
		t.Errorf("too many: %v", err)
	}
	for _, tc := range []struct {
		f      Forward
		toAddr string
		warn   string
	}{
		// ufwOut allows 22 from anywhere.
		{Forward{Proto: "TCP", Port: 2223, ToPort: 22, Comment: " SSH "}, "", "target_ssh"},
		// 8000: no rule lets anyone in.
		{Forward{Proto: "tcp", Port: 8080, ToPort: 8000}, "", "target_limited"},
		{Forward{Proto: "tcp", Port: 13306, ToPort: 3306}, "", "target_limited target_service"},
		{Forward{Proto: "tcp", Port: 9999, ToAddr: "::ffff:127.0.0.1", ToPort: 9998}, "", "target_not_listening target_limited"},
		{Forward{Proto: "tcp", Port: 8080, ToAddr: "192.0.2.10", ToPort: 8000}, "", "target_limited"},
		{Forward{Proto: "tcp", Port: 8080, ToAddr: "::ffff:198.51.100.20", ToPort: 80}, "198.51.100.20", "remote"},
		{Forward{Proto: "udp", Port: 51820, ToAddr: "10.0.0.5", ToPort: 6379}, "10.0.0.5", "remote target_service"},
	} {
		f, warn, err := m.CheckForward(context.Background(), tc.f, existing, own)
		if err != nil || f.ToAddr != tc.toAddr || strings.Join(warn, " ") != tc.warn {
			t.Errorf("%+v: %+v %q %v", tc.f, f, warn, err)
		}
		if f.Proto != strings.ToLower(tc.f.Proto) || f.Comment != strings.TrimSpace(tc.f.Comment) {
			t.Errorf("%+v: %+v", tc.f, f)
		}
	}
}

func TestRenderForwards(t *testing.T) {
	v4, v6 := renderForwards([]Forward{
		{ID: 1, Proto: "tcp", Port: 2222, ToPort: 22},
		{ID: 2, Proto: "tcp", Port: 9090, ToAddr: "192.0.2.2", ToPort: 8000},
		{ID: 3, Proto: "udp", Port: 5300, ToPort: 53},
	})
	head := "# Managed by the panel. Do not edit: the panel rewrites this file.\n# Port forwarding (Firewall & SSH, Port forwarding), loaded by nefo-forward.init.\n"
	want4 := head + `*nat
:nefo-forward - [0:0]
:nefo-forward-post - [0:0]
-I PREROUTING 1 -j nefo-forward
-A POSTROUTING -j nefo-forward-post
-A nefo-forward -p tcp --dport 2222 -j DNAT --to-destination :22
-A nefo-forward -p tcp --dport 9090 -j DNAT --to-destination 192.0.2.2:8000
-A nefo-forward -p udp --dport 5300 -j DNAT --to-destination :53
-A nefo-forward-post -p tcp -d 192.0.2.2 --dport 8000 -m conntrack --ctstate DNAT --ctorigdstport 9090 -j MASQUERADE
COMMIT
*filter
:nefo-forward-in - [0:0]
:nefo-forward-fwd - [0:0]
-I ufw-before-input 1 -j nefo-forward-in
-I ufw-before-forward 1 -j nefo-forward-fwd
-A nefo-forward-in -p tcp --dport 22 -m conntrack --ctstate DNAT --ctorigdstport 2222 -j ACCEPT
-A nefo-forward-in -p udp --dport 53 -m conntrack --ctstate DNAT --ctorigdstport 5300 -j ACCEPT
-A nefo-forward-fwd -p tcp -d 192.0.2.2 --dport 8000 -m conntrack --ctstate DNAT --ctorigdstport 9090 -j ACCEPT
COMMIT
`
	if v4 != want4 {
		t.Fatalf("v4:\n%s", v4)
	}
	if strings.Contains(v6, "192.0.2.2") || !strings.Contains(v6, "-I ufw6-before-input 1 -j nefo-forward-in\n-I ufw6-before-forward 1 -j nefo-forward-fwd\n") ||
		!strings.Contains(v6, "-A nefo-forward -p tcp --dport 2222 -j DNAT --to-destination :22\n") {
		t.Fatalf("v6:\n%s", v6)
	}
	// Remote only: nothing for IPv6.
	if _, v6 := renderForwards([]Forward{{Proto: "tcp", Port: 9090, ToAddr: "192.0.2.2", ToPort: 8000}}); v6 != "" {
		t.Fatalf("v6:\n%s", v6)
	}
}

func TestAfterInitBlock(t *testing.T) {
	in := insertAfterInitBlock(stockAfterInit, 0o640)
	if !strings.Contains(in, "set -e\n\n"+afterInitBegin+" (managed by the panel; after.init was mode 0640)\n[ -x /etc/ufw/nefo-forward.init ] && /etc/ufw/nefo-forward.init \"$1\" || true\n"+afterInitEnd+"\n\ncase \"$1\" in\n") {
		t.Fatalf("inserted:\n%s", in)
	}
	out, mode, ok := cutAfterInitBlock(in)
	if !ok || mode != 0o640 || out != stockAfterInit {
		t.Fatalf("cut (%v %o):\n%s", ok, mode, out)
	}
	// Without a case statement: at the end.
	in = insertAfterInitBlock("#!/bin/sh\nexit 0", 0o755)
	if !strings.HasSuffix(in, "exit 0\n"+afterInitBlock(0o755)) {
		t.Fatalf("appended:\n%s", in)
	}
	if _, _, ok := cutAfterInitBlock(stockAfterInit); ok {
		t.Fatal("cut a block that isn't there")
	}
}

func TestApplyForwards(t *testing.T) {
	m, f, dir := newForwardTest(t)
	ctx := context.Background()
	ufw := filepath.Join(dir, "ufw")
	initPath := filepath.Join(ufw, "nefo-forward.init")
	f.out = map[string]string{"iptables -w -t nat -S PREROUTING": "-P PREROUTING ACCEPT\n-A PREROUTING -j nefo-forward\n"}
	fs := []Forward{{ID: 1, Proto: "tcp", Port: 2222, ToPort: 22}, {ID: 2, Proto: "tcp", Port: 9090, ToAddr: "192.0.2.2", ToPort: 8000}}
	if err := m.ApplyForwards(ctx, fs); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"nefo-forward.rules", "nefo-forward6.rules", "nefo-forward.init"} {
		if _, err := os.Stat(filepath.Join(ufw, name)); err != nil {
			t.Fatal(err)
		}
	}
	after, _ := os.ReadFile(filepath.Join(ufw, "after.init"))
	if !strings.Contains(string(after), afterInitBegin+" (managed by the panel; after.init was mode ") || (runtime.GOOS != "windows" && !strings.Contains(string(after), "mode 0640)")) {
		t.Fatalf("after.init:\n%s", after)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(filepath.Join(ufw, "after.init")); st.Mode().Perm() != 0o750 {
			t.Fatalf("after.init mode %o", st.Mode().Perm())
		}
		if st, _ := os.Stat(initPath); st.Mode().Perm() != 0o750 {
			t.Fatalf("init mode %o", st.Mode().Perm())
		}
	}
	conf, _ := os.ReadFile(filepath.Join(dir, "sysctl.d", "60-nefo-forward.conf"))
	if !strings.Contains(string(conf), "# ip_forward before: 0\nnet.ipv4.ip_forward = 1\n") {
		t.Fatalf("sysctl:\n%s", conf)
	}
	if !slices.Contains(f.calls, "sysctl -q -w net.ipv4.ip_forward=1") || !slices.Contains(f.calls, initPath+" start") {
		t.Fatalf("ran %q", f.calls)
	}
	// Applying twice keeps one block, and does not load the rules again:
	// they are loaded and unchanged (a load clears the chains first, and
	// every start of the panel applies the forwards).
	os.WriteFile(filepath.Join(dir, "ip_forward"), []byte("1\n"), 0o644)
	n0 := len(f.calls)
	if err := m.ApplyForwards(ctx, fs); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(f.calls[n0:], initPath+" start") {
		t.Fatalf("unchanged rules loaded again: %q", f.calls[n0:])
	}
	after, _ = os.ReadFile(filepath.Join(ufw, "after.init"))
	if strings.Count(string(after), afterInitBegin) != 1 {
		t.Fatalf("after.init:\n%s", after)
	}
	// Local only: IPv4 forwarding goes back off.
	n := len(f.calls)
	if err := m.ApplyForwards(ctx, fs[:1]); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "sysctl.d", "60-nefo-forward.conf")); err == nil {
		t.Fatal("sysctl file left")
	}
	if !slices.Contains(f.calls[n:], "sysctl -q -w net.ipv4.ip_forward=0") {
		t.Fatalf("ran %q", f.calls[n:])
	}
	// None: everything goes, after.init is as it was.
	n = len(f.calls)
	if err := m.ApplyForwards(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(f.calls[n:], initPath+" stop") {
		t.Fatalf("ran %q", f.calls[n:])
	}
	for _, name := range []string{"nefo-forward.rules", "nefo-forward6.rules", "nefo-forward.init"} {
		if _, err := os.Stat(filepath.Join(ufw, name)); err == nil {
			t.Fatalf("%s left", name)
		}
	}
	after, _ = os.ReadFile(filepath.Join(ufw, "after.init"))
	if string(after) != stockAfterInit {
		t.Fatalf("after.init:\n%s", after)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(filepath.Join(ufw, "after.init")); st.Mode().Perm() != 0o640 {
			t.Fatalf("after.init mode %o", st.Mode().Perm())
		}
	}
	// The rules don't load: an error.
	f.out = nil
	if err := m.ApplyForwards(ctx, fs[:1]); err == nil {
		t.Fatal("no error when the rules are not loaded")
	}
	// No ufw.
	os.Remove(filepath.Join(ufw, "before.rules"))
	if err := m.ApplyForwards(ctx, fs); code(err) != "ufw_missing" {
		t.Fatalf("no ufw: %v", err)
	}
}

// IPv4 forwarding stays on when it was on before, or Docker runs.
func TestIPForwardStaysForOthers(t *testing.T) {
	m, f, dir := newForwardTest(t)
	ctx := context.Background()
	conf := filepath.Join(dir, "sysctl.d", "60-nefo-forward.conf")
	os.WriteFile(filepath.Join(dir, "ip_forward"), []byte("1\n"), 0o644)
	if err := m.setIPForward(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := m.setIPForward(ctx, false); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(f.calls, "sysctl -q -w net.ipv4.ip_forward=0") {
		t.Fatalf("turned off what was on: %q", f.calls)
	}
	os.WriteFile(filepath.Join(dir, "ip_forward"), []byte("0\n"), 0o644)
	m.setIPForward(ctx, true)
	os.WriteFile(filepath.Join(dir, "ip_forward"), []byte("1\n"), 0o644)
	f.out = map[string]string{"systemctl is-active docker": "active\n"}
	if err := m.setIPForward(ctx, false); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(f.calls, "sysctl -q -w net.ipv4.ip_forward=0") {
		t.Fatalf("turned off under Docker: %q", f.calls)
	}
	if _, err := os.Stat(conf); err == nil {
		t.Fatal("sysctl file left")
	}
}

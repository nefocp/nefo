package security

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nefocp/nefo/internal/geoip"
)

func TestCheckCountryBlock(t *testing.T) {
	c, err := CheckCountryBlock(CountryBlock{Mode: "block", Countries: []string{"cn", " RU", "CN"}, SSH: true,
		Custom: "8080; 3000:3010 51820/UDP", Allow: []string{"203.0.113.5/32", "2001:db8::/32"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(c.Countries, " ") != "CN RU" || c.Custom != "8080, 3000-3010, 51820/udp" || strings.Join(c.Allow, " ") != "203.0.113.5 2001:db8::/32" {
		t.Fatalf("%+v", c)
	}
	for _, tc := range []struct {
		c    CountryBlock
		code string
	}{
		{CountryBlock{Mode: "deny", Countries: []string{"CN"}, SSH: true}, "invalid_geo_mode"},
		{CountryBlock{Mode: "block", Countries: []string{"XX1"}, SSH: true}, "invalid_country"},
		{CountryBlock{Mode: "block", Countries: []string{"ZZ"}, SSH: true}, "invalid_country"},
		{CountryBlock{Mode: "block", SSH: true}, "no_countries"},
		{CountryBlock{Mode: "allow", Countries: []string{"VN"}}, "country_no_ports"},
		{CountryBlock{Mode: "block", Countries: []string{"CN"}, Custom: "70000"}, "invalid_port"},
		{CountryBlock{Mode: "block", Countries: []string{"CN"}, Custom: "20-10"}, "invalid_port"},
		{CountryBlock{Mode: "block", Countries: []string{"CN"}, Custom: "22/sctp"}, "invalid_port"},
		{CountryBlock{Mode: "block", Countries: []string{"CN"}, SSH: true, Allow: []string{"0.0.0.0/0"}}, "invalid_ip"},
	} {
		if _, err := CheckCountryBlock(tc.c); code(err) != tc.code {
			t.Errorf("%+v: %v, want %s", tc.c, err, tc.code)
		}
	}
	// Off keeps the ports chosen but no countries.
	if c, err := CheckCountryBlock(CountryBlock{Countries: []string{"CN"}, SSH: true}); err != nil || len(c.Countries) != 0 || c.On() {
		t.Fatalf("off: %+v %v", c, err)
	}
}

func TestCountryPorts(t *testing.T) {
	m, _ := newTest(t)
	m.SetToolsPort(46950)
	ctx := context.Background()
	old := procPortRange
	procPortRange = filepath.Join(t.TempDir(), "range")
	defer func() { procPortRange = old }()
	os.WriteFile(procPortRange, []byte("40000\t60999\n"), 0o644)
	m.SetForwardSource(func(context.Context) []Forward {
		return []Forward{
			{ID: 1, Proto: "tcp", Port: 2222, ToPort: 22},                      // to SSH: covered
			{ID: 2, Proto: "tcp", Port: 8081, ToPort: 8000},                    // not covered
			{ID: 3, Proto: "tcp", Port: 9022, ToAddr: "192.0.2.2", ToPort: 22}, // another host's SSH
			{ID: 4, Proto: "udp", Port: 5300, ToPort: 22},                      // UDP to 22: not SSH
			{ID: 5, Proto: "tcp", Port: 8443, ToPort: 443},                     // to the websites
		}
	})
	p := m.countryPorts(ctx, CountryBlock{Mode: "block", Countries: []string{"CN"}, SSH: true, Panel: true, Web: true, Custom: "22, 6000-6010/udp"})
	var got []string
	for _, r := range p.Ranges {
		got = append(got, r.String()+"/"+r.Proto)
	}
	if strings.Join(got, " ") != "22/tcp 46949/tcp 46950/tcp 80/tcp 443/tcp 443/udp 6000-6010/udp 2222/tcp 8443/tcp" || p.All || p.UDPBelow != 40000 {
		t.Fatalf("ports %v %+v", got, p)
	}
	all := m.countryPorts(ctx, CountryBlock{Mode: "block", Countries: []string{"CN"}, AllPorts: true})
	if !all.All || len(all.Ranges) != 0 || !all.has(5, "tcp") || !all.has(39999, "udp") || all.has(40000, "udp") {
		t.Fatalf("all ports %+v", all)
	}
}

func TestReserved(t *testing.T) {
	for addr, want := range map[string]bool{
		"172.17.0.1": true, "10.1.2.3": true, "100.64.1.1": true, "127.0.0.1": true, "::1": true,
		"fd00::5": true, "fe80::1": true, "::ffff:192.168.1.9": true,
		"198.51.100.7": false, "203.0.113.9": false, "2001:db8::1": false, "8.8.8.8": false,
	} {
		if got := Reserved(netip.MustParseAddr(addr)); got != want {
			t.Errorf("Reserved(%s) = %v, want %v", addr, got, want)
		}
	}
}

func TestCountryBlocks(t *testing.T) {
	ports := CountryPorts{Ranges: []PortRange{{22, 22, "tcp"}, {443, 443, "udp"}}, UDPBelow: 32768}
	block := CountryBlock{Mode: "block", Countries: []string{"CN"}, Allow: []string{"203.0.113.0/24"}}
	allow := CountryBlock{Mode: "allow", Countries: []string{"VN"}}
	a := netip.MustParseAddr
	for _, tc := range []struct {
		c     CountryBlock
		addr  string
		cc    string
		port  int
		proto string
		want  bool
	}{
		{block, "198.51.100.7", "CN", 22, "tcp", true},
		{block, "::ffff:198.51.100.7", "CN", 22, "tcp", true},
		{block, "198.51.100.7", "CN", 80, "tcp", false},
		{block, "198.51.100.7", "CN", 443, "udp", true},
		{block, "198.51.100.7", "CN", 22, "udp", false},
		{block, "198.51.100.7", "US", 22, "tcp", false},
		{block, "203.0.113.9", "CN", 22, "tcp", false}, // allowed
		{block, "10.0.0.5", "CN", 22, "tcp", false},    // private
		{block, "100.64.1.1", "CN", 22, "tcp", false},  // carrier-grade NAT
		{block, "127.0.0.1", "CN", 22, "tcp", false},
		{block, "fd00::1", "CN", 22, "tcp", false},
		{block, "fe80::1", "CN", 22, "tcp", false},
		{allow, "198.51.100.7", "VN", 22, "tcp", false},
		{allow, "198.51.100.7", "US", 22, "tcp", true},
		{allow, "2001:db8::7", "", 22, "tcp", true}, // unknown country: not let in
		{allow, "192.168.1.10", "", 22, "tcp", false},
		{CountryBlock{Mode: "", Countries: []string{"CN"}}, "198.51.100.7", "CN", 22, "tcp", false},
	} {
		if got := tc.c.Blocks(a(tc.addr), tc.cc, ports, tc.port, tc.proto); got != tc.want {
			t.Errorf("%s %s %s %d/%s: %v", tc.c.Mode, tc.addr, tc.cc, tc.port, tc.proto, got)
		}
	}
}

func rng(lo, hi string) geoip.Range {
	return geoip.Range{Lo: netip.MustParseAddr(lo), Hi: netip.MustParseAddr(hi), CC: "CN"}
}

func TestMergeRanges(t *testing.T) {
	got := MergeRanges([]geoip.Range{
		rng("1.0.8.0", "1.0.15.255"),
		rng("1.0.1.0", "1.0.3.255"),
		rng("1.0.4.0", "1.0.7.255"),   // touches both
		rng("1.0.10.0", "1.0.11.255"), // inside
		rng("2.0.0.0", "2.0.0.0"),
		rng("2.0.0.2", "2.0.0.9"), // gap at 2.0.0.1
	})
	var s []string
	for _, r := range got {
		s = append(s, r.Lo.String()+"-"+r.Hi.String())
	}
	if strings.Join(s, " ") != "1.0.1.0-1.0.15.255 2.0.0.0-2.0.0.0 2.0.0.2-2.0.0.9" {
		t.Fatalf("%v", s)
	}
	if CountryMemory(100_000) != 15_000_000 {
		t.Fatal(CountryMemory(100_000))
	}
}

func TestRenderCountry(t *testing.T) {
	r := Ranges{V4: []geoip.Range{rng("198.51.100.0", "198.51.100.255"), rng("192.0.2.7", "192.0.2.7")},
		V6: []geoip.Range{rng("2001:db8::", "2001:db8:ffff:ffff:ffff:ffff:ffff:ffff")}}
	c := CountryBlock{Mode: "block", Countries: []string{"AQ", "CN"}, Allow: []string{"203.0.113.5", "2001:db8:1::/48"}}
	ports := CountryPorts{Ranges: []PortRange{{22, 22, "tcp"}, {3000, 3010, "tcp"}, {443, 443, "udp"}}, UDPBelow: 32768}
	out := renderCountry(c, ports, r, "2026-12")
	for _, want := range []string{
		"# Server-wide country blocking (Firewall & SSH, Country blocking): block AQ CN, country data 2026-12.\n",
		"table inet nefo_country {}\ndelete table inet nefo_country\ntable inet nefo_country {\n",
		"\tset geo4 {\n\t\ttype ipv4_addr\n\t\tflags interval\n\t\tauto-merge\n\t\telements = {\n\t\t\t198.51.100.0-198.51.100.255, 192.0.2.7\n\t\t}\n\t}\n",
		"\t\t\t2001:db8::-2001:db8:ffff:ffff:ffff:ffff:ffff:ffff\n",
		"10.0.0.0/8, 100.64.0.0/10, 127.0.0.0/8",
		"203.0.113.5/32\n",
		"fe80::/10, ff00::/8, 2001:db8:1::/48\n",
		"\t\ttype filter hook prerouting priority -300; policy accept;\n\t\tiif \"lo\" accept\n\t\tip saddr @exempt4 accept\n\t\tip6 saddr @exempt6 accept\n",
		"\t\tip saddr @geo4 tcp dport { 22, 3000-3010 } tcp flags & (syn | ack) == syn counter drop\n",
		"\t\tip saddr @geo4 udp dport { 443 } counter drop\n",
		"\t\tip6 saddr @geo6 tcp dport { 22, 3000-3010 } tcp flags & (syn | ack) == syn counter drop\n",
		"\t\tip6 saddr @geo6 udp dport { 443 } counter drop\n\t}\n}\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("lacks %q:\n%s", want, out)
		}
	}
	c.Mode = "allow"
	out = renderCountry(c, CountryPorts{All: true, UDPBelow: 40000}, Ranges{}, "2026-12")
	for _, want := range []string{
		"\tset geo4 {\n\t\ttype ipv4_addr\n\t\tflags interval\n\t\tauto-merge\n\t}\n",
		"\t\tip saddr != @geo4 tcp flags & (syn | ack) == syn counter drop\n\t\tip saddr != @geo4 udp dport < 40000 counter drop\n",
		"\t\tip6 saddr != @geo6 tcp flags & (syn | ack) == syn counter drop\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "dport {") {
		t.Fatalf("all ports with a port list:\n%s", out)
	}
}

func TestApplyCountryBlock(t *testing.T) {
	m, f := newTest(t)
	ctx := context.Background()
	dir := t.TempDir()
	m.SetDataDir(dir)
	m.country.unit = filepath.Join(dir, "nefo-country-block.service")
	old := nftPath
	defer func() { nftPath = old }()
	nftPath = func() (string, error) { return "/usr/sbin/nft", nil }
	c := CountryBlock{Mode: "block", Countries: []string{"AQ"}, SSH: true}
	r := Ranges{V4: []geoip.Range{rng("198.51.100.0", "198.51.100.255")}}
	if err := m.ApplyCountryBlock(ctx, c, r, "2026-12", nopLog{}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "firewall", "country-block.nft")
	b, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(b), "198.51.100.0-198.51.100.255") {
		t.Fatalf("file: %s %v", b, err)
	}
	if m.CountryFileMonth() != "2026-12" {
		t.Fatalf("month %q", m.CountryFileMonth())
	}
	unit, _ := os.ReadFile(m.country.unit)
	if !strings.Contains(string(unit), "ExecStart=/usr/sbin/nft -f "+file+"\n") || !strings.Contains(string(unit), "ExecStop=-/usr/sbin/nft delete table inet nefo_country\n") {
		t.Fatalf("unit:\n%s", unit)
	}
	want := []string{"/usr/sbin/nft -c -f " + file + ".new", "/usr/sbin/nft -f " + file, "systemctl daemon-reload",
		"systemctl is-enabled nefo-country-block.service", "systemctl enable nefo-country-block.service"}
	if got := f.calls[len(f.calls)-len(want):]; !slices.Equal(got, want) {
		t.Fatalf("ran %q", got)
	}
	// The same again: checked, not loaded twice.
	n := len(f.calls)
	if err := m.ApplyCountryBlock(ctx, c, r, "2026-12", nopLog{}); err != nil {
		t.Fatal(err)
	}
	for _, call := range f.calls[n:] {
		if strings.Contains(call, " -f ") {
			t.Fatalf("loaded again: %q", f.calls[n:])
		}
	}
	// Too many ranges.
	big := Ranges{V4: make([]geoip.Range, maxCountryRanges+1)}
	if err := m.ApplyCountryBlock(ctx, c, big, "2026-12", nopLog{}); code(err) != "country_too_large" {
		t.Fatalf("too large: %v", err)
	}
	// Off: the table, the unit and the file go.
	n = len(f.calls)
	if err := m.ApplyCountryBlock(ctx, CountryBlock{}, Ranges{}, "", nopLog{}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(f.calls[n:], "/usr/sbin/nft delete table inet nefo_country") ||
		!slices.Contains(f.calls[n:], "systemctl disable --now nefo-country-block.service") {
		t.Fatalf("ran %q", f.calls[n:])
	}
	for _, p := range []string{file, m.country.unit} {
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("%s left", p)
		}
	}
	// Without nft.
	nftPath = func() (string, error) { return "", os.ErrNotExist }
	if err := m.ApplyCountryBlock(ctx, c, r, "2026-12", nopLog{}); code(err) != "nft_missing" {
		t.Fatalf("no nft: %v", err)
	}
}

type nopLog struct{}

func (nopLog) Write(p []byte) (int, error) { return len(p), nil }
func (nopLog) Logf(string, ...any)         {}

func TestProcAddr(t *testing.T) {
	for in, want := range map[string]string{
		"0100007F:0016":                         "127.0.0.1:22",
		"097100CB:B5F0":                         "203.0.113.9:46576",
		"B80D0120000000000000000005000000:01BB": "[2001:db8::5]:443",
		"0000000000000000FFFF0000076433C6:0016": "198.51.100.7:22", // IPv4 on an IPv6 socket
	} {
		a, p, ok := procAddr(in)
		if !ok || netip.AddrPortFrom(a, uint16(p)).String() != want {
			t.Errorf("%s: %v %d %v", in, a, p, ok)
		}
	}
	for _, bad := range []string{"", "0100007F", "0100007G:0016", "01000:0016", "0100007F:1FFFF"} {
		if _, _, ok := procAddr(bad); ok {
			t.Errorf("%q read", bad)
		}
	}
}

func TestCountryGuard(t *testing.T) {
	m, _ := newTest(t)
	m.SetToolsPort(46950)
	ctx := context.Background()
	dir := t.TempDir()
	tcp, tcp6 := filepath.Join(dir, "tcp"), filepath.Join(dir, "tcp6")
	// SSH from 203.0.113.9 (twice), the panel from 198.51.100.7, a
	// website visit and a listening socket, SSH from loopback.
	os.WriteFile(tcp, []byte(`  sl  local_address rem_address   st
   0: 0A0200C0:0016 097100CB:B5F0 01
   1: 0A0200C0:0016 097100CB:B5F1 01
   2: 0A0200C0:B765 076433C6:C000 01
   3: 0A0200C0:0050 076433C6:C001 01
   4: 00000000:0016 00000000:0000 0A
   5: 0100007F:0016 0100007F:C002 01
`), 0o644)
	os.WriteFile(tcp6, []byte(`  sl  local_address rem_address   st
   0: 00000000000000000000000001000000:0016 B80D0120000000000000000005000000:C003 01
`), 0o644)
	m.procNet = []string{tcp, tcp6}
	sessions := m.Sessions(ctx)
	var got []string
	for _, s := range sessions {
		got = append(got, s.Service+" "+s.Addr)
	}
	if strings.Join(got, ", ") != "panel 198.51.100.7, ssh 2001:db8::5, ssh 203.0.113.9" {
		t.Fatalf("sessions %q", got)
	}
	cc := map[string]string{"198.51.100.7": "AQ", "2001:db8::5": "VN", "203.0.113.9": "AQ"}
	for i := range sessions {
		sessions[i].Country = cc[sessions[i].Addr]
	}
	client := netip.MustParseAddr("203.0.113.9")
	block := CountryBlock{Mode: "block", Countries: []string{"AQ"}, SSH: true}
	// Only SSH covered: the administrator (on the panel from AQ) is cut
	// from SSH.
	if err := m.CountryGuard(ctx, block, client, "AQ", sessions); code(err) != "country_locks_out" {
		t.Fatalf("own country on SSH: %v", err)
	}
	var cut []string
	for _, s := range sessions {
		if s.Cut {
			cut = append(cut, s.Service+" "+s.Addr)
		}
	}
	if strings.Join(cut, ", ") != "ssh 203.0.113.9" {
		t.Fatalf("cut %q", cut)
	}
	// The websites only: no guard port.
	web := CountryBlock{Mode: "block", Countries: []string{"AQ"}, Web: true}
	if err := m.CountryGuard(ctx, web, client, "AQ", sessions); err != nil {
		t.Fatalf("websites only: %v", err)
	}
	// Allowed by address.
	block.Allow = []string{"203.0.113.0/24"}
	if err := m.CountryGuard(ctx, block, client, "AQ", sessions); err != nil {
		t.Fatalf("allowed: %v", err)
	}
	// Allow mode without the administrator's country, and an unknown one.
	allow := CountryBlock{Mode: "allow", Countries: []string{"VN"}, Panel: true}
	if err := m.CountryGuard(ctx, allow, client, "AQ", sessions); code(err) != "country_locks_out" {
		t.Fatalf("allow mode: %v", err)
	}
	if err := m.CountryGuard(ctx, allow, netip.MustParseAddr("2001:db8::9"), "", nil); code(err) != "country_locks_out" {
		t.Fatalf("unknown country: %v", err)
	}
	if err := m.CountryGuard(ctx, allow, netip.MustParseAddr("2001:db8::9"), "VN", nil); err != nil {
		t.Fatalf("allowed country: %v", err)
	}
	// Through an SSH tunnel: loopback.
	if err := m.CountryGuard(ctx, allow, netip.MustParseAddr("127.0.0.1"), "", nil); err != nil {
		t.Fatalf("loopback: %v", err)
	}
}

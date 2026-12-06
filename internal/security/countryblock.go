package security

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/geoip"
	"github.com/nefocp/nefo/internal/run"
	"github.com/nefocp/nefo/internal/usererr"
)

// Server-wide country blocking: connections from the countries listed (or
// from every country but those) are dropped on all ports or on the ports
// chosen, before the firewall's own rules, Docker's published ports
// included.
//
// It is an nftables table of its own, "inet nefo_country", with the
// countries' address ranges in native interval sets (IPv4 and IPv6) and one
// filter chain on the prerouting hook at priority -300 (before connection
// tracking, Docker's port publishing and ufw). It only ever drops: a packet
// it lets through still meets ufw's rules, so the two don't need ordering.
// Native sets need no kernel module beyond nf_tables itself (ipset's
// hash:net does), and nothing runs at rest: the table is in the kernel,
// loaded from one file by nft at boot (the oneshot unit
// nefo-country-block.service) and whenever the settings or the monthly
// country data change.
//
// Only new connections are dropped: a TCP packet with SYN and without ACK,
// and UDP to a port under the ephemeral range (where replies to the
// server's own DNS questions and the like arrive). So connections that are
// open stay open, and the server's own connections to blocked countries
// (updates, webhooks) keep working; no conntrack lookup is needed.
// Loopback, private and other reserved addresses and the addresses on the
// allowed list are never blocked.

const (
	// CountryTable is the nftables table the panel owns.
	CountryTable = "nefo_country"
	countryUnit  = "nefo-country-block.service"
	// maxCountryRanges limits the address ranges loaded into the kernel:
	// about 150 bytes each (measured on Linux 6.8: 150,000 ranges took
	// 21.6 MB). The United States alone has about 99,000.
	maxCountryRanges = 200_000
	// countryRangeBytes is the measured kernel memory per range.
	countryRangeBytes = 150
	maxCountryAllow   = 50
	maxCountryCount   = 100
)

// CountryBlock are the server-wide country blocking settings.
type CountryBlock struct {
	Mode      string   `json:"mode"` // "", "block" or "allow"
	Countries []string `json:"countries"`
	// AllPorts covers every TCP port and the UDP ports under the ephemeral
	// range; otherwise the ports below.
	AllPorts bool `json:"all_ports"`
	SSH      bool `json:"ssh"`
	Panel    bool `json:"panel"` // the panel's port and the database tools' port
	Web      bool `json:"web"`   // 80 and 443, TCP and UDP (HTTP/3)
	// Custom are more ports: "8080, 3000-3010, 51820/udp" (TCP unless
	// /udp).
	Custom string `json:"custom"`
	// Allow are addresses and networks never blocked.
	Allow []string `json:"allow"`
}

// On reports whether the settings block anything.
func (c CountryBlock) On() bool { return c.Mode != "" && len(c.Countries) > 0 }

// PortRange is a port or range of ports for one protocol.
type PortRange struct {
	Lo    int    `json:"lo"`
	Hi    int    `json:"hi"`
	Proto string `json:"proto"` // tcp or udp
}

func (p PortRange) String() string {
	if p.Lo == p.Hi {
		return strconv.Itoa(p.Lo)
	}
	return strconv.Itoa(p.Lo) + "-" + strconv.Itoa(p.Hi)
}

func (p PortRange) has(port int, proto string) bool {
	return p.Proto == proto && p.Lo <= port && port <= p.Hi
}

var customPortRe = regexp.MustCompile(`^([0-9]{1,5})(?:[-:]([0-9]{1,5}))?(?:/(tcp|udp))?$`)

// parseCustomPorts reads "8080, 3000-3010, 51820/udp".
func parseCustomPorts(s string) ([]PortRange, error) {
	var out []PortRange
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == ';' || r == '\n' }) {
		m := customPortRe.FindStringSubmatch(strings.ToLower(f))
		if m == nil {
			return nil, usererr.New("invalid_port", f)
		}
		lo, _ := strconv.Atoi(m[1])
		hi := lo
		if m[2] != "" {
			hi, _ = strconv.Atoi(m[2])
		}
		proto := m[3]
		if proto == "" {
			proto = "tcp"
		}
		if lo < 1 || hi > 65535 || hi < lo {
			return nil, usererr.New("invalid_port", f)
		}
		out = append(out, PortRange{lo, hi, proto})
	}
	if len(out) > 50 {
		return nil, usererr.New("invalid_port", s)
	}
	return out, nil
}

// CountryPorts are the ports a country block covers, resolved from the
// settings with the current SSH, panel and tools ports. All is true for
// every port.
type CountryPorts struct {
	All    bool        `json:"all"`
	Ranges []PortRange `json:"ranges"`
	// UDPBelow is where the ephemeral ports start: with All, UDP is
	// blocked under it.
	UDPBelow int `json:"udp_below"`
}

func (p CountryPorts) has(port int, proto string) bool {
	if p.All {
		return proto == "tcp" || port < p.UDPBelow
	}
	for _, r := range p.Ranges {
		if r.has(port, proto) {
			return true
		}
	}
	return false
}

// CheckCountryBlock validates the settings and returns them in canonical
// form.
func CheckCountryBlock(c CountryBlock) (CountryBlock, error) {
	out := CountryBlock{Mode: c.Mode, AllPorts: c.AllPorts, SSH: c.SSH, Panel: c.Panel, Web: c.Web,
		Countries: []string{}, Allow: []string{}}
	if c.Mode != "" && c.Mode != "block" && c.Mode != "allow" {
		return out, usererr.New("invalid_geo_mode")
	}
	for _, cc := range c.Countries {
		cc = strings.ToUpper(strings.TrimSpace(cc))
		if !geoip.IsCountry(cc) {
			return out, usererr.New("invalid_country", cc)
		}
		if !slices.Contains(out.Countries, cc) {
			out.Countries = append(out.Countries, cc)
		}
	}
	slices.Sort(out.Countries)
	if len(out.Countries) > maxCountryCount {
		return out, usererr.New("country_too_many", strconv.Itoa(maxCountryCount))
	}
	custom, err := parseCustomPorts(c.Custom)
	if err != nil {
		return out, err
	}
	parts := make([]string, 0, len(custom))
	for _, p := range custom {
		s := p.String()
		if p.Proto == "udp" {
			s += "/udp"
		}
		parts = append(parts, s)
	}
	out.Custom = strings.Join(parts, ", ")
	if out.Mode != "" && len(out.Countries) == 0 {
		return out, usererr.New("no_countries")
	}
	if out.Mode != "" && !out.AllPorts && !out.SSH && !out.Panel && !out.Web && len(custom) == 0 {
		return out, usererr.New("country_no_ports")
	}
	if out.Allow, err = checkAddrList(c.Allow, maxCountryAllow); err != nil {
		return out, err
	}
	if out.Mode == "" {
		out.Countries = []string{}
	}
	return out, nil
}

// countryPorts resolves the ports the settings cover.
func (m *Manager) countryPorts(ctx context.Context, c CountryBlock) CountryPorts {
	p := CountryPorts{All: c.AllPorts, Ranges: []PortRange{}, UDPBelow: ephemeralLow()}
	if c.AllPorts {
		return p
	}
	add := func(port int, protos ...string) {
		for _, proto := range protos {
			r := PortRange{port, port, proto}
			if port > 0 && !slices.Contains(p.Ranges, r) {
				p.Ranges = append(p.Ranges, r)
			}
		}
	}
	if c.SSH {
		add(m.sshPort(ctx), "tcp")
	}
	if c.Panel {
		add(m.panelPort, "tcp")
		add(m.toolsPort, "tcp")
	}
	if c.Web {
		add(80, "tcp")
		add(443, "tcp", "udp")
	}
	custom, _ := parseCustomPorts(c.Custom)
	for _, r := range custom {
		if !slices.Contains(p.Ranges, r) {
			p.Ranges = append(p.Ranges, r)
		}
	}
	// A port forwarded to a covered port of this server (2222 → 22) is
	// covered too: the block sees the port before the forward changes it.
	if m.forwards != nil {
		for _, f := range m.forwards(ctx) {
			if !f.Remote() && p.has(f.ToPort, f.Proto) && !p.has(f.Port, f.Proto) {
				p.Ranges = append(p.Ranges, PortRange{f.Port, f.Port, f.Proto})
			}
		}
	}
	return p
}

// SetForwardSource tells the manager where the port forwards come from.
func (m *Manager) SetForwardSource(src func(ctx context.Context) []Forward) {
	m.mu.Lock()
	m.forwards = src
	m.mu.Unlock()
}

// procPortRange is replaceable in tests.
var procPortRange = "/proc/sys/net/ipv4/ip_local_port_range"

// ephemeralLow is where the ephemeral ports start (32768 by default).
func ephemeralLow() int {
	b, err := os.ReadFile(procPortRange)
	if err == nil {
		if f := strings.Fields(string(b)); len(f) == 2 {
			if n, err := strconv.Atoi(f[0]); err == nil && n >= 1024 && n <= 65535 {
				return n
			}
		}
	}
	return 32768
}

// reservedV4 and reservedV6 are never blocked: no visitor from a country
// has such an address, and the server's containers, private networks and
// loopback use them. (The documentation ranges are left out: the tests
// use them as outside addresses.)
var (
	reservedV4 = []string{"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
		"172.16.0.0/12", "192.0.0.0/24", "192.168.0.0/16", "198.18.0.0/15", "224.0.0.0/3"}
	reservedV6 = []string{"::1/128", "fc00::/7", "fe80::/10", "ff00::/8"}
)

// exempt reports whether addr is never blocked: reserved, or on the
// allowed list.
func (c CountryBlock) exempt(addr netip.Addr) bool {
	addr = addr.Unmap()
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsMulticast() || addr.IsUnspecified() {
		return true
	}
	list := reservedV4
	if addr.Is6() {
		list = reservedV6
	}
	for _, s := range append(slices.Clone(list), c.Allow...) {
		if p, err := parseNet(s); err == nil && p.Contains(addr) {
			return true
		}
	}
	return false
}

// Reserved reports whether addr is a private or other reserved address,
// which has no country and is never blocked.
func Reserved(addr netip.Addr) bool { return CountryBlock{}.exempt(addr) }

// Blocks reports whether the settings refuse a new connection from addr,
// whose country is cc ("" when unknown), to port.
func (c CountryBlock) Blocks(addr netip.Addr, cc string, ports CountryPorts, port int, proto string) bool {
	if !c.On() || !addr.IsValid() || c.exempt(addr) || !ports.has(port, proto) {
		return false
	}
	in := slices.Contains(c.Countries, cc)
	if c.Mode == "block" {
		return in
	}
	return !in
}

// Ranges are the address ranges a country block loads: the listed
// countries' (both modes list the countries; the mode decides whether the
// set is the one blocked or the one let in), merged.
type Ranges struct {
	V4, V6 []geoip.Range
}

// Count is how many intervals the kernel holds.
func (r Ranges) Count() int { return len(r.V4) + len(r.V6) }

// MergeRanges sorts ranges of one family and joins those that touch or
// overlap, whatever their country.
func MergeRanges(in []geoip.Range) []geoip.Range {
	rs := slices.Clone(in)
	slices.SortFunc(rs, func(a, b geoip.Range) int { return a.Lo.Compare(b.Lo) })
	var out []geoip.Range
	for _, r := range rs {
		if n := len(out); n > 0 {
			last := &out[n-1]
			if !last.Hi.Less(r.Lo) || last.Hi.Next() == r.Lo {
				if last.Hi.Less(r.Hi) {
					last.Hi = r.Hi
				}
				continue
			}
		}
		out = append(out, r)
	}
	return out
}

// CountryMemory estimates the kernel memory of n ranges, in bytes.
func CountryMemory(n int) int64 { return int64(n) * countryRangeBytes }

// renderCountry writes the nft file: the table, created if missing, then
// deleted and made again, in one transaction (nft -f applies a file
// atomically), so loading it twice changes nothing and a replacement never
// leaves the server unprotected in between.
func renderCountry(c CountryBlock, ports CountryPorts, r Ranges, month string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Managed by the panel. Do not edit: the panel rewrites this file.\n")
	fmt.Fprintf(&b, "# Server-wide country blocking (Firewall & SSH, Country blocking): %s %s, country data %s.\n",
		c.Mode, strings.Join(c.Countries, " "), month)
	fmt.Fprintf(&b, "table inet %s {}\ndelete table inet %s\ntable inet %s {\n", CountryTable, CountryTable, CountryTable)
	var ex4, ex6 []string
	for _, s := range append(append(slices.Clone(reservedV4), reservedV6...), c.Allow...) {
		p, err := parseNet(s)
		if err != nil {
			continue
		}
		if p.Addr().Is4() {
			ex4 = append(ex4, p.String())
		} else {
			ex6 = append(ex6, p.String())
		}
	}
	set := func(name, typ string, elems []string) {
		fmt.Fprintf(&b, "\tset %s {\n\t\ttype %s\n\t\tflags interval\n\t\tauto-merge\n", name, typ)
		if len(elems) > 0 {
			b.WriteString("\t\telements = {")
			for i, e := range elems {
				if i%8 == 0 {
					b.WriteString("\n\t\t\t")
				} else {
					b.WriteString(" ")
				}
				b.WriteString(e)
				if i < len(elems)-1 {
					b.WriteString(",")
				}
			}
			b.WriteString("\n\t\t}\n")
		}
		b.WriteString("\t}\n")
	}
	set("exempt4", "ipv4_addr", ex4)
	set("exempt6", "ipv6_addr", ex6)
	elems := func(rs []geoip.Range) []string {
		out := make([]string, 0, len(rs))
		for _, x := range rs {
			if x.Lo == x.Hi {
				out = append(out, x.Lo.String())
			} else {
				out = append(out, x.Lo.String()+"-"+x.Hi.String())
			}
		}
		return out
	}
	set("geo4", "ipv4_addr", elems(r.V4))
	set("geo6", "ipv6_addr", elems(r.V6))
	fmt.Fprintf(&b, "\tchain filter {\n\t\ttype filter hook prerouting priority -300; policy accept;\n")
	b.WriteString("\t\tiif \"lo\" accept\n\t\tip saddr @exempt4 accept\n\t\tip6 saddr @exempt6 accept\n")
	op := ""
	if c.Mode == "allow" {
		op = "!= "
	}
	syn := "tcp flags & (syn | ack) == syn"
	var tcp, udp []string
	for _, p := range ports.Ranges {
		if p.Proto == "tcp" {
			tcp = append(tcp, p.String())
		} else {
			udp = append(udp, p.String())
		}
	}
	for _, fam := range []struct{ match, set string }{{"ip saddr", "@geo4"}, {"ip6 saddr", "@geo6"}} {
		src := fam.match + " " + op + fam.set
		switch {
		case ports.All:
			fmt.Fprintf(&b, "\t\t%s %s counter drop\n", src, syn)
			fmt.Fprintf(&b, "\t\t%s udp dport < %d counter drop\n", src, ports.UDPBelow)
		default:
			if len(tcp) > 0 {
				fmt.Fprintf(&b, "\t\t%s tcp dport { %s } %s counter drop\n", src, strings.Join(tcp, ", "), syn)
			}
			if len(udp) > 0 {
				fmt.Fprintf(&b, "\t\t%s udp dport { %s } counter drop\n", src, strings.Join(udp, ", "))
			}
		}
	}
	b.WriteString("\t}\n}\n")
	return b.String()
}

// countryState holds where the country block's files go.
type countryState struct {
	dir  string // the nft file's folder; SetDataDir
	unit string // the systemd unit; replaceable in tests
}

// SetDataDir tells the manager the panel's data folder, where the country
// block's nft file is kept.
func (m *Manager) SetDataDir(dir string) {
	m.mu.Lock()
	m.country.dir = filepath.Join(dir, "firewall")
	m.mu.Unlock()
}

func (m *Manager) countryFile() string {
	dir := m.country.dir
	if dir == "" {
		dir = "/var/lib/nefo/firewall"
	}
	return filepath.Join(dir, "country-block.nft")
}

func (m *Manager) countryUnitFile() string {
	if m.country.unit != "" {
		return m.country.unit
	}
	return "/etc/systemd/system/" + countryUnit
}

func countryUnitConf(nft, file string) string {
	return fmt.Sprintf(`# Managed by the panel. Do not edit: the panel rewrites this file.
# Loads server-wide country blocking (Firewall & SSH, Country blocking): the
# nftables table inet %s, from %s.
[Unit]
Description=Nefo server-wide country blocking (nftables)
DefaultDependencies=no
After=local-fs.target nftables.service
Before=network-pre.target shutdown.target
Wants=network-pre.target
Conflicts=shutdown.target
ConditionPathExists=%s

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=%s -f %s
ExecReload=%s -f %s
ExecStop=-%s delete table inet %s

[Install]
WantedBy=multi-user.target
`, CountryTable, file, file, nft, file, nft, file, nft, CountryTable)
}

// nftPath is where nft is; replaceable in tests.
var nftPath = func() (string, error) { return exec.LookPath("nft") }

// NftInstalled reports whether the nft command is installed.
func NftInstalled() bool {
	_, err := nftPath()
	return err == nil
}

// InstallNft installs nftables (the nft command) for country blocking and
// the website jails' bans.
func (m *Manager) InstallNft(ctx context.Context, lg Logger) error {
	if NftInstalled() {
		return nil
	}
	lg.Logf("Installing nftables (the nft command)")
	return run.Apt(ctx, m.run, lg, "install", "--no-install-recommends", "nftables")
}

// ApplyCountryBlock writes the country block's nft file and unit, checks
// the file with nft, loads it and enables the unit for the next boots.
// With settings that block nothing, it removes them (RemoveCountryBlock).
func (m *Manager) ApplyCountryBlock(ctx context.Context, c CountryBlock, r Ranges, month string, lg Logger) error {
	if !c.On() {
		return m.RemoveCountryBlock(ctx, lg)
	}
	if r.Count() > maxCountryRanges {
		return usererr.New("country_too_large", strconv.Itoa(r.Count()))
	}
	nft, err := nftPath()
	if err != nil {
		return usererr.New("nft_missing")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	ports := m.countryPorts(ctx, c)
	text := renderCountry(c, ports, r, month)
	file := m.countryFile()
	if err := fsutil.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	if old, err := os.ReadFile(file); err == nil && string(old) == text {
		if _, err := m.run.Output(ctx, nft, "list", "chain", "inet", CountryTable, "filter"); err == nil {
			lg.Logf("The country block is loaded and up to date")
			return m.enableCountryUnit(ctx, nft, file)
		}
	}
	tmp := file + ".new"
	if err := fsutil.WriteFileAtomic(tmp, []byte(text), 0o600); err != nil {
		return err
	}
	defer os.Remove(tmp)
	lg.Logf("Checking the rules with nft (%d address ranges)", r.Count())
	if out, err := m.run.Output(ctx, nft, "-c", "-f", tmp); err != nil {
		return fmt.Errorf("nft refused the rules: %s", run.Tail(out, 5))
	}
	if err := os.Rename(tmp, file); err != nil {
		return err
	}
	lg.Logf("Loading the rules")
	if out, err := m.run.Output(ctx, nft, "-f", file); err != nil {
		return fmt.Errorf("nft could not load the rules: %s", run.Tail(out, 5))
	}
	if err := m.enableCountryUnit(ctx, nft, file); err != nil {
		return err
	}
	lg.Logf("Country blocking is on, and is loaded again at each boot")
	return nil
}

// enableCountryUnit writes the unit that loads the file at boot and
// enables it. Only enabled: the table is loaded already, and starting the
// unit would load the file a second time.
func (m *Manager) enableCountryUnit(ctx context.Context, nft, file string) error {
	changed, err := writeFiles(map[string]string{m.countryUnitFile(): countryUnitConf(nft, file)})
	if err != nil {
		return err
	}
	if changed {
		m.run.Output(ctx, "systemctl", "daemon-reload")
	}
	if out, err := m.run.Output(ctx, "systemctl", "is-enabled", countryUnit); err == nil && strings.TrimSpace(out) == "enabled" {
		return nil
	}
	_, err = m.run.Output(ctx, "systemctl", "enable", countryUnit)
	return err
}

// RemoveCountryBlock deletes the table, the file and the unit.
func (m *Manager) RemoveCountryBlock(ctx context.Context, lg Logger) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if nft, err := nftPath(); err == nil {
		m.run.Output(ctx, nft, "delete", "table", "inet", CountryTable)
	}
	if _, err := os.Stat(m.countryUnitFile()); err == nil {
		m.run.Output(ctx, "systemctl", "disable", "--now", countryUnit)
		os.Remove(m.countryUnitFile())
		m.run.Output(ctx, "systemctl", "daemon-reload")
	}
	if err := os.Remove(m.countryFile()); err != nil && !os.IsNotExist(err) {
		return err
	}
	if lg != nil {
		lg.Logf("Country blocking is off")
	}
	return nil
}

// CountryLoaded reports whether the table is in the kernel, and how many
// new connections its rules dropped since it was loaded.
func (m *Manager) CountryLoaded(ctx context.Context) (bool, int64) {
	nft, err := nftPath()
	if err != nil {
		return false, 0
	}
	out, err := m.run.Output(ctx, nft, "list", "chain", "inet", CountryTable, "filter")
	if err != nil {
		return false, 0
	}
	var dropped int64
	for _, m := range counterRe.FindAllStringSubmatch(out, -1) {
		n, _ := strconv.ParseInt(m[1], 10, 64)
		dropped += n
	}
	return true, dropped
}

var counterRe = regexp.MustCompile(`counter packets ([0-9]+) bytes [0-9]+ drop`)

// CountryFileMonth reports the country data month the loaded file was made
// from ("" without a file), to see whether new data needs a reload.
func (m *Manager) CountryFileMonth() string {
	b, err := os.ReadFile(m.countryFile())
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(b), "\ntable")
	if _, after, ok := strings.Cut(line, ", country data "); ok {
		return strings.TrimSuffix(strings.TrimSpace(after), ".")
	}
	return ""
}

// ---- the lock-out guard ----

// Session is a TCP connection to SSH, the panel or the database tools
// that is open now.
type Session struct {
	Addr    string `json:"addr"`
	Port    int    `json:"port"`
	Service string `json:"service"` // ssh, panel or tools
	Country string `json:"country"`
	// Cut: the settings would refuse this address's next connection.
	Cut bool `json:"cut"`
}

// GuardPorts are the ports the lock-out guard protects, by service.
func (m *Manager) GuardPorts(ctx context.Context) map[string]int {
	out := map[string]int{"ssh": m.sshPort(ctx), "panel": m.panelPort}
	if m.toolsPort != 0 {
		out["tools"] = m.toolsPort
	}
	return out
}

// Sessions lists the TCP connections open now to SSH, the panel and the
// database tools, from /proc/net/tcp and tcp6, by remote address (one
// entry per address and port).
func (m *Manager) Sessions(ctx context.Context) []Session {
	ports := m.GuardPorts(ctx)
	byPort := map[int]string{}
	for svc, p := range ports {
		byPort[p] = svc
	}
	files := m.procNet
	if files == nil {
		files = []string{"/proc/net/tcp", "/proc/net/tcp6"}
	}
	seen := map[string]bool{}
	out := []Session{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n")[1:] {
			fields := strings.Fields(line)
			if len(fields) < 4 || fields[3] != "01" { // ESTABLISHED
				continue
			}
			_, lport, ok1 := procAddr(fields[1])
			raddr, _, ok2 := procAddr(fields[2])
			svc, mine := byPort[lport]
			if !ok1 || !ok2 || !mine || raddr.IsLoopback() {
				continue
			}
			key := raddr.String() + "/" + strconv.Itoa(lport)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, Session{Addr: raddr.String(), Port: lport, Service: svc})
		}
	}
	slices.SortFunc(out, func(a, b Session) int {
		if a.Service != b.Service {
			return strings.Compare(a.Service, b.Service)
		}
		return strings.Compare(a.Addr, b.Addr)
	})
	return out
}

// procAddr reads "0100007F:0016" (IPv4) or a 32-digit IPv6 address and a
// port, as /proc/net/tcp writes them (each 32-bit word in host order,
// little-endian on the systems the panel runs on).
func procAddr(s string) (netip.Addr, int, bool) {
	h, p, ok := strings.Cut(s, ":")
	if !ok {
		return netip.Addr{}, 0, false
	}
	port, err := strconv.ParseUint(p, 16, 16)
	if err != nil {
		return netip.Addr{}, 0, false
	}
	var raw []byte
	for i := 0; i+8 <= len(h); i += 8 {
		w, err := strconv.ParseUint(h[i:i+8], 16, 32)
		if err != nil {
			return netip.Addr{}, 0, false
		}
		raw = append(raw, byte(w), byte(w>>8), byte(w>>16), byte(w>>24))
	}
	a, ok := netip.AddrFromSlice(raw)
	if !ok || (len(raw) != 4 && len(raw) != 16) {
		return netip.Addr{}, 0, false
	}
	return a.Unmap(), int(port), true
}

// CountryGuard checks the settings against the administrator's own
// address (client, from country clientCC) and the open sessions (their
// Country filled in by the caller): it refuses settings that would refuse
// the administrator's next connection to SSH, the panel or the database
// tools, unless their address is on the allowed list, and marks the
// sessions whose next connection would be refused.
func (m *Manager) CountryGuard(ctx context.Context, c CountryBlock, client netip.Addr, clientCC string, sessions []Session) error {
	ports := m.countryPorts(ctx, c)
	for i := range sessions {
		a, err := netip.ParseAddr(sessions[i].Addr)
		sessions[i].Cut = err == nil && c.Blocks(a, sessions[i].Country, ports, sessions[i].Port, "tcp")
	}
	if !client.IsValid() {
		return nil
	}
	svcs := m.GuardPorts(ctx)
	for _, svc := range []string{"panel", "tools", "ssh"} {
		p, ok := svcs[svc]
		if ok && c.Blocks(client, clientCC, ports, p, "tcp") {
			cc := clientCC
			if cc == "" {
				cc = "?"
			}
			return usererr.New("country_locks_out", client.String()+" ("+cc+")")
		}
	}
	return nil
}

// CountryPortsFor resolves the ports the settings cover, for the page.
func (m *Manager) CountryPortsFor(ctx context.Context, c CountryBlock) CountryPorts {
	return m.countryPorts(ctx, c)
}

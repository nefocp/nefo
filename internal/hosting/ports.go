package hosting

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/nefocp/nefo/internal/secure"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

// The local ports of app websites, apps and background programs.
//
// The kernel gives a free port from its ephemeral range
// (net.ipv4.ip_local_port_range, 32768-60999 by default) to every
// outgoing connection and to every program that listens without asking
// for a port. A listening port inside that range can be taken that way
// while its program is down: by an outgoing connection, so the app then
// fails to start (address in use), or by another website's code, which
// the bind filter cannot stop (it never asks for the port; see
// internal/bindfilter). So the panel picks new ports below the range,
// and asks the kernel to keep the ports of existing ones that are inside
// it out of automatic use (net.ipv4.ip_local_reserved_ports).

// Files of the kernel's settings; tests replace them.
var (
	portRangeFile    = "/proc/sys/net/ipv4/ip_local_port_range"
	reservedPortFile = "/proc/sys/net/ipv4/ip_local_reserved_ports"
)

// ServicePorts are the TCP ports of the services the panel installs:
// MariaDB/MySQL (and MySQL's X protocol), PostgreSQL, Redis and Memcached.
// No app website or background program may use them.
var ServicePorts = []int{3306, 5432, 6379, 11211, 33060}

// Defaults when the kernel's range cannot be read.
const (
	defaultEphemeralLow  = 32768
	defaultEphemeralHigh = 60999
	// Ports below portFloor are left to programs that pick their own
	// (3000, 5000, 8000, 8080, 9000…).
	portFloor = 10000
	// minBand is the fewest ports a band must have to pick from.
	minBand = 1000
)

// ephemeralRange reads the kernel's range for automatic ports.
func ephemeralRange() (lo, hi int) {
	b, err := os.ReadFile(portRangeFile)
	if err != nil {
		return defaultEphemeralLow, defaultEphemeralHigh
	}
	f := strings.Fields(string(b))
	if len(f) != 2 {
		return defaultEphemeralLow, defaultEphemeralHigh
	}
	lo, err1 := strconv.Atoi(f[0])
	hi, err2 := strconv.Atoi(f[1])
	if err1 != nil || err2 != nil || lo < 1 || hi > 65535 || lo > hi {
		return defaultEphemeralLow, defaultEphemeralHigh
	}
	return lo, hi
}

// appPortBand is where the panel picks new ports: from 10000 up to just
// below the ephemeral range (10000-32767 by default), or above it when
// that has more room, or anywhere from 10000 when a tuned kernel uses
// nearly every port (then nothing is outside its range).
func appPortBand() (lo, hi int) {
	elo, ehi := ephemeralRange()
	below := elo - portFloor
	above := 65535 - ehi
	switch {
	case below >= minBand && below >= above:
		return portFloor, elo - 1
	case above >= minBand:
		return max(ehi+1, portFloor), 65535
	}
	return portFloor, 65535
}

// inEphemeral reports whether the kernel may hand out port by itself.
func inEphemeral(port int) bool {
	lo, hi := ephemeralRange()
	return port >= lo && port <= hi
}

// freePort picks a random port in appPortBand that nothing listens on
// now, or 0 when 50 tries found none (the callers then refuse it). The
// callers check that no website, app or background program has it.
func freePort() int {
	lo, hi := appPortBand()
	for range 50 {
		p := lo + secure.Intn(hi-lo+1)
		if portFree(p) {
			return p
		}
	}
	return 0
}

func portFree(p int) bool {
	l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(p))
	if err != nil {
		return false
	}
	l.Close()
	return true
}

// PortOwner is who asks for a port: an app website (SiteID, 0 for a new
// one) or a background program (Daemon, with DaemonID 0 for a new one). It
// may keep its own ports.
type PortOwner struct {
	SiteID   int64
	Daemon   bool
	DaemonID int64
}

// CheckListenPort checks that a port may be given to an app website or a
// background program: from 1024 to 65535, not the panel's, not a service
// the panel installs, and not one another website, app instance or
// background program has.
func (m *Manager) CheckListenPort(ctx context.Context, port int, self PortOwner) error {
	if port < 1024 || port > 65535 || slices.Contains(m.reserved, port) || slices.Contains(ServicePorts, port) {
		if self.Daemon {
			return usererr.New("invalid_daemon_port", strconv.Itoa(port))
		}
		return usererr.New("invalid_app_port", strconv.Itoa(port))
	}
	sites, err := m.store.ListSites(ctx)
	if err != nil {
		return err
	}
	for _, s := range sites {
		if s.ProxyPort == port && (self.Daemon || s.ID != self.SiteID) {
			return usererr.New("app_port_taken", s.Domain)
		}
	}
	apps, err := m.store.ListApps(ctx)
	if err != nil {
		return err
	}
	for _, a := range apps {
		if !self.Daemon && a.SiteID != 0 && a.SiteID == self.SiteID {
			continue // a Docker app website's own ports
		}
		used := a.Port == port
		for _, p := range a.ExtraPorts {
			used = used || p == port
		}
		if used {
			return usererr.New("app_port_taken", a.Name)
		}
	}
	daemons, err := m.store.ListDaemons(ctx)
	if err != nil {
		return err
	}
	for _, d := range daemons {
		if (!self.Daemon || d.ID != self.DaemonID) && slices.Contains(d.Ports, port) {
			return usererr.New("port_taken_by_daemon", d.Name)
		}
	}
	return nil
}

// listenPorts are the TCP ports the panel's websites, apps and background
// programs listen on, and the services it installs.
func (m *Manager) listenPorts(ctx context.Context) ([]int, error) {
	set := map[int]bool{}
	for _, p := range ServicePorts {
		set[p] = true
	}
	sites, err := m.store.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range sites {
		set[s.ProxyPort] = true
	}
	apps, err := m.store.ListApps(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range apps {
		set[a.Port] = true
		for _, p := range a.ExtraPorts {
			set[p] = true
		}
	}
	var daemons []*store.Daemon
	if daemons, err = m.store.ListDaemons(ctx); err != nil {
		return nil, err
	}
	for _, d := range daemons {
		for _, p := range d.Ports {
			set[p] = true
		}
	}
	var out []int
	for p := range set {
		if p >= 1 && p <= 65535 {
			out = append(out, p)
		}
	}
	sort.Ints(out)
	return out, nil
}

// reservedAddedKey remembers which ports the panel added to the kernel's
// reserved ports, so it takes away only its own.
const reservedAddedKey = "reserved_ports_added"

// ReserveListenPorts asks the kernel to keep the ports the panel's
// programs listen on, those inside its ephemeral range, out of automatic
// use (net.ipv4.ip_local_reserved_ports), next to any the administrator
// reserved. It is set at run time only: a file in /etc/sysctl.d could
// replace the administrator's own value at boot. Until the panel starts
// after a boot, the ports are not reserved. It returns the ports reserved.
func (m *Manager) ReserveListenPorts(ctx context.Context) ([]int, error) {
	ports, err := m.listenPorts(ctx)
	if err != nil {
		return nil, err
	}
	var want []int
	for _, p := range ports {
		if inEphemeral(p) {
			want = append(want, p)
		}
	}
	b, err := os.ReadFile(reservedPortFile)
	if err != nil {
		return nil, err
	}
	current, err := parsePortList(strings.TrimSpace(string(b)))
	if err != nil {
		return nil, err
	}
	prev, _ := m.store.Setting(ctx, reservedAddedKey)
	added, _ := parsePortList(prev)
	next := map[int]bool{}
	for p := range current {
		if !added[p] {
			next[p] = true // the administrator's, or another program's
		}
	}
	mine := map[int]bool{}
	for _, p := range want {
		if !next[p] {
			mine[p] = true
		}
		next[p] = true
	}
	text := formatPortList(next)
	if text != formatPortList(current) {
		if err := os.WriteFile(reservedPortFile, []byte(text+"\n"), 0o644); err != nil {
			return nil, fmt.Errorf("reserve ports: %w", err)
		}
	}
	if err := m.store.SetSetting(ctx, reservedAddedKey, formatPortList(mine)); err != nil {
		return nil, err
	}
	return want, nil
}

// parsePortList reads the kernel's list of ports: "8080,40000-40010".
func parsePortList(s string) (map[int]bool, error) {
	out := map[int]bool{}
	if s == "" {
		return out, nil
	}
	for _, part := range strings.Split(s, ",") {
		a, b, isRange := strings.Cut(strings.TrimSpace(part), "-")
		lo, err := strconv.Atoi(a)
		if err != nil {
			return nil, fmt.Errorf("invalid port list %q", s)
		}
		hi := lo
		if isRange {
			if hi, err = strconv.Atoi(b); err != nil {
				return nil, fmt.Errorf("invalid port list %q", s)
			}
		}
		if lo < 1 || hi > 65535 || lo > hi {
			return nil, fmt.Errorf("invalid port list %q", s)
		}
		if hi-lo > 65535 {
			return nil, errors.New("invalid port range")
		}
		for p := lo; p <= hi; p++ {
			out[p] = true
		}
	}
	return out, nil
}

// formatPortList writes ports as the kernel does: sorted, with ranges.
func formatPortList(set map[int]bool) string {
	ports := make([]int, 0, len(set))
	for p := range set {
		ports = append(ports, p)
	}
	sort.Ints(ports)
	var parts []string
	for i := 0; i < len(ports); {
		j := i
		for j+1 < len(ports) && ports[j+1] == ports[j]+1 {
			j++
		}
		if j > i {
			parts = append(parts, strconv.Itoa(ports[i])+"-"+strconv.Itoa(ports[j]))
		} else {
			parts = append(parts, strconv.Itoa(ports[i]))
		}
		i = j + 1
	}
	return strings.Join(parts, ",")
}

package hosting

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nefocp/nefo/internal/bindfilter"
	"github.com/nefocp/nefo/internal/store"
)

// kernelFiles points the kernel's port settings at files of a test.
func kernelFiles(t *testing.T, portRange, reserved string) (rangeFile, reservedFile string) {
	t.Helper()
	dir := t.TempDir()
	rangeFile, reservedFile = filepath.Join(dir, "ip_local_port_range"), filepath.Join(dir, "ip_local_reserved_ports")
	os.WriteFile(rangeFile, []byte(portRange), 0o644)
	os.WriteFile(reservedFile, []byte(reserved), 0o644)
	oldRange, oldReserved := portRangeFile, reservedPortFile
	portRangeFile, reservedPortFile = rangeFile, reservedFile
	t.Cleanup(func() { portRangeFile, reservedPortFile = oldRange, oldReserved })
	return
}

// New ports come from below the kernel's range for automatic ports, where
// an outgoing connection or a program that listens without asking for a
// port never takes them.
func TestAppPortBand(t *testing.T) {
	for _, c := range []struct {
		kernel string
		lo, hi int
	}{
		{"32768\t60999\n", 10000, 32767},
		{"40000 65000\n", 10000, 39999},
		{"10500 20000\n", 20001, 65535}, // little room below: above
		{"1024 65535\n", 10000, 65535},  // a kernel that uses every port
		{"garbage\n", 10000, 32767},
		{"60999 32768\n", 10000, 32767},
	} {
		kernelFiles(t, c.kernel, "")
		if lo, hi := appPortBand(); lo != c.lo || hi != c.hi {
			t.Errorf("%q: %d-%d, want %d-%d", c.kernel, lo, hi, c.lo, c.hi)
		}
	}
	kernelFiles(t, "32768 60999\n", "")
	for range 50 {
		p := freePort()
		if p < 10000 || p > 32767 || inEphemeral(p) {
			t.Fatalf("freePort %d", p)
		}
	}
	os.Remove(portRangeFile)
	if lo, hi := ephemeralRange(); lo != 32768 || hi != 60999 {
		t.Fatal(lo, hi)
	}
}

func TestCheckListenPort(t *testing.T) {
	m := newTestManager(t)
	ctx := context.Background()
	m.SetReservedPorts(46949, 7809)
	a := &store.Site{Domain: "a.example", SysUser: "a_example", ProxyPort: 3000, AppCommand: "node a.js"}
	b := &store.Site{Domain: "b.example", SysUser: "b_example", ProxyPort: 3001}
	vault := &store.Site{Domain: "vault.example", SysUser: "vault_example", ProxyPort: 20001}
	for _, s := range []*store.Site{a, b, vault} {
		if err := m.store.CreateSite(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	m.store.CreateApp(ctx, &store.App{Name: "vault_example", AppID: "vaultwarden", Kind: "docker", SiteID: vault.ID, Version: "1",
		Port: 20001, ExtraPorts: map[int]int{3012: 20002}})
	ws := &store.Daemon{Name: "reverb", SiteID: a.ID, Command: "php artisan reverb:start", BindFilter: true, Ports: []int{8080}, Enabled: true}
	m.store.SaveDaemon(ctx, ws)

	app := func(id int64) PortOwner { return PortOwner{SiteID: id} }
	daemon := func(id int64) PortOwner { return PortOwner{Daemon: true, DaemonID: id} }
	for _, c := range []struct {
		port int
		self PortOwner
		want string
	}{
		{3000, app(a.ID), ""},            // its own
		{3000, app(0), "app_port_taken"}, // a new website
		{3001, app(a.ID), "app_port_taken"},
		{4000, app(a.ID), ""},
		{80, app(a.ID), "invalid_app_port"},
		{1023, app(0), "invalid_app_port"},
		{65536, app(0), "invalid_app_port"},
		{46949, app(0), "invalid_app_port"}, // the panel's
		{7809, app(0), "invalid_app_port"},
		{3306, app(0), "invalid_app_port"},
		{5432, app(0), "invalid_app_port"},
		{6379, app(0), "invalid_app_port"},
		{11211, app(0), "invalid_app_port"},
		{33060, app(0), "invalid_app_port"},
		{8080, app(0), "port_taken_by_daemon"},
		{20002, app(0), "app_port_taken"},         // a Docker app's other port
		{20001, app(vault.ID), ""},                // the Docker app website's own
		{8080, daemon(ws.ID), ""},                 // its own
		{8080, daemon(0), "port_taken_by_daemon"}, // a new program
		{3000, daemon(ws.ID), "app_port_taken"},
		{20002, daemon(0), "app_port_taken"},
		{6379, daemon(0), "invalid_daemon_port"},
		{443, daemon(0), "invalid_daemon_port"},
		{9000, daemon(0), ""},
	} {
		err := m.CheckListenPort(ctx, c.port, c.self)
		if got := userCode(err); got != c.want {
			t.Errorf("port %d for %+v: %q (%v), want %q", c.port, c.self, got, err, c.want)
		}
	}
	// Docker apps do not get a background program's port either.
	if used, err := m.usedAppPorts(ctx); err != nil || !used[8080] {
		t.Fatal(used, err)
	}
}

func userCode(err error) string {
	if err == nil {
		return ""
	}
	code, _, _ := strings.Cut(err.Error(), ":")
	return code
}

func put(path, text string) {
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte(text), 0o644)
}

func TestPortList(t *testing.T) {
	set, err := parsePortList("8080,40000-40002, 9000")
	if err != nil || len(set) != 5 || !set[40001] || !set[9000] {
		t.Fatal(set, err)
	}
	if got := formatPortList(set); got != "8080,9000,40000-40002" {
		t.Fatal(got)
	}
	if empty, err := parsePortList(""); err != nil || len(empty) != 0 || formatPortList(empty) != "" {
		t.Fatal(empty, err)
	}
	for _, bad := range []string{"x", "0", "70000", "5-3", "1-", "8080,,9000"} {
		if _, err := parsePortList(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// The listening ports inside the kernel's range are reserved, next to the
// administrator's own; the panel takes back only those it added.
func TestReserveListenPorts(t *testing.T) {
	m := newTestManager(t)
	ctx := context.Background()
	_, reserved := kernelFiles(t, "32768 60999\n", "8080,50000\n")
	low := &store.Site{Domain: "low.example", SysUser: "low_example", ProxyPort: 3000}
	high := &store.Site{Domain: "high.example", SysUser: "high_example", ProxyPort: 45000}
	m.store.CreateSite(ctx, low)
	m.store.CreateSite(ctx, high)
	m.store.SaveDaemon(ctx, &store.Daemon{Name: "ws", SiteID: low.ID, Command: "x", BindFilter: true, Ports: []int{50000, 50001}})

	got, err := m.ReserveListenPorts(ctx)
	if err != nil || !slices.Equal(got, []int{33060, 45000, 50000, 50001}) { // 33060: MySQL's X protocol
		t.Fatal(got, err)
	}
	b, _ := os.ReadFile(reserved)
	if string(b) != "8080,33060,45000,50000-50001\n" {
		t.Fatalf("%q", b)
	}
	if added, _ := m.store.Setting(ctx, reservedAddedKey); added != "33060,45000,50001" {
		t.Fatalf("added %q", added) // 50000 was the administrator's
	}
	// The website goes: its port is free for automatic use again.
	m.store.DeleteSite(ctx, high.ID)
	if _, err := m.ReserveListenPorts(ctx); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(reserved)
	if string(b) != "8080,33060,50000-50001\n" {
		t.Fatalf("%q", b)
	}
}

// The units that run website code get the filter's drop-in (PHP-FPM and
// cron with no port: root opens a pool's TCP socket), app websites' units
// get it in their file, without a restart; PHP versions removed since
// lose theirs. Without the filter, everything goes back as it was.
func TestRefreshBindFilter(t *testing.T) {
	m := newTestManager(t)
	ctx := context.Background()
	oldDir, oldPkg := bindfilter.UnitDir, bindfilter.PackageUnitDirs
	bindfilter.UnitDir, bindfilter.PackageUnitDirs = t.TempDir(), nil
	t.Cleanup(func() { bindfilter.UnitDir, bindfilter.PackageUnitDirs = oldDir, oldPkg })
	bindfilter.SetExe("/usr/local/bin/nefo")
	oldStatus := bindfilter.Current()
	t.Cleanup(func() { bindfilter.Set(oldStatus) })
	bindfilter.Set(bindfilter.Status{Working: true})
	units := bindfilter.UnitDir

	put(filepath.Join(m.paths.PHP, "8.3", "fpm", "php-fpm.conf"), "[global]\n")
	put(filepath.Join(m.paths.PHP, "8.3", "fpm", "pool.d", "www.conf"), "[www]\nlisten = /run/php/php8.3-fpm.sock\n")
	put(filepath.Join(m.paths.PHP, "8.3", "fpm", "pool.d", "tcp.conf"), "[tcp]\nlisten = 127.0.0.1:9000\n")
	for _, u := range []string{"php8.3-fpm.service", "cron.service"} {
		put(filepath.Join(units, u), "[Service]\n")
	}
	// PHP 7.4, removed by hand: its drop-in goes.
	put(filepath.Join(units, "php7.4-fpm.service.d", bindfilter.DropInName), "x")

	site := &store.Site{Domain: "node.example", SysUser: "node_example", ProxyPort: 3000, AppCommand: "node server.js"}
	m.store.CreateSite(ctx, site)
	bindfilter.Set(bindfilter.Status{})
	old := m.appUnitText(site) // as 0.26 wrote it: no filter
	bindfilter.Set(bindfilter.Status{Working: true})
	put(appUnitFile(site.SysUser), old)

	changed, err := m.refreshBindFilter(ctx)
	if err != nil || !changed {
		t.Fatal(changed, err)
	}
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }
	if s := read(filepath.Join(units, "php8.3-fpm.service.d", bindfilter.DropInName)); !strings.Contains(s, "ExecStartPre=-+/usr/local/bin/nefo bindfilter attach\n") {
		t.Fatalf("PHP drop-in %q", s)
	}
	if s := read(filepath.Join(units, "cron.service.d", bindfilter.DropInName)); !strings.Contains(s, "ExecStartPre=-+/usr/local/bin/nefo bindfilter attach\n") {
		t.Fatalf("cron drop-in %q", s)
	}
	if _, err := os.Stat(filepath.Join(units, "php7.4-fpm.service.d")); err == nil {
		t.Fatal("PHP 7.4's drop-in stayed")
	}
	if s := read(appUnitFile(site.SysUser)); !strings.Contains(s, "ExecStartPre=-+/usr/local/bin/nefo bindfilter attach 3000\nExecStart=") {
		t.Fatalf("app unit %q", s)
	}
	bu, err := m.BindUnits(ctx)
	if err != nil || len(bu) != 3 || bu["php8.3-fpm.service"] != nil || bu["cron.service"] != nil ||
		!slices.Equal(bu[appUnit(site.SysUser)], []int{3000}) {
		t.Fatal(bu, err)
	}
	if changed, err := m.refreshBindFilter(ctx); err != nil || changed {
		t.Fatal("changed again", changed, err)
	}

	// The filter does not work (any more) on this server.
	bindfilter.Set(bindfilter.Status{Reason: bindfilter.ReasonBPF})
	if changed, err := m.refreshBindFilter(ctx); err != nil || !changed {
		t.Fatal(changed, err)
	}
	if got := bindfilter.DropInUnits(); len(got) != 0 {
		t.Fatal(got)
	}
	if s := read(appUnitFile(site.SysUser)); s != old {
		t.Fatalf("app unit %q", s)
	}
}

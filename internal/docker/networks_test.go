package docker

import (
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What Docker 28 prints (trimmed to the fields the panel reads, plus some
// it ignores).
const (
	netInspect = `[
 {"Name":"bridge","Id":"b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1b1","Created":"2026-12-01T08:00:00.123456789Z","Scope":"local","Driver":"bridge","EnableIPv4":true,"EnableIPv6":false,
  "IPAM":{"Driver":"default","Options":null,"Config":[{"Subnet":"172.17.0.0/16","Gateway":"172.17.0.1"}]},"Internal":false,"Attachable":false,"Ingress":false,"ConfigOnly":false,
  "Containers":{},"Options":{"com.docker.network.bridge.default_bridge":"true","com.docker.network.bridge.enable_icc":"true"},"Labels":{}},
 {"Name":"host","Id":"h2h2","Created":"2026-12-01T08:00:00Z","Scope":"local","Driver":"host","IPAM":{"Driver":"default","Config":[]},"Options":{},"Labels":{}},
 {"Name":"none","Id":"n3n3","Created":"2026-12-01T08:00:00Z","Scope":"local","Driver":"null","IPAM":{"Driver":"default","Config":[]},"Options":{},"Labels":{}},
 {"Name":"shared","Id":"5a5a5a5a5a5a5a5a","Created":"2026-12-02T08:00:00Z","Scope":"local","Driver":"bridge","EnableIPv6":false,
  "IPAM":{"Driver":"default","Options":{},"Config":[{"Subnet":"172.30.0.0/24","Gateway":"172.30.0.1"}]},"Internal":true,"Options":{},"Labels":{}},
 {"Name":"panel-web_default","Id":"7c7c7c7c7c7c","Created":"2026-12-02T08:00:00Z","Driver":"bridge",
  "IPAM":{"Driver":"default","Config":[{"Subnet":"172.18.0.0/16","Gateway":"172.18.0.1"}]},"Options":{},
  "Labels":{"com.docker.compose.network":"default","com.docker.compose.project":"panel-web","com.docker.compose.version":"2.40.0"}},
 {"Name":"panelapp-ghost_default","Id":"8d8d","Driver":"bridge","IPAM":{"Driver":"default","Config":[{"Subnet":"172.19.0.0/16"}]},
  "Labels":{"com.docker.compose.project":"panelapp-ghost"}},
 {"Name":"panel-services","Id":"9e9e","Driver":"bridge","IPAM":{"Driver":"default","Config":[{"Subnet":"172.20.0.0/16"}]},"Labels":{}},
 {"Name":"mine_default","Id":"afaf","Driver":"bridge","IPAM":{"Driver":"default","Config":[{"Subnet":"172.21.0.0/16"}]},"Labels":{"com.docker.compose.project":"mine"}},
 {"Name":"v6net","Id":"b0b0","Driver":"bridge","EnableIPv6":true,"IPAM":{"Driver":"default","Config":[{"Subnet":"172.22.0.0/16"},{"Subnet":"fd00::/64"}]},"Labels":{}},
 {"Name":"mac","Id":"c1c1","Driver":"macvlan","IPAM":{"Driver":"default","Config":[{"Subnet":"192.168.50.0/24"}]},"Options":{"parent":"eth0"},"Labels":{}}
]`
	psIDs     = "aaaa\nbbbb\ncccc\n"
	linkLines = `{"name":"/panel-web-app-1","state":"running","networks":{"panel-web_default":{"IPAddress":"172.18.0.2","Aliases":["panel-web-app-1","app"]},"shared":{"IPAddress":"172.30.0.5","Aliases":["api","0123456789ab"]}},"mounts":[{"Type":"volume","Name":"panel-web_data","Destination":"/data"},{"Type":"bind","Source":"/srv/x","Destination":"/x"}]}
{"name":"/old","state":"exited","networks":{"shared":{"IPAddress":"","Aliases":null}},"mounts":[{"Type":"volume","Name":"keep","Destination":"/keep"}]}
{"name":"/plain","state":"running","networks":{"bridge":{"IPAddress":"172.17.0.2","Aliases":null}},"mounts":null}
`
)

// dockerScript answers the list and inspect commands of networks and
// volumes from the fixtures.
func dockerScript(extra func(cmd string) (string, error, bool)) *script {
	return &script{respond: func(cmd string) (string, error) {
		if extra != nil {
			if out, err, ok := extra(cmd); ok {
				return out, err
			}
		}
		switch {
		case cmd == "docker network ls -q --no-trunc":
			return "b1\nh2\nn3\n5a\n7c\n8d\n9e\naf\nb0\nc1\n", nil
		case strings.HasPrefix(cmd, "docker network inspect "):
			return netInspect, nil
		case cmd == "docker volume ls -q":
			return "keep\npanel-web_data\nold-data\n" + hex64 + "\nghost-db\n", nil
		case strings.HasPrefix(cmd, "docker volume inspect "):
			return volInspect, nil
		case cmd == "docker ps -a -q --no-trunc":
			return psIDs, nil
		case strings.HasPrefix(cmd, "docker container inspect --format "):
			return linkLines, nil
		}
		return "", nil
	}}
}

func TestNetworks(t *testing.T) {
	s := dockerScript(nil)
	m := New(s)
	nets, err := m.Networks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	byName := map[string]Network{}
	for _, n := range nets {
		names = append(names, n.Name)
		byName[n.Name] = n
	}
	// Docker's own first, then by name.
	if strings.Join(names, " ") != "bridge host none mac mine_default panel-services panel-web_default panelapp-ghost_default shared v6net" {
		t.Errorf("order: %v", names)
	}
	if want := "docker container inspect --format " + linkFormat + " aaaa bbbb cccc"; s.calls[3] != want {
		t.Errorf("links: %q", s.calls[3])
	}
	b := byName["bridge"]
	if !b.System || b.Custom || b.Owner != nil || len(b.Containers) != 1 || b.Containers[0].Name != "plain" || b.Subnets[0] != "172.17.0.0/16" {
		t.Errorf("bridge: %+v", b)
	}
	sh := byName["shared"]
	if sh.System || sh.Custom || !sh.Internal || sh.Owner != nil || sh.Gateways[0] != "172.30.0.1" || sh.Created == nil {
		t.Errorf("shared: %+v", sh)
	}
	// Stopped containers count; Docker's own aliases (name, short ID) are
	// left out.
	if len(sh.Containers) != 2 || sh.Containers[0].Name != "old" || sh.Containers[0].State != "exited" ||
		sh.Containers[1].IP != "172.30.0.5" || strings.Join(sh.Containers[1].Aliases, ",") != "api" {
		t.Errorf("shared's containers: %+v", sh.Containers)
	}
	for name, want := range map[string]string{
		"panel-web_default": "project web", "panelapp-ghost_default": "app ghost", "panel-services": "apps", "mine_default": "compose mine",
	} {
		if o := byName[name].Owner; o == nil || ownerText(o) != want {
			t.Errorf("%s: owner %+v, want %s", name, o, want)
		}
	}
	if pw := byName["panel-web_default"]; len(pw.Containers) != 1 || strings.Join(pw.Containers[0].Aliases, ",") != "app" {
		t.Errorf("panel-web_default: %+v", pw.Containers)
	}
	if !byName["v6net"].Custom || !byName["mac"].Custom || byName["mine_default"].Custom {
		t.Error("custom settings")
	}
}

func TestCreateNetwork(t *testing.T) {
	old := hostAddrs
	hostAddrs = func() ([]netip.Prefix, error) {
		return []netip.Prefix{netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("10.8.0.0/16"), netip.MustParsePrefix("fe80::/64")}, nil
	}
	t.Cleanup(func() { hostAddrs = old })
	ctx := context.Background()
	for _, c := range []struct {
		req  NetworkRequest
		want string // the command line, or the error code
	}{
		{NetworkRequest{Name: "backend"}, "docker network create --driver bridge backend"},
		{NetworkRequest{Name: "db.net", Subnet: "172.31.5.0/24", Gateway: "172.31.5.254", Internal: true},
			"docker network create --driver bridge --subnet 172.31.5.0/24 --gateway 172.31.5.254 --internal db.net"},
		{NetworkRequest{Name: "x2", Subnet: " 192.168.77.0/29 "}, "docker network create --driver bridge --subnet 192.168.77.0/29 x2"},
		{NetworkRequest{Name: "Shared"}, "network_exists: shared"},
		{NetworkRequest{Name: "bridge"}, "network_name_reserved: bridge"},
		{NetworkRequest{Name: "panel-services"}, "network_name_reserved: panel-services"},
		{NetworkRequest{Name: "panel-web_default"}, "network_name_reserved: panel-web_default"},
		{NetworkRequest{Name: "panelapp-x"}, "network_name_reserved: panelapp-x"},
		{NetworkRequest{Name: "-x"}, "invalid_network: -x"},
		{NetworkRequest{Name: "a"}, "invalid_network: a"},
		{NetworkRequest{Name: "a b"}, "invalid_network: a b"},
		{NetworkRequest{Name: "n1", Gateway: "172.31.5.1"}, "network_gateway_needs_subnet: "},
		{NetworkRequest{Name: "n1", Subnet: "172.31.5.0"}, "invalid_subnet: 172.31.5.0"},
		{NetworkRequest{Name: "n1", Subnet: "fd00::/64"}, "invalid_subnet: fd00::/64"},
		{NetworkRequest{Name: "n1", Subnet: "172.31.5.0/30"}, "invalid_subnet: 172.31.5.0/30"},
		{NetworkRequest{Name: "n1", Subnet: "10.0.0.0/7"}, "invalid_subnet: 10.0.0.0/7"},
		{NetworkRequest{Name: "n1", Subnet: "172.31.5.1/24"}, "subnet_not_network: 172.31.5.1/24 → 172.31.5.0/24"},
		{NetworkRequest{Name: "n1", Subnet: "127.1.0.0/16"}, "invalid_subnet: 127.1.0.0/16"},
		{NetworkRequest{Name: "n1", Subnet: "169.254.1.0/24"}, "invalid_subnet: 169.254.1.0/24"},
		{NetworkRequest{Name: "n1", Subnet: "239.0.0.0/24"}, "invalid_subnet: 239.0.0.0/24"},
		{NetworkRequest{Name: "n1", Subnet: "172.31.5.0/24", Gateway: "172.31.6.1"}, "invalid_gateway: 172.31.6.1 (172.31.5.0/24)"},
		{NetworkRequest{Name: "n1", Subnet: "172.31.5.0/24", Gateway: "172.31.5.0"}, "invalid_gateway: 172.31.5.0 (172.31.5.0/24)"},
		{NetworkRequest{Name: "n1", Subnet: "172.31.5.0/24", Gateway: "172.31.5.255"}, "invalid_gateway: 172.31.5.255 (172.31.5.0/24)"},
		{NetworkRequest{Name: "n1", Subnet: "172.31.5.0/24", Gateway: "x; rm"}, "invalid_gateway: x; rm (172.31.5.0/24)"},
		// Overlaps: another network (bridge's 172.17.0.0/16), the server's own.
		{NetworkRequest{Name: "n1", Subnet: "172.17.3.0/24"}, "subnet_overlap: 172.17.3.0/24 ∩ bridge 172.17.0.0/16"},
		{NetworkRequest{Name: "n1", Subnet: "172.16.0.0/12"}, "subnet_overlap: 172.16.0.0/12 ∩ bridge 172.17.0.0/16"},
		{NetworkRequest{Name: "n1", Subnet: "10.0.0.0/8"}, "subnet_overlap_host: 10.0.0.0/8 ∩ 10.8.0.0/16"},
		{NetworkRequest{Name: "n1", Subnet: "203.0.113.128/25"}, "subnet_overlap_host: 203.0.113.128/25 ∩ 203.0.113.0/24"},
	} {
		s := dockerScript(nil)
		err := New(s).CreateNetwork(ctx, c.req)
		got := code(err)
		if err == nil {
			got = s.calls[len(s.calls)-1]
			if s.ran("network create") && !strings.HasPrefix(got, "docker network create") {
				got = "ran " + strings.Join(s.calls, "; ")
			}
		} else if s.ran("network create") {
			got += " (and created it)"
		}
		if got != c.want {
			t.Errorf("%+v: %s, want %s", c.req, got, c.want)
		}
	}
}

func TestRemoveConnectNetwork(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name, want string
	}{
		{"bridge", "network_system: bridge"},
		{"panel-web_default", "network_owned: panel-web_default: project web"},
		{"panel-services", "network_owned: panel-services: apps"},
		{"mine_default", "network_owned: mine_default: compose mine"},
		{"shared", "network_in_use: shared (old, panel-web-app-1)"},
		{"v6net", "docker network rm v6net"},
		{"nothere", "network_not_found: nothere"},
		{"--force", "invalid_network: --force"},
	} {
		s := dockerScript(nil)
		err := New(s).RemoveNetwork(ctx, c.name)
		got := code(err)
		if err == nil {
			got = s.calls[len(s.calls)-1]
		} else if s.ran("network rm") {
			got += " (and removed it)"
		}
		if got != c.want {
			t.Errorf("remove %s: %s, want %s", c.name, got, c.want)
		}
	}
	for _, c := range []struct {
		connect                   bool
		network, container, alias string
		want                      string
	}{
		{true, "shared", "plain", "", "docker network connect shared plain"},
		{true, "shared", "plain", "db-1", "docker network connect --alias db-1 shared plain"},
		{true, "panel-web_default", "plain", "", "docker network connect panel-web_default plain"},
		{true, "shared", "old", "", "network_connected: old → shared"},
		{true, "host", "plain", "", "network_system: host"},
		{true, "none", "plain", "", "network_system: none"},
		{true, "shared", "plain", "-x", "invalid_network_alias: -x"},
		{true, "shared", "plain", "a b", "invalid_network_alias: a b"},
		{true, "shared", "--privileged", "", "invalid_container: --privileged"},
		{false, "shared", "old", "", "docker network disconnect shared old"},
		{false, "bridge", "old", "", "network_not_connected: old → bridge"},
		{false, "nothere", "old", "", "network_not_found: nothere"},
	} {
		s := dockerScript(nil)
		m := New(s)
		var err error
		if c.connect {
			err = m.Connect(ctx, c.network, c.container, c.alias)
		} else {
			err = m.Disconnect(ctx, c.network, c.container)
		}
		got := code(err)
		if err == nil {
			got = s.calls[len(s.calls)-1]
		}
		if got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

const volInspect = `[
 {"CreatedAt":"2026-12-02T08:00:00Z","Driver":"local","Labels":null,"Mountpoint":"/var/lib/docker/volumes/keep/_data","Name":"keep","Options":null,"Scope":"local"},
 {"CreatedAt":"2026-12-02T08:00:00Z","Driver":"local","Labels":{"com.docker.compose.project":"panel-web","com.docker.compose.volume":"data"},"Mountpoint":"/var/lib/docker/volumes/panel-web_data/_data","Name":"panel-web_data","Scope":"local"},
 {"CreatedAt":"2026-12-03T08:00:00Z","Driver":"local","Labels":{},"Mountpoint":"/var/lib/docker/volumes/old-data/_data","Name":"old-data","Scope":"local"},
 {"CreatedAt":"2026-12-03T08:00:00Z","Driver":"local","Labels":{"com.docker.volume.anonymous":""},"Mountpoint":"/var/lib/docker/volumes/` + hex64 + `/_data","Name":"` + hex64 + `","Scope":"local"},
 {"CreatedAt":"2026-12-03T08:00:00Z","Driver":"local","Labels":{"com.docker.compose.project":"panelapp-ghost"},"Mountpoint":"/var/lib/docker/volumes/ghost-db/_data","Name":"ghost-db","Scope":"local"}
]`

func TestVolumes(t *testing.T) {
	s := dockerScript(nil)
	m := newCompose(t, s)
	oldApps := appsDir
	appsDir = t.TempDir()
	t.Cleanup(func() { appsDir = oldApps })
	os.Mkdir(filepath.Join(appsDir, "ghost"), 0o700)
	// panel-web's project folder is gone: its unused volume may go too.
	ctx := context.Background()
	vols, err := m.Volumes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Volume{}
	var names []string
	for _, v := range vols {
		got[v.Name] = v
		names = append(names, v.Name)
	}
	if strings.Join(names, " ") != "ghost-db keep old-data panel-web_data "+hex64 {
		t.Errorf("order: %v", names)
	}
	if v := got["keep"]; !v.InUse || strings.Join(v.UsedBy, ",") != "old" || v.Prunable || v.Owner != nil {
		t.Errorf("keep: %+v", v)
	}
	if v := got["panel-web_data"]; !v.InUse || v.Owner == nil || ownerText(v.Owner) != "project web" {
		t.Errorf("panel-web_data: %+v", v)
	}
	if v := got["old-data"]; v.InUse || !v.Prunable || v.Created == nil || v.Anonymous {
		t.Errorf("old-data: %+v", v)
	}
	if v := got[hex64]; !v.Anonymous || !v.Prunable {
		t.Errorf("anonymous: %+v", v)
	}
	// An unused volume of an app that exists is kept by "Remove unused".
	if v := got["ghost-db"]; v.InUse || v.Prunable || ownerText(v.Owner) != "app ghost" {
		t.Errorf("ghost-db: %+v", v)
	}

	// Create refuses a name that exists ("docker volume create" would
	// answer success); delete refuses a volume in use.
	s = dockerScript(func(cmd string) (string, error, bool) {
		if strings.HasPrefix(cmd, "docker volume inspect --format {{.Name}} ") {
			if strings.HasSuffix(cmd, " keep") {
				return "keep\n", nil, true
			}
			return "", failed("Error response from daemon: get x: no such volume"), true
		}
		return "", nil, false
	})
	m.run = s
	for _, c := range []struct{ name, want string }{
		{"newvol", "docker volume create --driver local newvol"},
		{"keep", "volume_exists: keep"},
		{"-o", "invalid_volume: -o"},
		{"a/b", "invalid_volume: a/b"},
		{hex64, "docker volume create --driver local " + hex64[:64]},
	} {
		s.calls = nil
		err := m.CreateVolume(ctx, c.name)
		g := code(err)
		if err == nil {
			g = s.calls[len(s.calls)-1]
		}
		if c.name == hex64 {
			continue // a 64-character name is longer than the panel creates
		}
		if g != c.want {
			t.Errorf("create %s: %s, want %s", c.name, g, c.want)
		}
	}
	for _, c := range []struct{ name, want string }{
		{"old-data", "docker volume rm old-data"},
		{hex64, "docker volume rm " + hex64},
		{"keep", "volume_in_use: keep (old)"},
		{"panel-web_data", "volume_in_use: panel-web_data (panel-web-app-1)"},
		{"gone", "volume_not_found: gone"},
		{"--force", "invalid_volume: --force"},
	} {
		s.calls = nil
		err := m.RemoveVolume(ctx, c.name)
		g := code(err)
		if err == nil {
			g = s.calls[len(s.calls)-1]
		} else if s.ran("volume rm") {
			g += " (and removed it)"
		}
		if g != c.want {
			t.Errorf("remove %s: %s, want %s", c.name, g, c.want)
		}
	}

	// Remove unused: only what was listed and is still unused and not an
	// existing project's or app's; a failure does not stop the others.
	s = dockerScript(func(cmd string) (string, error, bool) {
		if cmd == "docker volume rm old-data" {
			return "Error response from daemon: remove old-data: volume is in use", failed("in use"), true
		}
		return "", nil, false
	})
	m.run = s
	lg := &testLog{}
	err = m.RemoveVolumes(ctx, []string{"old-data", hex64, "keep", "ghost-db", "gone"}, lg)
	if err == nil || !strings.Contains(err.Error(), "old-data") {
		t.Errorf("error: %v", err)
	}
	var rms []string
	for _, c := range s.calls {
		if strings.HasPrefix(c, "docker volume rm ") {
			rms = append(rms, strings.TrimPrefix(c, "docker volume rm "))
		}
	}
	if strings.Join(rms, " ") != "old-data "+hex64 {
		t.Errorf("removed %v", rms)
	}
	for _, want := range []string{"keep: kept, used by old", "ghost-db: kept, it belongs to app ghost", "gone: no longer exists", hex64 + ": removed", "1 removed"} {
		if !strings.Contains(lg.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, lg.String())
		}
	}
	if m.RemoveVolumes(ctx, []string{"-rf"}, lg) == nil {
		t.Error("bad name accepted")
	}
}

// TestVolumeSizesOneAtATime: a second measure while one runs is refused
// before it runs anything.
func TestVolumeSizesOneAtATime(t *testing.T) {
	s := &script{}
	m := New(s)
	m.sizing.Lock()
	_, err := m.VolumeSizes(context.Background())
	m.sizing.Unlock()
	if err == nil || err.Error() != "volume_sizes_running" || len(s.calls) != 0 {
		t.Fatalf("err %v, calls %v", err, s.calls)
	}
}

func TestVolumeSizes(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "volumes", "keep", "_data")
	os.MkdirAll(filepath.Join(data, "sub"), 0o755)
	os.WriteFile(filepath.Join(data, "a.bin"), make([]byte, 10000), 0o644)
	os.WriteFile(filepath.Join(data, "sub", "b.bin"), make([]byte, 5000), 0o644)
	// A link out of the volume is counted as a link, never followed.
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "big"), make([]byte, 1<<20), 0o644)
	os.Symlink(outside, filepath.Join(data, "escape"))
	inspect := strings.ReplaceAll(volInspect, "/var/lib/docker", filepath.ToSlash(root))
	// A volume whose mount point is not where Docker keeps local volumes
	// is not walked.
	inspect = strings.Replace(inspect, filepath.ToSlash(root)+"/volumes/old-data/_data", "/etc", 1)
	s := dockerScript(func(cmd string) (string, error, bool) {
		switch {
		case cmd == "docker info --format {{.DockerRootDir}}":
			return filepath.ToSlash(root) + "\n", nil, true
		case strings.HasPrefix(cmd, "docker volume inspect "):
			return inspect, nil, true
		}
		return "", nil, false
	})
	if os.PathSeparator != '/' {
		t.Skip("mount points are Linux paths")
	}
	sizes, err := New(s).VolumeSizes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	k := sizes["keep"]
	if k.Error != "" || k.Truncated || k.Bytes < 15000 || k.Bytes > 200000 {
		t.Errorf("keep: %+v", k)
	}
	if o := sizes["old-data"]; o.Error != "not_local" || o.Bytes != 0 {
		t.Errorf("old-data: %+v", o)
	}
	if g := sizes["ghost-db"]; g.Error != "unreadable" {
		t.Errorf("ghost-db (no folder): %+v", g)
	}
}

package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestToolsPort(t *testing.T) {
	c := &Config{Listen: "0.0.0.0:46949", Entrance: "abcdefgh", DataDir: "/var/lib/nefo"}
	if c.ToolsListen() != "" {
		t.Errorf("no tools port: %q", c.ToolsListen())
	}
	c.ToolsPort = 46950
	if err := c.Validate(); err != nil || c.ToolsListen() != "0.0.0.0:46950" {
		t.Errorf("%v %q", err, c.ToolsListen())
	}
	c.Listen = "[::1]:46949"
	if c.ToolsListen() != "[::1]:46950" {
		t.Errorf("IPv6: %q", c.ToolsListen())
	}
	for _, p := range []int{46949, -1, 65536} {
		c.ToolsPort = p
		if c.Validate() == nil {
			t.Errorf("tools_port %d accepted", p)
		}
	}
}

// A tools port that cannot be, in the file, does not keep the panel from
// starting: it is chosen again.
func TestLoadForgivesToolsPort(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	for _, p := range []string{"46949", "-5", "70000"} {
		os.WriteFile(path, []byte(`{"listen": ":46949", "entrance": "abcdefgh", "data_dir": "/var/lib/nefo", "tools_port": `+p+`}`), 0o600)
		c, err := Load(path)
		if err != nil || c.ToolsPort != 0 {
			t.Errorf("tools_port %s: %v %+v", p, err, c)
		}
	}
}

func TestChooseToolsPort(t *testing.T) {
	c := &Config{Listen: ":46949"}
	if p := c.ChooseToolsPort(func(int) bool { return true }); p != 46950 {
		t.Errorf("free: %d", p)
	}
	// The next port is taken: a random one, never the panel's.
	p := c.ChooseToolsPort(func(p int) bool { return p != 46950 && p != 46949 })
	if p < 20000 || p >= 50000 || p == 46950 {
		t.Errorf("taken: %d", p)
	}
	if p := c.ChooseToolsPort(func(int) bool { return false }); p != 0 {
		t.Errorf("none free: %d", p)
	}
	c.Listen = ":65535"
	if p := c.ChooseToolsPort(func(p int) bool { return true }); p == 65536 || p == 0 {
		t.Errorf("last port: %d", p)
	}
}

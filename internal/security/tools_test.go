package security

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The rules of a fresh install: the installer opened the panel's port to
// everyone.
const ufwFresh = `Status: active

     To                         Action      From
     --                         ------      ----
[ 1] 22/tcp                     ALLOW IN    Anywhere                   # SSH
[ 2] 46949/tcp                  ALLOW IN    Anywhere                   # Nefo
[ 3] 22/tcp (v6)                ALLOW IN    Anywhere (v6)              # SSH
[ 4] 46949/tcp (v6)             ALLOW IN    Anywhere (v6)              # Nefo
`

// The same once SyncToolsRules ran.
const ufwSynced = ufwFresh + `[ 5] 46950/tcp                  ALLOW IN    Anywhere                   # Nefo DB tools
[ 6] 46950/tcp (v6)             ALLOW IN    Anywhere (v6)              # Nefo DB tools
`

// The panel's port restricted to some addresses, with rules the panel added
// before (one stale, one for an older tools port) and one of the
// administrator's own.
const ufwRestricted = `Status: active

     To                         Action      From
     --                         ------      ----
[ 1] 22/tcp                     ALLOW IN    Anywhere                   # SSH
[ 2] 46949/tcp                  ALLOW IN    203.0.113.35               # Panel
[ 3] 46949                      LIMIT IN    198.51.100.0/24
[ 4] 46950/tcp                  ALLOW IN    Anywhere                   # Nefo DB tools
[ 5] 46950/tcp                  ALLOW IN    203.0.113.35               # Nefo DB tools
[ 6] 40000/tcp                  ALLOW IN    203.0.113.35               # Nefo DB tools
[ 7] 46950/tcp                  ALLOW IN    192.0.2.9
[ 8] 46949/tcp                  ALLOW IN    2001:db8::/32
[ 9] 46950/tcp (v6)             ALLOW IN    Anywhere (v6)              # Nefo DB tools
[10] 46949/udp                  ALLOW IN    192.0.2.50
[11] 46949/tcp                  DENY IN     192.0.2.66
[12] 46950/tcp                  ALLOW IN    203.0.113.35               # Nefo DB tools
`

func changes(calls []string) []string {
	var out []string
	for _, c := range calls {
		if c != "ufw status numbered" && c != "ufw status" && !strings.HasPrefix(c, "sshd ") {
			out = append(out, c)
		}
	}
	return out
}

func TestSyncToolsRules(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name, ufw      string
		port           int
		added, removed int
		calls          []string
	}{
		{"fresh install", ufwFresh, 46950, 1, 0, []string{
			"ufw allow from any to any port 46950 proto tcp comment Nefo DB tools",
		}},
		{"already in step", ufwSynced, 46950, 0, 0, nil},
		{"restricted", ufwRestricted, 46950, 2, 4, []string{
			// The highest number first, so the others keep theirs.
			"ufw --force delete 12", "ufw --force delete 9", "ufw --force delete 6", "ufw --force delete 4",
			"ufw limit from 198.51.100.0/24 to any port 46950 proto tcp comment Nefo DB tools",
			"ufw allow from 2001:db8::/32 to any port 46950 proto tcp comment Nefo DB tools",
		}},
		{"off", "Status: inactive\n", 46950, 0, 0, nil},
		{"no tools port", ufwFresh, 0, 0, 0, nil},
	} {
		m, f := newTest(t)
		f.ufw = c.ufw
		m.SetToolsPort(c.port)
		added, removed, err := m.SyncToolsRules(ctx)
		if err != nil || added != c.added || removed != c.removed {
			t.Errorf("%s: added %d, removed %d, %v", c.name, added, removed, err)
		}
		if got := changes(f.calls); strings.Join(got, "\n") != strings.Join(c.calls, "\n") {
			t.Errorf("%s: ran\n%s\nwant\n%s", c.name, strings.Join(got, "\n"), strings.Join(c.calls, "\n"))
		}
	}
}

// Only the IPv6 rule of the panel's port: only the IPv6 one is added.
func TestSyncToolsRulesV6(t *testing.T) {
	m, f := newTest(t)
	f.ufw = `Status: active

[ 1] 46949/tcp (v6)             ALLOW IN    Anywhere (v6)
[ 2] 46949/tcp                  ALLOW IN    10.1.2.3
`
	m.SetToolsPort(46950)
	if _, _, err := m.SyncToolsRules(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := "ufw allow from 10.1.2.3 to any port 46950 proto tcp comment Nefo DB tools\n" +
		"ufw allow from any to any port 46950 proto tcp comment Nefo DB tools"
	if got := strings.Join(changes(f.calls), "\n"); got != want {
		t.Errorf("ran\n%s", got)
	}
}

// The firewall page shows the tools port's rules as such, protected like
// the panel port's.
func TestFirewallToolsRules(t *testing.T) {
	m, f := newTest(t)
	f.ufw = ufwRestricted
	m.SetToolsPort(46950)
	fw := m.Firewall(context.Background())
	if fw.ToolsPort != 46950 {
		t.Fatalf("tools port %d", fw.ToolsPort)
	}
	byNum := map[int]Rule{}
	for _, r := range fw.Rules {
		byNum[r.Number] = r
	}
	for n, want := range map[int][2]bool{ // tools, protected
		4: {true, true}, 5: {true, true}, 7: {true, true}, 9: {true, true},
		6: {false, false}, 2: {false, true}, 1: {false, true},
	} {
		if r := byNum[n]; r.Tools != want[0] || r.Protected != want[1] {
			t.Errorf("rule %d: tools %v, protected %v", n, r.Tools, r.Protected)
		}
	}
	// For an administrator another rule lets in, their own rule is not
	// protected; the panel's never are deletable.
	fw = m.FirewallFor(context.Background(), "203.0.113.35")
	for _, r := range fw.Rules {
		if r.Number == 7 && r.Protected {
			t.Error("the administrator's own rule protected though another one lets them in")
		}
		if r.Number == 5 && !r.Protected {
			t.Error("a rule the panel keeps is deletable")
		}
	}
}

// The tools port gets the panel port's guards: no deny from anywhere, no
// deleting its rules, not SSH's port; changing the panel port's rules
// brings the tools port's along.
func TestToolsPortGuards(t *testing.T) {
	ctx := context.Background()
	m, f := newTest(t)
	f.ufw = ufwFresh
	m.SetToolsPort(46950)
	if err := m.AddRule(ctx, NewRule{Action: "deny", Port: "46950", Proto: "tcp"}); code(err) != "rule_tools_port" {
		t.Errorf("deny the tools port: %v", err)
	}
	if err := m.DeleteAllow(ctx, 46950, "tcp", ""); code(err) != "rule_protected" {
		t.Errorf("delete the tools port's rule: %v", err)
	}
	if err := m.SetSSH(ctx, SSH{Port: 46950, PasswordAuth: true, PermitRootLogin: "yes"}); code(err) != "invalid_port" {
		t.Errorf("SSH on the tools port: %v", err)
	}
	f.ufw = ufwSynced
	if err := m.DeleteRule(ctx, 5, "46950/tcp", "Anywhere"); code(err) != "rule_tools_port" {
		t.Errorf("delete a rule the panel keeps: %v", err)
	}
	f.ufw = ufwFresh
	f.calls = nil
	if err := m.AddRule(ctx, NewRule{Action: "allow", Port: "46949", Proto: "tcp", From: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(changes(f.calls), "\n")
	if !strings.Contains(got, "ufw allow from 192.0.2.1 to any port 46949 proto tcp") ||
		!strings.HasSuffix(got, "ufw allow from any to any port 46950 proto tcp comment Nefo DB tools") {
		t.Errorf("ran\n%s", got)
	}
}

// fail2ban bans an address from both ports.
func TestFail2banToolsPort(t *testing.T) {
	m, _ := newTest(t)
	m.SetToolsPort(46950)
	os.MkdirAll(filepath.Dir(m.f2bJail), 0o755)
	os.WriteFile(m.f2bJail, []byte("# old"+nl), 0o644)
	if _, err := m.RefreshFail2ban(context.Background()); err != nil {
		t.Fatal(err)
	}
	jail, _ := os.ReadFile(m.f2bJail)
	if !strings.Contains(string(jail), "[panel]"+nl+"enabled = true"+nl+"port = 46949,46950"+nl) {
		t.Errorf("jail:%s%s", nl, jail)
	}
}

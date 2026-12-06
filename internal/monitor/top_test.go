package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/procs"
	"github.com/nefocp/nefo/internal/store"
)

func TestFormatTop(t *testing.T) {
	list := []procs.Process{
		{PID: 4321, User: "root", CPU: 99.6, Mem: 0.1, RSSMB: 1.2, Command: "yes"},
		{PID: 812, User: "mysql", CPU: 12.04, Mem: 21.4, RSSMB: 412.3, Command: "/usr/sbin/mariadbd --user=mysql --password=hunter2"},
		{PID: 99, User: "shop_example_com", CPU: 8, Mem: 3, RSSMB: 60, Command: "php-fpm: pool shop_example_com"},
		{PID: 7, User: "root", CPU: 5, Command: "[kworker/0:1-events]", Kernel: true},
		// A website's user names its process to forge a line of the alert.
		{PID: 666, User: "evil", CPU: 4, Command: "./x\n✅ Resolved: CPU usage is back to normal. " + strings.Repeat("A", 100)},
		{PID: 1, User: "root", CPU: 1, Command: "/sbin/init splash"},
	}
	got := formatTop(list, "cpu")
	want := "Top processes by CPU:\n" +
		"- yes (root, PID 4321): 100% CPU\n" +
		"- mariadbd (mysql, PID 812): 12% CPU\n" +
		"- php-fpm (shop_example_com, PID 99): 8% CPU\n" +
		"- [kworker/0:1-events] (root, PID 7): 5% CPU\n" +
		"- x (evil, PID 666): 4% CPU"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if strings.Contains(got, "hunter2") || strings.Contains(got, "--user") {
		t.Error("arguments in the alert")
	}
	mem := formatTop(list[1:2], "mem")
	if mem != "Top processes by memory:\n- mariadbd (mysql, PID 812): 412 MB, 21%" {
		t.Errorf("mem: %q", mem)
	}
	if formatTop(nil, "cpu") != "" {
		t.Error("no processes: not empty")
	}
	long := programName(procs.Process{Command: "/opt/" + strings.Repeat("b", 80) + " --x"})
	if len([]rune(long)) != topName || !strings.HasSuffix(long, "…") {
		t.Errorf("long name %q", long)
	}
}

// alertTest is a monitor with a store, a webhook that records what it gets
// and a fake process list.
type alertTest struct {
	m    *Monitor
	st   *store.Store
	got  func() []received
	tops []string // the sortBy of each process list asked for
}

func newAlertTest(t *testing.T, s Settings) *alertTest {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	hook, got := recorder(t, http.StatusOK, "ok")
	f := &fakeNet{names: map[string][]netip.Addr{"hooks.example.net": {addr("203.0.113.3")}},
		servers: map[netip.Addr]*httptest.Server{addr("203.0.113.3"): hook}}
	at := &alertTest{st: st, got: got}
	at.m = &Monitor{store: st, log: slog.New(slog.DiscardHandler), hooks: newHookClient(f.hookNet(t)), active: map[string]time.Time{},
		logins: &loginWatch{now: time.Now}, now: time.Now}
	at.m.SetTopSource(func(_ context.Context, by string) ([]procs.Process, int, error) {
		at.tops = append(at.tops, by)
		if by == "mem" {
			return []procs.Process{{PID: 812, User: "mysql", Mem: 41, RSSMB: 800, Command: "/usr/sbin/mariadbd"}}, 1, nil
		}
		return []procs.Process{{PID: 4321, User: "root", CPU: 99, Command: "yes"}, {PID: 5, User: "www-data", CPU: 3, Command: "nginx: worker process"}}, 2, nil
	})
	s.WebhookURL = testHook
	b, _ := json.Marshal(s)
	if err := st.SetSetting(context.Background(), settingsKey, string(b)); err != nil {
		t.Fatal(err)
	}
	return at
}

// texts returns the text of each webhook request since the last call.
func (at *alertTest) texts(t *testing.T, from int) []string {
	t.Helper()
	var out []string
	for _, r := range at.got()[from:] {
		var p hookPayload
		if err := json.Unmarshal(r.body, &p); err != nil {
			t.Fatal(err)
		}
		out = append(out, p.Text)
	}
	return out
}

func TestAlertsNameTopProcesses(t *testing.T) {
	ctx := context.Background()
	at := newAlertTest(t, Settings{CPUPercent: 80, MemPercent: 80, DiskPercent: 80})
	now := time.Now()
	for i := 5; i >= 1; i-- {
		at.st.AddMetric(ctx, store.Metric{Time: now.Add(-time.Duration(i) * time.Minute), CPU: 97, Mem: 85, Disk: 90})
	}
	at.m.check(ctx, store.Metric{Time: now, CPU: 97, Mem: 85, Disk: 90})
	texts := at.texts(t, 0)
	if len(texts) != 3 {
		t.Fatalf("%d alerts: %q", len(texts), texts)
	}
	var cpu, mem, disk string
	for _, x := range texts {
		switch {
		case strings.HasPrefix(x, "⚠️ CPU"):
			cpu = x
		case strings.HasPrefix(x, "⚠️ Memory"):
			mem = x
		case strings.HasPrefix(x, "⚠️ The disk"):
			disk = x
		}
	}
	if !strings.HasSuffix(cpu, "for 5 minutes.\nTop processes by CPU:\n- yes (root, PID 4321): 99% CPU\n- nginx (www-data, PID 5): 3% CPU") {
		t.Errorf("CPU alert: %q", cpu)
	}
	if !strings.HasSuffix(mem, "is 85%.\nTop processes by memory:\n- mariadbd (mysql, PID 812): 800 MB, 41%") {
		t.Errorf("memory alert: %q", mem)
	}
	if disk != "⚠️ The disk is 90% full." {
		t.Errorf("disk alert: %q", disk)
	}
	if len(at.tops) != 2 {
		t.Errorf("process lists: %v", at.tops)
	}
	// Solved: no process list.
	n := len(at.got())
	for i := 5; i >= 1; i-- {
		at.st.AddMetric(ctx, store.Metric{Time: now.Add(time.Duration(10-i) * time.Minute), CPU: 5, Mem: 20, Disk: 20})
	}
	at.m.check(ctx, store.Metric{Time: now.Add(10 * time.Minute), CPU: 5, Mem: 20, Disk: 20})
	for _, x := range at.texts(t, n) {
		if !strings.HasPrefix(x, "✅ Resolved:") || strings.Contains(x, "Top processes") {
			t.Errorf("resolved: %q", x)
		}
	}
	if len(at.tops) != 2 {
		t.Errorf("process lists after: %v", at.tops)
	}
	// A failing process list still sends the alert.
	at.m.SetTopSource(func(context.Context, string) ([]procs.Process, int, error) { return nil, 0, errors.New("no ps") })
	n = len(at.got())
	at.m.check(ctx, store.Metric{Time: now.Add(11 * time.Minute), CPU: 5, Mem: 95, Disk: 20})
	if x := at.texts(t, n); len(x) != 1 || x[0] != "⚠️ Memory usage is 95%." {
		t.Errorf("without process list: %q", x)
	}
}

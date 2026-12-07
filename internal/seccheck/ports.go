package seccheck

import (
	"os"
	"strconv"
	"strings"
)

// The checks of local ports. Any program may listen on a free port from
// 1024 up: while Redis, a database or an app website restarts, another
// website's code (a hacked plugin) could take its port and receive what
// was meant for it. The panel's bind filter (internal/bindfilter) keeps
// website code off ports that are not its own; site_ports reports a
// server where it does not work, and units that run website code without
// it. Ports below net.ipv4.ip_unprivileged_port_start are root's alone
// (1024 by default): a lower value lets any program take the web
// server's ports 80 and 443, or the mail server's, while it restarts
// (unprivileged_ports).

// BindFilter is the state of the bind filter.
type BindFilter struct {
	Working bool
	// Reason and Detail say why it does not work (bindfilter.Reason*).
	Reason string
	Detail string
	// Unfiltered are the units that run website code without the filter
	// now (PHP-FPM, cron, an app website, a background program, the slice
	// of the cron jobs every few seconds).
	Unfiltered []string
	// CronJobs: websites' users have cron jobs every few seconds, website
	// code that runs even when no website has PHP or an app.
	CronJobs bool
	// Pending are the background programs that run without the filter
	// until the panel has seen them running and knows their ports
	// (programs made before the panel had the filter).
	Pending []string
}

// unitExamples is how many units a finding names.
const unitExamples = 5

func init() {
	titles["bind_filter_off"] = "website code can listen on other programs' ports ({reason})"
	titles["bind_filter_units"] = "{n} units run website code without the bind filter: {units}"
	titles["bind_filter_pending"] = "{n} background programs run without the bind filter until the panel knows their ports"
	titles["unpriv_ports"] = "any program may listen on ports from {start} up, below 1024 too"
	titles["unpriv_ports_filtered"] = "programs other than website code may listen on ports from {start} up, below 1024 too"
}

func checkSitePorts(c *runner) ([]Finding, bool) {
	b := c.f.BindFilter
	if b == nil || (codeSites(c.f.Sites) == 0 && !b.CronJobs) {
		return nil, false
	}
	if !b.Working {
		f := finding("bind_filter_off", "bind_filter_off", Warning, nil, "reason", b.Reason)
		f.Extra = map[string]string{"detail": b.Detail}
		return []Finding{f}, true
	}
	var out []Finding
	if len(b.Unfiltered) > 0 {
		f := finding("bind_filter_units", "bind_filter_units", Warning, page("services"), "n", itoa(len(b.Unfiltered)))
		f.Params["all"] = shortHash(strings.Join(b.Unfiltered, "\n"))
		f.Extra = map[string]string{"units": list(b.Unfiltered, unitExamples)}
		out = append(out, f)
	}
	if len(b.Pending) > 0 {
		f := finding("bind_filter_pending", "bind_filter_pending", Info, page("daemons"), "n", itoa(len(b.Pending)))
		f.Params["all"] = shortHash(strings.Join(b.Pending, "\n"))
		f.Extra = map[string]string{"programs": list(b.Pending, unitExamples)}
		out = append(out, f)
	}
	return out, true
}

func checkUnprivilegedPorts(c *runner) ([]Finding, bool) {
	b, err := os.ReadFile(c.env.UnprivPorts)
	if err != nil {
		return nil, false // not Linux, or a kernel older than 4.11
	}
	start, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return nil, false
	}
	if start >= 1024 {
		return nil, true
	}
	// With the bind filter, website code still cannot take those ports;
	// other programs that do not run as root can.
	if bf := c.f.BindFilter; bf != nil && bf.Working && len(bf.Unfiltered) == 0 {
		return []Finding{finding("unpriv_ports", "unpriv_ports_filtered", Info, page("terminal"), "start", itoa(start))}, true
	}
	return []Finding{finding("unpriv_ports", "unpriv_ports", Warning, page("terminal"), "start", itoa(start))}, true
}

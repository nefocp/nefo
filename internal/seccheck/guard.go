package seccheck

import (
	"strconv"

	"github.com/nefocp/nefo/internal/security"
)

// The checks of server-wide country blocking and port forwarding (Firewall
// & SSH). country_block: country blocking is on in the panel, but its
// nftables table is not in the kernel (deleted by hand or by `nft flush
// ruleset`, nftables removed, or its unit failed at boot), so the blocked
// countries get in. port_forwards: a forward makes a database, a cache or
// a similar service reachable from outside through a port of this server,
// whatever address that service listens on.

// Guard is what the panel keeps of country blocking and port forwarding.
type Guard struct {
	CountryOn     bool // country blocking is on in the panel's settings
	CountryLoaded bool // its table is in the kernel
	Forwards      []security.Forward
}

func init() {
	titles["country_block_unloaded"] = "country blocking is on, but its rules are not loaded"
	titles["forward_service"] = "port {port} is forwarded to {service} (port {to_port})"
}

func checkCountryBlock(c *runner) ([]Finding, bool) {
	g := c.f.Guard
	if g == nil || !g.CountryOn {
		return nil, false
	}
	if g.CountryLoaded {
		return nil, true
	}
	return []Finding{finding("country_block_unloaded", "country_block_unloaded", Warning, page("firewall", "tab", "country"))}, true
}

// checkForwardTargets warns of the forwards whose target port is one the
// Firewall page warns of when the forward is added (security.ServiceName).
func checkForwardTargets(c *runner) ([]Finding, bool) {
	g := c.f.Guard
	if g == nil || len(g.Forwards) == 0 {
		return nil, false
	}
	var out []Finding
	for _, f := range g.Forwards {
		svc := security.ServiceName(f.ToPort)
		if svc == "" {
			continue
		}
		port := strconv.Itoa(f.Port) + "/" + f.Proto
		out = append(out, finding("forward_service:"+port, "forward_service", Warning, page("firewall", "tab", "fwd"),
			"port", port, "service", svc, "to_addr", f.ToAddr, "to_port", strconv.Itoa(f.ToPort)))
	}
	return out, true
}

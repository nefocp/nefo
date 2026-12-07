package backup

import (
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/nefocp/nefo/internal/docker"
)

// Docker in a panel backup: the networks the administrator made (bridge
// networks that no Compose project or app owns, Docker's own excluded)
// and the private registries' credentials. Compose projects, apps and
// volumes are not in it: volumes are data, apps come back from the App
// store with their app backups.

// PanelNetwork is a Docker network the administrator made. Custom: it has
// settings the panel does not make (another driver, IPv6, options); the
// move lists it to be made by hand.
type PanelNetwork struct {
	Name     string `json:"name"`
	Driver   string `json:"driver"`
	Subnet   string `json:"subnet,omitempty"`
	Gateway  string `json:"gateway,omitempty"`
	Internal bool   `json:"internal,omitempty"`
	Custom   bool   `json:"custom,omitempty"`
}

// Request is how the Docker page would create the network.
func (n PanelNetwork) Request() docker.NetworkRequest {
	return docker.NetworkRequest{Name: n.Name, Subnet: n.Subnet, Gateway: n.Gateway, Internal: n.Internal}
}

// PanelRegistry is the credentials of a private Docker registry.
type PanelRegistry struct {
	Host     string `json:"host"`
	Username string `json:"username"`
	Secret   string `json:"secret"`
}

// docker lists the networks and the registries. A network with settings
// the panel does not make is listed to be made by hand; one whose name is
// here already, or whose subnet overlaps a network here, is not made.
// Registries' secrets are masked.
func (p *planner) docker() {
	st, env := p.st, p.env
	dockerComing := env.Software["docker"] || slices.ContainsFunc(st.Software, func(s PanelSoftware) bool { return s.ID == "docker" })
	for i, n := range st.DockerNetworks {
		it := PanelItem{ID: "docker_network:" + strconv.Itoa(i), Group: "docker", Title: n.Name, Detail: describeNetwork(n)}
		req := n.Request()
		switch {
		case n.Custom || n.Driver != "bridge":
			it.Status, it.Reason = ItemManual, "network_custom"
		case req.Check() != nil:
			it.Status, it.Reason = ItemInvalid, "invalid_value"
		case env.DockerNetworks[n.Name] != nil:
			it.Status = ItemExists
		case !dockerComing:
			it.Status, it.Reason = ItemUnavailable, "docker_needed"
		default:
			if other := overlapping(req.Subnet, env.DockerNetworks); other != "" {
				it.Status, it.Reason = ItemInvalid, "network_overlap:"+other
			}
		}
		p.add(it, n)
	}
	for i, r := range st.DockerRegistries {
		it := PanelItem{ID: "docker_registry:" + strconv.Itoa(i), Group: "docker", Title: r.Host,
			Detail: "user " + r.Username + ", password " + mask(r.Secret)}
		host, err := docker.NormalizeRegistryHost(r.Host)
		switch {
		case err != nil || host != r.Host || docker.CheckRegistryAuth(docker.RegistryAuth{Host: host, Username: r.Username, Secret: r.Secret}, false) != nil:
			it.Status, it.Reason = ItemInvalid, "invalid_value"
		case env.DockerRegistries[host]:
			it.Status = ItemExists
		}
		p.add(it, r)
	}
}

// describeNetwork shows what the move creates.
func describeNetwork(n PanelNetwork) string {
	var l []string
	if n.Driver != "bridge" {
		l = append(l, "driver "+n.Driver)
	}
	if n.Subnet != "" {
		l = append(l, "subnet "+n.Subnet)
	}
	if n.Gateway != "" {
		l = append(l, "gateway "+n.Gateway)
	}
	if n.Internal {
		l = append(l, "internal")
	}
	if len(l) == 0 {
		return "addresses chosen by Docker"
	}
	return strings.Join(l, ", ")
}

// overlapping names the network here whose subnet overlaps subnet.
func overlapping(subnet string, here map[string][]string) string {
	p, err := netip.ParsePrefix(subnet)
	if err != nil {
		return ""
	}
	names := make([]string, 0, len(here))
	for name := range here {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		for _, s := range here[name] {
			if q, err := netip.ParsePrefix(s); err == nil && q.Overlaps(p) {
				return name
			}
		}
	}
	return ""
}

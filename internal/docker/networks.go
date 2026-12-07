package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/usererr"
)

// Networks
//
// The panel lists every Docker network and creates bridge networks only:
// overlay, macvlan and ipvlan need kernel modules and a swarm or a
// physical network that one server does not need. A network the panel
// creates may have its own subnet and gateway (checked against the other
// networks and the server's own addresses) and may be internal (no way
// out of it). Docker's own networks (bridge, host, none) and those of
// Compose projects and apps are never deleted here: they belong to Docker
// and to their projects.

// Owner says who a network or volume belongs to.
type Owner struct {
	// Kind is "project" (a Compose project of the panel), "app" (an App
	// store app), "apps" (a network the App store's apps share) or
	// "compose" (a Compose project the panel does not manage).
	Kind string `json:"kind"`
	Name string `json:"name,omitempty"`
}

// ownerOf reads who owns a network or volume from its name and labels.
func ownerOf(name string, labels map[string]string) *Owner {
	if p := labels["com.docker.compose.project"]; p != "" {
		switch {
		case strings.HasPrefix(p, "panelapp-"):
			return &Owner{Kind: "app", Name: strings.TrimPrefix(p, "panelapp-")}
		case strings.HasPrefix(p, projectPrefix) && ValidProject(strings.TrimPrefix(p, projectPrefix)) == nil:
			return &Owner{Kind: "project", Name: strings.TrimPrefix(p, projectPrefix)}
		}
		return &Owner{Kind: "compose", Name: p}
	}
	if slices.Contains(appNetworks, name) {
		return &Owner{Kind: "apps"}
	}
	return nil
}

// appNetworks are the networks the App store's apps share (see
// appstore/validate.go).
var appNetworks = []string{"panel-ai", "panel-services"}

// systemNetworks are Docker's own.
var systemNetworks = []string{"bridge", "host", "none"}

// Network is one Docker network.
type Network struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Driver   string     `json:"driver"`
	Subnets  []string   `json:"subnets"`
	Gateways []string   `json:"gateways"`
	Internal bool       `json:"internal"`
	IPv6     bool       `json:"ipv6"`
	System   bool       `json:"system"` // bridge, host or none: Docker's own
	Owner    *Owner     `json:"owner"`
	Created  *time.Time `json:"created,omitempty"`
	// Containers are those connected to it, stopped ones included.
	Containers []NetContainer `json:"containers"`
	// Custom: settings the panel does not make (another driver or IP
	// address manager, IPv6, driver options): a move lists it to be made
	// by hand.
	Custom bool `json:"custom"`
}

// NetContainer is a container connected to a network.
type NetContainer struct {
	Name    string   `json:"name"`
	State   string   `json:"state"`
	IP      string   `json:"ip,omitempty"`
	Aliases []string `json:"aliases,omitempty"`
}

// netNameRe is a network or volume name the panel creates: what Docker
// accepts for volumes, which is stricter than for networks.
var netNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{1,63}$`)

// aliasRe is a container's other name on a network (a DNS name).
var aliasRe = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9_.-]{0,62}[a-zA-Z0-9])?$`)

// ValidNetworkName checks the name of an existing network.
func ValidNetworkName(name string) error {
	if !netNameRe.MatchString(name) && !slices.Contains(systemNetworks, name) {
		return usererr.New("invalid_network", truncate(name, 80))
	}
	return nil
}

// containerLink is what the network and volume lists need of a container.
type containerLink struct {
	Name     string `json:"name"`
	State    string `json:"state"`
	Networks map[string]struct {
		IPAddress string   `json:"IPAddress"`
		Aliases   []string `json:"Aliases"`
	} `json:"networks"`
	Mounts []struct {
		Type string `json:"Type"`
		Name string `json:"Name"`
	} `json:"mounts"`
}

// linkFormat prints one JSON object per container.
const linkFormat = `{"name":{{json .Name}},"state":{{json .State.Status}},"networks":{{json .NetworkSettings.Networks}},"mounts":{{json .Mounts}}}`

// containerLinks returns the networks and volumes of every container,
// stopped ones included.
func (m *Manager) containerLinks(ctx context.Context) ([]containerLink, error) {
	out, err := m.stdout(ctx, "ps", "-a", "-q", "--no-trunc")
	if err != nil {
		return nil, err
	}
	ids := strings.Fields(out)
	if len(ids) == 0 {
		return nil, nil
	}
	out, err = m.stdout(ctx, append([]string{"container", "inspect", "--format", linkFormat}, ids...)...)
	// A container removed in the meantime makes inspect fail, but it still
	// prints the others.
	if err != nil && strings.TrimSpace(out) == "" {
		return nil, err
	}
	var list []containerLink
	for _, l := range strings.Split(out, "\n") {
		var c containerLink
		if l = strings.TrimSpace(l); l == "" || json.Unmarshal([]byte(l), &c) != nil {
			continue
		}
		c.Name = strings.TrimPrefix(c.Name, "/")
		list = append(list, c)
	}
	slices.SortFunc(list, func(a, b containerLink) int { return strings.Compare(a.Name, b.Name) })
	return list, nil
}

// inspectAll runs "docker <kind> ls -q" then "docker <kind> inspect" on
// what it listed, and returns the JSON array inspect printed.
func (m *Manager) inspectAll(ctx context.Context, kind string, lsArgs ...string) (string, error) {
	out, err := m.stdout(ctx, append([]string{kind, "ls", "-q"}, lsArgs...)...)
	if err != nil {
		return "", err
	}
	ids := strings.Fields(out)
	if len(ids) == 0 {
		return "[]", nil
	}
	out, err = m.stdout(ctx, append([]string{kind, "inspect"}, ids...)...)
	// One removed in the meantime: inspect prints the others.
	if err != nil && !strings.HasPrefix(strings.TrimSpace(out), "[") {
		return "", err
	}
	return out, nil
}

// networkInspect is the part of "docker network inspect" the panel reads.
type networkInspect struct {
	Name       string
	ID         string `json:"Id"`
	Created    string
	Driver     string
	EnableIPv6 bool
	Internal   bool
	Attachable bool
	Ingress    bool
	ConfigOnly bool
	IPAM       struct {
		Driver  string
		Options map[string]string
		Config  []struct {
			Subnet  string
			Gateway string
			IPRange string
		}
	}
	Options map[string]string
	Labels  map[string]string
}

// Networks lists the networks with the containers connected to them.
func (m *Manager) Networks(ctx context.Context) ([]Network, error) {
	out, err := m.inspectAll(ctx, "network", "--no-trunc")
	if err != nil {
		return nil, err
	}
	var raw []networkInspect
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		return nil, fmt.Errorf("read docker network inspect: %w", err)
	}
	links, err := m.containerLinks(ctx)
	if err != nil {
		return nil, err
	}
	list := []Network{}
	for _, n := range raw {
		net := Network{ID: shortID(n.ID), Name: n.Name, Driver: n.Driver, Subnets: []string{}, Gateways: []string{},
			Internal: n.Internal, IPv6: n.EnableIPv6, System: slices.Contains(systemNetworks, n.Name),
			Owner: ownerOf(n.Name, n.Labels), Containers: []NetContainer{}}
		if at, err := time.Parse(time.RFC3339Nano, n.Created); err == nil {
			at = at.UTC()
			net.Created = &at
		}
		for _, c := range n.IPAM.Config {
			if c.Subnet != "" {
				net.Subnets = append(net.Subnets, c.Subnet)
			}
			if c.Gateway != "" {
				net.Gateways = append(net.Gateways, c.Gateway)
			}
		}
		net.Custom = !net.System && (n.Driver != "bridge" || n.EnableIPv6 || n.Attachable || n.Ingress || n.ConfigOnly ||
			(n.IPAM.Driver != "" && n.IPAM.Driver != "default") || len(n.IPAM.Options) > 0 || customOptions(n.Options) ||
			len(n.IPAM.Config) > 1 || (len(n.IPAM.Config) == 1 && n.IPAM.Config[0].IPRange != ""))
		for _, c := range links {
			if ep, ok := c.Networks[n.Name]; ok {
				nc := NetContainer{Name: c.Name, State: c.State, IP: ep.IPAddress}
				for _, a := range ep.Aliases {
					// Docker adds the container's short ID and name as aliases.
					if a != c.Name && !slices.Contains(nc.Aliases, a) && !isShortID(a) {
						nc.Aliases = append(nc.Aliases, a)
					}
				}
				net.Containers = append(net.Containers, nc)
			}
		}
		list = append(list, net)
	}
	slices.SortFunc(list, func(a, b Network) int {
		if a.System != b.System {
			if a.System {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return list, nil
}

// isShortID reports whether an alias looks like the 12-character ID that
// Docker gives a container as an alias.
func isShortID(alias string) bool {
	if len(alias) != 12 {
		return false
	}
	for _, r := range alias {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return false
		}
	}
	return true
}

// customOptions reports whether a network has driver options beyond those
// Docker sets itself on a plain bridge network.
func customOptions(o map[string]string) bool {
	for k, v := range o {
		if (k == "com.docker.network.enable_ipv4" && v == "true") || (k == "com.docker.network.enable_ipv6" && v == "false") {
			continue
		}
		return true
	}
	return false
}

// NetworkRequest is a network to create.
type NetworkRequest struct {
	Name     string `json:"name"`
	Subnet   string `json:"subnet"`  // such as 172.30.0.0/24; "" lets Docker choose
	Gateway  string `json:"gateway"` // inside the subnet; "" for its first address
	Internal bool   `json:"internal"`
}

// reservedRanges may not be a network's subnet.
var reservedRanges = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("224.0.0.0/3"),
}

// checkName checks the name of a network or volume the panel creates.
func checkName(code, name string) error {
	if !netNameRe.MatchString(name) {
		return usererr.New(code, truncate(name, 80))
	}
	return nil
}

// Check validates a request without asking Docker.
func (r *NetworkRequest) Check() error {
	if err := checkName("invalid_network", r.Name); err != nil {
		return err
	}
	low := strings.ToLower(r.Name)
	if slices.Contains(systemNetworks, low) || slices.Contains(appNetworks, low) ||
		strings.HasPrefix(low, projectPrefix) || strings.HasPrefix(low, "panelapp-") {
		return usererr.New("network_name_reserved", r.Name)
	}
	r.Subnet, r.Gateway = strings.TrimSpace(r.Subnet), strings.TrimSpace(r.Gateway)
	if r.Subnet == "" {
		if r.Gateway != "" {
			return usererr.New("network_gateway_needs_subnet")
		}
		return nil
	}
	p, err := netip.ParsePrefix(r.Subnet)
	if err != nil || !p.Addr().Is4() || p.Bits() < 8 || p.Bits() > 29 {
		return usererr.New("invalid_subnet", truncate(r.Subnet, 60))
	}
	if p.Masked() != p {
		return usererr.New("subnet_not_network", r.Subnet+" → "+p.Masked().String())
	}
	for _, res := range reservedRanges {
		if res.Overlaps(p) {
			return usererr.New("invalid_subnet", r.Subnet)
		}
	}
	r.Subnet = p.String()
	if r.Gateway != "" {
		g, err := netip.ParseAddr(r.Gateway)
		if err != nil || !g.Is4() || !p.Contains(g) || g == p.Addr() || g == lastAddr(p) {
			return usererr.New("invalid_gateway", truncate(r.Gateway, 60)+" ("+p.String()+")")
		}
		r.Gateway = g.String()
	}
	return nil
}

// lastAddr is a subnet's broadcast address.
func lastAddr(p netip.Prefix) netip.Addr {
	a := p.Addr().As4()
	host := uint32(1)<<(32-p.Bits()) - 1
	v := uint32(a[0])<<24 | uint32(a[1])<<16 | uint32(a[2])<<8 | uint32(a[3])
	v |= host
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
}

// CreateNetwork creates a bridge network. Its subnet must not overlap
// another network's or one of the server's own.
func (m *Manager) CreateNetwork(ctx context.Context, r NetworkRequest) error {
	if err := r.Check(); err != nil {
		return err
	}
	nets, err := m.Networks(ctx)
	if err != nil {
		return err
	}
	for _, n := range nets {
		if strings.EqualFold(n.Name, r.Name) {
			return usererr.New("network_exists", n.Name)
		}
	}
	if r.Subnet != "" {
		p := netip.MustParsePrefix(r.Subnet)
		for _, n := range nets {
			for _, s := range n.Subnets {
				if q, err := netip.ParsePrefix(s); err == nil && q.Overlaps(p) {
					return usererr.New("subnet_overlap", r.Subnet+" ∩ "+n.Name+" "+s)
				}
			}
		}
		own, err := hostAddrs()
		if err != nil {
			return err
		}
		for _, q := range own {
			if q.Addr().Is4() && q.Overlaps(p) {
				return usererr.New("subnet_overlap_host", r.Subnet+" ∩ "+q.String())
			}
		}
	}
	args := []string{"network", "create", "--driver", "bridge"}
	if r.Subnet != "" {
		args = append(args, "--subnet", r.Subnet)
	}
	if r.Gateway != "" {
		args = append(args, "--gateway", r.Gateway)
	}
	if r.Internal {
		args = append(args, "--internal")
	}
	_, err = m.run.Output(ctx, "docker", append(args, r.Name)...)
	return err
}

// findNetwork returns the network with a name.
func (m *Manager) findNetwork(ctx context.Context, name string) (*Network, error) {
	if err := ValidNetworkName(name); err != nil {
		return nil, err
	}
	nets, err := m.Networks(ctx)
	if err != nil {
		return nil, err
	}
	for i := range nets {
		if nets[i].Name == name {
			return &nets[i], nil
		}
	}
	return nil, usererr.New("network_not_found", name)
}

// RemoveNetwork deletes a network that no container uses and that neither
// Docker, a Compose project nor an app owns.
func (m *Manager) RemoveNetwork(ctx context.Context, name string) error {
	n, err := m.findNetwork(ctx, name)
	if err != nil {
		return err
	}
	if n.System {
		return usererr.New("network_system", name)
	}
	if n.Owner != nil {
		return usererr.New("network_owned", name+": "+ownerText(n.Owner))
	}
	if len(n.Containers) > 0 {
		names := make([]string, len(n.Containers))
		for i, c := range n.Containers {
			names[i] = c.Name
		}
		return usererr.New("network_in_use", name+" ("+strings.Join(names, ", ")+")")
	}
	_, err = m.run.Output(ctx, "docker", "network", "rm", n.Name)
	return err
}

func ownerText(o *Owner) string {
	if o.Name == "" {
		return o.Kind
	}
	return o.Kind + " " + o.Name
}

// Connect connects a container to a network, with an optional alias (its
// other name on that network).
func (m *Manager) Connect(ctx context.Context, network, container, alias string) error {
	if err := ValidContainer(container); err != nil {
		return err
	}
	if alias != "" && !aliasRe.MatchString(alias) {
		return usererr.New("invalid_network_alias", truncate(alias, 64))
	}
	n, err := m.findNetwork(ctx, network)
	if err != nil {
		return err
	}
	if n.Driver == "host" || n.Driver == "null" {
		return usererr.New("network_system", n.Name)
	}
	for _, c := range n.Containers {
		if c.Name == container {
			return usererr.New("network_connected", container+" → "+n.Name)
		}
	}
	args := []string{"network", "connect"}
	if alias != "" {
		args = append(args, "--alias", alias)
	}
	_, err = m.run.Output(ctx, "docker", append(args, n.Name, container)...)
	return err
}

// Disconnect disconnects a container from a network.
func (m *Manager) Disconnect(ctx context.Context, network, container string) error {
	if err := ValidContainer(container); err != nil {
		return err
	}
	n, err := m.findNetwork(ctx, network)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(n.Containers, func(c NetContainer) bool { return c.Name == container }) {
		return usererr.New("network_not_connected", container+" → "+n.Name)
	}
	_, err = m.run.Output(ctx, "docker", "network", "disconnect", n.Name, container)
	return err
}

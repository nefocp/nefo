package api

import (
	"context"
	"errors"

	"github.com/nefocp/nefo/internal/backup"
)

// Docker in the panel backup and the server move (backup/paneldocker.go):
// the networks the administrator made and the private registries'
// credentials.

// panelDocker gathers the Docker networks no Compose project or app owns
// (Docker's own excluded) and the registries' credentials. Without Docker,
// or when Docker does not answer, the backup has no networks (logged).
func (s *Server) panelDocker(ctx context.Context) ([]backup.PanelNetwork, []backup.PanelRegistry, error) {
	var nets []backup.PanelNetwork
	if s.docker.Installed() {
		list, err := s.docker.Networks(ctx)
		if err != nil {
			s.log.Warn("panel backup: Docker networks left out", "err", err)
		}
		for _, n := range list {
			if n.System || n.Owner != nil {
				continue
			}
			pn := backup.PanelNetwork{Name: n.Name, Driver: n.Driver, Internal: n.Internal, Custom: n.Custom}
			if len(n.Subnets) == 1 {
				pn.Subnet = n.Subnets[0]
			}
			if len(n.Gateways) == 1 {
				pn.Gateway = n.Gateways[0]
			}
			nets = append(nets, pn)
		}
	}
	regs, err := s.store.DockerRegistries(ctx)
	if err != nil {
		return nil, nil, err
	}
	var out []backup.PanelRegistry
	for _, r := range regs {
		out = append(out, backup.PanelRegistry{Host: r.Host, Username: r.Username, Secret: r.Secret})
	}
	return nets, out, nil
}

// panelDockerEnv says which networks (with their subnets) and registries
// this server has.
func (s *Server) panelDockerEnv(ctx context.Context) (map[string][]string, map[string]bool) {
	nets, regs := map[string][]string{}, map[string]bool{}
	if s.docker.Installed() {
		if list, err := s.docker.Networks(ctx); err == nil {
			for _, n := range list {
				nets[n.Name] = append([]string{}, n.Subnets...)
			}
		}
	}
	if list, err := s.store.DockerRegistries(ctx); err == nil {
		for _, r := range list {
			regs[r.Host] = true
		}
	}
	return nets, regs
}

// docker creates a network as the Docker page does (with its checks of
// the subnet against this server's networks and addresses), or saves a
// registry's credentials as "Add" does.
func (ap *panelApply) docker(ctx context.Context, kind string, idx int) error {
	s, st := ap.s, ap.st
	if kind == "docker_registry" {
		r := st.DockerRegistries[idx]
		_, err := s.addRegistry(ctx, registryRequest{Host: r.Host, Username: r.Username, Secret: r.Secret})
		return err
	}
	if !s.docker.Installed() {
		return errors.New("Docker is not installed: tick it in Software")
	}
	return s.docker.CreateNetwork(ctx, st.DockerNetworks[idx].Request())
}

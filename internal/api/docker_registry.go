package api

import (
	"context"
	"net/http"
	"time"

	"github.com/nefocp/nefo/internal/dnsprov"
	"github.com/nefocp/nefo/internal/docker"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

// Private Docker registries (Docker → Registries): the credentials that
// pulls from those hosts use (docker/registry.go). The password or token
// is never answered back: the list shows its last characters, and nothing
// of the credentials to a read-only API key. Changing a registry's host
// needs the secret again, so a saved secret is never sent to a host it was
// not saved for.

// registryInfo is a registry as the page lists it.
type registryInfo struct {
	ID       int64     `json:"id"`
	Host     string    `json:"host"`
	Username string    `json:"username,omitempty"`
	Secret   string    `json:"secret,omitempty"` // its last characters
	Created  time.Time `json:"created"`
}

// dockerRegistries gives the docker manager the saved credentials.
func (s *Server) dockerRegistries(ctx context.Context) ([]docker.RegistryAuth, error) {
	list, err := s.store.DockerRegistries(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]docker.RegistryAuth, len(list))
	for i, r := range list {
		out[i] = docker.RegistryAuth{Host: r.Host, Username: r.Username, Secret: r.Secret}
	}
	return out, nil
}

func (s *Server) handleListRegistries(w http.ResponseWriter, r *http.Request, a *authed) {
	list, err := s.store.DockerRegistries(r.Context())
	if err != nil {
		s.opError(w, r, err)
		return
	}
	readOnly := a.key != nil && a.key.ReadOnly()
	out := []registryInfo{}
	for _, reg := range list {
		info := registryInfo{ID: reg.ID, Host: reg.Host, Created: reg.CreatedAt}
		if !readOnly {
			info.Username, info.Secret = reg.Username, dnsprov.Hint(reg.Secret)
		}
		out = append(out, info)
	}
	writeJSON(w, http.StatusOK, map[string]any{"registries": out, "max": docker.MaxRegistries})
}

type registryRequest struct {
	ID       int64  `json:"id"` // for a test: the saved registry whose secret to use
	Host     string `json:"host"`
	Username string `json:"username"`
	Secret   string `json:"secret"`
}

// checkRegistry validates a request against the saved registries. old is
// the registry being changed (nil for a new one): an empty secret keeps
// its secret, which is only allowed for the same host.
func (s *Server) checkRegistry(ctx context.Context, req registryRequest, old *store.DockerRegistry) (*store.DockerRegistry, error) {
	host, err := docker.NormalizeRegistryHost(req.Host)
	if err != nil {
		return nil, err
	}
	reg := &store.DockerRegistry{Host: host, Username: req.Username, Secret: req.Secret}
	if old != nil {
		reg.ID = old.ID
		if reg.Secret == "" {
			if host != old.Host {
				return nil, usererr.New("registry_secret_needed")
			}
			reg.Secret = old.Secret
		}
	}
	if err := docker.CheckRegistryAuth(docker.RegistryAuth{Host: host, Username: reg.Username, Secret: reg.Secret}, false); err != nil {
		return nil, err
	}
	list, err := s.store.DockerRegistries(ctx)
	if err != nil {
		return nil, err
	}
	for _, x := range list {
		if x.Host == host && x.ID != reg.ID {
			return nil, usererr.New("registry_exists", host)
		}
	}
	if old == nil && len(list) >= docker.MaxRegistries {
		return nil, usererr.New("registry_limit", "20")
	}
	return reg, nil
}

// addRegistry saves a new registry's credentials (also for a server move).
func (s *Server) addRegistry(ctx context.Context, req registryRequest) (*store.DockerRegistry, error) {
	reg, err := s.checkRegistry(ctx, req, nil)
	if err != nil {
		return nil, err
	}
	return reg, s.store.CreateDockerRegistry(ctx, reg)
}

func (s *Server) handleAddRegistry(w http.ResponseWriter, r *http.Request, a *authed) {
	var req registryRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	reg, err := s.addRegistry(r.Context(), req)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	s.audit(r.Context(), a.user.Username, "registry_added", clientIP(r), reg.Host+" ("+reg.Username+")")
	writeJSON(w, http.StatusCreated, registryInfo{ID: reg.ID, Host: reg.Host, Username: reg.Username,
		Secret: dnsprov.Hint(reg.Secret), Created: reg.CreatedAt})
}

func (s *Server) handleUpdateRegistry(w http.ResponseWriter, r *http.Request, a *authed) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	var req registryRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	old, err := s.store.DockerRegistryByID(r.Context(), id)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	reg, err := s.checkRegistry(r.Context(), req, old)
	if err == nil {
		err = s.store.UpdateDockerRegistry(r.Context(), reg)
	}
	if err != nil {
		s.opError(w, r, err)
		return
	}
	detail := reg.Host + " (" + reg.Username + ")"
	if req.Secret != "" {
		detail += ": new password"
	}
	s.audit(r.Context(), a.user.Username, "registry_changed", clientIP(r), detail)
	writeJSON(w, http.StatusOK, registryInfo{ID: reg.ID, Host: reg.Host, Username: reg.Username,
		Secret: dnsprov.Hint(reg.Secret), Created: old.CreatedAt})
}

func (s *Server) handleDeleteRegistry(w http.ResponseWriter, r *http.Request, a *authed) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	old, err := s.store.DockerRegistryByID(r.Context(), id)
	if err == nil {
		err = s.store.DeleteDockerRegistry(r.Context(), id)
	}
	if err != nil {
		s.opError(w, r, err)
		return
	}
	s.audit(r.Context(), a.user.Username, "registry_removed", clientIP(r), old.Host)
	w.WriteHeader(http.StatusNoContent)
}

// handleTestRegistry signs in to a registry with the credentials of the
// form, or with a saved registry's (id, and no secret), and keeps nothing.
func (s *Server) handleTestRegistry(w http.ResponseWriter, r *http.Request, a *authed) {
	var req registryRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	var old *store.DockerRegistry
	if req.ID != 0 {
		var err error
		if old, err = s.store.DockerRegistryByID(r.Context(), req.ID); err != nil {
			s.opError(w, r, err)
			return
		}
		if req.Host == "" {
			req.Host = old.Host
		}
		if req.Username == "" {
			req.Username = old.Username
		}
	}
	host, err := docker.NormalizeRegistryHost(req.Host)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	auth := docker.RegistryAuth{Host: host, Username: req.Username, Secret: req.Secret}
	if auth.Secret == "" && old != nil {
		if host != old.Host {
			s.opError(w, r, usererr.New("registry_secret_needed"))
			return
		}
		auth.Secret = old.Secret
	}
	if !s.needDocker(w, r) {
		return
	}
	if err := s.docker.TestRegistry(r.Context(), auth); err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "host": host})
}

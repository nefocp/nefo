package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/docker"
	"github.com/nefocp/nefo/internal/jobs"
	"github.com/nefocp/nefo/internal/usererr"
)

// Docker networks and volumes, and pulling an image (see docker/networks.go,
// docker/volumes.go). A page load runs four docker commands (list, inspect,
// and the containers' list and inspect); nothing runs in the background.
// Volume sizes are measured only when asked.

// handleListNetworks lists the networks with their containers.
func (s *Server) handleListNetworks(w http.ResponseWriter, r *http.Request, a *authed) {
	if !s.needDocker(w, r) {
		return
	}
	nets, err := s.docker.Networks(r.Context())
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"networks": nets})
}

// handleCreateNetwork creates a bridge network.
func (s *Server) handleCreateNetwork(w http.ResponseWriter, r *http.Request, a *authed) {
	var req docker.NetworkRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := req.Check(); err != nil {
		s.opError(w, r, err)
		return
	}
	if !s.needDocker(w, r) {
		return
	}
	if err := s.docker.CreateNetwork(r.Context(), req); err != nil {
		s.opError(w, r, err)
		return
	}
	detail := req.Name
	if req.Subnet != "" {
		detail += " " + req.Subnet
	}
	if req.Internal {
		detail += " (internal)"
	}
	s.audit(r.Context(), a.user.Username, "network_created", clientIP(r), detail)
	writeJSON(w, http.StatusCreated, map[string]bool{"ok": true})
}

// handleDeleteNetwork deletes a network no container uses.
func (s *Server) handleDeleteNetwork(w http.ResponseWriter, r *http.Request, a *authed) {
	if !s.needDocker(w, r) {
		return
	}
	name := r.PathValue("name")
	if err := s.docker.RemoveNetwork(r.Context(), name); err != nil {
		s.opError(w, r, err)
		return
	}
	s.audit(r.Context(), a.user.Username, "network_removed", clientIP(r), name)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleNetworkConnect connects a container to a network (connect) or
// disconnects it (disconnect).
func (s *Server) handleNetworkConnect(w http.ResponseWriter, r *http.Request, a *authed) {
	action := r.PathValue("action")
	if action != "connect" && action != "disconnect" {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	var req struct {
		Container string `json:"container"`
		Alias     string `json:"alias"`
	}
	if !decodeJSON(w, r, &req) || !s.needDocker(w, r) {
		return
	}
	name := r.PathValue("name")
	connect := action == "connect"
	var err error
	if connect {
		err = s.docker.Connect(r.Context(), name, req.Container, req.Alias)
	} else {
		err = s.docker.Disconnect(r.Context(), name, req.Container)
	}
	if err != nil {
		s.opError(w, r, err)
		return
	}
	what := "network_disconnected"
	if connect {
		what = "network_connected"
	}
	s.audit(r.Context(), a.user.Username, what, clientIP(r), req.Container+" → "+name)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleListVolumes lists the volumes with the containers using them.
func (s *Server) handleListVolumes(w http.ResponseWriter, r *http.Request, a *authed) {
	if !s.needDocker(w, r) {
		return
	}
	vols, err := s.docker.Volumes(r.Context())
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"volumes": vols})
}

// handleVolumeSizes measures the volumes, when the administrator asks: at
// the lowest priority, for a minute at most.
func (s *Server) handleVolumeSizes(w http.ResponseWriter, r *http.Request, a *authed) {
	if !s.needDocker(w, r) {
		return
	}
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(3 * time.Minute))
	start := time.Now()
	sizes, err := s.docker.VolumeSizes(r.Context())
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sizes": sizes, "measured_at": time.Now().UTC(),
		"seconds": time.Since(start).Seconds()})
}

// handleCreateVolume creates a volume with the local driver.
func (s *Server) handleCreateVolume(w http.ResponseWriter, r *http.Request, a *authed) {
	var req struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &req) || !s.needDocker(w, r) {
		return
	}
	if err := s.docker.CreateVolume(r.Context(), req.Name); err != nil {
		s.opError(w, r, err)
		return
	}
	s.audit(r.Context(), a.user.Username, "volume_created", clientIP(r), req.Name)
	writeJSON(w, http.StatusCreated, map[string]bool{"ok": true})
}

// handleDeleteVolume deletes a volume that no container uses, once its
// name is typed: its data is lost.
func (s *Server) handleDeleteVolume(w http.ResponseWriter, r *http.Request, a *authed) {
	var req struct {
		Confirm string `json:"confirm"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	name := r.PathValue("name")
	if req.Confirm != name {
		s.opError(w, r, usererr.New("volume_confirm_mismatch"))
		return
	}
	if !s.needDocker(w, r) {
		return
	}
	if err := s.docker.RemoveVolume(r.Context(), name); err != nil {
		s.opError(w, r, err)
		return
	}
	s.audit(r.Context(), a.user.Username, "volume_removed", clientIP(r), name)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handlePruneVolumes removes the unused volumes the administrator saw and
// confirmed, as a job: only those, and only if they are still unused.
func (s *Server) handlePruneVolumes(w http.ResponseWriter, r *http.Request, a *authed) {
	var req struct {
		Names []string `json:"names"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.Names) == 0 || len(req.Names) > 1000 {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	for _, n := range req.Names {
		if err := docker.ValidVolume(n); err != nil {
			s.opError(w, r, err)
			return
		}
	}
	if !s.needDocker(w, r) {
		return
	}
	names := slices.Clone(req.Names)
	user, ip := a.user.Username, clientIP(r)
	s.startDockerJob(w, r, "volume_prune", "", false, func(ctx context.Context, j *jobs.Job) error {
		j.Logf("Removing %d unused volumes", len(names))
		err := s.docker.RemoveVolumes(ctx, names, j)
		s.audit(ctx, user, "volumes_pruned", ip, truncate(strings.Join(names, ", "), 400))
		return err
	})
}

// handlePullImage downloads an image, with the saved credentials of its
// registry, as a job.
func (s *Server) handlePullImage(w http.ResponseWriter, r *http.Request, a *authed) {
	var req struct {
		Image string `json:"image"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := docker.ValidImage(req.Image); err != nil {
		s.opError(w, r, err)
		return
	}
	if !s.needDocker(w, r) {
		return
	}
	user, ip := a.user.Username, clientIP(r)
	s.startDockerJob(w, r, "image_pull", req.Image, false, func(ctx context.Context, j *jobs.Job) error {
		j.Logf("Pulling %s", req.Image)
		if err := s.docker.Pull(ctx, req.Image, j); err != nil {
			return err
		}
		s.audit(ctx, user, "image_pulled", ip, req.Image)
		return nil
	})
}

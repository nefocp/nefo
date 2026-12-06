package api

import (
	"context"
	"fmt"
	"net/http"

	"github.com/nefocp/nefo/internal/hosting"
)

// A website's PHP-FPM slow log and hard time limit, on its PHP tab
// (hosting/phpslow.go). The slow log itself is on the Logs tab
// (GET /api/sites/{id}/logs?type=slow).

func (s *Server) phpSlowRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/sites/{id}/php-slowlog", s.requireAuth(s.handleGetPHPSlow))
	mux.Handle("PUT /api/sites/{id}/php-slowlog", s.requireAuth(s.handleSetPHPSlow))
}

func (s *Server) phpSlowState(ctx context.Context, id int64) (map[string]any, error) {
	site, err := s.store.SiteByID(ctx, id)
	if err != nil {
		return nil, err
	}
	p, err := s.hosting.PHPTimes(ctx, id)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"slowlog": p.SlowLog, "terminate": p.Terminate,
		"max_execution_time": site.PHPTime,
		"min_slowlog":        hosting.MinPHPSlowLog, "max_slowlog": hosting.MaxPHPSlowLog,
		"min_terminate": hosting.MinPHPTerminate, "max_terminate": hosting.MaxPHPTerminate,
	}, nil
}

// handleGetPHPSlow answers {"slowlog": 5, "terminate": 0, ...}: the slow
// log's threshold and the time limit in seconds, 0 for off.
func (s *Server) handleGetPHPSlow(w http.ResponseWriter, r *http.Request, a *authed) {
	id, ok := siteID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "site_not_found")
		return
	}
	res, err := s.phpSlowState(r.Context(), id)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handleSetPHPSlow changes them: {"slowlog": 5, "terminate": 120}.
func (s *Server) handleSetPHPSlow(w http.ResponseWriter, r *http.Request, a *authed) {
	id, ok := siteID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "site_not_found")
		return
	}
	var req struct {
		SlowLog   int `json:"slowlog"`
		Terminate int `json:"terminate"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	if err := s.hosting.SetPHPTimes(ctx, id, req.SlowLog, req.Terminate); err != nil {
		s.opError(w, r, err)
		return
	}
	res, err := s.phpSlowState(ctx, id)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	if site, err := s.store.SiteByID(ctx, id); err == nil {
		s.audit(ctx, a.user.Username, "php_slowlog_changed", clientIP(r),
			fmt.Sprintf("%s: slow log %d s, time limit %d s", site.Domain, req.SlowLog, req.Terminate))
	}
	writeJSON(w, http.StatusOK, res)
}

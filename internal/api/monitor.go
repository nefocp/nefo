package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/monitor"
)

// alertEvents are audit actions that also send an alert, when enabled.
var alertEvents = map[string]string{
	"backup_failed":           "A backup failed",
	"restore_failed":          "A restore failed",
	"ssl_renew_failed":        "A website certificate could not be renewed",
	"panel_cert_renew_failed": "The panel certificate could not be renewed",
}

// watchedServices are the services whose failure sends an alert.
func (s *Server) watchedServices(ctx context.Context) map[string]string {
	out := map[string]string{}
	for _, svc := range s.services.List(ctx) {
		if svc.Name == "nginx" || svc.Name == "apache2" || svc.Name == "lshttpd" || svc.Name == "mariadb" || svc.Name == "mysql" || svc.Name == "redis-server" || svc.Name == "fail2ban" ||
			svc.Name == "memcached" || strings.HasPrefix(svc.Name, "postgresql@") ||
			strings.HasSuffix(svc.Name, "-fpm") {
			// PostgreSQL's clusters start through postgresql.service, so their
			// own units are not enabled.
			if svc.Enabled || strings.HasPrefix(svc.Name, "postgresql@") {
				out[svc.Name] = svc.Active
			}
		}
	}
	return out
}

// RunMonitor records metrics and checks alerts until ctx is done.
func (s *Server) RunMonitor(ctx context.Context) { s.monitor.Run(ctx) }

// handleHistory answers GET /api/system/history?hours=N: about 240 points
// over the last N hours (at most the retention), the bytes received and
// sent in that time, and how long the history is kept.
func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request, a *authed) {
	days := s.monitor.Retention(r.Context())
	hours, _ := strconv.Atoi(r.URL.Query().Get("hours"))
	if hours < 1 || hours > days*24 {
		hours = 24
	}
	span := time.Duration(hours) * time.Hour
	since := time.Now().Add(-span)
	points, err := s.store.Metrics(r.Context(), since, span/240)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	rx, tx, err := s.store.NetTotals(r.Context(), since)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	// net: bytes received and sent in the range.
	writeJSON(w, http.StatusOK, map[string]any{"points": points, "net": map[string]float64{"rx": rx, "tx": tx},
		"retention_days": days})
}

// handleSetRetention answers PUT /api/system/history/retention {"days": 30}:
// keep 7, 30 or 90 days of history. It answers at once; the older history
// is averaged or deleted in the background (a shorter choice deletes it).
func (s *Server) handleSetRetention(w http.ResponseWriter, r *http.Request, a *authed) {
	var req struct {
		Days int `json:"days"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.monitor.SetRetention(r.Context(), req.Days); err != nil {
		s.opError(w, r, err)
		return
	}
	s.audit(r.Context(), a.user.Username, "history_retention_saved", clientIP(r), strconv.Itoa(req.Days)+" days")
	writeJSON(w, http.StatusOK, map[string]any{"retention_days": req.Days})
}

// handleSiteDomains answers GET /api/sites/{id}/domain-expiry: the
// registration expiry of the website's domains, when the domain expiry
// alerts are on.
func (s *Server) handleSiteDomains(w http.ResponseWriter, r *http.Request, a *authed) {
	id, ok := siteID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "site_not_found")
		return
	}
	site, err := s.store.SiteByID(r.Context(), id)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	res, err := s.monitor.SiteDomains(r.Context(), site)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handleSetSiteDomains answers PUT /api/sites/{id}/domain-expiry
// {"ignore": true}: stop (or start again) looking up the website's domains.
func (s *Server) handleSetSiteDomains(w http.ResponseWriter, r *http.Request, a *authed) {
	id, ok := siteID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "site_not_found")
		return
	}
	var req struct {
		Ignore bool `json:"ignore"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	site, err := s.store.SiteByID(r.Context(), id)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	if err := s.monitor.SetSiteDomainIgnored(r.Context(), id, req.Ignore); err != nil {
		s.opError(w, r, err)
		return
	}
	detail := site.Domain + ": checked"
	if req.Ignore {
		detail = site.Domain + ": not checked"
	}
	s.audit(r.Context(), a.user.Username, "domain_expiry_saved", clientIP(r), detail)
	res, err := s.monitor.SiteDomains(r.Context(), site)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGetAlerts(w http.ResponseWriter, r *http.Request, a *authed) {
	st, err := s.monitor.Settings(r.Context())
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleSaveAlerts(w http.ResponseWriter, r *http.Request, a *authed) {
	var req monitor.Settings
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.monitor.Save(r.Context(), req); err != nil {
		s.opError(w, r, err)
		return
	}
	s.audit(r.Context(), a.user.Username, "alerts_saved", clientIP(r), "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleTestAlerts(w http.ResponseWriter, r *http.Request, a *authed) {
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, map[string]any{"results": s.monitor.Test(ctx)})
}

// handleTestReport answers POST /api/alerts/report/test: the daily report
// of the last 24 hours, sent now through the report's channels.
func (s *Server) handleTestReport(w http.ResponseWriter, r *http.Request, a *authed) {
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, map[string]any{"results": s.monitor.TestReport(ctx)})
}

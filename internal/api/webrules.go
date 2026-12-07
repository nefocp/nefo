package api

import (
	"net/http"

	"github.com/nefocp/nefo/internal/hosting"
	"github.com/nefocp/nefo/internal/store"
)

// A website's password-protected folders and redirect rules (Websites →
// Block access, Websites → Redirect; see hosting/webrules.go). The folders'
// users are shown by name: their password hashes never leave the panel.

func (s *Server) handleGetProtect(w http.ResponseWriter, r *http.Request, a *authed) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	paths, err := s.hosting.Protect(r.Context(), id)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"paths": paths})
}

func (s *Server) handleSetProtect(w http.ResponseWriter, r *http.Request, a *authed) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	var req struct {
		Paths []hosting.ProtectInput `json:"paths"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	site, paths, err := s.hosting.SetProtect(r.Context(), id, req.Paths)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	s.audit(r.Context(), a.user.Username, "site_protect_changed", clientIP(r), site.Domain)
	writeJSON(w, http.StatusOK, map[string]any{"paths": paths, "site": s.siteJSON(site)})
}

// redirectJSON is a redirect rule in the API; keep_query is on when left
// out.
type redirectJSON struct {
	From      string `json:"from"`
	Prefix    bool   `json:"prefix"`
	Host      string `json:"host"`
	To        string `json:"to"`
	Code      int    `json:"code"`
	KeepQuery *bool  `json:"keep_query"`
	Rest      bool   `json:"rest"`
}

func redirectsJSON(rules []store.RedirectRule) []redirectJSON {
	out := make([]redirectJSON, len(rules))
	for i, r := range rules {
		keep := r.KeepQuery
		out[i] = redirectJSON{From: r.From, Prefix: r.Prefix, Host: r.Host, To: r.To, Code: r.Code, KeepQuery: &keep, Rest: r.Rest}
	}
	return out
}

func (s *Server) handleGetRedirects(w http.ResponseWriter, r *http.Request, a *authed) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	rules, err := s.hosting.Redirects(r.Context(), id)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": redirectsJSON(rules)})
}

func (s *Server) handleSetRedirects(w http.ResponseWriter, r *http.Request, a *authed) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	var req struct {
		Rules []redirectJSON `json:"rules"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	in := make([]store.RedirectRule, len(req.Rules))
	for i, x := range req.Rules {
		in[i] = store.RedirectRule{From: x.From, Prefix: x.Prefix, Host: x.Host, To: x.To, Code: x.Code,
			KeepQuery: x.KeepQuery == nil || *x.KeepQuery, Rest: x.Rest}
	}
	site, rules, err := s.hosting.SetRedirects(r.Context(), id, in)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	s.audit(r.Context(), a.user.Username, "site_redirects_changed", clientIP(r), site.Domain)
	writeJSON(w, http.StatusOK, map[string]any{"rules": redirectsJSON(rules), "site": s.siteJSON(site)})
}

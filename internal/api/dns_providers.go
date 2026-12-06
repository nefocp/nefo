package api

import (
	"net/http"

	"github.com/nefocp/nefo/internal/dnsprov"
	"github.com/nefocp/nefo/internal/hosting"
)

// DNS provider accounts (Settings → DNS providers): the credentials the DNS
// page, "point DNS here", the e-mail helper and DNS validation of
// certificates use. Secret credentials are never answered back, only their
// last characters; the first Cloudflare account is also the one of
// /api/settings/cloudflare.

// handleDNSProviders answers the accounts and the providers that can be
// added. It asks no provider anything. A read-only API key gets no
// credential fields at all, not even the ones that are not secret (such
// as Route 53's access key ID or Namecheap's user name).
func (s *Server) handleDNSProviders(w http.ResponseWriter, r *http.Request, a *authed) {
	accts, err := s.hosting.DNSAccountList(r.Context())
	if err != nil {
		s.opError(w, r, err)
		return
	}
	if a.key != nil && a.key.ReadOnly() {
		for i := range accts {
			accts[i].Fields = map[string]string{}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": accts, "providers": dnsprov.Providers()})
}

type dnsAccountRequest struct {
	Provider    string            `json:"provider"`
	Label       string            `json:"label"`
	Credentials map[string]string `json:"credentials"`
}

func (s *Server) handleAddDNSProvider(w http.ResponseWriter, r *http.Request, a *authed) {
	var req dnsAccountRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	acct, err := s.hosting.AddDNSAccount(r.Context(), req.Provider, req.Label, req.Credentials)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	s.audit(r.Context(), a.user.Username, "dns_account_added", clientIP(r), hosting.DNSAccountTitle(acct))
	writeJSON(w, http.StatusCreated, acct)
}

// handleUpdateDNSProvider changes an account's label and, when credentials
// are sent, its credentials (checked with the provider first).
func (s *Server) handleUpdateDNSProvider(w http.ResponseWriter, r *http.Request, a *authed) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	var req dnsAccountRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	acct, err := s.hosting.UpdateDNSAccount(r.Context(), id, req.Label, req.Credentials)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	detail := hosting.DNSAccountTitle(acct)
	if len(req.Credentials) > 0 {
		detail += ": new credentials"
	}
	s.audit(r.Context(), a.user.Username, "dns_account_changed", clientIP(r), detail)
	writeJSON(w, http.StatusOK, acct)
}

func (s *Server) handleDeleteDNSProvider(w http.ResponseWriter, r *http.Request, a *authed) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	acct, err := s.hosting.DeleteDNSAccount(r.Context(), id)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	s.audit(r.Context(), a.user.Username, "dns_account_removed", clientIP(r), hosting.DNSAccountTitle(acct))
	w.WriteHeader(http.StatusNoContent)
}

// handleTestDNSProvider asks the provider whether the saved credentials
// still work, and answers the zones they reach, with those that another
// account holds too.
func (s *Server) handleTestDNSProvider(w http.ResponseWriter, r *http.Request, a *authed) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	res, err := s.hosting.TestDNSAccount(r.Context(), id)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handleSiteDNSProvider answers which account's zone holds each name of a
// website, for DNS validation of its certificate. It lists the accounts'
// zones and changes nothing.
func (s *Server) handleSiteDNSProvider(w http.ResponseWriter, r *http.Request, a *authed) {
	id, ok := siteID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "site_not_found")
		return
	}
	out, err := s.hosting.SiteDNSProviders(r.Context(), id)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nefocp/nefo/internal/gitdeploy"
	"github.com/nefocp/nefo/internal/secure"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

// phpMyAdmin and Adminer on their own port.
//
// The panel serves the database tools on a second port of its own, the
// tools port (config.json "tools_port", the panel's port + 1 by default):
// another origin, so a script that runs in one of their pages (a bug of the
// tool, or a hostile value in a website's database) cannot use the panel's
// API as the administrator. The tools port serves nothing of the panel
// and does not know its entrance.
//
// The way in: the panel's page asks POST /api/dbtools/ticket (a browser
// session only) for a ticket that works once, within 30 seconds, and opens
// https://<the host the administrator uses>:<tools port>/dbtools/<tool>/?nefo_ticket=…
// in a new tab. The tools port takes the ticket, sets its own cookie
// (nefo_tools: HttpOnly, SameSite=Strict, Secure with TLS, Path=/dbtools/) and
// sends the browser on to the same address without the ticket. The cookie
// stays tied to the panel session that asked for the ticket: when that
// session ends (sign-out, expiry, a new password), the cookie no longer
// works.

const (
	// toolsPrefix is the first path segment on the tools port:
	// /dbtools/phpmyadmin/… and /dbtools/adminer/…. The tools' internal
	// servers take one segment of a-z and 0-9 there, and phpMyAdmin builds
	// its links, redirects and cookie paths from it only when it has 3 to 32
	// of them (config.inc.php, hosting/phpmyadmin.go; a shorter one made it
	// use "/"), see TestToolsPrefix. The installer's entrances have 12
	// characters, so the panel's cookies (Path=/<entrance>/) are not sent
	// to it; nothing depends on that, as cookies ignore ports anyway (see
	// toolsCookie, panelCookie and session()).
	toolsPrefix = "/dbtools"
	// toolsCookie is the tools port's session cookie.
	toolsCookie = "nefo_tools"
	// ticketParam carries the ticket in the address the panel opens.
	ticketParam = "nefo_ticket"
	// ticketTTL is how long a ticket can be used.
	ticketTTL = 30 * time.Second
	// maxTickets and maxToolSessions bound the memory they take.
	maxTickets      = 64
	maxToolSessions = 64
)

// portsState is the panel's state about its ports.
type portsState struct {
	mu        sync.Mutex
	toolsPort int
	toolsUp   bool                   // the panel listens on the tools port
	tickets   map[string]toolTicket  // by SHA-256 of the ticket
	sessions  map[string]toolSession // by SHA-256 of the cookie
	// restart restarts the panel without freeing its ports, while it is
	// not on its socket units yet (cmd/nefo/sockets.go); nil: systemctl.
	restart func(context.Context) error
}

type toolTicket struct {
	session string // the panel session's token hash
	expires time.Time
}

type toolSession struct {
	session string // the panel session's token hash
	created time.Time
}

func hashSecret(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// SetToolsPort tells the server the database tools' port, and whether the
// panel listens on it.
func (s *Server) SetToolsPort(port int, listening bool) {
	s.ports.mu.Lock()
	s.ports.toolsPort, s.ports.toolsUp = port, listening
	s.ports.mu.Unlock()
	s.security.SetToolsPort(port)
	s.hosting.SetReservedPorts(s.cfg.Port(), port, gitdeploy.LegacyHookPort)
}

// ToolsPort returns the database tools' port and whether the panel listens on it.
func (s *Server) ToolsPort() (int, bool) {
	s.ports.mu.Lock()
	defer s.ports.mu.Unlock()
	return s.ports.toolsPort, s.ports.toolsUp
}

// SyncToolsFirewall lets into the tools port whoever ufw lets into the
// panel's port (security.SyncToolsRules). It runs at each start, so an
// update gets the rules without the administrator doing anything.
func (s *Server) SyncToolsFirewall(ctx context.Context) {
	added, removed, err := s.security.SyncToolsRules(ctx)
	switch {
	case err != nil:
		s.log.Warn("firewall rules of the database tools' port", "err", err)
	case added+removed > 0:
		s.log.Info("firewall rules of the database tools' port", "added", added, "removed", removed)
	}
}

// JobRunning reports whether a job that changes the server runs (see
// jobs.Manager.Busy): a job started aside, such as the disk usage scan,
// which only reads, does not count, and is stopped if the panel restarts.
func (s *Server) JobRunning() bool { return s.jobRunning() }

// PanelUnit returns the systemd unit the panel runs in ("nefo.service"),
// or "" when it does not run as a service.
func PanelUnit() string { return panelUnit() }

// SetPanelRestart sets how Restart in Settings restarts the panel (see
// portsState.restart).
func (s *Server) SetPanelRestart(fn func(context.Context) error) {
	s.ports.mu.Lock()
	s.ports.restart = fn
	s.ports.mu.Unlock()
}

func (s *Server) panelRestart() func(context.Context) error {
	s.ports.mu.Lock()
	defer s.ports.mu.Unlock()
	return s.ports.restart
}

// ---- the ticket, on the panel's port ----

// handleDBToolTicket answers POST /api/dbtools/ticket {"tool": "phpmyadmin"
// or "adminer"}: a ticket for the tools port, for this browser session only
// (s.sessionOnly), with the port to open.
func (s *Server) handleDBToolTicket(w http.ResponseWriter, r *http.Request, a *authed) {
	var req struct {
		Tool string `json:"tool"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Tool != "phpmyadmin" && req.Tool != "adminer" {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	port, up := s.ToolsPort()
	if !up {
		s.opError(w, r, usererr.New("dbtools_port_closed", strconv.Itoa(port)))
		return
	}
	ticket := base64.RawURLEncoding.EncodeToString(secure.Bytes(32))
	now := s.now()
	s.ports.mu.Lock()
	if s.ports.tickets == nil {
		s.ports.tickets = map[string]toolTicket{}
	}
	for k, t := range s.ports.tickets {
		if !now.Before(t.expires) {
			delete(s.ports.tickets, k)
		}
	}
	for k := range s.ports.tickets { // a full table: drop any
		if len(s.ports.tickets) < maxTickets {
			break
		}
		delete(s.ports.tickets, k)
	}
	s.ports.tickets[hashSecret(ticket)] = toolTicket{session: a.tokenHash, expires: now.Add(ticketTTL)}
	s.ports.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"port":       port,
		"path":       toolsPrefix + "/" + req.Tool + "/",
		"param":      ticketParam,
		"ticket":     ticket,
		"expires_in": int(ticketTTL.Seconds()),
	})
}

// handleOldDBToolPath answers the tools' old addresses on the panel's port
// (/<entrance>/phpmyadmin/…, /<entrance>/adminer/…), from bookmarks: the
// Databases page, which opens the tool on its own port.
func (s *Server) handleOldDBToolPath(w http.ResponseWriter, r *http.Request) {
	tool := "phpmyadmin"
	if strings.HasPrefix(r.URL.Path, "/adminer") {
		tool = "adminer"
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "phpMyAdmin and Adminer now open on their own port: use the Databases page of the panel.", http.StatusGone)
		return
	}
	http.Redirect(w, r, "/"+s.cfg.Entrance+"/#/databases?dbtool="+tool, http.StatusSeeOther)
}

// toolsConnectSrc is the tools port's origin for the panel's CSP: the
// panel's page checks that the browser reaches the port before it opens a
// tool there. A host that CSP cannot name (an IPv6 address) gets any host
// on that port.
func (s *Server) toolsConnectSrc(r *http.Request) string {
	port, _ := s.ToolsPort()
	if port == 0 {
		return ""
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(r.Host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if host == "" || strings.Contains(host, ":") || strings.ContainsAny(host, " ;,'\"") {
		host = "*"
	}
	return scheme + "://" + host + ":" + strconv.Itoa(port)
}

// ---- the tools port ----

// ToolsHandler serves the tools port: phpMyAdmin and Adminer behind the
// ticket and the tools cookie, and /dbtools/ping for the panel's check. Nothing
// of the panel.
func (s *Server) ToolsHandler() http.Handler {
	// Not "mux": the panel's route tests (apikeys_test.go) read every
	// mux.Handle of the package as a route of the panel's port.
	tm := http.NewServeMux()
	tm.HandleFunc("GET "+toolsPrefix+"/ping", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	})
	tm.Handle(toolsPrefix+"/phpmyadmin/", s.toolsSession(s.handlePhpMyAdmin))
	tm.Handle(toolsPrefix+"/adminer/", s.toolsSession(s.handleAdminer))
	tm.HandleFunc("/", http.NotFound)
	return toolsHeaders(http.NewCrossOriginProtection().Handler(tm))
}

// toolsHeaders are the tools port's headers. The tools send their own CSP;
// the proxy keeps what else they answer from running (hardenDBToolResponse).
func toolsHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		// A window a tool's page opens (such as the panel) is cut off from it.
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		if r.URL.Path != toolsPrefix+"/ping" { // the panel's page fetches that one
			h.Set("Cross-Origin-Resource-Policy", "same-origin")
		}
		next.ServeHTTP(w, r)
	})
}

// toolsSession lets a request through to a tool's handler with the tools
// cookie of a panel session that is still valid, or takes a ticket.
func (s *Server) toolsSession(h authedHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hasTicket(r.URL.RawQuery) {
			s.redeemTicket(w, r)
			return
		}
		a, err := s.toolsAuthed(r)
		if err != nil {
			if !errors.Is(err, errNoSession) && !errors.Is(err, store.ErrNotFound) {
				s.internalError(w, r, err)
				return
			}
			http.SetCookie(w, s.toolsCookie("", -1))
			toolsPage(w, http.StatusUnauthorized, toolsSignedOut)
			return
		}
		r2 := new(http.Request)
		*r2 = *r
		r2.URL = new(url.URL)
		*r2.URL = *r.URL
		r2.URL.Path = strings.TrimPrefix(r.URL.Path, toolsPrefix)
		if r.URL.RawPath != "" {
			r2.URL.RawPath = strings.TrimPrefix(r.URL.RawPath, toolsPrefix)
		}
		h(w, r2, a)
	})
}

const (
	toolsSignedOut = "Open phpMyAdmin or Adminer from the panel (Databases). This tab works only while you are signed in to the panel."
	toolsExpired   = "This link has expired or was already used. Open phpMyAdmin or Adminer again from the panel (Databases)."
)

// toolsPage answers with a short page that runs nothing.
func toolsPage(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	w.Write([]byte(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Database tools</title>` +
		`<body style="font-family:system-ui,sans-serif;max-width:36rem;margin:4rem auto;padding:0 1rem;line-height:1.5"><p>` + msg + `</p></body></html>`))
}

func (s *Server) toolsCookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     toolsCookie,
		Value:    value,
		Path:     toolsPrefix + "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   s.cfg.TLS.Enabled,
		SameSite: http.SameSiteStrictMode,
	}
}

// hasTicket reports whether a query string has the ticket parameter.
func hasTicket(raw string) bool {
	for _, pair := range strings.Split(raw, "&") {
		if name, _, _ := strings.Cut(pair, "="); decodeOnce(name) == ticketParam {
			return true
		}
	}
	return false
}

// withoutTicket returns a query string without the ticket parameter, the
// rest as it was.
func withoutTicket(raw string) string {
	var keep []string
	for _, pair := range strings.Split(raw, "&") {
		if name, _, _ := strings.Cut(pair, "="); pair != "" && decodeOnce(name) != ticketParam {
			keep = append(keep, pair)
		}
	}
	return strings.Join(keep, "&")
}

// redeemTicket takes a ticket (once), sets the tools cookie for the panel
// session that asked for it, and sends the browser on to the same address
// without the ticket, so it stays out of the page's address.
func (s *Server) redeemTicket(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	values := r.URL.Query()[ticketParam]
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) || len(values) != 1 {
		toolsPage(w, http.StatusBadRequest, toolsExpired)
		return
	}
	now := s.now()
	s.ports.mu.Lock()
	t, ok := s.ports.tickets[hashSecret(values[0])]
	delete(s.ports.tickets, hashSecret(values[0])) // once, whatever follows
	s.ports.mu.Unlock()
	if !ok || !now.Before(t.expires) {
		toolsPage(w, http.StatusForbidden, toolsExpired)
		return
	}
	if _, err := s.store.ValidSession(r.Context(), t.session, now); err != nil {
		toolsPage(w, http.StatusForbidden, toolsSignedOut)
		return
	}
	token := base64.RawURLEncoding.EncodeToString(secure.Bytes(32))
	s.ports.mu.Lock()
	if s.ports.sessions == nil {
		s.ports.sessions = map[string]toolSession{}
	}
	for len(s.ports.sessions) >= maxToolSessions { // drop the oldest
		oldest, at := "", now
		for k, v := range s.ports.sessions {
			if v.created.Before(at) || oldest == "" {
				oldest, at = k, v.created
			}
		}
		delete(s.ports.sessions, oldest)
	}
	s.ports.sessions[hashSecret(token)] = toolSession{session: t.session, created: now}
	s.ports.mu.Unlock()
	http.SetCookie(w, s.toolsCookie(token, 0))
	loc := r.URL.EscapedPath()
	if q := withoutTicket(r.URL.RawQuery); q != "" {
		loc += "?" + q
	}
	http.Redirect(w, r, loc, http.StatusSeeOther)
}

// toolsAuthed returns who sent a request to the tools port: the panel
// session behind its tools cookie, if both are still valid. Every
// nefo_tools cookie the browser sent is tried (at most four), so a cookie
// that a script set with a narrower path cannot hide the real one.
func (s *Server) toolsAuthed(r *http.Request) (*authed, error) {
	err := errNoSession
	tried := 0
	for _, c := range r.Cookies() {
		if c.Name != toolsCookie || c.Value == "" {
			continue
		}
		if tried++; tried > 4 {
			break
		}
		key := hashSecret(c.Value)
		s.ports.mu.Lock()
		ts, ok := s.ports.sessions[key]
		s.ports.mu.Unlock()
		if !ok {
			continue
		}
		sess, serr := s.store.ValidSession(r.Context(), ts.session, s.now())
		if errors.Is(serr, store.ErrNotFound) { // the panel session ended
			s.ports.mu.Lock()
			delete(s.ports.sessions, key)
			s.ports.mu.Unlock()
			err = serr
			continue
		}
		if serr != nil {
			return nil, serr
		}
		u, err := s.store.UserByID(r.Context(), sess.UserID)
		if err != nil {
			return nil, err
		}
		return &authed{user: u, tokenHash: ts.session}, nil
	}
	return nil, err
}

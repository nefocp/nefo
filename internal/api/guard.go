package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nefocp/nefo/internal/geoip"
	"github.com/nefocp/nefo/internal/hosting"
	"github.com/nefocp/nefo/internal/jobs"
	"github.com/nefocp/nefo/internal/malware"
	"github.com/nefocp/nefo/internal/seccheck"
	"github.com/nefocp/nefo/internal/security"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

// The server-wide protections of the Firewall & SSH page (agent guard):
// fail2ban jails for the websites, country blocking for the whole server,
// port forwarding, and the malware scan schedule of the websites' Malware
// scan tab. Their settings are JSON values in the settings table.
const (
	webJailsKey      = "fail2ban_web"
	countryBlockKey  = "country_block"
	forwardsKey      = "port_forwards"
	malwareSchedKey  = "malware_schedule"
	malwareStateKey  = "malware_schedule_state"
	maxAlertFindings = 30
)

// guardRoutes registers the routes (server.go calls it).
func (s *Server) guardRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/security/fail2ban/web", s.requireAuth(s.handleGetWebJails))
	mux.Handle("PUT /api/security/fail2ban/web", s.requireAuth(s.handleSetWebJails))
	mux.Handle("GET /api/security/country", s.requireAuth(s.handleGetCountryBlock))
	mux.Handle("POST /api/security/country/preview", s.requireAuth(s.handleCountryPreview))
	mux.Handle("PUT /api/security/country", s.requireAuth(s.handleSetCountryBlock))
	mux.Handle("GET /api/security/forwards", s.requireAuth(s.handleListForwards))
	mux.Handle("POST /api/security/forwards", s.requireAuth(s.handleAddForward))
	mux.Handle("DELETE /api/security/forwards/{id}", s.requireAuth(s.handleDeleteForward))
	mux.Handle("GET /api/malware/schedule", s.requireAuth(s.handleGetMalwareSchedule))
	mux.Handle("PUT /api/malware/schedule", s.requireAuth(s.handleSetMalwareSchedule))
	mux.Handle("POST /api/malware/schedule/run", s.requireAuth(s.handleRunMalwareSchedule))
}

// guardStartup wires the security manager to the settings (server.go's New).
func (s *Server) guardStartup() {
	s.security.SetDataDir(s.cfg.DataDir)
	s.security.SetWebJailSource(func(ctx context.Context) (security.WebJails, []string, []string) {
		return s.webJailSettings(ctx), s.hosting.AccessLogFiles(), s.hosting.CloudflarePrefixes()
	})
	s.security.SetForwardSource(s.forwards)
}

// guardRefresh brings the country block and the port forwards up to date
// at start (RefreshConfig), in the background: the country block follows
// the SSH and tools ports and the country data, the forwards' files this
// version's.
func (s *Server) guardRefresh(ctx context.Context) {
	go func() {
		s.refreshCountryBlock(ctx)
		if fs := s.forwards(ctx); len(fs) > 0 {
			if err := s.security.ApplyForwards(ctx, fs); err != nil {
				s.log.Warn("port forwarding", "err", err)
			}
		}
	}()
}

// guardMaintenance runs from the hourly maintenance loop: the website
// jails follow the websites' logs, the country data its monthly edition.
func (s *Server) guardMaintenance(ctx context.Context) {
	if changed, err := s.security.RefreshFail2ban(ctx); err != nil && ctx.Err() == nil {
		s.log.Warn("refresh fail2ban configuration", "err", err)
	} else if changed {
		s.log.Info("updated the fail2ban jails")
	}
	if cb := s.countryBlockSettings(ctx); cb.On() && s.hosting.RefreshGeoCSV(ctx) {
		go s.refreshCountryBlock(ctx)
	}
}

// guardTick runs from the scheduler's minute tick (RunScheduler): the
// malware scan schedule, and the website jails following the websites.
func (s *Server) guardTick(ctx context.Context) {
	s.scheduledMalwareScan(ctx)
	if changed, err := s.security.RefreshWebJails(ctx); err != nil && ctx.Err() == nil {
		s.log.Warn("website jails", "err", err)
	} else if changed {
		s.log.Info("the website jails follow the websites' logs")
	}
}

func (s *Server) jsonSetting(ctx context.Context, key string, v any) {
	if raw, err := s.store.Setting(ctx, key); err == nil && raw != "" {
		if err := json.Unmarshal([]byte(raw), v); err != nil {
			s.log.Warn("setting", "key", key, "err", err)
		}
	}
}

func (s *Server) setJSONSetting(ctx context.Context, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.store.SetSetting(ctx, key, string(b))
}

// ---- fail2ban jails for the websites ----

func (s *Server) webJailSettings(ctx context.Context) security.WebJails {
	cfg := security.DefaultWebJails()
	s.jsonSetting(ctx, webJailsKey, &cfg)
	if c, err := cfg.Check(); err == nil {
		return c
	}
	return cfg
}

func (s *Server) handleGetWebJails(w http.ResponseWriter, r *http.Request, a *authed) {
	ctx := r.Context()
	cfg := s.webJailSettings(ctx)
	cf, _ := s.hosting.CloudflareSites(ctx)
	st := s.security.Fail2banJails(ctx)
	writeJSON(w, http.StatusOK, map[string]any{
		"settings":         cfg,
		"defaults":         security.DefaultWebJails(),
		"logs":             len(s.hosting.AccessLogFiles()),
		"web_server":       s.hosting.WebServer(),
		"cloudflare_sites": cf,
		"your_ip":          clientIP(r),
		"your_ip_ignored":  cfg.Ignored(clientIP(r)),
		"installed":        st.Installed,
		"running":          st.Running,
		"nft":              security.NftInstalled(),
	})
}

func (s *Server) handleSetWebJails(w http.ResponseWriter, r *http.Request, a *authed) {
	var req security.WebJails
	if !decodeJSON(w, r, &req) {
		return
	}
	cfg, err := req.Check()
	if err != nil {
		s.opError(w, r, err)
		return
	}
	ctx := r.Context()
	if !s.security.Fail2banJails(ctx).Installed {
		s.opError(w, r, usererr.New("fail2ban_not_installed"))
		return
	}
	old := s.webJailSettings(ctx)
	user, ip := a.user.Username, clientIP(r)
	apply := func(ctx context.Context) error {
		if err := s.applyWebJails(ctx, cfg, old); err != nil {
			return err
		}
		s.audit(ctx, user, "fail2ban_web_changed", ip, webJailsDetail(cfg))
		return nil
	}
	if cfg.AnyOn() && !security.NftInstalled() {
		// fail2ban's default ban action runs nft on current systems
		// (Debian 13, Ubuntu 24.04), and older panels installed it without.
		job, err := s.jobs.Start("fail2ban_web", "", 20*time.Minute, func(ctx context.Context, j *jobs.Job) error {
			if err := s.security.InstallNft(ctx, j); err != nil {
				return err
			}
			j.Logf("Writing the website jails and reloading fail2ban")
			return apply(ctx)
		})
		if err != nil {
			s.opError(w, r, err)
			return
		}
		writeJSON(w, http.StatusAccepted, job.Snapshot())
		return
	}
	if err := apply(ctx); err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// applyWebJails saves checked website jail settings and reloads fail2ban;
// when fail2ban refuses them, it goes back to old.
func (s *Server) applyWebJails(ctx context.Context, cfg, old security.WebJails) error {
	if err := s.setJSONSetting(ctx, webJailsKey, cfg); err != nil {
		return err
	}
	if err := s.security.ApplyFail2ban(ctx); err != nil {
		// Back to what worked.
		s.setJSONSetting(context.WithoutCancel(ctx), webJailsKey, old)
		s.security.ApplyFail2ban(context.WithoutCancel(ctx))
		return err
	}
	return nil
}

func webJailsDetail(cfg security.WebJails) string {
	var on []string
	for name, j := range map[string]security.JailSettings{security.JailWordPress: cfg.WordPress, security.JailScan: cfg.Scan, security.JailAuth: cfg.Auth} {
		if j.On {
			on = append(on, name)
		}
	}
	slices.Sort(on)
	if len(on) == 0 {
		return "website jails off"
	}
	return strings.Join(on, ", ")
}

// ---- server-wide country blocking ----

func (s *Server) countryBlockSettings(ctx context.Context) security.CountryBlock {
	var cb security.CountryBlock
	s.jsonSetting(ctx, countryBlockKey, &cb)
	if c, err := security.CheckCountryBlock(cb); err == nil {
		return c
	}
	return cb
}

// guardFacts reads, for the security check, whether country blocking that
// is on is loaded in the kernel, and where the port forwards lead.
func (s *Server) guardFacts(ctx context.Context) func(*seccheck.Facts) {
	g := &seccheck.Guard{CountryOn: s.countryBlockSettings(ctx).On(), Forwards: s.forwards(ctx)}
	if g.CountryOn {
		g.CountryLoaded, _ = s.security.CountryLoaded(ctx)
	}
	return func(f *seccheck.Facts) { f.Guard = g }
}

func (s *Server) handleGetCountryBlock(w http.ResponseWriter, r *http.Request, a *authed) {
	ctx := r.Context()
	cb := s.countryBlockSettings(ctx)
	loaded, dropped := s.security.CountryLoaded(ctx)
	writeJSON(w, http.StatusOK, map[string]any{
		"settings":        cb,
		"loaded":          loaded,
		"dropped":         dropped,
		"data":            s.hosting.GeoCSV(),
		"ports":           s.security.CountryPortsFor(ctx, cb),
		"guard_ports":     s.security.GuardPorts(ctx),
		"your_ip":         clientIP(r),
		"nft":             security.NftInstalled(),
		"max_ranges":      200000,
		"attribution":     geoip.Attribution,
		"attribution_url": geoip.AttributionURL,
		"license":         geoip.License,
	})
}

// countryPlan is what a country block would load and whom it would cut.
type countryPlan struct {
	Ranges      security.Ranges       `json:"-"`
	Month       string                `json:"month"`
	Count       int                   `json:"ranges"`
	Memory      int64                 `json:"memory"`
	YourIP      string                `json:"your_ip"`
	YourCountry string                `json:"your_country"`
	Lockout     string                `json:"lockout"` // the guard's refusal, "" when none
	Sessions    []security.Session    `json:"sessions"`
	Ports       security.CountryPorts `json:"ports"`
	TooLarge    bool                  `json:"too_large"`
}

// planCountry checks settings that block something against the country
// data, the administrator's address and the open sessions.
func (s *Server) planCountry(ctx context.Context, cb security.CountryBlock, client string) (*countryPlan, error) {
	if err := s.hosting.EnsureGeoCSV(ctx); err != nil {
		return nil, err
	}
	sessions := s.security.Sessions(ctx)
	var addrs []netip.Addr
	ca, _ := netip.ParseAddr(client)
	ca = ca.Unmap()
	if ca.IsValid() {
		addrs = append(addrs, ca)
	}
	for _, se := range sessions {
		if a, err := netip.ParseAddr(se.Addr); err == nil {
			addrs = append(addrs, a)
		}
	}
	v4, v6, cc, month, err := s.hosting.ServerGeo(ctx, cb.Countries, addrs)
	if err != nil {
		return nil, err
	}
	// Private and other reserved addresses have no country, whatever the
	// data says.
	country := func(a netip.Addr) string {
		if !a.IsValid() || security.Reserved(a) {
			return ""
		}
		return cc[a]
	}
	for i := range sessions {
		if a, err := netip.ParseAddr(sessions[i].Addr); err == nil {
			sessions[i].Country = country(a)
		}
	}
	p := &countryPlan{Ranges: security.Ranges{V4: security.MergeRanges(v4), V6: security.MergeRanges(v6)}, Month: month,
		YourIP: client, YourCountry: country(ca), Sessions: sessions, Ports: s.security.CountryPortsFor(ctx, cb)}
	p.Count = p.Ranges.Count()
	p.Memory = security.CountryMemory(p.Count)
	p.TooLarge = p.Count > 200000
	var ue *usererr.Error
	if err := s.security.CountryGuard(ctx, cb, ca, p.YourCountry, p.Sessions); errors.As(err, &ue) {
		p.Lockout = ue.Detail
	} else if err != nil {
		return nil, err
	}
	return p, nil
}

func (s *Server) handleCountryPreview(w http.ResponseWriter, r *http.Request, a *authed) {
	var req security.CountryBlock
	if !decodeJSON(w, r, &req) {
		return
	}
	cb, err := security.CheckCountryBlock(req)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	if !cb.On() {
		writeJSON(w, http.StatusOK, &countryPlan{Sessions: []security.Session{}, YourIP: clientIP(r)})
		return
	}
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(3 * time.Minute))
	p, err := s.planCountry(r.Context(), cb, clientIP(r))
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleSetCountryBlock(w http.ResponseWriter, r *http.Request, a *authed) {
	var req security.CountryBlock
	if !decodeJSON(w, r, &req) {
		return
	}
	cb, err := security.CheckCountryBlock(req)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	ctx := r.Context()
	user, ip := a.user.Username, clientIP(r)
	if !cb.On() {
		if err := s.security.RemoveCountryBlock(ctx, nil); err != nil {
			s.opError(w, r, err)
			return
		}
		if err := s.setJSONSetting(ctx, countryBlockKey, cb); err != nil {
			s.opError(w, r, err)
			return
		}
		s.audit(ctx, user, "country_block_changed", ip, "off")
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(3 * time.Minute))
	p, err := s.planCountry(ctx, cb, ip)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	if p.Lockout != "" {
		s.opError(w, r, usererr.New("country_locks_out", p.Lockout))
		return
	}
	if p.TooLarge {
		s.opError(w, r, usererr.New("country_too_large", strconv.Itoa(p.Count)))
		return
	}
	detail := cb.Mode + " " + strings.Join(cb.Countries, " ")
	job, err := s.jobs.Start("country_block", "", 20*time.Minute, func(ctx context.Context, j *jobs.Job) error {
		if err := s.security.InstallNft(ctx, j); err != nil {
			return err
		}
		j.Logf("%d address ranges, about %d MB of kernel memory", p.Count, (p.Memory+(1<<20)-1)>>20)
		if err := s.security.ApplyCountryBlock(ctx, cb, p.Ranges, p.Month, j); err != nil {
			return err
		}
		if err := s.setJSONSetting(ctx, countryBlockKey, cb); err != nil {
			return err
		}
		s.audit(ctx, user, "country_block_changed", ip, detail)
		return nil
	})
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job.Snapshot())
}

// refreshCountryBlock loads the country block again from the stored
// settings and data, when it is on: the file is rewritten and loaded only if
// it changed (new data, another SSH or tools port, a forward to a covered
// port) or the table is missing.
func (s *Server) refreshCountryBlock(ctx context.Context) error {
	cb := s.countryBlockSettings(ctx)
	if !cb.On() {
		return nil
	}
	v4, v6, _, month, err := s.hosting.ServerGeo(ctx, cb.Countries, nil)
	if err == nil {
		r := security.Ranges{V4: security.MergeRanges(v4), V6: security.MergeRanges(v6)}
		err = s.security.ApplyCountryBlock(ctx, cb, r, month, slogLines{s, "country blocking"})
	}
	if err != nil {
		s.log.Warn("country blocking", "err", err)
	}
	return err
}

// slogLines is a job logger that writes to the panel's log.
type slogLines struct {
	s      *Server
	prefix string
}

func (l slogLines) Write(p []byte) (int, error) { return len(p), nil }
func (l slogLines) Logf(format string, args ...any) {
	l.s.log.Info(l.prefix + ": " + fmt.Sprintf(format, args...))
}

// ---- port forwarding ----

func (s *Server) forwards(ctx context.Context) []security.Forward {
	fs := []security.Forward{}
	s.jsonSetting(ctx, forwardsKey, &fs)
	return fs
}

// ownAddr reports whether an address is one of this server's.
func ownAddr(a netip.Addr) bool {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, x := range addrs {
		if n, ok := x.(*net.IPNet); ok {
			if b, ok := netip.AddrFromSlice(n.IP); ok && b.Unmap() == a {
				return true
			}
		}
	}
	return false
}

func (s *Server) handleListForwards(w http.ResponseWriter, r *http.Request, a *authed) {
	ctx := r.Context()
	fw := s.security.Firewall(ctx)
	loaded, on := false, false
	fs := s.forwards(ctx)
	if fw.Installed && len(fs) > 0 {
		loaded, on = s.security.ForwardsActive(ctx)
	} else {
		on = fw.Active
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"forwards":      fs,
		"ufw_installed": fw.Installed,
		"ufw_active":    on,
		"loaded":        loaded,
	})
}

func (s *Server) handleAddForward(w http.ResponseWriter, r *http.Request, a *authed) {
	var req struct {
		security.Forward
		Confirm bool `json:"confirm"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	if !s.security.Firewall(ctx).Installed {
		s.opError(w, r, usererr.New("ufw_missing"))
		return
	}
	fs := s.forwards(ctx)
	f, warn, err := s.security.CheckForward(ctx, req.Forward, fs, ownAddr)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	if len(warn) > 0 && !req.Confirm {
		writeJSON(w, http.StatusOK, map[string]any{"added": false, "warnings": warn, "forward": f,
			"service": security.ServiceName(f.ToPort)})
		return
	}
	if f, err = s.addForward(ctx, fs, f); err != nil {
		s.opError(w, r, err)
		return
	}
	s.audit(ctx, a.user.Username, "port_forward_added", clientIP(r), forwardDetail(f))
	writeJSON(w, http.StatusOK, map[string]any{"added": true, "forward": f})
}

// addForward stores a checked forward (CheckForward) after the forwards
// there are, with the next ID, and loads them; when that fails, it goes
// back to fs.
func (s *Server) addForward(ctx context.Context, fs []security.Forward, f security.Forward) (security.Forward, error) {
	for _, e := range fs {
		f.ID = max(f.ID, e.ID)
	}
	f.ID++
	next := append(slices.Clone(fs), f)
	// Stored first, so that the country block covers the new port (when it
	// forwards to a covered one) before the forward is loaded: a blocked
	// country never gets in through it, not even for a moment.
	if err := s.setJSONSetting(ctx, forwardsKey, next); err != nil {
		return f, err
	}
	bg := context.WithoutCancel(ctx)
	err := s.refreshCountryBlock(bg)
	if err == nil {
		err = s.security.ApplyForwards(bg, next)
	}
	if err != nil {
		s.setJSONSetting(bg, forwardsKey, fs)
		s.security.ApplyForwards(bg, fs)
		s.refreshCountryBlock(bg)
		return f, err
	}
	return f, nil
}

func forwardDetail(f security.Forward) string {
	to := "this server"
	if f.ToAddr != "" {
		to = f.ToAddr
	}
	return fmt.Sprintf("%d/%s → %s:%d", f.Port, f.Proto, to, f.ToPort)
}

func (s *Server) handleDeleteForward(w http.ResponseWriter, r *http.Request, a *authed) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	ctx := r.Context()
	fs := s.forwards(ctx)
	i := slices.IndexFunc(fs, func(f security.Forward) bool { return f.ID == id })
	if i < 0 {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	gone := fs[i]
	next := slices.Delete(slices.Clone(fs), i, i+1)
	if err := s.security.ApplyForwards(ctx, next); err != nil {
		s.opError(w, r, err)
		return
	}
	if err := s.setJSONSetting(ctx, forwardsKey, next); err != nil {
		s.opError(w, r, err)
		return
	}
	s.audit(ctx, a.user.Username, "port_forward_removed", clientIP(r), forwardDetail(gone))
	go s.refreshCountryBlock(context.WithoutCancel(ctx))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- the malware scan schedule ----

// malwareSchedule is the schedule of the scan of every website.
type malwareSchedule struct {
	On        bool   `json:"on"`
	Frequency string `json:"frequency"` // daily or weekly
	Weekday   int    `json:"weekday"`   // 0 = Sunday
	Hour      int    `json:"hour"`      // server time
	ClamAV    bool   `json:"clamav"`
	Alert     bool   `json:"alert"`
}

func defaultMalwareSchedule() malwareSchedule {
	return malwareSchedule{Frequency: "weekly", Weekday: 0, Hour: 3, Alert: true}
}

// malwareFound is a new finding, for the alert and the page.
type malwareFound struct {
	Domain   string `json:"domain"`
	Path     string `json:"path"`
	Rule     string `json:"rule"`
	Name     string `json:"name"`
	Severity string `json:"severity"`
}

// malwareState is the latest round of the schedule.
type malwareState struct {
	Slot     time.Time      `json:"slot"`    // the scheduled time it ran for
	Started  time.Time      `json:"started"` // when it started
	Finished time.Time      `json:"finished,omitempty"`
	Sites    int            `json:"sites"`
	Scanned  int            `json:"scanned"`
	New      int            `json:"new"`
	Found    []malwareFound `json:"found"`
	// Paused: the server was busy; the round goes on an hour later, every
	// hour on the day it started. Stopped: that day ended first, the
	// websites left wait for the next scheduled time.
	Paused   string    `json:"paused,omitempty"`
	PausedAt time.Time `json:"paused_at,omitempty"`
	Stopped  bool      `json:"stopped,omitempty"`
	Error    string    `json:"error,omitempty"`
}

var malwareRunning atomic.Bool

func (s *Server) malwareSchedule(ctx context.Context) malwareSchedule {
	ms := defaultMalwareSchedule()
	s.jsonSetting(ctx, malwareSchedKey, &ms)
	return ms
}

// malwareSlot is the latest scheduled time at or before now.
func malwareSlot(ms malwareSchedule, now time.Time) time.Time {
	t := time.Date(now.Year(), now.Month(), now.Day(), ms.Hour, 0, 0, 0, now.Location())
	if ms.Frequency == "daily" {
		if t.After(now) {
			t = t.AddDate(0, 0, -1)
		}
		return t
	}
	t = t.AddDate(0, 0, -((int(now.Weekday()) - ms.Weekday + 7) % 7))
	if t.After(now) {
		t = t.AddDate(0, 0, -7)
	}
	return t
}

// malwareNext is the next scheduled time after now.
func malwareNext(ms malwareSchedule, now time.Time) time.Time {
	if ms.Frequency == "daily" {
		return malwareSlot(ms, now).AddDate(0, 0, 1)
	}
	return malwareSlot(ms, now).AddDate(0, 0, 7)
}

func (s *Server) handleGetMalwareSchedule(w http.ResponseWriter, r *http.Request, a *authed) {
	ctx := r.Context()
	ms := s.malwareSchedule(ctx)
	var st malwareState
	s.jsonSetting(ctx, malwareStateKey, &st)
	if st.Found == nil {
		st.Found = []malwareFound{}
	}
	var next *time.Time
	if ms.On {
		n := malwareNext(ms, time.Now())
		next = &n
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"settings":         ms,
		"last":             st,
		"running":          malwareRunning.Load(),
		"next":             next,
		"clamav_installed": s.hosting.ClamAVInstalled(),
	})
}

func (s *Server) handleSetMalwareSchedule(w http.ResponseWriter, r *http.Request, a *authed) {
	var req malwareSchedule
	if !decodeJSON(w, r, &req) {
		return
	}
	if (req.Frequency != "daily" && req.Frequency != "weekly") || req.Weekday < 0 || req.Weekday > 6 || req.Hour < 0 || req.Hour > 23 {
		s.opError(w, r, usererr.New("invalid_scan_schedule"))
		return
	}
	ctx := r.Context()
	if err := s.saveMalwareSchedule(ctx, req); err != nil {
		s.opError(w, r, err)
		return
	}
	detail := "off"
	if req.On {
		detail = fmt.Sprintf("%s %d %02d:00", req.Frequency, req.Weekday, req.Hour)
	}
	s.audit(ctx, a.user.Username, "malware_schedule_changed", clientIP(r), detail)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// saveMalwareSchedule stores a checked schedule.
func (s *Server) saveMalwareSchedule(ctx context.Context, req malwareSchedule) error {
	old := s.malwareSchedule(ctx)
	if err := s.setJSONSetting(ctx, malwareSchedKey, req); err != nil {
		return err
	}
	if req.On && (!old.On || old.Frequency != req.Frequency || old.Weekday != req.Weekday || old.Hour != req.Hour) {
		// A new schedule starts at its next time, not at the one just past.
		var st malwareState
		s.jsonSetting(ctx, malwareStateKey, &st)
		if slot := malwareSlot(req, time.Now()); st.Slot.Before(slot) {
			st.Slot = slot
			s.setJSONSetting(ctx, malwareStateKey, st)
		}
	}
	return nil
}

func (s *Server) handleRunMalwareSchedule(w http.ResponseWriter, r *http.Request, a *authed) {
	if !s.hosting.Supported() {
		s.opError(w, r, hosting.ErrUnsupported)
		return
	}
	if !malwareRunning.CompareAndSwap(false, true) {
		writeError(w, http.StatusConflict, "busy")
		return
	}
	ctx := context.WithoutCancel(r.Context())
	st := malwareState{Slot: time.Now(), Started: time.Now(), Found: []malwareFound{}}
	s.setJSONSetting(ctx, malwareStateKey, st)
	s.audit(ctx, a.user.Username, "malware_scan_all_started", clientIP(r), "")
	// Not tied to the request: the round goes on after the answer.
	go s.malwareRound(context.Background(), st)
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

// scheduledMalwareScan starts the round that is due, or goes on with one
// that paused an hour ago or was cut by a restart, from the scheduler's
// minute tick (RunScheduler).
func (s *Server) scheduledMalwareScan(ctx context.Context) {
	ms := s.malwareSchedule(ctx)
	if !ms.On || malwareRunning.Load() || !s.hosting.Supported() {
		return
	}
	var old malwareState
	s.jsonSetting(ctx, malwareStateKey, &old)
	st, ok := malwareDue(ms, old, time.Now())
	if st.Stopped && !old.Stopped {
		// A paused round with no hour left on its day: the findings so far
		// are reported now.
		s.setJSONSetting(ctx, malwareStateKey, st)
		s.malwareReport(ctx, ms, st)
		return
	}
	if !ok || !malwareRunning.CompareAndSwap(false, true) {
		return
	}
	s.setJSONSetting(ctx, malwareStateKey, st)
	go s.malwareRound(ctx, st)
}

// malwareDue decides whether a round runs now: a new one when the latest
// scheduled time has no round yet, or the latest one again when it did not
// finish, on the day it started: at once after a restart cut it, every hour
// while the server is busy. A paused round with no hour left on that day
// stops (Stopped, not due): its websites wait for the next scheduled time.
func malwareDue(ms malwareSchedule, st malwareState, now time.Time) (malwareState, bool) {
	if !ms.On {
		return st, false
	}
	if slot := malwareSlot(ms, now); st.Slot.Before(slot) {
		return malwareState{Slot: slot, Started: now, Found: []malwareFound{}}, true
	}
	if !st.Finished.IsZero() || st.Started.IsZero() || st.Stopped {
		return st, false
	}
	if st.Paused == "" {
		return st, sameDay(st.Started, now)
	}
	if !sameDay(st.Started, st.PausedAt.Add(time.Hour)) || !sameDay(st.Started, now) {
		st.Stopped = true
		return st, false
	}
	return st, now.Sub(st.PausedAt) >= time.Hour
}

// sameDay reports whether a falls on b's calendar day, in b's time zone.
func sameDay(a, b time.Time) bool {
	ay, am, ad := a.In(b.Location()).Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

// malwareRound scans the websites not scanned since the round started, one
// at a time at low priority; when the server is busy it waits, then pauses
// until the next hour. New findings are sent as one alert at the end.
func (s *Server) malwareRound(ctx context.Context, st malwareState) {
	defer malwareRunning.Store(false)
	save := func() {
		if err := s.setJSONSetting(context.WithoutCancel(ctx), malwareStateKey, st); err != nil {
			s.log.Warn("malware schedule", "err", err)
		}
	}
	ms := s.malwareSchedule(ctx)
	sites, err := s.store.ListSites(ctx)
	if err != nil {
		st.Error = err.Error()
		save()
		return
	}
	todo := []*store.Site{}
	for _, site := range sites {
		if s.hosting.SiteHasFiles(site) {
			todo = append(todo, site)
		}
	}
	st.Sites, st.Paused, st.Error = len(todo), "", ""
	save()
	for _, site := range todo {
		if ctx.Err() != nil {
			return
		}
		if sc, err := s.store.MalwareScan(ctx, site.ID); err == nil && !sc.FinishedAt.Before(st.Started) {
			continue // scanned in this round already (before a pause)
		}
		if why := s.waitNotBusy(ctx); why != "" {
			st.Paused, st.PausedAt = why, time.Now()
			save()
			s.log.Info("scheduled malware scan paused: the server is busy", "why", why)
			return
		}
		found, err := s.hosting.ScanSiteScheduled(ctx, site.ID, ms.ClamAV, nopLogger{})
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.log.Warn("scheduled malware scan", "site", site.Domain, "err", err)
			continue
		}
		st.Scanned++
		st.New += len(found)
		for _, f := range found {
			if len(st.Found) < maxAlertFindings {
				st.Found = append(st.Found, malwareFound{Domain: site.Domain, Path: f.Path, Rule: f.Rule, Name: f.Name, Severity: f.Severity})
			}
		}
		save()
	}
	st.Finished, st.Paused = time.Now(), ""
	save()
	s.malwareReport(ctx, ms, st)
}

// malwareReport records a round that finished or stopped, and sends its new
// findings as one alert.
func (s *Server) malwareReport(ctx context.Context, ms malwareSchedule, st malwareState) {
	detail := fmt.Sprintf("%d websites, %d new findings", st.Scanned, st.New)
	if st.Stopped {
		detail = fmt.Sprintf("%d of %d websites, %d new findings; stopped, the server stayed busy", st.Scanned, st.Sites, st.New)
	}
	s.audit(ctx, "system", "malware_scheduled_scan", "", detail)
	if st.New > 0 && ms.Alert {
		s.monitor.Notify(ctx, malwareAlert(st))
	}
}

// waitNotBusy waits, up to 15 minutes, while the server is busy (load at
// least one per CPU, or under 150 MB of memory free), and returns why it
// is still busy then ("" when it is not).
func (s *Server) waitNotBusy(ctx context.Context) string {
	for i := 0; ; i++ {
		why := hosting.ServerBusy()
		if why == "" || i == 15 {
			return why
		}
		select {
		case <-ctx.Done():
			return "stopped"
		case <-time.After(malwareBusyWait):
		}
	}
}

// malwareBusyWait is how long a busy server is waited for, per try.
var malwareBusyWait = time.Minute

// malwareAlert is the alert text for new findings.
func malwareAlert(st malwareState) string {
	var b strings.Builder
	fmt.Fprintf(&b, "🦠 The scheduled malware scan found %d new suspicious file(s):", st.New)
	for _, f := range st.Found {
		fmt.Fprintf(&b, "\n- [%s] %s: %s (%s)", malwareSeverity(f.Severity), f.Domain, f.Path, f.Name)
	}
	if st.New > len(st.Found) {
		fmt.Fprintf(&b, "\n… and %d more", st.New-len(st.Found))
	}
	if st.Stopped {
		fmt.Fprintf(&b, "\nThe server stayed busy: %d of %d websites were scanned, the others wait for the next scheduled time.", st.Scanned, st.Sites)
	}
	b.WriteString("\nReview them in Websites → (website) → Malware scan. Nothing was quarantined.")
	return b.String()
}

func malwareSeverity(s string) string {
	if s == malware.Medium {
		return "check"
	}
	return s
}

// nopLogger drops a scan's progress lines (scheduled scans log their
// result to the panel's log and the activity log).
type nopLogger struct{}

func (nopLogger) Write(p []byte) (int, error) { return len(p), nil }
func (nopLogger) Logf(string, ...any)         {}

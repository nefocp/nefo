package monitor

// Domain expiry alerts: once a day, the registration expiry of each
// website's registrable domain (example.com for shop.example.com) is looked
// up by RDAP (package rdap), one domain a minute at most, and an alert is
// sent 30, 14, 7 and 1 days before it. Off by default: the lookups send the
// domain names to the registries' RDAP servers.

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/publicsuffix"

	"github.com/nefocp/nefo/internal/rdap"
	"github.com/nefocp/nefo/internal/store"
)

const (
	domainEvery      = 24 * time.Hour      // each domain is looked up again after this…
	domainJitter     = time.Hour           // …plus up to this, by its name, so the lookups drift apart
	domainRetry      = 6 * time.Hour       // after a failed lookup
	bootstrapEvery   = 30 * 24 * time.Hour // IANA's bootstrap file is downloaded again after this
	bootstrapRetry   = 6 * time.Hour       // after a failed download
	domainAlertsEach = time.Hour           // the alerts are checked this often
	bootstrapKey     = "rdap_bootstrap"
)

// expiryLevels are the alerts before a domain expires, in days; one more,
// expiredLevel, goes when it has expired.
var expiryLevels = []int{30, 14, 7, 1}

// expiredLevel is the level of a domain that has expired: below every other,
// so it comes after the 1-day alert and once only.
const expiredLevel = -1

// domainWatch is the in-memory part of the domain expiry alerts.
type domainWatch struct {
	client *rdap.Client

	mu        sync.Mutex
	boot      *rdap.Bootstrap
	bootAt    time.Time // when boot was downloaded
	bootTried time.Time // the last failed download
	alertedAt time.Time // the alerts were last checked
	// lookup replaces the bootstrap and the registry in tests.
	lookup func(ctx context.Context, domain string) (rdap.Domain, error)
}

func newDomainWatch(n hookNet) *domainWatch {
	return &domainWatch{client: &rdap.Client{HTTP: newRDAPClient(n)}}
}

// newRDAPClient is the webhooks' client (no local or metadata addresses,
// no proxy) that follows up to 3 redirects to https:// addresses, as some
// registries send.
func newRDAPClient(n hookNet) *http.Client {
	c := newHookClient(n)
	c.Timeout = 20 * time.Second
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 || req.URL.Scheme != "https" {
			return errors.New("redirect refused")
		}
		return nil
	}
	return c
}

// specialTLDs are names that are never registered (RFC 2606, 6761, 6762,
// 7686, 9476) or used inside private networks.
var specialTLDs = map[string]bool{"test": true, "localhost": true, "invalid": true, "example": true, "local": true,
	"onion": true, "internal": true, "arpa": true, "alt": true, "lan": true, "home": true, "corp": true, "localdomain": true}

// Registrable returns the domain registered at a registry for a website's
// name: example.com for www.example.com, example.co.uk for
// shop.example.co.uk. Names under a suffix that is not ICANN's (such as
// github.io or a dynamic DNS service: the website's owner doesn't register
// those), IP addresses and special-use names have none.
func Registrable(name string) (string, bool) {
	name = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
	name = strings.TrimPrefix(name, "*.")
	if name == "" || len(name) > 253 || net.ParseIP(name) != nil || !strings.Contains(name, ".") {
		return "", false
	}
	if specialTLDs[name[strings.LastIndexByte(name, '.')+1:]] {
		return "", false
	}
	suffix, icann := publicsuffix.PublicSuffix(name)
	if !icann || suffix == name {
		return "", false
	}
	reg, err := publicsuffix.EffectiveTLDPlusOne(name)
	if err != nil {
		return "", false
	}
	return reg, true
}

// watchedDomains returns the registrable domains of the websites that are
// not ignored, each with the websites' names that use it.
func (m *Monitor) watchedDomains(ctx context.Context) (map[string][]string, error) {
	sites, err := m.store.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	ignored, err := m.store.DomainIgnored(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, site := range sites {
		if ignored[site.ID] {
			continue
		}
		seen := map[string]bool{}
		for _, name := range site.Names() {
			if reg, ok := Registrable(name); ok && !seen[reg] {
				seen[reg] = true
				out[reg] = append(out[reg], site.Domain)
			}
		}
	}
	return out, nil
}

// jitter is a domain's own delay, up to domainJitter.
func jitter(domain string) time.Duration {
	h := fnv.New32a()
	h.Write([]byte(domain))
	return time.Duration(h.Sum32()%uint32(domainJitter/time.Minute)) * time.Minute
}

// dueDomain returns the domain to look up now, the one waiting longest, or
// "".
func dueDomain(watched map[string][]string, rows map[string]*store.DomainExpiry, now time.Time) string {
	best, bestAt := "", time.Time{}
	for d := range watched {
		r := rows[d]
		var at time.Time // when it is due
		switch {
		case r == nil || r.CheckedAt.IsZero():
		case r.Status == "error":
			at = r.CheckedAt.Add(domainRetry)
		default:
			at = r.CheckedAt.Add(domainEvery + jitter(d))
		}
		if at.After(now) {
			continue
		}
		if best == "" || at.Before(bestAt) || (at.Equal(bestAt) && d < best) {
			best, bestAt = d, at
		}
	}
	return best
}

// watchDomains does the minute's work of the domain expiry alerts: at most
// one lookup, and the alerts once an hour (and after each lookup). With
// the alerts off it does nothing, not even read the websites.
func (m *Monitor) watchDomains(ctx context.Context, now time.Time) {
	s, err := m.settings(ctx)
	if err != nil || !s.DomainExpiry {
		return
	}
	watched, err := m.watchedDomains(ctx)
	if err != nil {
		return
	}
	names := make([]string, 0, len(watched))
	for d := range watched {
		names = append(names, d)
	}
	if err := m.store.KeepDomainExpiries(ctx, names); err != nil {
		m.log.Warn("domain expiry: remove unused domains", "err", err)
		return
	}
	list, err := m.store.DomainExpiries(ctx)
	if err != nil {
		return
	}
	rows := map[string]*store.DomainExpiry{}
	for _, r := range list {
		rows[r.Domain] = r
	}
	looked := false
	if d := dueDomain(watched, rows, now); d != "" {
		r := rows[d]
		if r == nil {
			r = &store.DomainExpiry{Domain: d}
			rows[d] = r
		}
		m.lookupDomain(ctx, r, now)
		if err := m.store.SaveDomainExpiry(ctx, r); err != nil {
			m.log.Warn("domain expiry: save", "domain", d, "err", err)
		}
		looked = true
	}
	w := m.domains
	w.mu.Lock()
	due := looked || now.Sub(w.alertedAt) >= domainAlertsEach
	if due {
		w.alertedAt = now
	}
	w.mu.Unlock()
	if due && s.HasChannel() {
		for _, d := range names {
			if r := rows[d]; r != nil {
				m.domainAlert(ctx, s, r, watched[d], now)
			}
		}
	}
}

// lookupDomain asks the domain's registry and records the answer in r.
func (m *Monitor) lookupDomain(ctx context.Context, r *store.DomainExpiry, now time.Time) {
	d, err := m.domains.find(ctx, m, r.Domain, now)
	r.CheckedAt, r.Error = now, ""
	switch {
	case err == nil:
		r.Status, r.Expires = "ok", d.Expires
	case errors.Is(err, rdap.ErrNoRDAP):
		r.Status, r.Expires = "no_rdap", time.Time{}
	case errors.Is(err, rdap.ErrNotFound):
		r.Status, r.Expires = "not_found", time.Time{}
	case errors.Is(err, rdap.ErrNoDate):
		r.Status, r.Expires = "no_date", time.Time{}
	default:
		// The last known expiry stays, for the alerts and the website's page.
		r.Status, r.Error = "error", oneLine(err.Error(), 200)
		m.log.Info("domain expiry lookup failed", "domain", r.Domain, "err", err)
	}
}

// find looks a domain up through the bootstrap file and its registry.
func (w *domainWatch) find(ctx context.Context, m *Monitor, domain string, now time.Time) (rdap.Domain, error) {
	if w.lookup != nil {
		return w.lookup(ctx, domain)
	}
	boot, err := w.bootstrap(ctx, m, now)
	if err != nil {
		return rdap.Domain{}, err
	}
	base, err := boot.Server(domain)
	if err != nil {
		return rdap.Domain{}, err
	}
	return w.client.Lookup(ctx, base, domain)
}

// savedBootstrap is the bootstrap file as kept in the settings.
type savedBootstrap struct {
	At time.Time `json:"at"`
	rdap.Bootstrap
}

// bootstrap returns IANA's bootstrap file: kept in the settings and
// downloaded again after bootstrapEvery. A failed download keeps the old
// one, and is tried again after bootstrapRetry.
func (w *domainWatch) bootstrap(ctx context.Context, m *Monitor, now time.Time) (*rdap.Bootstrap, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.boot == nil {
		var sb savedBootstrap
		if m.loadJSON(ctx, bootstrapKey, &sb) && len(sb.Servers) > 0 {
			b := sb.Bootstrap
			w.boot, w.bootAt = &b, sb.At
		}
	}
	if (w.boot == nil || now.Sub(w.bootAt) >= bootstrapEvery) && now.Sub(w.bootTried) >= bootstrapRetry {
		b, err := w.client.FetchBootstrap(ctx)
		if err != nil {
			w.bootTried = now
			m.log.Info("download the RDAP bootstrap file", "err", err)
			if w.boot == nil {
				return nil, err
			}
		} else {
			w.boot, w.bootAt = b, now
			m.saveJSON(ctx, bootstrapKey, savedBootstrap{At: now, Bootstrap: *b})
		}
	}
	if w.boot == nil {
		return nil, errors.New("the RDAP bootstrap file is not downloaded yet")
	}
	return w.boot, nil
}

// daysLeft is the number of days until t, rounded up: 1 for t later
// today, 0 or less once it passed.
func daysLeft(now, t time.Time) int {
	d := t.Sub(now)
	if d <= 0 {
		return int(d / (24 * time.Hour))
	}
	return int((d + 24*time.Hour - 1) / (24 * time.Hour))
}

// expiryLevel is the alert level for days left: the smallest of
// expiryLevels that is at least days, expiredLevel once expired (0 days or
// fewer), 0 when more than 30. A level is sent once per expiry date (see
// domainAlert); a lower level than the last one sent goes too.
func expiryLevel(days int) int {
	if days <= 0 {
		return expiredLevel
	}
	level := 0
	for _, l := range expiryLevels {
		if days <= l {
			level = l
		}
	}
	return level
}

// domainAlert sends the alert a domain's expiry calls for, once per level.
func (m *Monitor) domainAlert(ctx context.Context, s Settings, r *store.DomainExpiry, sites []string, now time.Time) {
	if r.Expires.IsZero() {
		return
	}
	if !r.WarnedExpires.Equal(r.Expires) {
		r.WarnedLevel = 0 // a new expiry: renewed, or first seen
	}
	days := daysLeft(now, r.Expires)
	level := expiryLevel(days)
	if level == 0 || (r.WarnedLevel != 0 && level >= r.WarnedLevel) {
		return
	}
	r.WarnedLevel, r.WarnedExpires = level, r.Expires
	if err := m.store.SaveDomainExpiry(ctx, r); err != nil {
		m.log.Warn("domain expiry: save", "domain", r.Domain, "err", err)
		return
	}
	m.send(ctx, s, domainText(r.Domain, r.Expires, days, sites))
}

// domainText is the alert for a domain that expires in days.
func domainText(domain string, expires time.Time, days int, sites []string) string {
	date := expires.Format("2006-01-02")
	var text string
	switch {
	case days <= 0:
		text = fmt.Sprintf("📅 The domain %s expired on %s.", domain, date)
	case days == 1:
		text = fmt.Sprintf("📅 The domain %s expires in 1 day, on %s.", domain, date)
	default:
		text = fmt.Sprintf("📅 The domain %s expires in %d days, on %s.", domain, days, date)
	}
	var others []string
	for _, s := range sites {
		if s != domain {
			others = append(others, s)
		}
	}
	if len(others) > 0 {
		sort.Strings(others)
		if len(others) > 3 {
			others = append(others[:3], fmt.Sprintf("%d more", len(others)-3))
		}
		text += " Websites: " + strings.Join(others, ", ") + "."
	}
	return text + " Renew it at your registrar."
}

// SiteDomain is a website's registrable domain and what its registry said.
type SiteDomain struct {
	Domain    string     `json:"domain"`
	Status    string     `json:"status"` // "" (not looked up yet), ok, no_rdap, not_found, no_date, error
	Expires   *time.Time `json:"expires,omitempty"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
	Error     string     `json:"error,omitempty"`
}

// SiteDomains is the domain expiry of one website, for its overview.
type SiteDomains struct {
	Enabled bool         `json:"enabled"` // the alerts are on (Settings → Alerts)
	Ignored bool         `json:"ignored"` // this website's domains are not looked up
	Domains []SiteDomain `json:"domains"`
}

// SiteDomains returns the registrable domains of a website and their
// expiry.
func (m *Monitor) SiteDomains(ctx context.Context, site *store.Site) (SiteDomains, error) {
	s, err := m.settings(ctx)
	if err != nil {
		return SiteDomains{}, err
	}
	ignored, err := m.store.DomainIgnored(ctx)
	if err != nil {
		return SiteDomains{}, err
	}
	rows, err := m.store.DomainExpiries(ctx)
	if err != nil {
		return SiteDomains{}, err
	}
	byName := map[string]*store.DomainExpiry{}
	for _, r := range rows {
		byName[r.Domain] = r
	}
	out := SiteDomains{Enabled: s.DomainExpiry, Ignored: ignored[site.ID], Domains: []SiteDomain{}}
	seen := map[string]bool{}
	for _, name := range site.Names() {
		reg, ok := Registrable(name)
		if !ok || seen[reg] {
			continue
		}
		seen[reg] = true
		sd := SiteDomain{Domain: reg}
		if r := byName[reg]; r != nil {
			sd.Status, sd.Error = r.Status, r.Error
			if !r.Expires.IsZero() {
				t := r.Expires
				sd.Expires = &t
			}
			if !r.CheckedAt.IsZero() {
				t := r.CheckedAt
				sd.CheckedAt = &t
			}
		}
		out.Domains = append(out.Domains, sd)
	}
	return out, nil
}

// SetSiteDomainIgnored stops or starts the lookups of a website's domains.
func (m *Monitor) SetSiteDomainIgnored(ctx context.Context, siteID int64, ignore bool) error {
	return m.store.SetDomainIgnored(ctx, siteID, ignore)
}

// ExpiringDomains returns the looked-up domains that expire within days,
// soonest first, for the daily report.
func (m *Monitor) ExpiringDomains(ctx context.Context, now time.Time, days int) ([]Expiring, error) {
	rows, err := m.store.DomainExpiries(ctx)
	if err != nil {
		return nil, err
	}
	var out []Expiring
	for _, r := range rows {
		if r.Expires.IsZero() {
			continue
		}
		if d := daysLeft(now, r.Expires); d <= days {
			out = append(out, Expiring{Name: r.Domain, Days: d})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Days < out[j].Days })
	return out, nil
}

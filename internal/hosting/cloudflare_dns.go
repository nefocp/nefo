package hosting

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/nefocp/nefo/internal/dnsprov"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

// The DNS page: the zones of every DNS provider account (Settings → DNS
// providers), a zone's records, read and changed through its provider, and
// "point this website here", which writes the A and AAAA records of a
// site's names. Only the record types in EditableTypes can be changed; the
// others are listed read-only. Cloudflare's proxy and cache purge exist
// only for Cloudflare zones.

// The permissions a request needs, as Cloudflare's token editor names them.
// The UI shows the missing one when Cloudflare refuses the token.
const (
	permZoneRead = "Zone → Zone → Read"
	permDNSRead  = "Zone → DNS → Read"
	permDNSEdit  = "Zone → DNS → Edit"
	permPurge    = "Zone → Cache Purge → Purge"
)

// Limits on what the panel reads from and sends to the providers.
const (
	maxZones     = dnsprov.MaxZones
	maxRecords   = dnsprov.MaxRecords // records listed per zone; the page says when there are more
	maxPurgeURLs = 30                 // Cloudflare's limit per request on most plans
	maxTXT       = dnsprov.MaxTXT     // Cloudflare's limit on a TXT record's content
)

// EditableTypes are the record types the DNS page can create and change.
var EditableTypes = []string{"A", "AAAA", "CNAME", "TXT", "MX", "CAA"}

func editableType(t string) bool  { return slices.Contains(EditableTypes, t) }
func proxiableType(t string) bool { return t == "A" || t == "AAAA" || t == "CNAME" }

// cfIDRe matches Cloudflare's object identifiers.
var cfIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// hostLabelRe is one label of a DNS name. Underscores appear in names such
// as _dmarc and selector._domainkey.
var hostLabelRe = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?$`)

// DNSZone is a zone of a DNS provider account.
type DNSZone struct {
	ID     string `json:"id"` // "<account>-<the provider's zone ID>"
	Name   string `json:"name"`
	Status string `json:"status"` // active, pending, moved…
	Plan   string `json:"plan"`
	// The account and its provider, with what the provider can do.
	Account     int64  `json:"account"`
	AccountName string `json:"account_name"` // the provider and the account's label
	Provider    string `json:"provider"`
	ProvName    string `json:"provider_name"` // such as "DigitalOcean"
	Proxy       bool   `json:"proxy"`         // records can be proxied (Cloudflare)
	Purge       bool   `json:"purge"`         // the cache can be purged (Cloudflare)
	MinTTL      int    `json:"min_ttl"`
	DefaultTTL  int    `json:"default_ttl"` // what "Auto" means; 1 when the provider decides
	// Shared is set when another account holds a zone of the same name.
	Shared *SharedZone `json:"shared,omitempty"`
}

// CAAData is the content of a CAA record.
type CAAData = dnsprov.CAAData

// DNSRecord is one record of a zone.
type DNSRecord = dnsprov.Record

// cfRecord is a record as Cloudflare sends it. "data" has a different shape
// for each type, so it is only decoded for CAA.
type cfRecord struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"`
	Name      string          `json:"name"`
	Content   string          `json:"content"`
	Proxied   bool            `json:"proxied"`
	Proxiable bool            `json:"proxiable"`
	TTL       int             `json:"ttl"`
	Priority  *int            `json:"priority"`
	Data      json.RawMessage `json:"data"`
	Comment   string          `json:"comment"`
}

func (r cfRecord) record() DNSRecord {
	d := DNSRecord{ID: r.ID, Type: r.Type, Name: r.Name, Content: r.Content, Proxied: r.Proxied,
		Proxiable: r.Proxiable, TTL: r.TTL, Comment: r.Comment}
	if r.Type == "MX" {
		d.Priority = r.Priority
	}
	if r.Type == "CAA" && len(r.Data) > 0 {
		var c CAAData
		if json.Unmarshal(r.Data, &c) == nil {
			d.Data = &c
		}
	}
	return d
}

// listZones returns every zone the token can see, by name.
func (c *cloudflare) listZones(ctx context.Context) ([]cfZone, error) {
	all := []cfZone{}
	for page := 1; page <= maxZones/50; page++ {
		var zs []cfZone
		info, err := c.call(ctx, http.MethodGet, fmt.Sprintf("/zones?per_page=50&page=%d", page), nil, &zs)
		if err != nil {
			return nil, err
		}
		all = append(all, zs...)
		if info == nil || len(zs) == 0 || page >= info.TotalPages {
			break
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	return all, nil
}

// records returns a zone's records (query adds filters such as
// "&name=…"), at most maxRecords; more reports that the zone has more.
func (c *cloudflare) records(ctx context.Context, zoneID, query string) (recs []DNSRecord, more bool, err error) {
	recs = []DNSRecord{}
	for page := 1; page <= maxRecords/100; page++ {
		var rs []cfRecord
		path := fmt.Sprintf("/zones/%s/dns_records?per_page=100&page=%d%s", url.PathEscape(zoneID), page, query)
		info, err := c.call(ctx, http.MethodGet, path, nil, &rs)
		if err != nil {
			return nil, false, err
		}
		for _, r := range rs {
			recs = append(recs, r.record())
		}
		if info == nil || len(rs) == 0 || page >= info.TotalPages {
			return recs, false, nil
		}
	}
	return recs, true, nil
}

func (c *cloudflare) record(ctx context.Context, zoneID, id string) (*DNSRecord, error) {
	var r cfRecord
	if err := c.do(ctx, http.MethodGet, "/zones/"+url.PathEscape(zoneID)+"/dns_records/"+url.PathEscape(id), nil, &r); err != nil {
		return nil, err
	}
	d := r.record()
	return &d, nil
}

// cfUserError turns a refusal from Cloudflare into an error the UI
// explains: a missing permission names the one perm the request needs.
// Network errors stay as they are.
func cfUserError(err error, perm string) error {
	var ce *cfError
	if !errors.As(err, &ce) {
		return err
	}
	switch {
	case ce.denied():
		return usererr.New("cloudflare_permission", perm)
	case ce.badToken():
		return usererr.New("cloudflare_token_invalid", ce.Text)
	default:
		return usererr.New("cloudflare_error", ce.Text)
	}
}

// zoneInfo is a zone as the API shows it.
func zoneInfo(a *dnsAccount, z dnsprov.Zone) DNSZone {
	status := z.Status
	if status == "" {
		status = "active"
	}
	return DNSZone{ID: zoneRef(a.ID, z.ID), Name: z.Name, Status: status, Plan: z.Plan,
		Account: a.ID, AccountName: a.title(), Provider: a.Provider, ProvName: a.info.Name,
		Proxy: a.info.Proxy, Purge: a.info.Purge, MinTTL: a.info.MinTTL, DefaultTTL: a.info.DefaultTTL}
}

// DNSZoneList is the zones of every account, and how listing each
// account went.
type DNSZoneList struct {
	Zones    []DNSZone         `json:"zones"`
	Accounts []DNSAccountState `json:"accounts"`
}

// DNSZones lists the zones of every account, by name. When no account
// could list its zones, the first account's error is returned.
func (m *Manager) DNSZones(ctx context.Context) (*DNSZoneList, error) {
	accts, err := m.dnsAccounts(ctx)
	if err != nil {
		return nil, err
	}
	if len(accts) == 0 {
		return nil, usererr.New("dns_not_configured")
	}
	zones, states := m.allZones(ctx, accts)
	if err := failed(states); err != nil {
		return nil, err
	}
	out := &DNSZoneList{Zones: make([]DNSZone, 0, len(zones)), Accounts: states}
	shared := sharedZones(zones)
	for _, z := range zones {
		info := zoneInfo(z.acct, z.zone)
		info.Shared = shared[z.zone.Name]
		out.Zones = append(out.Zones, info)
	}
	sort.SliceStable(out.Zones, func(i, j int) bool { return out.Zones[i].Name < out.Zones[j].Name })
	return out, nil
}

// dnsZone returns the account and the zone with this ID (see zoneRef),
// which must be one the account can see. The zone comes from the list,
// which works with Cloudflare's "Edit zone DNS" template's permissions
// alone. A bare Cloudflare zone ID is looked for in the Cloudflare
// accounts.
func (m *Manager) dnsZone(ctx context.Context, ref string) (*dnsAccount, *dnsprov.Zone, error) {
	acct, zoneID, ok := parseZoneRef(ref)
	if !ok {
		return nil, nil, store.ErrNotFound
	}
	var accts []*dnsAccount
	if acct == 0 {
		all, err := m.dnsAccounts(ctx)
		if err != nil {
			return nil, nil, err
		}
		for _, a := range all {
			if a.cf != nil {
				accts = append(accts, a)
			}
		}
		if len(all) == 0 {
			return nil, nil, usererr.New("dns_not_configured")
		}
	} else {
		a, err := m.dnsAccount(ctx, acct)
		if err != nil {
			return nil, nil, err
		}
		accts = []*dnsAccount{a}
	}
	for _, a := range accts {
		zones, err := a.prov.Zones(ctx)
		if err != nil {
			return nil, nil, dnsUserError(a, err, permZoneRead)
		}
		for _, z := range zones {
			if z.ID == zoneID {
				z.Name = dnsprov.Fqdn(z.Name)
				return a, &z, nil
			}
		}
	}
	return nil, nil, store.ErrNotFound
}

// DNSRecordList is a zone with its records.
type DNSRecordList struct {
	Zone    DNSZone     `json:"zone"`
	Records []DNSRecord `json:"records"`
	More    bool        `json:"more"` // the zone has more than the records listed
	Limit   int         `json:"limit"`
}

// DNSRecords lists a zone's records, by name and type.
func (m *Manager) DNSRecords(ctx context.Context, zoneRef string) (*DNSRecordList, error) {
	a, zone, err := m.dnsZone(ctx, zoneRef)
	if err != nil {
		return nil, err
	}
	recs, more, err := a.prov.Records(ctx, *zone, "")
	if err != nil {
		return nil, dnsUserError(a, err, permDNSRead)
	}
	if recs == nil {
		recs = []DNSRecord{}
	}
	sort.SliceStable(recs, func(i, j int) bool {
		a, b := recs[i], recs[j]
		if a.Name != b.Name {
			// The zone's apex first, then names in order.
			if a.Name == zone.Name || b.Name == zone.Name {
				return a.Name == zone.Name
			}
			return a.Name < b.Name
		}
		if a.Type != b.Type {
			return a.Type < b.Type
		}
		return a.Content < b.Content
	})
	return &DNSRecordList{Zone: zoneInfo(a, *zone), Records: recs, More: more, Limit: maxRecords}, nil
}

// RecordInput is a record to create, or the new state of one.
type RecordInput struct {
	Type     string   `json:"type"`
	Name     string   `json:"name"` // "@", "www", or the full name
	Content  string   `json:"content"`
	Proxied  bool     `json:"proxied"`
	TTL      int      `json:"ttl"` // 1 (or 0) is automatic
	Priority int      `json:"priority"`
	Data     *CAAData `json:"data"`
}

// CreateDNSRecord adds a record to a zone.
func (m *Manager) CreateDNSRecord(ctx context.Context, zoneRef string, in RecordInput) (*DNSRecord, error) {
	a, zone, err := m.dnsZone(ctx, zoneRef)
	if err != nil {
		return nil, err
	}
	spec, err := checkRecord(zone.Name, in, a.info)
	if err != nil {
		return nil, err
	}
	rec, err := a.prov.Create(ctx, *zone, spec)
	if err != nil {
		return nil, dnsUserError(a, err, permDNSEdit)
	}
	return rec, nil
}

// UpdateDNSRecord changes a record; its type stays. It returns the record
// before and after. name, if not "", is the record's name, which spares
// listing the whole zone at providers that cannot read one record.
func (m *Manager) UpdateDNSRecord(ctx context.Context, zoneRef, id, name string, in RecordInput) (old, rec *DNSRecord, err error) {
	a, zone, old, err := m.editableRecord(ctx, zoneRef, id, name)
	if err != nil {
		return nil, nil, err
	}
	if !strings.EqualFold(strings.TrimSpace(in.Type), old.Type) {
		return nil, nil, usererr.New("dns_type_change", old.Type)
	}
	spec, err := checkRecord(zone.Name, in, a.info)
	if err != nil {
		return nil, nil, err
	}
	rec, err = a.prov.Update(ctx, *zone, *old, spec)
	if err != nil {
		return nil, nil, dnsUserError(a, err, permDNSEdit)
	}
	return old, rec, nil
}

// DeleteDNSRecord deletes a record and returns it.
func (m *Manager) DeleteDNSRecord(ctx context.Context, zoneRef, id, name string) (*DNSRecord, error) {
	a, zone, old, err := m.editableRecord(ctx, zoneRef, id, name)
	if err != nil {
		return nil, err
	}
	if err := a.prov.Delete(ctx, *zone, *old); err != nil {
		return nil, dnsUserError(a, err, permDNSEdit)
	}
	return old, nil
}

// editableRecord reads a record of a type the panel may change: from
// Cloudflare by its ID, from other providers out of the list of the
// record's name (or of the zone).
func (m *Manager) editableRecord(ctx context.Context, zoneRef, id, name string) (*dnsAccount, *dnsprov.Zone, *DNSRecord, error) {
	if !dnsprov.RecordIDRe.MatchString(id) {
		return nil, nil, nil, store.ErrNotFound
	}
	// Cloudflare's record IDs are checked before Cloudflare is asked
	// anything, as before.
	if acct, _, ok := parseZoneRef(zoneRef); ok && !cfIDRe.MatchString(id) {
		if acct == 0 {
			return nil, nil, nil, store.ErrNotFound
		}
		if a, err := m.dnsAccount(ctx, acct); err == nil && a.cf != nil {
			return nil, nil, nil, store.ErrNotFound
		}
	}
	a, zone, err := m.dnsZone(ctx, zoneRef)
	if err != nil {
		return nil, nil, nil, err
	}
	var old *DNSRecord
	if a.cf != nil {
		if !cfIDRe.MatchString(id) {
			return nil, nil, nil, store.ErrNotFound
		}
		if old, err = a.cf.record(ctx, zone.ID, id); err != nil {
			return nil, nil, nil, cfUserError(err, permDNSEdit)
		}
	} else {
		name = dnsprov.Fqdn(name)
		if name != zone.Name && !strings.HasSuffix(name, "."+zone.Name) {
			name = ""
		}
		recs, _, err := a.prov.Records(ctx, *zone, name)
		if err != nil {
			return nil, nil, nil, dnsUserError(a, err, permDNSRead)
		}
		i := slices.IndexFunc(recs, func(r DNSRecord) bool { return r.ID == id })
		if i < 0 {
			return nil, nil, nil, store.ErrNotFound
		}
		old = &recs[i]
	}
	if !editableType(old.Type) {
		return nil, nil, nil, usererr.New("dns_type_unsupported", old.Type)
	}
	return a, zone, old, nil
}

// PurgeCache empties Cloudflare's cache for the zone: everything, or the
// given URLs, which must belong to the zone. It returns the zone's name.
// Only Cloudflare zones have a cache to purge.
func (m *Manager) PurgeCache(ctx context.Context, zoneRef string, everything bool, urls []string) (string, int, error) {
	a, zone, err := m.dnsZone(ctx, zoneRef)
	if err != nil {
		return "", 0, err
	}
	if a.cf == nil {
		return "", 0, usererr.New("dns_feature_unsupported", a.info.Name)
	}
	body := map[string]any{"purge_everything": true}
	n := 0
	if !everything {
		files, err := purgeURLs(zone.Name, urls)
		if err != nil {
			return "", 0, err
		}
		body = map[string]any{"files": files}
		n = len(files)
	}
	if err := a.cf.do(ctx, http.MethodPost, "/zones/"+url.PathEscape(zone.ID)+"/purge_cache", body, nil); err != nil {
		return "", 0, cfUserError(err, permPurge)
	}
	return zone.Name, n, nil
}

// purgeURLs checks the URLs to purge: http(s), in the zone, at most
// maxPurgeURLs. Empty lines are skipped.
func purgeURLs(zone string, in []string) ([]string, error) {
	out := []string{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || slices.Contains(out, s) {
			continue
		}
		u, err := url.Parse(s)
		if err != nil || len(s) > 2048 || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			return nil, usererr.New("dns_invalid_url", truncateText(s, 200))
		}
		if h := strings.ToLower(u.Hostname()); h != zone && !strings.HasSuffix(h, "."+zone) {
			return nil, usererr.New("dns_url_not_in_zone", truncateText(s, 200))
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, usererr.New("dns_no_urls")
	}
	if len(out) > maxPurgeURLs {
		return nil, usererr.New("dns_too_many_urls", fmt.Sprint(maxPurgeURLs))
	}
	return out, nil
}

// recordName turns "@", "www" or "www.example.com" into the full name in
// the zone.
func recordName(zone, s string) (string, error) {
	n := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
	switch {
	case n == "" || n == "@":
		return zone, nil
	case n == zone || strings.HasSuffix(n, "."+zone):
	default:
		n += "." + zone
	}
	if len(n) > 253 {
		return "", usererr.New("dns_invalid_name", truncateText(s, 100))
	}
	rel := strings.TrimSuffix(strings.TrimSuffix(n, zone), ".")
	if rel == "" {
		return n, nil
	}
	for i, l := range strings.Split(rel, ".") {
		if l == "*" && i == 0 {
			continue // a wildcard record
		}
		if !hostLabelRe.MatchString(l) {
			return "", usererr.New("dns_invalid_name", truncateText(s, 100))
		}
	}
	return n, nil
}

// hostName checks a host name that a record points to (CNAME, MX).
func hostName(s string) (string, bool) {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
	if h == "" || len(h) > 253 || !strings.Contains(h, ".") {
		return "", false
	}
	for _, l := range strings.Split(h, ".") {
		if !hostLabelRe.MatchString(l) {
			return "", false
		}
	}
	return h, true
}

// cfInfo is Cloudflare's description, for recordBody.
var cfInfo = dnsprov.Lookup(dnsprov.Cloudflare)

// recordBody checks a record for the zone and returns the request body for
// Cloudflare.
func recordBody(zone string, in RecordInput) (map[string]any, error) {
	s, err := checkRecord(zone, in, cfInfo)
	if err != nil {
		return nil, err
	}
	return cfBody(s), nil
}

// cfBody is a checked record as Cloudflare takes it.
func cfBody(s dnsprov.Spec) map[string]any {
	body := map[string]any{"type": s.Type, "name": s.Name, "ttl": s.TTL}
	if proxiableType(s.Type) {
		body["proxied"] = s.Proxied
	}
	switch s.Type {
	case "MX":
		body["priority"] = s.Priority
	case "CAA":
		if s.Data != nil {
			body["data"] = *s.Data
		}
		return body // Cloudflare writes the content from data
	}
	body["content"] = s.Content
	return body
}

// checkRecord checks a record for the zone at a provider: the panel's own
// rules for each type, and what the provider allows (the proxy, the
// shortest TTL).
func checkRecord(zone string, in RecordInput, info *dnsprov.Info) (dnsprov.Spec, error) {
	typ := strings.ToUpper(strings.TrimSpace(in.Type))
	if !editableType(typ) {
		return dnsprov.Spec{}, usererr.New("dns_type_unsupported", truncateText(in.Type, 20))
	}
	name, err := recordName(zone, in.Name)
	if err != nil {
		return dnsprov.Spec{}, err
	}
	if in.Proxied && !proxiableType(typ) {
		return dnsprov.Spec{}, usererr.New("dns_proxied_not_allowed", typ)
	}
	if in.Proxied && !info.Proxy {
		return dnsprov.Spec{}, usererr.New("dns_proxy_unsupported", info.Name)
	}
	ttl := in.TTL
	if ttl == 0 || in.Proxied {
		ttl = 1 // proxied records always have Cloudflare's automatic TTL
	}
	if ttl != 1 && (ttl < 60 || ttl > 86400) {
		return dnsprov.Spec{}, usererr.New("dns_invalid_ttl")
	}
	if ttl != 1 && ttl < info.MinTTL {
		return dnsprov.Spec{}, usererr.New("dns_ttl_min", fmt.Sprint(info.MinTTL))
	}
	s := dnsprov.Spec{Type: typ, Name: name, TTL: ttl, Proxied: in.Proxied}
	content := strings.TrimSpace(in.Content)
	short := truncateText(content, 100)
	switch typ {
	case "A":
		a, err := netip.ParseAddr(content)
		if err != nil || !a.Is4() {
			return s, usererr.New("dns_invalid_ipv4", short)
		}
		content = a.String()
	case "AAAA":
		a, err := netip.ParseAddr(content)
		if err != nil || !a.Is6() || a.Is4In6() || a.Zone() != "" {
			return s, usererr.New("dns_invalid_ipv6", short)
		}
		content = a.String()
	case "CNAME":
		h, ok := hostName(content)
		if !ok {
			return s, usererr.New("dns_invalid_target", short)
		}
		if h == name {
			return s, usererr.New("dns_cname_self", h)
		}
		content = h
	case "MX":
		h, ok := hostName(content)
		if !ok {
			return s, usererr.New("dns_invalid_mail_server", short)
		}
		if in.Priority < 0 || in.Priority > 65535 {
			return s, usererr.New("dns_invalid_priority")
		}
		s.Priority = in.Priority
		content = h
	case "TXT":
		if err := checkTXT(content); err != nil {
			return s, err
		}
	case "CAA":
		if in.Data == nil {
			return s, usererr.New("dns_invalid_caa_tag", "")
		}
		d, err := checkCAA(*in.Data)
		if err != nil {
			return s, err
		}
		s.Data = &d
		return s, nil
	}
	s.Content = content
	return s, nil
}

// checkTXT checks a TXT record's content: one line of at most maxTXT
// bytes, either plain text (Cloudflare splits it into strings of 255
// bytes) or one or more "quoted strings" of at most 255 bytes each.
func checkTXT(s string) error {
	if s == "" {
		return usererr.New("dns_txt_empty")
	}
	if len(s) > maxTXT {
		return usererr.New("dns_txt_too_long", fmt.Sprint(maxTXT))
	}
	if !utf8.ValidString(s) {
		return usererr.New("dns_txt_invalid")
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return usererr.New("dns_txt_invalid")
		}
	}
	if !strings.Contains(s, `"`) {
		return nil
	}
	for i := 0; i < len(s); {
		if s[i] == ' ' {
			i++
			continue
		}
		if s[i] != '"' {
			return usererr.New("dns_txt_quotes")
		}
		i++
		n, closed := 0, false
		for i < len(s) {
			switch {
			case s[i] == '\\' && i+1 < len(s):
				i += 2
			case s[i] == '"':
				closed = true
				i++
			default:
				i++
			}
			if closed {
				break
			}
			n++
		}
		if !closed {
			return usererr.New("dns_txt_quotes")
		}
		if n > 255 {
			return usererr.New("dns_txt_string_long")
		}
		if i < len(s) && s[i] != ' ' {
			return usererr.New("dns_txt_quotes")
		}
	}
	return nil
}

// checkCAA checks a CAA record: flags 0 or 128 (critical), the tag issue,
// issuewild or iodef, and a value that suits the tag.
func checkCAA(d CAAData) (CAAData, error) {
	tag := strings.ToLower(strings.TrimSpace(d.Tag))
	v := strings.TrimSpace(d.Value)
	if d.Flags != 0 && d.Flags != 128 {
		return d, usererr.New("dns_invalid_caa_flags")
	}
	bad := v == "" || len(v) > 255 || strings.Contains(v, `"`)
	for _, r := range v {
		if r < 0x20 || r >= 0x7f {
			bad = true
		}
	}
	switch tag {
	case "issue", "issuewild":
		// "letsencrypt.org", "letsencrypt.org; validationmethods=dns-01",
		// or ";" for "no CA may issue".
		ca, _, _ := strings.Cut(v, ";")
		if ca = strings.TrimSpace(ca); ca != "" {
			if _, ok := hostName(ca); !ok {
				bad = true
			}
		}
	case "iodef":
		if rest, ok := strings.CutPrefix(v, "mailto:"); ok {
			bad = bad || !strings.Contains(rest, "@")
		} else if u, err := url.Parse(v); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			bad = true
		}
	default:
		return d, usererr.New("dns_invalid_caa_tag", truncateText(d.Tag, 20))
	}
	if bad {
		return d, usererr.New("dns_invalid_caa_value", truncateText(v, 100))
	}
	return CAAData{Flags: d.Flags, Tag: tag, Value: v}, nil
}

// ---- point a website's names to this server ----

// ServerAddrs are this server's addresses, read from its network
// interfaces: nothing is sent anywhere to find them.
type ServerAddrs struct {
	Local  []netip.Addr // every address of the interfaces
	Route4 string       // the IPv4 address the default route leaves from
	Route6 string
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

func publicIPv4(a netip.Addr) bool {
	return a.Is4() && a.IsGlobalUnicast() && !a.IsPrivate() && !cgnat.Contains(a)
}

func publicIPv6(a netip.Addr) bool {
	return a.Is6() && !a.Is4In6() && a.IsGlobalUnicast() && !a.IsPrivate()
}

// detect returns the public IPv4 and IPv6 address to point names to (""
// when there is none), preferring the default route's, and the private
// IPv4 address the server has when it has no public one.
func (s ServerAddrs) detect() (v4, v6, private4 string) {
	cands := []netip.Addr{}
	for _, r := range []string{s.Route4, s.Route6} {
		if a, err := netip.ParseAddr(r); err == nil {
			cands = append(cands, a.Unmap())
		}
	}
	for _, a := range s.Local {
		cands = append(cands, a.Unmap())
	}
	for _, a := range cands {
		switch {
		case v4 == "" && publicIPv4(a):
			v4 = a.String()
		case v6 == "" && publicIPv6(a):
			v6 = a.String()
		case private4 == "" && a.Is4() && !a.IsLoopback():
			private4 = a.String()
		}
	}
	if v4 != "" {
		private4 = ""
	}
	return v4, v6, private4
}

// PointOptions say where to point a website's names.
type PointOptions struct {
	IPv4    string `json:"ipv4"`    // "" uses the detected public address
	IPv6    string `json:"ipv6"`    // "" uses the detected one, if any
	NoIPv6  bool   `json:"no_ipv6"` // publish no AAAA record
	Proxied bool   `json:"proxied"`
}

// PointChange is one record that pointing the names changes, or keeps.
type PointChange struct {
	Name       string `json:"name"`
	Zone       string `json:"zone"`
	Type       string `json:"type"`
	Action     string `json:"action"` // create, update, delete or keep
	Old        string `json:"old,omitempty"`
	OldProxied bool   `json:"old_proxied"`
	New        string `json:"new,omitempty"`
	Proxied    bool   `json:"proxied"`

	at       *zoneAt
	rec      DNSRecord // the record before, for update and delete
	recordID string
	ttl      int
}

// PointSkip is a name of the site that is left alone.
type PointSkip struct {
	Name   string `json:"name"`
	Reason string `json:"reason"` // no_zone: no zone of the DNS accounts holds it
}

// PointPlan is what pointing a website's names to this server would change.
type PointPlan struct {
	IPv4      string        `json:"ipv4"`
	IPv6      string        `json:"ipv6"`
	Detected4 string        `json:"detected_ipv4"`
	Detected6 string        `json:"detected_ipv6"`
	Proxied   bool          `json:"proxied"`
	Changes   []PointChange `json:"changes"`
	Skipped   []PointSkip   `json:"skipped"`
	Zones     []DNSZone     `json:"zones"`
	SSLDNS    bool          `json:"ssl_dns"` // the site's certificate is validated through DNS
	// Failed are the accounts whose zones could not be listed: a name in
	// one of their zones may be skipped for that.
	Failed []DNSAccountState `json:"failed"`
	Hash   string            `json:"hash"` // sent back to apply exactly this plan
}

// PlanPointDNS works out the records that point the website's names (its
// domain and aliases) to this server. Only records of those names change:
// A records (and AAAA with an IPv6 address) are created or updated, other
// A and AAAA records of the names are deleted, and a CNAME is replaced,
// unless it points to another name of the site. Each name's records are
// at the account whose zone holds it; only zones at a provider with a
// proxy (Cloudflare) get proxied records.
func (m *Manager) PlanPointDNS(ctx context.Context, siteID int64, opts PointOptions, addrs ServerAddrs) (*PointPlan, error) {
	return m.planPointDNS(ctx, siteID, opts, addrs)
}

func (m *Manager) planPointDNS(ctx context.Context, siteID int64, opts PointOptions, addrs ServerAddrs) (*PointPlan, error) {
	site, err := m.store.SiteByID(ctx, siteID)
	if err != nil {
		return nil, err
	}
	accts, err := m.dnsAccounts(ctx)
	if err != nil {
		return nil, err
	}
	if len(accts) == 0 {
		return nil, usererr.New("dns_not_configured")
	}
	v4, v6, private4 := addrs.detect()
	plan := &PointPlan{Detected4: v4, Detected6: v6, Proxied: opts.Proxied, SSLDNS: site.SSLDNS,
		Changes: []PointChange{}, Skipped: []PointSkip{}, Zones: []DNSZone{}, Failed: []DNSAccountState{}}

	ip4 := strings.TrimSpace(opts.IPv4)
	if ip4 == "" {
		if v4 == "" {
			return nil, usererr.New("dns_need_ipv4", private4)
		}
		ip4 = v4
	}
	a4, err := netip.ParseAddr(ip4)
	if err != nil || !a4.Is4() {
		return nil, usererr.New("dns_invalid_ipv4", truncateText(ip4, 50))
	}
	if !publicIPv4(a4) {
		return nil, usererr.New("dns_ip_not_public", a4.String())
	}
	plan.IPv4 = a4.String()
	if !opts.NoIPv6 {
		ip6 := strings.TrimSpace(opts.IPv6)
		if ip6 == "" {
			ip6 = v6
		}
		if ip6 != "" {
			a6, err := netip.ParseAddr(ip6)
			if err != nil || !a6.Is6() || a6.Is4In6() || a6.Zone() != "" {
				return nil, usererr.New("dns_invalid_ipv6", truncateText(ip6, 50))
			}
			if !publicIPv6(a6) {
				return nil, usererr.New("dns_ip_not_public", a6.String())
			}
			plan.IPv6 = a6.String()
		}
	}

	zones, states := m.allZones(ctx, accts)
	if err := failed(states); err != nil {
		return nil, err
	}
	for _, st := range states {
		if st.Code != "" {
			plan.Failed = append(plan.Failed, st)
		}
	}
	type target struct {
		name string
		at   *zoneAt
	}
	var targets []target
	planned := map[string]bool{}
	for _, n := range append([]string{site.Domain}, site.Aliases...) {
		z := zoneOf(zones, n)
		if z == nil {
			plan.Skipped = append(plan.Skipped, PointSkip{Name: n, Reason: "no_zone"})
			continue
		}
		targets = append(targets, target{n, z})
		planned[n] = true
		info := zoneInfo(z.acct, z.zone)
		if !slices.ContainsFunc(plan.Zones, func(d DNSZone) bool { return d.ID == info.ID }) {
			plan.Zones = append(plan.Zones, info)
		}
	}
	if len(targets) == 0 {
		return nil, usererr.New("dns_no_zone", strings.Join(append([]string{site.Domain}, site.Aliases...), ", "))
	}
	local := map[netip.Addr]bool{}
	for _, a := range addrs.Local {
		local[a.Unmap()] = true
	}
	for _, t := range targets {
		recs, _, err := t.at.acct.prov.Records(ctx, t.at.zone, t.name)
		if err != nil {
			return nil, dnsUserError(t.at.acct, err, permDNSRead)
		}
		var mine []DNSRecord
		for _, r := range recs {
			if strings.EqualFold(r.Name, t.name) && (r.Type == "A" || r.Type == "AAAA" || r.Type == "CNAME") {
				mine = append(mine, r)
			}
		}
		base := PointChange{Name: t.name, Zone: t.at.zone.Name, at: t.at}
		proxied := opts.Proxied && t.at.acct.info.Proxy
		plan.Changes = append(plan.Changes, pointName(base, mine, plan.IPv4, plan.IPv6, proxied, planned, local)...)
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s|%s|%t\n", plan.IPv4, plan.IPv6, plan.Proxied)
	for _, ch := range plan.Changes {
		fmt.Fprintf(h, "%s|%s|%s|%s|%s|%s|%t|%s|%t\n", zoneRef(ch.at.acct.ID, ch.at.zone.ID), ch.Name, ch.Type, ch.Action, ch.recordID, ch.Old, ch.OldProxied, ch.New, ch.Proxied)
	}
	plan.Hash = hex.EncodeToString(h.Sum(nil)[:16])
	return plan, nil
}

// pointName plans the records of one name.
func pointName(base PointChange, recs []DNSRecord, ip4, ip6 string, proxied bool, planned map[string]bool, local map[netip.Addr]bool) []PointChange {
	var as, aaaas, cnames []DNSRecord
	for _, r := range recs {
		switch r.Type {
		case "A":
			as = append(as, r)
		case "AAAA":
			aaaas = append(aaaas, r)
		case "CNAME":
			cnames = append(cnames, r)
		}
	}
	var out []PointChange
	for _, r := range cnames {
		// "www CNAME example.com" already reaches this server once
		// example.com does: keep it.
		if target := strings.TrimSuffix(strings.ToLower(r.Content), "."); planned[target] && target != base.Name {
			ch := change(base, "CNAME", r, r.Content, proxied)
			return []PointChange{ch}
		}
	}
	for _, r := range cnames {
		out = append(out, deletion(base, r))
	}
	out = append(out, pointType(base, "A", as, ip4, proxied)...)
	if ip6 != "" {
		return append(out, pointType(base, "AAAA", aaaas, ip6, proxied)...)
	}
	// Without IPv6, AAAA records that point elsewhere would send IPv6
	// visitors (and Let's Encrypt) to another server.
	for _, r := range aaaas {
		if a, err := netip.ParseAddr(r.Content); err == nil && local[a] {
			out = append(out, change(base, "AAAA", r, r.Content, proxied))
		} else {
			out = append(out, deletion(base, r))
		}
	}
	return out
}

// pointType plans the A or AAAA records of a name: one record with want,
// and no other.
func pointType(base PointChange, typ string, recs []DNSRecord, want string, proxied bool) []PointChange {
	keep := -1
	for i, r := range recs {
		if sameAddr(r.Content, want) {
			keep = i
			break
		}
	}
	if keep < 0 && len(recs) > 0 {
		keep = 0
	}
	var out []PointChange
	if keep < 0 {
		ch := base
		ch.Type, ch.Action, ch.New, ch.Proxied, ch.ttl = typ, "create", want, proxied, 1
		out = append(out, ch)
	} else {
		out = append(out, change(base, typ, recs[keep], want, proxied))
	}
	for i, r := range recs {
		if i != keep {
			out = append(out, deletion(base, r))
		}
	}
	return out
}

// change keeps record r, with the content want and the proxy setting.
func change(base PointChange, typ string, r DNSRecord, want string, proxied bool) PointChange {
	ch := base
	ch.Type, ch.recordID, ch.ttl, ch.rec = typ, r.ID, r.TTL, r
	ch.Old, ch.OldProxied, ch.New, ch.Proxied = r.Content, r.Proxied, want, proxied
	ch.Action = "update"
	if (r.Content == want || sameAddr(r.Content, want)) && r.Proxied == proxied {
		ch.Action = "keep"
	}
	return ch
}

func deletion(base PointChange, r DNSRecord) PointChange {
	ch := base
	ch.Type, ch.Action, ch.recordID, ch.rec = r.Type, "delete", r.ID, r
	ch.Old, ch.OldProxied = r.Content, r.Proxied
	return ch
}

func sameAddr(a, b string) bool {
	x, err1 := netip.ParseAddr(a)
	y, err2 := netip.ParseAddr(b)
	return err1 == nil && err2 == nil && x == y
}

// ApplyPointDNS makes the changes of the plan the admin saw (hash), after
// working it out again. done is called after each change. On an error the
// changes made so far stay; the count says how many.
func (m *Manager) ApplyPointDNS(ctx context.Context, siteID int64, opts PointOptions, addrs ServerAddrs, hash string, done func(PointChange)) (int, error) {
	plan, err := m.planPointDNS(ctx, siteID, opts, addrs)
	if err != nil {
		return 0, err
	}
	if hash == "" || plan.Hash != hash {
		return 0, usererr.New("dns_plan_changed")
	}
	// Deletions first: a CNAME has to go before an A record of its name
	// can be added.
	var order []PointChange
	for _, action := range []string{"delete", "update", "create"} {
		for _, ch := range plan.Changes {
			if ch.Action == action {
				order = append(order, ch)
			}
		}
	}
	n := 0
	for _, ch := range order {
		p, zone := ch.at.acct.prov, ch.at.zone
		var err error
		switch ch.Action {
		case "delete":
			err = p.Delete(ctx, zone, ch.rec)
		case "update":
			ttl := ch.ttl
			if ch.Proxied || ttl == 0 {
				ttl = 1
			}
			_, err = p.Update(ctx, zone, ch.rec, dnsprov.Spec{Type: ch.Type, Name: ch.rec.Name, Content: ch.New, Proxied: ch.Proxied, TTL: ttl})
		case "create":
			_, err = p.Create(ctx, zone, dnsprov.Spec{Type: ch.Type, Name: ch.Name, Content: ch.New, Proxied: ch.Proxied, TTL: 1})
		}
		if err != nil {
			return n, dnsUserError(ch.at.acct, err, permDNSEdit)
		}
		n++
		done(ch)
	}
	return n, nil
}

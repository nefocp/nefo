package dnsprov

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Gandi LiveDNS, API v5.
// Docs: https://api.gandi.net/docs/livedns/, https://api.gandi.net/docs/authentication/,
// https://api.gandi.net/docs/reference/, https://api.gandi.net/docs/changelog/,
// https://docs.gandi.net/en/managing_an_organization/organizations/personal_access_token.html
// and https://helpdesk.gandi.net/hc/en-us/articles/14001708548380-DNS-records
// - Auth: "Authorization: Bearer <personal access token>" (the "Apikey"
//   scheme is deprecated). A token belongs to one organization and expires
//   (7 days to a year); a wrong, expired or under-privileged token is
//   answered 403, 401 is for API keys.
// - GET /livedns/domains?page=&per_page= → [{"fqdn","domain_href","domain_records_href"}]:
//   the domains whose DNS is LiveDNS; headers Total-Count and Link; a page
//   past the last is an empty list. The docs warn that it lists the
//   domains of the user's own organization unless a sharing_id is given.
// - GET /livedns/domains/{fqdn}/records?page=&per_page= →
//   [{"rrset_name","rrset_type","rrset_ttl","rrset_values":[…],"rrset_href"}],
//   names relative ("@" for the apex), values in zone-file form (TXT
//   "quoted", absolute names with the final dot);
//   GET …/records/{rrset_name} → the sets of one name.
// - POST …/records/{name}/{type} {"rrset_values","rrset_ttl"} → 201 (200 if
//   the same set exists, 409 if another set of that name and type does);
//   PUT …/records/{name}/{type} {"rrset_values","rrset_ttl"} → 201, the set
//   replaced; PATCH …/records/{name}/{type} {"add_rrset_values",
//   "remove_rrset_values","rrset_ttl"} → 200, or 204 when the set ends up
//   empty and is gone (since 2025-03-20); DELETE …/records/{name}/{type} → 204.
// - TTL 300 to 2592000 seconds.
// - Errors: {"code":403,"message":"…","object":"HTTPForbidden","cause":"Forbidden"};
//   1000 requests a minute per IP address.

// gandiAPI is the API's base URL; tests point it at a fake server.
var gandiAPI = "https://api.gandi.net/v5/livedns"

// gandiDefaultTTL is Gandi's own default TTL (3 hours), the panel's
// "automatic".
const gandiDefaultTTL = 10800

func init() {
	// Wait: Gandi says a new record is in its zone at once and "should be
	// available within a few minutes".
	register(&Info{Kind: Gandi, Name: "Gandi", Fields: []Field{{Key: "token", Secret: true}},
		MinTTL: 300, DefaultTTL: gandiDefaultTTL, Wait: 5 * time.Minute,
		TokenURL: "https://admin.gandi.net/organizations/account/pat",
		New:      func(c map[string]string) Provider { return newGandi(c["token"]) }})
}

func newGandi(token string) *rrsetProvider {
	return &rrsetProvider{api: &gandiSets{api: &api{
		name: "Gandi",
		base: gandiAPI,
		auth: func(req *http.Request, _ []byte) { req.Header.Set("Authorization", "Bearer "+token) },
		errText: func(_ int, body []byte) string {
			return jsonMessage(body, "message", "cause")
		},
		secrets: []string{token},
	}}, name: "Gandi", defaultTTL: gandiDefaultTTL, minTTL: 300}
}

type gandiSets struct{ api *api }

type gandiRRSet struct {
	Name   string   `json:"rrset_name"`
	Type   string   `json:"rrset_type"`
	TTL    int      `json:"rrset_ttl"`
	Values []string `json:"rrset_values"`
}

func (g *gandiSets) verify(ctx context.Context) error {
	var out []struct{}
	return g.api.do(ctx, http.MethodGet, "/domains?per_page=1", nil, &out)
}

func (g *gandiSets) zones(ctx context.Context) ([]Zone, error) {
	const per = 100
	zones := []Zone{}
	for page := 1; page <= MaxZones/per; page++ {
		var out []struct {
			FQDN string `json:"fqdn"`
		}
		if err := g.api.do(ctx, http.MethodGet, fmt.Sprintf("/domains?per_page=%d&page=%d", per, page), nil, &out); err != nil {
			return nil, err
		}
		for _, d := range out {
			if n := Fqdn(d.FQDN); ZoneIDRe.MatchString(n) {
				zones = append(zones, Zone{ID: n, Name: n, Status: "active"})
			}
		}
		if len(out) < per {
			break
		}
	}
	return zones, nil
}

// rrset is a set as the panel keeps it, or false for an empty one.
func (g *gandiSets) rrset(z Zone, s gandiRRSet) (RRSet, bool) {
	set := RRSet{Name: Absolute(s.Name, z.Name), Type: strings.ToUpper(s.Type), TTL: s.TTL, Values: s.Values}
	if set.TTL <= 0 {
		set.TTL = gandiDefaultTTL
	}
	return set, len(set.Values) > 0
}

func (g *gandiSets) sets(ctx context.Context, z Zone, name string) ([]RRSet, bool, error) {
	base := "/domains/" + pathEscape(z.ID) + "/records"
	sets := []RRSet{}
	if name != "" {
		var out []gandiRRSet
		err := g.api.do(ctx, http.MethodGet, base+"/"+pathEscape(Relative(name, z.Name)), nil, &out)
		if err != nil && !IsKind(err, ErrNotFound) { // a name without records may be "not found"
			return nil, false, err
		}
		for _, s := range out {
			if set, ok := g.rrset(z, s); ok && set.Name == Fqdn(name) {
				sets = append(sets, set)
			}
		}
		sortSets(sets)
		return sets, false, nil
	}
	const per = 100
	values := 0
	for page := 1; ; page++ {
		if page > MaxRecords/per || values > MaxRecords {
			// The previous page was full.
			sortSets(sets)
			return sets, true, nil
		}
		var out []gandiRRSet
		if err := g.api.do(ctx, http.MethodGet, fmt.Sprintf("%s?per_page=%d&page=%d", base, per, page), nil, &out); err != nil {
			return nil, false, err
		}
		for _, s := range out {
			if set, ok := g.rrset(z, s); ok {
				values += len(set.Values)
				sets = append(sets, set)
			}
		}
		if len(out) < per {
			break
		}
	}
	sortSets(sets)
	return sets, false, nil
}

// path is the URL of a record set.
func (g *gandiSets) path(z Zone, s RRSet) string {
	return "/domains/" + pathEscape(z.ID) + "/records/" + pathEscape(Relative(s.Name, z.Name)) + "/" + pathEscape(s.Type)
}

// gandiDiff returns the values of now that before lacks, and those of
// before that now lacks.
func gandiDiff(now, before []string) (added, removed []string) {
	for _, v := range now {
		if !slices.Contains(before, v) {
			added = append(added, v)
		}
	}
	for _, v := range before {
		if !slices.Contains(now, v) {
			removed = append(removed, v)
		}
	}
	return added, removed
}

func (g *gandiSets) put(ctx context.Context, z Zone, set RRSet, old *RRSet) error {
	path := g.path(z, set)
	ttl := max(set.TTL, 300)
	if old == nil {
		return g.api.do(ctx, http.MethodPost, path, map[string]any{"rrset_values": set.Values, "rrset_ttl": ttl}, nil)
	}
	added, removed := gandiDiff(set.Values, old.Values)
	if len(added) > 0 && len(removed) > 0 {
		// A value replaced by another: the set is rewritten in one request
		// (a CNAME cannot have two values even for a moment).
		return g.api.do(ctx, http.MethodPut, path, map[string]any{"rrset_values": set.Values, "rrset_ttl": ttl}, nil)
	}
	// Otherwise values are added or removed rather than the set rewritten:
	// a value another client adds meanwhile (the other TXT record of
	// DNS-01) stays.
	body := map[string]any{}
	if len(added) > 0 {
		body["add_rrset_values"] = added
	}
	if len(removed) > 0 {
		body["remove_rrset_values"] = removed
	}
	if set.TTL != old.TTL {
		body["rrset_ttl"] = ttl
	}
	if len(body) == 0 {
		return nil
	}
	return g.api.do(ctx, http.MethodPatch, path, body, nil)
}

func (g *gandiSets) remove(ctx context.Context, z Zone, set RRSet) error {
	if len(set.Values) == 0 {
		return g.api.do(ctx, http.MethodDelete, g.path(z, set), nil, nil)
	}
	// Removing the values deletes the set too, but keeps a value another
	// client added meanwhile.
	return g.api.do(ctx, http.MethodPatch, g.path(z, set), map[string]any{"remove_rrset_values": set.Values}, nil)
}

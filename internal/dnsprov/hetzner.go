package dnsprov

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Hetzner DNS, through the Hetzner Cloud API. DNS moved there from the DNS
// Console, whose API (dns.hetzner.com/api/v1) was shut down in May 2026:
// tokens made in the old DNS Console do not work here.
// Docs: https://docs.hetzner.cloud/reference/cloud#tag/zones,
// https://docs.hetzner.cloud/reference/cloud#tag/zone-rrsets,
// https://docs.hetzner.cloud/reference/cloud#tag/zone-actions,
// https://docs.hetzner.cloud/reference/cloud#description/errors (and
// #description/actions, #description/pagination), the OpenAPI file
// https://docs.hetzner.cloud/cloud.spec.json, https://docs.hetzner.cloud/changelog
// and https://docs.hetzner.com/networking/dns/record-types/txt-record
// - Auth: "Authorization: Bearer <token>", an API token of the Hetzner
//   Console project that holds the zones, with Read & Write permission.
// - GET /zones?mode=primary&page=&per_page= (at most 50) →
//   {"zones":[{"id":42,"name","mode":"primary|secondary","status":"ok|updating|error",
//   "authoritative_nameservers":{"assigned":["hydrogen.ns.hetzner.com."],"delegation_status"}}],
//   "meta":{"pagination":{"page","per_page","next_page","last_page","total_entries"}}};
//   next_page is null on the last page. Secondary zones are filled by AXFR
//   from another server: the panel skips them.
// - GET /zones/{id}/rrsets?name=<relative name>&page=&per_page= →
//   {"rrsets":[{"id":"www/A","name":"www","type":"A","ttl":3600,"records":[{"value","comment"}]}],"meta":{…}};
//   names are relative ("@" for the apex); "ttl": null is the zone's
//   default TTL; values are in zone-file form: TXT quoted (strings of at
//   most 255 characters), absolute names with the final dot.
// - POST /zones/{id}/rrsets {"name","type","ttl","records":[{"value"}]} → 201 {"rrset","action"};
//   POST /zones/{id}/rrsets/{name}/{type}/actions/add_records {"records"},
//   …/remove_records {"records"} (an emptied set is deleted), …/set_records
//   {"records"}, …/change_ttl {"ttl": n or null} → 201 {"action"}, at most
//   50 records a call; DELETE /zones/{id}/rrsets/{name}/{type} → 201 {"action"}.
// - Actions are asynchronous: GET /zones/actions/{id} →
//   {"action":{"id","status":"running|success|error","error":{"code","message"}}}.
// - Errors: {"error":{"code","message","details"}}: 401 unauthorized,
//   403 forbidden, 404 not_found, 409 uniqueness_error or conflict ("please
//   retry"), 422 invalid_input or incorrect_zone_mode, 423 locked ("there is
//   already an Action running"), 429 rate_limit_exceeded (3600 requests an
//   hour per project).

// hetznerAPI is the API's base URL; tests point it at a fake server.
var hetznerAPI = "https://api.hetzner.cloud/v1"

// hetznerPoll is how often the panel asks for the state of a change, and
// hetznerActionWait how long it waits for one at most; tests shorten them.
var (
	hetznerPoll       = time.Second
	hetznerActionWait = 30 * time.Second
)

func init() {
	// DefaultTTL 1: "automatic" leaves the set without a TTL, so it
	// follows the zone's default TTL, as in the Hetzner Console.
	register(&Info{Kind: Hetzner, Name: "Hetzner", Fields: []Field{{Key: "token", Secret: true}},
		MinTTL: 60, DefaultTTL: 1, Wait: 3 * time.Minute,
		TokenURL: "https://console.hetzner.com/projects",
		New:      func(c map[string]string) Provider { return newHetzner(c["token"]) }})
}

func newHetzner(token string) *rrsetProvider {
	return &rrsetProvider{api: &hetznerSets{api: &api{
		name: "Hetzner",
		base: hetznerAPI,
		auth: func(req *http.Request, _ []byte) { req.Header.Set("Authorization", "Bearer "+token) },
		errText: func(_ int, body []byte) string {
			return jsonMessage(body, "message", "code")
		},
		secrets: []string{token},
	}}, name: "Hetzner", defaultTTL: 1, minTTL: 60}
}

type hetznerSets struct{ api *api }

type hetznerMeta struct {
	Pagination *struct {
		NextPage *int `json:"next_page"`
	} `json:"pagination"`
}

// last reports whether a page of n items (of at most per) is the last.
func (m hetznerMeta) last(n, per int) bool {
	if n == 0 {
		return true
	}
	if m.Pagination != nil {
		return m.Pagination.NextPage == nil
	}
	return n < per
}

type hetznerRecord struct {
	Value   string `json:"value"`
	Comment string `json:"comment,omitempty"`
}

type hetznerRRSet struct {
	Name    string          `json:"name"`
	Type    string          `json:"type"`
	TTL     *int            `json:"ttl"`
	Records []hetznerRecord `json:"records"`
}

type hetznerAction struct {
	ID     int64  `json:"id"`
	Status string `json:"status"`
	Error  *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (h *hetznerSets) verify(ctx context.Context) error {
	var out struct {
		Zones []struct{} `json:"zones"`
	}
	return h.api.do(ctx, http.MethodGet, "/zones?per_page=1", nil, &out)
}

func (h *hetznerSets) zones(ctx context.Context) ([]Zone, error) {
	const per = 50
	zones := []Zone{}
	for page := 1; page <= MaxZones/per; page++ {
		var out struct {
			Zones []struct {
				ID     int64  `json:"id"`
				Name   string `json:"name"`
				Mode   string `json:"mode"`
				Status string `json:"status"`
				NS     struct {
					Assigned   []string `json:"assigned"`
					Delegation string   `json:"delegation_status"`
				} `json:"authoritative_nameservers"`
			} `json:"zones"`
			Meta hetznerMeta `json:"meta"`
		}
		path := fmt.Sprintf("/zones?mode=primary&sort=name&per_page=%d&page=%d", per, page)
		if err := h.api.do(ctx, http.MethodGet, path, nil, &out); err != nil {
			return nil, err
		}
		for _, z := range out.Zones {
			id, name := strconv.FormatInt(z.ID, 10), Fqdn(z.Name)
			if (z.Mode != "" && z.Mode != "primary") || z.ID <= 0 || !ZoneIDRe.MatchString(name) {
				continue
			}
			zone := Zone{ID: id, Name: name, Status: "active"}
			switch {
			case z.Status == "error":
				zone.Status = "error" // could not be published
			case slices.Contains([]string{"invalid", "lame", "unregistered"}, z.NS.Delegation):
				// The domain does not point at Hetzner's name servers.
				zone.Status = z.NS.Delegation
			}
			for _, ns := range z.NS.Assigned {
				if ns = Fqdn(ns); ns != "" {
					zone.NameServers = append(zone.NameServers, ns)
				}
			}
			zones = append(zones, zone)
		}
		if out.Meta.last(len(out.Zones), per) {
			break
		}
	}
	return zones, nil
}

func (h *hetznerSets) sets(ctx context.Context, z Zone, name string) ([]RRSet, bool, error) {
	const per = 50
	base := "/zones/" + pathEscape(z.ID) + "/rrsets?per_page=50"
	if name != "" {
		base += "&name=" + url.QueryEscape(Relative(name, z.Name))
	}
	sets := []RRSet{}
	values := 0
	for page := 1; ; page++ {
		if page > MaxRecords/per || values > MaxRecords {
			// The previous page was not the last.
			sortSets(sets)
			return sets, true, nil
		}
		var out struct {
			RRSets []hetznerRRSet `json:"rrsets"`
			Meta   hetznerMeta    `json:"meta"`
		}
		if err := h.api.do(ctx, http.MethodGet, fmt.Sprintf("%s&page=%d", base, page), nil, &out); err != nil {
			return nil, false, err
		}
		for _, s := range out.RRSets {
			set := RRSet{Name: Absolute(s.Name, z.Name), Type: strings.ToUpper(s.Type), TTL: 1}
			if name != "" && set.Name != Fqdn(name) {
				continue
			}
			if s.TTL != nil && *s.TTL > 1 {
				set.TTL = *s.TTL
			}
			for _, r := range s.Records {
				set.Values = append(set.Values, r.Value)
			}
			if len(set.Values) > 0 {
				values += len(set.Values)
				sets = append(sets, set)
			}
		}
		if out.Meta.last(len(out.RRSets), per) {
			break
		}
	}
	sortSets(sets)
	return sets, false, nil
}

// path is the URL of a record set.
func (h *hetznerSets) path(z Zone, s RRSet) string {
	return "/zones/" + pathEscape(z.ID) + "/rrsets/" + pathEscape(Relative(s.Name, z.Name)) + "/" + pathEscape(s.Type)
}

func hetznerRecords(values []string, comments map[string]string) []hetznerRecord {
	out := make([]hetznerRecord, 0, len(values))
	for _, v := range values {
		out = append(out, hetznerRecord{Value: v, Comment: comments[v]})
	}
	return out
}

// hetznerDiff returns the values of now that before lacks, and those of
// before that now lacks.
func hetznerDiff(now, before []string) (added, removed []string) {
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

func (h *hetznerSets) put(ctx context.Context, z Zone, set RRSet, old *RRSet) error {
	if old == nil {
		body := map[string]any{"name": Relative(set.Name, z.Name), "type": set.Type, "records": hetznerRecords(set.Values, nil)}
		if set.TTL > 1 {
			body["ttl"] = set.TTL
		}
		return h.act(ctx, http.MethodPost, "/zones/"+pathEscape(z.ID)+"/rrsets", body)
	}
	path := h.path(z, set)
	// Values are added and removed rather than the set rewritten when
	// possible: a value another client adds meanwhile (the other TXT record
	// of DNS-01) stays, and so do the comments of the other values.
	added, removed := hetznerDiff(set.Values, old.Values)
	var err error
	switch {
	case len(added) == 0 && len(removed) == 0:
	case len(removed) == 0:
		err = h.act(ctx, http.MethodPost, path+"/actions/add_records", map[string]any{"records": hetznerRecords(added, nil)})
	case len(added) == 0:
		err = h.act(ctx, http.MethodPost, path+"/actions/remove_records", map[string]any{"records": hetznerRecords(removed, nil)})
	default:
		// A value replaced by another: set_records, in one change (a CNAME
		// cannot have two values even for a moment). It drops comments, so
		// they are read first; the new value keeps the comment of the one
		// it replaces.
		comments := h.comments(ctx, path)
		if len(added) == 1 && len(removed) == 1 && comments[removed[0]] != "" {
			comments[added[0]] = comments[removed[0]]
		}
		err = h.act(ctx, http.MethodPost, path+"/actions/set_records", map[string]any{"records": hetznerRecords(set.Values, comments)})
	}
	if err != nil || set.TTL == old.TTL {
		return err
	}
	var ttl any // null: the zone's default TTL
	if set.TTL > 1 {
		ttl = set.TTL
	}
	return h.act(ctx, http.MethodPost, path+"/actions/change_ttl", map[string]any{"ttl": ttl})
}

// comments returns the comments of a set's values, or an empty map.
func (h *hetznerSets) comments(ctx context.Context, path string) map[string]string {
	var out struct {
		RRSet hetznerRRSet `json:"rrset"`
	}
	m := map[string]string{}
	if h.api.do(ctx, http.MethodGet, path, nil, &out) == nil {
		for _, r := range out.RRSet.Records {
			if r.Comment != "" {
				m[r.Value] = r.Comment
			}
		}
	}
	return m
}

func (h *hetznerSets) remove(ctx context.Context, z Zone, set RRSet) error {
	path := h.path(z, set)
	if len(set.Values) == 0 || len(set.Values) > 50 {
		return h.act(ctx, http.MethodDelete, path, nil)
	}
	// Removing the values deletes the set too, but keeps a value another
	// client added meanwhile.
	return h.act(ctx, http.MethodPost, path+"/actions/remove_records", map[string]any{"records": hetznerRecords(set.Values, nil)})
}

// act makes a change and waits for it. Hetzner makes changes
// asynchronously ("actions") and refuses another change of the zone while
// one runs (423 locked), so each change is waited for, at most
// hetznerActionWait: the panel's next change (the second TXT record of
// DNS-01, the e-mail helper's records, the two steps of a renamed record)
// then finds the zone free, a change that fails late is reported, and
// DNS-01 starts looking for its record once it is published. A change that
// is still running after the wait was accepted and counts as made. A zone
// locked by someone else's change, or changed during the request (409
// conflict), is tried again within the same time.
func (h *hetznerSets) act(ctx context.Context, method, path string, in any) error {
	var body []byte
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = b
	}
	deadline := time.Now().Add(hetznerActionWait)
	for {
		status, data, err := h.api.raw(ctx, method, path, "application/json", body)
		if err == nil {
			var out struct {
				Action *hetznerAction `json:"action"`
			}
			if len(bytes.TrimSpace(data)) > 0 && json.Unmarshal(data, &out) != nil {
				return fmt.Errorf("%s API: unexpected answer (HTTP %d)", h.api.name, status)
			}
			return h.wait(ctx, out.Action, deadline)
		}
		code := jsonMessage(data, "code")
		busy := status == http.StatusLocked && code == "locked" || status == http.StatusConflict && code == "conflict"
		if !busy || time.Now().Add(hetznerPoll).After(deadline) {
			return err
		}
		if err := hetznerSleep(ctx, hetznerPoll); err != nil {
			return err
		}
	}
}

// wait waits until an action is no longer running, or the deadline.
func (h *hetznerSets) wait(ctx context.Context, a *hetznerAction, deadline time.Time) error {
	for a != nil {
		switch a.Status {
		case "success":
			return nil
		case "error":
			text := "the change failed"
			if a.Error != nil {
				if m := strings.TrimSpace(a.Error.Message); m != "" {
					text = m
				} else if c := strings.TrimSpace(a.Error.Code); c != "" {
					text = c
				}
			}
			return &Error{Provider: h.api.name, Kind: ErrOther, Text: h.api.clean(text)}
		}
		if a.ID <= 0 || time.Now().Add(hetznerPoll).After(deadline) {
			return nil
		}
		if err := hetznerSleep(ctx, hetznerPoll); err != nil {
			return err
		}
		var out struct {
			Action *hetznerAction `json:"action"`
		}
		if err := h.api.do(ctx, http.MethodGet, fmt.Sprintf("/zones/actions/%d", a.ID), nil, &out); err != nil {
			// The change was accepted; only its progress is unknown.
			return ctx.Err()
		}
		a = out.Action
	}
	return nil
}

func hetznerSleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

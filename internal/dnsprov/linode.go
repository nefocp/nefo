package dnsprov

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Akamai (Linode)'s DNS Manager, API v4.
// Docs: https://techdocs.akamai.com/linode-api/reference/get-domains ,
// …/get-domain-records , …/post-domain-record , …/put-domain-record ,
// …/delete-domain-record , …/pagination , …/filtering-and-sorting ,
// …/errors , …/401.md and …/403.md
// - Auth: "Authorization: Bearer <personal access token>"; the token needs
//   Domains Read/Write (OAuth scope domains:read_write).
// - Lists are paged: ?page=N&page_size=25…500 → {"data":[…],"page","pages","results"}.
//   Filters go in the X-Filter header as JSON, {"name":"www"} for an
//   exact match on a filterable field.
// - GET /v4/domains → domains {"id","domain","type":"master"|"slave","status",…};
//   only master domains can be edited.
// - GET /v4/domains/{id}/records → records {"id","type","name","target",
//   "priority","ttl_sec","tag",…}; names are relative ("" for the apex);
//   CAA records carry their tag (issue, issuewild, iodef) in "tag" and the
//   value in "target", without flags; TXT targets are the plain text.
// - ttl_sec: 0 is the domain's default TTL; other values are rounded to the
//   nearest of 300, 3600, 7200, 14400, 28800, 57600, 86400, 172800, 345600,
//   604800, 1209600 and 2419200.
// - POST …/records {"type","name","target","priority","ttl_sec","tag"} → 200
//   the record; PUT …/records/{id} (the same fields without "type", which
//   the body may not carry) → 200 the record; DELETE …/records/{id} → 200 {}.
//   Targets "accept a trailing period" except for A, AAAA and CAA.
// - Errors: {"errors":[{"field","reason"}]} with 400, 401 (token invalid or
//   expired), 403 (the token lacks the scope), 404, 429.
// - DNS Manager regenerates the zones on Linode's name servers in batches:
//   Linode has said every quarter hour, and up to 30 minutes; recent
//   reports see changes within a few minutes. DNS-01 waits the most the
//   panel allows.

// linodeAPI is the API's base URL; tests point it at a fake server.
var linodeAPI = "https://api.linode.com/v4"

func init() {
	register(&Info{Kind: Linode, Name: "Akamai (Linode)", Fields: []Field{{Key: "token", Secret: true}},
		MinTTL: 300, DefaultTTL: 1, Wait: 8 * time.Minute,
		TokenURL: "https://cloud.linode.com/profile/tokens",
		New:      func(c map[string]string) Provider { return newLinode(c["token"]) }})
}

type linode struct{ api *api }

func newLinode(token string) *linode {
	return &linode{api: &api{
		name:    "Akamai (Linode)",
		base:    linodeAPI,
		auth:    func(req *http.Request, _ []byte) { req.Header.Set("Authorization", "Bearer "+token) },
		errText: linodeErrText,
		secrets: []string{token},
	}}
}

// linodeErrText reads {"errors":[{"field","reason"}]}.
func linodeErrText(_ int, body []byte) string {
	var out struct {
		Errors []struct {
			Field  string `json:"field"`
			Reason string `json:"reason"`
		} `json:"errors"`
	}
	if json.Unmarshal(body, &out) != nil {
		return ""
	}
	var parts []string
	for _, e := range out.Errors {
		if len(parts) == 3 {
			break
		}
		switch {
		case e.Reason == "":
		case e.Field != "":
			parts = append(parts, e.Field+": "+e.Reason)
		default:
			parts = append(parts, e.Reason)
		}
	}
	return strings.Join(parts, "; ")
}

// filtered is the API with an X-Filter header on every request.
func (l *linode) filtered(filter any) *api {
	f, _ := json.Marshal(filter)
	a := *l.api
	auth := a.auth
	a.auth = func(req *http.Request, body []byte) {
		auth(req, body)
		req.Header.Set("X-Filter", string(f))
	}
	return &a
}

type linodeRecord struct {
	ID       int64   `json:"id"`
	Type     string  `json:"type"`
	Name     string  `json:"name"`
	Target   string  `json:"target"`
	Priority *int    `json:"priority"`
	TTL      int     `json:"ttl_sec"`
	Tag      *string `json:"tag"`
}

type linodePage struct {
	Page  int `json:"page"`
	Pages int `json:"pages"`
}

func (l *linode) Verify(ctx context.Context) error {
	var out struct {
		Data []struct{} `json:"data"`
	}
	return l.api.do(ctx, http.MethodGet, "/domains?page=1&page_size=25", nil, &out)
}

func (l *linode) Zones(ctx context.Context) ([]Zone, error) {
	const per = 500
	zones := []Zone{}
	for page := 1; page <= MaxZones/per; page++ {
		var out struct {
			Data []struct {
				ID     int64  `json:"id"`
				Domain string `json:"domain"`
				Type   string `json:"type"`
				Status string `json:"status"`
			} `json:"data"`
			linodePage
		}
		if err := l.api.do(ctx, http.MethodGet, fmt.Sprintf("/domains?page=%d&page_size=%d", page, per), nil, &out); err != nil {
			return nil, err
		}
		for _, d := range out.Data {
			// Slave zones are copies of another server's: read-only.
			if !strings.EqualFold(d.Type, "master") {
				continue
			}
			id, n := strconv.FormatInt(d.ID, 10), Fqdn(d.Domain)
			if d.ID <= 0 || !ZoneIDRe.MatchString(n) {
				continue
			}
			status := strings.ToLower(Clean(d.Status, 30))
			if status == "" {
				status = "active"
			}
			zones = append(zones, Zone{ID: id, Name: n, Status: status})
		}
		if page >= out.Pages || len(out.Data) == 0 {
			break
		}
	}
	return zones, nil
}

func (l *linode) record(z Zone, r linodeRecord) Record {
	rec := Record{ID: strconv.FormatInt(r.ID, 10), Type: strings.ToUpper(r.Type), Name: Absolute(r.Name, z.Name), Content: r.Target, TTL: r.TTL}
	if r.TTL == 0 {
		rec.TTL = 1 // the domain's default
	}
	switch rec.Type {
	case "CNAME", "MX", "NS", "PTR":
		rec.Content = Fqdn(r.Target)
		if rec.Type == "MX" {
			rec.Priority = r.Priority
		}
	case "TXT":
		rec.Content = TXTText(r.Target)
	case "CAA":
		tag := ""
		if r.Tag != nil {
			tag = strings.ToLower(*r.Tag)
		}
		rec.Data = &CAAData{Tag: tag, Value: r.Target}
		rec.Content = CAAContent(*rec.Data)
	}
	return rec
}

func (l *linode) Records(ctx context.Context, z Zone, name string) ([]Record, bool, error) {
	const per = 500
	name = Fqdn(name)
	a := l.api
	if name != "" && name != Fqdn(z.Name) {
		a = l.filtered(map[string]string{"name": Relative(name, z.Name)})
	}
	recs := []Record{}
	for page := 1; page <= MaxRecords/per; page++ {
		var out struct {
			Data []linodeRecord `json:"data"`
			linodePage
		}
		if err := a.do(ctx, http.MethodGet, fmt.Sprintf("/domains/%s/records?page=%d&page_size=%d", pathEscape(z.ID), page, per), nil, &out); err != nil {
			return nil, false, err
		}
		for _, r := range out.Data {
			if r.ID <= 0 {
				continue
			}
			if rec := l.record(z, r); name == "" || rec.Name == name {
				if len(recs) == MaxRecords {
					return recs, true, nil
				}
				recs = append(recs, rec)
			}
		}
		if page >= out.Pages || len(out.Data) == 0 {
			return recs, false, nil
		}
	}
	return recs, true, nil
}

// body is a record as Linode takes it (without the type).
func (l *linode) body(z Zone, s Spec) (linodeRecord, error) {
	name := Relative(s.Name, z.Name)
	if name == "@" {
		name = ""
	}
	r := linodeRecord{Type: s.Type, Name: name, Target: s.Content, TTL: s.TTL}
	switch {
	case s.TTL <= 1:
		r.TTL = 0 // the domain's default
	case s.TTL < 300:
		r.TTL = 300
	}
	switch s.Type {
	case "CNAME":
		r.Target = Fqdn(s.Content) + "."
	case "MX":
		p := s.Priority
		r.Target, r.Priority = Fqdn(s.Content)+".", &p
	case "TXT":
		r.Target = TXTText(s.Content)
	case "CAA":
		if s.Data == nil {
			return r, fmt.Errorf("Akamai (Linode) API: a CAA record needs its data")
		}
		if s.Data.Flags != 0 {
			return r, &Error{Provider: "Akamai (Linode)", Text: "Linode's CAA records have no flags; use flags 0"}
		}
		tag := s.Data.Tag
		r.Target, r.Tag = s.Data.Value, &tag
	}
	return r, nil
}

func (r linodeRecord) fields(withType bool) map[string]any {
	m := map[string]any{"name": r.Name, "target": r.Target, "ttl_sec": r.TTL}
	if withType {
		m["type"] = r.Type
	}
	if r.Priority != nil {
		m["priority"] = *r.Priority
	}
	if r.Tag != nil {
		m["tag"] = *r.Tag
	}
	return m
}

func (l *linode) Create(ctx context.Context, z Zone, s Spec) (*Record, error) {
	b, err := l.body(z, s)
	if err != nil {
		return nil, err
	}
	var out linodeRecord
	if err := l.api.do(ctx, http.MethodPost, "/domains/"+pathEscape(z.ID)+"/records", b.fields(true), &out); err != nil {
		return nil, err
	}
	if out.ID <= 0 {
		return nil, fmt.Errorf("Akamai (Linode) API: unexpected answer (no record ID)")
	}
	rec := l.record(z, out)
	return &rec, nil
}

func (l *linode) Update(ctx context.Context, z Zone, old Record, s Spec) (*Record, error) {
	b, err := l.body(z, s)
	if err != nil {
		return nil, err
	}
	var out linodeRecord
	if err := l.api.do(ctx, http.MethodPut, "/domains/"+pathEscape(z.ID)+"/records/"+pathEscape(old.ID), b.fields(false), &out); err != nil {
		return nil, err
	}
	if out.ID <= 0 {
		return nil, fmt.Errorf("Akamai (Linode) API: unexpected answer (no record ID)")
	}
	rec := l.record(z, out)
	return &rec, nil
}

func (l *linode) Delete(ctx context.Context, z Zone, old Record) error {
	return l.api.do(ctx, http.MethodDelete, "/domains/"+pathEscape(z.ID)+"/records/"+pathEscape(old.ID), nil, nil)
}

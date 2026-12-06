package dnsprov

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Vultr's DNS, API v2.
// Docs: https://www.vultr.com/api/#tag/dns (the operations list-dns-domains,
// list-dns-domain-records, create-dns-domain-record,
// update-dns-domain-record and delete-dns-domain-record) and the API's
// introduction (https://www.vultr.com/api/#section/Introduction: response
// codes, "Meta and Pagination"); API access control:
// https://docs.vultr.com/platform/other/api/manage-api-access-control
// - Auth: "Authorization: Bearer <API key>". When the account's API access
//   control lists addresses, others are refused with 401
//   {"error":"Unauthorized IP address: 198.51.100.7"}.
// - GET /v2/domains?per_page=&cursor= → {"domains":[{"domain","date_created","dns_sec"}],
//   "meta":{"total","links":{"next","prev"}}}; per_page at most 500; the
//   next page is asked with cursor=<meta.links.next>, which is "" on the last.
// - GET /v2/domains/{domain}/records?per_page=&cursor= →
//   {"records":[{"id","type","name","data","priority","ttl"}],"meta":{…}};
//   IDs are UUIDs, names are relative ("" for the apex); no name filter.
// - POST /v2/domains/{domain}/records {"name","type","data","ttl","priority"}
//   → 201 {"record":{…}}; PATCH …/records/{id} {"name","data","ttl","priority"}
//   → 204 without a body (the type cannot change); DELETE …/records/{id} → 204.
// - TXT data is one "quoted" string: Vultr refuses quotes anywhere else
//   ("Quotes may only appear at the beginning and end of the data") and
//   lists TXT data quoted. CAA data is the zone-file form: 0 issue "ca.example".
//   CNAME and MX data are host names without the final dot, the MX
//   priority is separate.
// - Errors: every 4xx answer is a JSON object with an "error" text.

// vultrAPI is the API's base URL; tests point it at a fake server.
var vultrAPI = "https://api.vultr.com/v2"

func init() {
	register(&Info{Kind: Vultr, Name: "Vultr", Fields: []Field{{Key: "api_key", Secret: true}},
		MinTTL: 120, DefaultTTL: 300, Wait: 3 * time.Minute,
		TokenURL: "https://my.vultr.com/settings/#settingsapi",
		New:      func(c map[string]string) Provider { return newVultr(c["api_key"]) }})
}

type vultr struct{ api *api }

func newVultr(key string) *vultr {
	return &vultr{api: &api{
		name: "Vultr",
		base: vultrAPI,
		auth: func(req *http.Request, _ []byte) { req.Header.Set("Authorization", "Bearer "+key) },
		errText: func(_ int, body []byte) string {
			return jsonMessage(body, "error", "message")
		},
		secrets: []string{key},
	}}
}

type vultrRecord struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Data     string `json:"data"`
	Priority *int   `json:"priority"`
	TTL      int    `json:"ttl"`
}

type vultrMeta struct {
	Total int `json:"total"`
	Links struct {
		Next string `json:"next"`
	} `json:"links"`
}

// do is api.do; a refusal because of the account's API access control is
// a missing permission, not wrong credentials, whatever its status.
func (v *vultr) do(ctx context.Context, method, path string, in, out any) error {
	err := v.api.do(ctx, method, path, in, out)
	var e *Error
	if errors.As(err, &e) && strings.Contains(strings.ToLower(e.Text), "unauthorized ip") {
		e.Kind, e.Why = ErrDenied, WhyIP
	}
	return err
}

func (v *vultr) Verify(ctx context.Context) error {
	var out struct {
		Domains []struct{} `json:"domains"`
	}
	return v.do(ctx, http.MethodGet, "/domains?per_page=1", nil, &out)
}

func (v *vultr) Zones(ctx context.Context) ([]Zone, error) {
	const per = 500
	zones := []Zone{}
	cursor := ""
	for page := 0; page < MaxZones/per && len(zones) < MaxZones; page++ {
		path := fmt.Sprintf("/domains?per_page=%d", per)
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		var out struct {
			Domains []struct {
				Domain string `json:"domain"`
			} `json:"domains"`
			Meta vultrMeta `json:"meta"`
		}
		if err := v.do(ctx, http.MethodGet, path, nil, &out); err != nil {
			return nil, err
		}
		for _, d := range out.Domains {
			if n := Fqdn(d.Domain); ZoneIDRe.MatchString(n) && len(zones) < MaxZones {
				zones = append(zones, Zone{ID: n, Name: n, Status: "active"})
			}
		}
		next := out.Meta.Links.Next
		if next == "" || next == cursor || len(out.Domains) == 0 {
			break
		}
		cursor = next
	}
	return zones, nil
}

func (v *vultr) record(z Zone, r vultrRecord) Record {
	rec := Record{ID: r.ID, Type: strings.ToUpper(r.Type), Name: Absolute(r.Name, z.Name), Content: r.Data, TTL: r.TTL}
	switch rec.Type {
	case "CNAME", "MX", "NS", "PTR":
		rec.Content = Fqdn(r.Data)
		if rec.Type == "MX" {
			rec.Priority = r.Priority
		}
	case "TXT":
		rec.Content = TXTText(r.Data)
	case "CAA":
		p := ParseZoneValue(rec.Name, "CAA", r.Data)
		rec.Content, rec.Data = p.Content, p.Data
	}
	return rec
}

func (v *vultr) Records(ctx context.Context, z Zone, name string) ([]Record, bool, error) {
	const per = 500
	name = Fqdn(name)
	recs := []Record{}
	cursor := ""
	for page := 0; page < MaxRecords/per; page++ {
		path := fmt.Sprintf("/domains/%s/records?per_page=%d", pathEscape(z.ID), per)
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		var out struct {
			Records []vultrRecord `json:"records"`
			Meta    vultrMeta     `json:"meta"`
		}
		if err := v.do(ctx, http.MethodGet, path, nil, &out); err != nil {
			return nil, false, err
		}
		for _, r := range out.Records {
			if !RecordIDRe.MatchString(r.ID) {
				continue
			}
			if rec := v.record(z, r); name == "" || rec.Name == name {
				if len(recs) == MaxRecords {
					return recs, true, nil
				}
				recs = append(recs, rec)
			}
		}
		next := out.Meta.Links.Next
		if next == "" || next == cursor || len(out.Records) == 0 {
			return recs, false, nil
		}
		cursor = next
	}
	return recs, true, nil
}

// vultrTTL is the TTL Vultr gets for the spec's.
func vultrTTL(ttl int) int {
	switch {
	case ttl <= 1:
		return 300
	case ttl < 120:
		return 120
	}
	return ttl
}

// vultrQuoted is a TXT text as Vultr takes it: one quoted string, even
// past 255 bytes.
func vultrQuoted(text string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(text) + `"`
}

// body is a record as Vultr takes it (without the type).
func (v *vultr) body(z Zone, s Spec) vultrRecord {
	name := Relative(s.Name, z.Name)
	if name == "@" {
		name = ""
	}
	r := vultrRecord{Type: s.Type, Name: name, Data: s.Content, TTL: vultrTTL(s.TTL)}
	switch s.Type {
	case "CNAME":
		r.Data = Fqdn(s.Content)
	case "MX":
		p := s.Priority
		r.Data, r.Priority = Fqdn(s.Content), &p
	case "TXT":
		r.Data = vultrQuoted(TXTText(s.Content))
	case "CAA":
		r.Data = ZoneValue(s)
	}
	return r
}

func (r vultrRecord) fields(withType bool) map[string]any {
	m := map[string]any{"name": r.Name, "data": r.Data, "ttl": r.TTL}
	if withType {
		m["type"] = r.Type
	}
	if r.Priority != nil {
		m["priority"] = *r.Priority
	}
	return m
}

func (v *vultr) Create(ctx context.Context, z Zone, s Spec) (*Record, error) {
	var out struct {
		Record vultrRecord `json:"record"`
	}
	if err := v.do(ctx, http.MethodPost, "/domains/"+pathEscape(z.ID)+"/records", v.body(z, s).fields(true), &out); err != nil {
		return nil, err
	}
	if !RecordIDRe.MatchString(out.Record.ID) {
		return nil, fmt.Errorf("Vultr API: unexpected answer (no record ID)")
	}
	rec := v.record(z, out.Record)
	return &rec, nil
}

func (v *vultr) Update(ctx context.Context, z Zone, old Record, s Spec) (*Record, error) {
	b := v.body(z, s)
	if err := v.do(ctx, http.MethodPatch, "/domains/"+pathEscape(z.ID)+"/records/"+pathEscape(old.ID), b.fields(false), nil); err != nil {
		return nil, err
	}
	// Vultr answers 204 without the record: it is what was sent.
	b.ID, b.Type = old.ID, old.Type
	rec := v.record(z, b)
	return &rec, nil
}

func (v *vultr) Delete(ctx context.Context, z Zone, old Record) error {
	return v.do(ctx, http.MethodDelete, "/domains/"+pathEscape(z.ID)+"/records/"+pathEscape(old.ID), nil, nil)
}

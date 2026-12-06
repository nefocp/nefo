package dnsprov

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// DigitalOcean's DNS, API v2.
// Docs: https://docs.digitalocean.com/reference/api/reference/domains/ and
// https://docs.digitalocean.com/reference/api/reference/domain-records/
// - Auth: "Authorization: Bearer <token>"; a custom-scoped token needs
//   domain:read and domain:update (domain:create and domain:delete for
//   records).
// - GET /v2/domains?page=&per_page= → {"domains":[{"name","ttl"}], "meta":{"total"}}
// - GET /v2/domains/{domain}/records?name=<fqdn>&page=&per_page= (at most 200)
//   → {"domain_records":[{"id","type","name","data","priority","ttl","flags","tag"}], "meta":{"total"}};
//   names are relative ("@", "www"), the name filter takes the full name.
// - POST /v2/domains/{domain}/records → 201 {"domain_record":{…}};
//   PUT …/records/{id} → 200 {"domain_record":{…}}; DELETE …/records/{id} → 204.
// - Errors: {"id":"unauthorized","message":"Unable to authenticate you"} with 401, 403, 404, 422, 429.

// digitaloceanAPI is the API's base URL; tests point it at a fake server.
var digitaloceanAPI = "https://api.digitalocean.com/v2"

func init() {
	register(&Info{Kind: DigitalOcean, Name: "DigitalOcean", Fields: []Field{{Key: "token", Secret: true}},
		MinTTL: 30, DefaultTTL: 1800, Wait: 3 * time.Minute,
		TokenURL: "https://cloud.digitalocean.com/account/api/tokens",
		New:      func(c map[string]string) Provider { return newDigitalOcean(c["token"]) }})
}

type digitalOcean struct{ api *api }

func newDigitalOcean(token string) *digitalOcean {
	return &digitalOcean{api: &api{
		name: "DigitalOcean",
		base: digitaloceanAPI,
		auth: func(req *http.Request, _ []byte) { req.Header.Set("Authorization", "Bearer "+token) },
		errText: func(_ int, body []byte) string {
			return jsonMessage(body, "message", "id")
		},
		secrets: []string{token},
	}}
}

type doRecord struct {
	ID       int64  `json:"id"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Data     string `json:"data"`
	Priority *int   `json:"priority"`
	TTL      int    `json:"ttl"`
	Flags    *int   `json:"flags"`
	Tag      string `json:"tag"`
}

type doMeta struct {
	Total int `json:"total"`
}

func (d *digitalOcean) Verify(ctx context.Context) error {
	var out struct {
		Domains []struct{} `json:"domains"`
	}
	return d.api.do(ctx, http.MethodGet, "/domains?per_page=1", nil, &out)
}

func (d *digitalOcean) Zones(ctx context.Context) ([]Zone, error) {
	const per = 50 // each domain comes with its zone file
	zones := []Zone{}
	for page := 1; page <= MaxZones/per; page++ {
		var out struct {
			Domains []struct {
				Name string `json:"name"`
			} `json:"domains"`
			Meta doMeta `json:"meta"`
		}
		if err := d.api.do(ctx, http.MethodGet, fmt.Sprintf("/domains?per_page=%d&page=%d", per, page), nil, &out); err != nil {
			return nil, err
		}
		for _, z := range out.Domains {
			if n := Fqdn(z.Name); ZoneIDRe.MatchString(n) {
				zones = append(zones, Zone{ID: n, Name: n, Status: "active"})
			}
		}
		if len(out.Domains) < per || page*per >= out.Meta.Total {
			break
		}
	}
	return zones, nil
}

func (d *digitalOcean) record(z Zone, r doRecord) Record {
	rec := Record{ID: strconv.FormatInt(r.ID, 10), Type: r.Type, Name: Absolute(r.Name, z.Name), Content: r.Data, TTL: r.TTL}
	switch r.Type {
	case "CNAME", "MX", "NS":
		if r.Data == "@" {
			rec.Content = z.Name
		} else {
			rec.Content = Fqdn(r.Data)
		}
		if r.Type == "MX" {
			rec.Priority = r.Priority
		}
	case "CAA":
		flags := 0
		if r.Flags != nil {
			flags = *r.Flags
		}
		rec.Data = &CAAData{Flags: flags, Tag: r.Tag, Value: r.Data}
		rec.Content = CAAContent(*rec.Data)
	}
	return rec
}

func (d *digitalOcean) Records(ctx context.Context, z Zone, name string) ([]Record, bool, error) {
	const per = 200
	recs := []Record{}
	base := "/domains/" + pathEscape(z.ID) + "/records?per_page=200"
	if name != "" {
		base += "&name=" + url.QueryEscape(name)
	}
	for page := 1; page <= MaxRecords/per; page++ {
		var out struct {
			Records []doRecord `json:"domain_records"`
			Meta    doMeta     `json:"meta"`
		}
		if err := d.api.do(ctx, http.MethodGet, fmt.Sprintf("%s&page=%d", base, page), nil, &out); err != nil {
			return nil, false, err
		}
		for _, r := range out.Records {
			recs = append(recs, d.record(z, r))
		}
		if len(out.Records) < per || page*per >= out.Meta.Total {
			return recs, false, nil
		}
	}
	return recs, true, nil
}

// body is a record as DigitalOcean takes it.
func (d *digitalOcean) body(z Zone, s Spec) map[string]any {
	ttl := s.TTL
	if ttl <= 1 {
		ttl = 1800
	}
	b := map[string]any{"type": s.Type, "name": Relative(s.Name, z.Name), "ttl": ttl}
	switch s.Type {
	case "CNAME":
		b["data"] = Fqdn(s.Content) + "."
	case "MX":
		b["data"] = Fqdn(s.Content) + "."
		b["priority"] = s.Priority
	case "TXT":
		b["data"] = TXTText(s.Content)
	case "CAA":
		if s.Data != nil {
			b["data"], b["flags"], b["tag"] = s.Data.Value, s.Data.Flags, s.Data.Tag
		}
	default:
		b["data"] = s.Content
	}
	return b
}

func (d *digitalOcean) Create(ctx context.Context, z Zone, s Spec) (*Record, error) {
	var out struct {
		Record doRecord `json:"domain_record"`
	}
	if err := d.api.do(ctx, http.MethodPost, "/domains/"+pathEscape(z.ID)+"/records", d.body(z, s), &out); err != nil {
		return nil, err
	}
	rec := d.record(z, out.Record)
	return &rec, nil
}

func (d *digitalOcean) Update(ctx context.Context, z Zone, old Record, s Spec) (*Record, error) {
	var out struct {
		Record doRecord `json:"domain_record"`
	}
	if err := d.api.do(ctx, http.MethodPut, "/domains/"+pathEscape(z.ID)+"/records/"+pathEscape(old.ID), d.body(z, s), &out); err != nil {
		return nil, err
	}
	rec := d.record(z, out.Record)
	return &rec, nil
}

func (d *digitalOcean) Delete(ctx context.Context, z Zone, old Record) error {
	return d.api.do(ctx, http.MethodDelete, "/domains/"+pathEscape(z.ID)+"/records/"+pathEscape(old.ID), nil, nil)
}

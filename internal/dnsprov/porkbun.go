package dnsprov

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Porkbun's API v3.
// Docs: https://porkbun.com/api/json/v3/documentation , its Markdown form
// https://porkbun.com/llms-full.txt (authentication, HTTP status codes,
// error codes, API key restrictions), https://porkbun.com/llms/dns and
// https://porkbun.com/llms/domain , and the OpenAPI document
// https://porkbun.com/api/json/v3/spec
// - Every call is a POST with a JSON body carrying "apikey" and
//   "secretapikey" (never in the URL). Answers carry "status":"SUCCESS" or
//   "ERROR" with "message" and a "code" (INVALID_API_KEYS_001,
//   IP_NOT_ALLOWED, DOMAIN_NOT_ALLOWED, INSUFFICIENT_SCOPE,
//   API_ACCESS_DISABLED, INVALID_DOMAIN, INVALID_RECORD_ID, …), with HTTP
//   400 or 403 (an ERROR is also read from an HTTP 200).
// - A domain can only be changed over the API once it is opted in to API
//   access (per domain, or for all domains, in the account):
//   API_ACCESS_DISABLED, "Domain is not opted in to API access."
// - POST /ping → {"status","yourIp","credentialsValid":true,"scopes",…}.
// - POST /domain/listAll {"start"} → {"domains":[{"domain","status",
//   "apiAccess":0|1,"notLocal":0|1,…}]}, up to 1000 a call, "start" is the
//   offset.
// - POST /dns/retrieve/{domain} → {"records":[{"id","name","type",
//   "content","ttl","prio","notes"}]}: every record but SOA and Porkbun's
//   own NS; IDs, TTLs and priorities are strings, names are FULL names; no
//   paging (a zone holds at most 2,500 records).
// - POST /dns/create/{domain} {"name","type","content","ttl","prio"} →
//   {"id":123} (a number); names are relative ("" for the apex). The TTL's
//   minimum is the account's (typically 600); 0 or none gives that
//   minimum. An exact duplicate is refused with DUPLICATE_RECORD and its
//   "existingId".
// - POST /dns/edit/{domain}/{id} (the same fields) and
//   POST /dns/delete/{domain}/{id} → {"status":"SUCCESS"}.
// - Contents: TXT is the plain text, CNAME and MX a host name (the MX
//   priority in "prio"), CAA the zone-file form 0 issue "ca.example".

// porkbunAPI is the API's base URL; tests point it at a fake server.
var porkbunAPI = "https://api.porkbun.com/api/json/v3"

func init() {
	register(&Info{Kind: Porkbun, Name: "Porkbun",
		Fields: []Field{{Key: "api_key", Secret: true}, {Key: "secret_api_key", Secret: true}},
		MinTTL: 600, DefaultTTL: 1, Wait: 5 * time.Minute,
		TokenURL: "https://porkbun.com/account/api",
		New:      func(c map[string]string) Provider { return newPorkbun(c["api_key"], c["secret_api_key"]) }})
}

type porkbun struct {
	api         *api
	key, secret string
}

func newPorkbun(key, secret string) *porkbun {
	return &porkbun{key: key, secret: secret, api: &api{
		name: "Porkbun",
		base: porkbunAPI,
		errText: func(_ int, body []byte) string {
			return jsonMessage(body, "message", "code")
		},
		secrets: []string{key, secret},
	}}
}

// porkbunNum is a number Porkbun sends as a string, a number or null.
type porkbunNum string

func (n *porkbunNum) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*n = porkbunNum(strings.TrimSpace(s))
		return nil
	}
	var f json.Number
	if json.Unmarshal(b, &f) == nil {
		*n = porkbunNum(f.String())
		return nil
	}
	*n = "" // null, or anything else
	return nil
}

func (n porkbunNum) int() (int, bool) {
	v, err := strconv.Atoi(string(n))
	return v, err == nil
}

// porkbunKind is the kind of a refusal, and why when it says, from its
// code or message.
func porkbunKind(code, msg string) (ErrKind, Why, bool) {
	msg = strings.ToLower(msg)
	switch strings.ToUpper(code) {
	case "INVALID_API_KEYS_001", "INVALID_TOKEN", "INVALID_USER", "API_KEY_REQUIRED":
		return ErrAuth, "", true
	case "IP_NOT_ALLOWED":
		return ErrDenied, WhyIP, true
	case "API_ACCESS_DISABLED":
		return ErrDenied, WhyAPIOff, true
	case "DOMAIN_NOT_ALLOWED", "INSUFFICIENT_SCOPE", "ACCOUNT_VERIFICATION_REQUIRED":
		return ErrDenied, "", true
	case "INVALID_DOMAIN", "DOMAIN_NOT_FOUND", "INVALID_RECORD_ID":
		return ErrNotFound, "", true
	}
	switch {
	case strings.Contains(msg, "invalid api key"):
		return ErrAuth, "", true
	case strings.Contains(msg, "not opted in to api access"):
		return ErrDenied, WhyAPIOff, true
	}
	return ErrOther, "", false
}

type porkbunAnswer struct {
	Status     string     `json:"status"`
	Code       string     `json:"code"`
	Message    string     `json:"message"`
	ExistingID porkbunNum `json:"existingId"`
}

// call posts in (with the keys) to path and decodes the answer into out.
// A refusal is an *Error, also when it comes with HTTP 200; its answer is
// returned too.
func (p *porkbun) call(ctx context.Context, path string, in map[string]any, out any) (porkbunAnswer, error) {
	body := map[string]any{}
	for k, v := range in {
		body[k] = v
	}
	body["apikey"], body["secretapikey"] = p.key, p.secret
	b, err := json.Marshal(body)
	if err != nil {
		return porkbunAnswer{}, err
	}
	status, data, err := p.api.raw(ctx, http.MethodPost, path, "application/json", b)
	var head porkbunAnswer
	json.Unmarshal(data, &head)
	var e *Error
	if errors.As(err, &e) {
		if k, why, ok := porkbunKind(head.Code, head.Message); ok {
			e.Kind, e.Why = k, why
		}
		return head, e
	}
	if err != nil {
		return head, err
	}
	if !strings.EqualFold(head.Status, "SUCCESS") {
		if len(bytes.TrimSpace(data)) == 0 || head.Status == "" && head.Message == "" {
			return head, fmt.Errorf("Porkbun API: unexpected answer (HTTP %d)", status)
		}
		e := p.api.refusal(status, data)
		e.Kind, e.Why, _ = porkbunKind(head.Code, head.Message)
		return head, e
	}
	if out != nil && json.Unmarshal(data, out) != nil {
		return head, fmt.Errorf("Porkbun API: unexpected answer (HTTP %d)", status)
	}
	return head, nil
}

func (p *porkbun) Verify(ctx context.Context) error {
	var out struct {
		CredentialsValid *bool `json:"credentialsValid"`
	}
	if _, err := p.call(ctx, "/ping", nil, &out); err != nil {
		return err
	}
	if out.CredentialsValid != nil && !*out.CredentialsValid {
		return &Error{Provider: "Porkbun", Kind: ErrAuth, Text: "the API keys were not accepted"}
	}
	return nil
}

func (p *porkbun) Zones(ctx context.Context) ([]Zone, error) {
	const per = 1000 // what /domain/listAll answers at most
	zones := []Zone{}
	start := 0
	for page := 0; page <= MaxZones/per && len(zones) < MaxZones; page++ {
		var out struct {
			Domains []struct {
				Domain    string     `json:"domain"`
				APIAccess porkbunNum `json:"apiAccess"`
				NotLocal  porkbunNum `json:"notLocal"`
			} `json:"domains"`
		}
		if _, err := p.call(ctx, "/domain/listAll", map[string]any{"start": start}, &out); err != nil {
			return nil, err
		}
		for _, d := range out.Domains {
			n := Fqdn(d.Domain)
			if !ZoneIDRe.MatchString(n) || len(zones) == MaxZones {
				continue
			}
			// Listed even without API access, so that the DNS page says
			// why its records cannot be read.
			status := "active"
			if v, ok := d.APIAccess.int(); ok && v == 0 {
				status = "API access off"
			} else if v, ok := d.NotLocal.int(); ok && v == 1 {
				status = "not authoritative"
			}
			zones = append(zones, Zone{ID: n, Name: n, Status: status})
		}
		if len(out.Domains) < per {
			break
		}
		start += len(out.Domains)
	}
	return zones, nil
}

type porkbunRecord struct {
	ID      porkbunNum `json:"id"`
	Name    string     `json:"name"`
	Type    string     `json:"type"`
	Content string     `json:"content"`
	TTL     porkbunNum `json:"ttl"`
	Prio    porkbunNum `json:"prio"`
}

func (p *porkbun) record(z Zone, r porkbunRecord) Record {
	rec := Record{ID: string(r.ID), Type: strings.ToUpper(r.Type), Name: Absolute(r.Name, z.Name), Content: r.Content}
	rec.TTL, _ = r.TTL.int()
	switch rec.Type {
	case "CNAME", "ALIAS", "MX", "NS":
		rec.Content = Fqdn(r.Content)
		if prio, ok := r.Prio.int(); ok && rec.Type == "MX" {
			rec.Priority = &prio
		}
	case "TXT":
		rec.Content = TXTText(r.Content)
	case "CAA":
		v := ParseZoneValue(rec.Name, "CAA", r.Content)
		rec.Content, rec.Data = v.Content, v.Data
	}
	return rec
}

func (p *porkbun) Records(ctx context.Context, z Zone, name string) ([]Record, bool, error) {
	var out struct {
		Records []porkbunRecord `json:"records"`
	}
	if _, err := p.call(ctx, "/dns/retrieve/"+pathEscape(z.ID), nil, &out); err != nil {
		return nil, false, err
	}
	name = Fqdn(name)
	recs := []Record{}
	for _, r := range out.Records {
		rec := p.record(z, r)
		if !RecordIDRe.MatchString(rec.ID) || (name != "" && rec.Name != name) {
			continue
		}
		if len(recs) == MaxRecords {
			return recs, true, nil
		}
		recs = append(recs, rec)
	}
	return recs, false, nil
}

// body is a record as Porkbun takes it.
func (p *porkbun) body(z Zone, s Spec) map[string]any {
	name := Relative(s.Name, z.Name)
	if name == "@" {
		name = ""
	}
	ttl := s.TTL
	switch {
	case ttl <= 1:
		ttl = 0 // the account's minimum
	case ttl < 600:
		ttl = 600
	}
	b := map[string]any{"name": name, "type": s.Type, "content": s.Content, "ttl": ttl}
	switch s.Type {
	case "CNAME":
		b["content"] = Fqdn(s.Content)
	case "MX":
		b["content"], b["prio"] = Fqdn(s.Content), s.Priority
	case "TXT":
		b["content"] = TXTText(s.Content)
	case "CAA":
		b["content"] = ZoneValue(s)
	}
	return b
}

// sent is the record that was sent, as Records would list it.
func (p *porkbun) sent(z Zone, id string, b map[string]any) *Record {
	r := porkbunRecord{ID: porkbunNum(id), Name: Absolute(b["name"].(string), z.Name), Type: b["type"].(string), Content: b["content"].(string)}
	if ttl := b["ttl"].(int); ttl > 0 {
		r.TTL = porkbunNum(strconv.Itoa(ttl))
	}
	if prio, ok := b["prio"].(int); ok {
		r.Prio = porkbunNum(strconv.Itoa(prio))
	}
	rec := p.record(z, r)
	if rec.TTL == 0 {
		rec.TTL = 1
	}
	return &rec
}

func (p *porkbun) Create(ctx context.Context, z Zone, s Spec) (*Record, error) {
	b := p.body(z, s)
	var out struct {
		ID porkbunNum `json:"id"`
	}
	head, err := p.call(ctx, "/dns/create/"+pathEscape(z.ID), b, &out)
	if err != nil {
		// The same record is already there (a retried DNS-01 for
		// example): Porkbun says to adopt it.
		if strings.EqualFold(head.Code, "DUPLICATE_RECORD") && RecordIDRe.MatchString(string(head.ExistingID)) {
			return p.sent(z, string(head.ExistingID), b), nil
		}
		return nil, err
	}
	if !RecordIDRe.MatchString(string(out.ID)) {
		return nil, fmt.Errorf("Porkbun API: unexpected answer (no record ID)")
	}
	return p.sent(z, string(out.ID), b), nil
}

func (p *porkbun) Update(ctx context.Context, z Zone, old Record, s Spec) (*Record, error) {
	b := p.body(z, s)
	if _, err := p.call(ctx, "/dns/edit/"+pathEscape(z.ID)+"/"+pathEscape(old.ID), b, nil); err != nil {
		return nil, err
	}
	return p.sent(z, old.ID, b), nil
}

func (p *porkbun) Delete(ctx context.Context, z Zone, old Record) error {
	_, err := p.call(ctx, "/dns/delete/"+pathEscape(z.ID)+"/"+pathEscape(old.ID), nil, nil)
	return err
}

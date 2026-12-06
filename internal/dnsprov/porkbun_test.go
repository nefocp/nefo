package dnsprov

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakePorkbun is Porkbun's API v3 as its docs describe it
// (https://porkbun.com/llms-full.txt, https://porkbun.com/llms/dns):
// POSTs with the keys in the JSON body, "status"/"code"/"message" answers,
// per-domain API access, listAll paged by "start", records with full
// names and string TTLs, a 600 s minimum TTL, DUPLICATE_RECORD.
type fakePorkbun struct {
	mu       sync.Mutex
	domains  []string
	noAPI    map[string]bool // domains not opted in to API access
	records  map[string][]porkbunFakeRecord
	nextID   int
	per      int    // domains per listAll answer
	mode     string // "ip": IP allow list refusal; "200": errors with HTTP 200, the old way
	calls    []string
	lastBody map[string]any
}

type porkbunFakeRecord struct {
	ID, Name, Type, Content string // Name relative
	TTL, Prio               int
}

func newFakePorkbun() *fakePorkbun {
	return &fakePorkbun{domains: []string{"example.com", "example.org", "locked.example"}, noAPI: map[string]bool{"locked.example": true},
		records: map[string][]porkbunFakeRecord{}, nextID: 300000000, per: 1000}
}

func (f *fakePorkbun) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.String())
	send := func(status int, v map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	fail := func(status int, code, msg string, extra ...any) {
		v := map[string]any{"status": "ERROR", "code": code, "message": msg}
		for i := 0; i+1 < len(extra); i += 2 {
			v[extra[i].(string)] = extra[i+1]
		}
		if f.mode == "200" {
			// The API before error codes: HTTP 200, a message only.
			status = 200
			delete(v, "code")
		}
		send(status, v)
	}
	if strings.Contains(r.URL.String(), "pk1_") || strings.Contains(r.URL.String(), "sk1_") {
		fail(400, "LEAK", "credentials in the URL")
		return
	}
	if r.Method != "POST" {
		fail(405, "METHOD_NOT_ALLOWED", "Method not allowed.")
		return
	}
	var in map[string]any
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(400, "INVALID_OR_EMPTY_JSON", "Request body is missing or not valid JSON.")
		return
	}
	f.lastBody = in
	if f.mode == "ip" {
		fail(403, "IP_NOT_ALLOWED", "This API key cannot be used from 198.51.100.7.")
		return
	}
	if str(in["apikey"]) != "pk1_good" || str(in["secretapikey"]) != "sk1_good" {
		fail(400, "INVALID_API_KEYS_001", "Invalid API key. (001)")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/json/v3")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	switch {
	case path == "/ping":
		send(200, map[string]any{"status": "SUCCESS", "yourIp": "203.0.113.9", "credentialsValid": true, "account": "someone", "scopes": []string{"full"}, "domains": []string{"all"}})
	case path == "/domain/listAll":
		start := num(in["start"])
		var out []any
		for i := start; i < len(f.domains) && i < start+f.per; i++ {
			d := f.domains[i]
			api := 1
			if f.noAPI[d] {
				api = 0
			}
			out = append(out, map[string]any{"domain": d, "status": "ACTIVE", "tld": d[strings.LastIndex(d, ".")+1:], "createDate": "2021-01-15 10:00:00",
				"expireDate": "2027-01-15 10:00:00", "securityLock": 1, "whoisPrivacy": 1, "autoRenew": 1, "apiAccess": api, "notLocal": 0})
		}
		send(200, map[string]any{"status": "SUCCESS", "count": len(out), "domains": out})
	case len(parts) >= 3 && parts[0] == "dns":
		dom := parts[2]
		if !contains(f.domains, dom) {
			fail(400, "INVALID_DOMAIN", "Invalid domain.", "account", "someone")
			return
		}
		if f.noAPI[dom] {
			fail(400, "API_ACCESS_DISABLED", "Domain is not opted in to API access.", "account", "someone")
			return
		}
		recs := f.records[dom]
		idx := -1
		if len(parts) == 4 {
			for i, x := range recs {
				if x.ID == parts[3] {
					idx = i
				}
			}
			if idx < 0 {
				fail(400, "INVALID_RECORD_ID", "Invalid record ID.")
				return
			}
		}
		full := func(x porkbunFakeRecord) map[string]any {
			name := dom
			if x.Name != "" {
				name = x.Name + "." + dom
			}
			var prio any
			if x.Type == "MX" || x.Type == "SRV" {
				prio = strconv.Itoa(x.Prio)
			}
			return map[string]any{"id": x.ID, "name": name, "type": x.Type, "content": x.Content, "ttl": strconv.Itoa(x.TTL), "prio": prio, "notes": nil}
		}
		read := func(x *porkbunFakeRecord) bool {
			if v, ok := in["name"]; ok {
				x.Name = str(v)
			}
			if v, ok := in["type"]; ok {
				x.Type = str(v)
			}
			if v, ok := in["content"]; ok {
				x.Content = str(v)
			}
			if v, ok := in["ttl"]; ok {
				x.TTL = num(v)
			}
			if x.TTL == 0 {
				x.TTL = 600 // the account's minimum
			}
			if v, ok := in["prio"]; ok {
				x.Prio = num(v)
			}
			switch {
			case strings.HasSuffix(x.Name, dom) || strings.HasSuffix(x.Name, ".") || x.Name == "@":
				fail(400, "INVALID_INPUT", "Do not include the domain name in the record name.")
			case !contains([]string{"A", "AAAA", "MX", "CNAME", "ALIAS", "TXT", "NS", "SRV", "TLSA", "CAA"}, x.Type):
				fail(400, "INVALID_TYPE", "Invalid type.")
			case x.Content == "":
				fail(400, "MISSING_PARAMETER", "Missing content.")
			case x.TTL < 600:
				fail(400, "INVALID_INPUT", "TTL must be at least 600.")
			case x.Type == "TXT" && strings.HasPrefix(x.Content, `"`):
				fail(400, "INVALID_INPUT", "TXT content is the text itself, without quotes.")
			case (x.Type == "CNAME" || x.Type == "MX") && strings.HasSuffix(x.Content, "."):
				fail(400, "INVALID_INPUT", "Host names are written without the final dot.")
			default:
				return true
			}
			return false
		}
		switch parts[1] {
		case "retrieve":
			out := []any{}
			for _, x := range recs {
				out = append(out, full(x))
			}
			send(200, map[string]any{"status": "SUCCESS", "cloudflare": "disabled", "records": out})
		case "create":
			var x porkbunFakeRecord
			if !read(&x) {
				return
			}
			for _, o := range recs {
				if o.Name == x.Name && o.Type == x.Type && o.Content == x.Content {
					fail(400, "DUPLICATE_RECORD", "A record with this name, type and content already exists.", "existingId", o.ID)
					return
				}
			}
			f.nextID++
			x.ID = strconv.Itoa(f.nextID)
			f.records[dom] = append(recs, x)
			send(200, map[string]any{"status": "SUCCESS", "id": f.nextID})
		case "edit":
			x := recs[idx]
			if !read(&x) {
				return
			}
			recs[idx] = x
			send(200, map[string]any{"status": "SUCCESS"})
		case "delete":
			f.records[dom] = append(recs[:idx:idx], recs[idx+1:]...)
			send(200, map[string]any{"status": "SUCCESS"})
		default:
			fail(404, "NOT_FOUND", "Unknown endpoint.")
		}
	default:
		fail(404, "NOT_FOUND", "Unknown endpoint.")
	}
}

func withPorkbun(t *testing.T) *fakePorkbun {
	fake := newFakePorkbun()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	old := porkbunAPI
	porkbunAPI = srv.URL + "/api/json/v3"
	t.Cleanup(func() { porkbunAPI = old })
	return fake
}

func TestPorkbun(t *testing.T) {
	withPorkbun(t)
	conformance(t, newPorkbun("pk1_good", "sk1_good"), newPorkbun("pk1_good", "sk1_bad-secret"), "sk1_bad-secret")
}

func TestPorkbunPaging(t *testing.T) {
	fake := withPorkbun(t)
	ctx := context.Background()
	p := newPorkbun("pk1_good", "sk1_good")
	// listAll answers 1000 domains a call; "start" is the offset.
	for i := 0; i < 1100; i++ {
		name := fmt.Sprintf("d%d.example", i)
		if i < 200 {
			name = fmt.Sprintf("bad name %d", i) // skipped
		}
		fake.domains = append(fake.domains, name)
	}
	fake.calls = nil
	zones, err := p.Zones(ctx)
	if err != nil || len(zones) != 903 || len(fake.calls) != 2 || fake.lastBody["start"] != float64(1000) {
		t.Fatalf("%d zones, %v, calls %q, last %v", len(zones), err, fake.calls, fake.lastBody["start"])
	}
	for _, z := range zones {
		if z.Name == "locked.example" && z.Status != "API access off" || z.Name == "example.com" && z.Status != "active" {
			t.Fatalf("zone %+v", z)
		}
	}
	// No paging for records; the MaxRecords cut.
	for i := 0; i < MaxRecords+5; i++ {
		fake.records["example.com"] = append(fake.records["example.com"], porkbunFakeRecord{ID: strconv.Itoa(i + 1), Name: fmt.Sprintf("h%d", i), Type: "A", Content: "203.0.113.1", TTL: 600})
	}
	z := Zone{ID: "example.com", Name: "example.com"}
	recs, more, err := p.Records(ctx, z, "")
	if err != nil || !more || len(recs) != MaxRecords || recs[0].Name != "h0.example.com" || recs[0].TTL != 600 {
		t.Fatalf("%d records, more %v, %v", len(recs), more, err)
	}
	recs, more, err = p.Records(ctx, z, "h5003.example.com")
	if err != nil || more || len(recs) != 1 || recs[0].ID != "5004" {
		t.Fatalf("one name: %+v %v %v", recs, more, err)
	}
}

func TestPorkbunErrors(t *testing.T) {
	fake := withPorkbun(t)
	ctx := context.Background()
	err := newPorkbun("pk1_bad", "sk1_bad").Verify(ctx)
	if !IsKind(err, ErrAuth) || !strings.Contains(err.Error(), "Invalid API key") || strings.Contains(err.Error(), "sk1_bad") {
		t.Fatalf("bad keys: %v", err)
	}
	p := newPorkbun("pk1_good", "sk1_good")
	// API access is off for this domain: the account holder turns it on.
	_, _, err = p.Records(ctx, Zone{ID: "locked.example", Name: "locked.example"}, "")
	if !IsKind(err, ErrDenied) || !strings.Contains(err.Error(), "not opted in to API access") || why(err) != WhyAPIOff {
		t.Fatalf("API access: %v", err)
	}
	if _, _, err := p.Records(ctx, Zone{ID: "nope.example", Name: "nope.example"}, ""); !IsKind(err, ErrNotFound) {
		t.Fatalf("unknown domain: %v", err)
	}
	if err := p.Delete(ctx, Zone{ID: "example.com", Name: "example.com"}, Record{ID: "42"}); !IsKind(err, ErrNotFound) {
		t.Fatalf("unknown record: %v", err)
	}
	fake.mode = "ip"
	if err := p.Verify(ctx); !IsKind(err, ErrDenied) || !strings.Contains(err.Error(), "198.51.100.7") || why(err) != WhyIP {
		t.Fatalf("IP: %v", err)
	}
	// Errors that come with HTTP 200 and no code.
	fake.mode = "200"
	if err := newPorkbun("pk1_bad", "sk1_bad").Verify(ctx); !IsKind(err, ErrAuth) {
		t.Fatalf("200 bad keys: %v", err)
	}
	if _, _, err := p.Records(ctx, Zone{ID: "locked.example", Name: "locked.example"}, ""); !IsKind(err, ErrDenied) {
		t.Fatalf("200 API access: %v", err)
	}
	if _, err := p.Create(ctx, Zone{ID: "example.com", Name: "example.com"}, Spec{Type: "A", Name: "x.example.com", Content: ""}); err == nil || IsKind(err, ErrAuth) || !strings.Contains(err.Error(), "Missing content") {
		t.Fatalf("200 other: %v", err)
	}
}

// What goes over the wire and comes back: relative names out, full names
// in, TTLs raised to 600, automatic as 0, plain TXT, CAA zone-file form,
// duplicates adopted.
func TestPorkbunWire(t *testing.T) {
	fake := withPorkbun(t)
	ctx := context.Background()
	p := newPorkbun("pk1_good", "sk1_good")
	z := Zone{ID: "example.com", Name: "example.com"}
	t1, err := p.Create(ctx, z, Spec{Type: "TXT", Name: "_acme-challenge.example.com", Content: "tok", TTL: 120})
	if err != nil || t1.TTL != 600 || t1.Content != "tok" || fake.lastBody["name"] != "_acme-challenge" || fake.lastBody["ttl"] != float64(600) {
		t.Fatalf("txt %+v %v %v", t1, err, fake.lastBody)
	}
	// A retried DNS-01: the same record again is the same record.
	again, err := p.Create(ctx, z, Spec{Type: "TXT", Name: "_acme-challenge.example.com", Content: "tok", TTL: 120})
	if err != nil || again.ID != t1.ID {
		t.Fatalf("duplicate %+v %v", again, err)
	}
	if _, err := p.Create(ctx, z, Spec{Type: "CAA", Name: "example.com", Data: &CAAData{Flags: 0, Tag: "issue", Value: "letsencrypt.org"}, TTL: 1}); err != nil {
		t.Fatal(err)
	}
	if fake.lastBody["name"] != "" || fake.lastBody["content"] != `0 issue "letsencrypt.org"` || fake.lastBody["ttl"] != float64(0) {
		t.Fatalf("caa body %v", fake.lastBody)
	}
	mx, err := p.Create(ctx, z, Spec{Type: "MX", Name: "example.com", Content: "mail.example.net", Priority: 20, TTL: 3600})
	if err != nil || mx.Priority == nil || *mx.Priority != 20 || fake.lastBody["prio"] != float64(20) {
		t.Fatalf("mx %+v %v", mx, err)
	}
	u, err := p.Update(ctx, z, *mx, Spec{Type: "MX", Name: "example.com", Content: "mx2.example.net", Priority: 30, TTL: 1})
	if err != nil || u.ID != mx.ID || u.Content != "mx2.example.net" || *u.Priority != 30 || u.TTL != 1 {
		t.Fatalf("update %+v %v", u, err)
	}
	recs, _, err := p.Records(ctx, z, "example.com")
	if err != nil || len(recs) != 2 {
		t.Fatalf("%+v %v", recs, err)
	}
	for _, r := range recs {
		switch r.Type {
		case "MX":
			if r.Content != "mx2.example.net" || r.Priority == nil || *r.Priority != 30 || r.TTL != 600 {
				t.Fatalf("mx %+v", r)
			}
		case "CAA":
			if r.Data == nil || *r.Data != (CAAData{Tag: "issue", Value: "letsencrypt.org"}) {
				t.Fatalf("caa %+v", r)
			}
		}
	}
	// Answers are not trusted: numbers as numbers, nulls, odd types and
	// IDs the panel cannot use.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"status":"SUCCESS","records":[
			{"id":12,"name":"EXAMPLE.com","type":"MX","content":"mail.example.net.","ttl":600,"prio":10,"extra":{"x":1}},
			{"id":"13","name":"www.example.com","type":"A","content":"203.0.113.5","ttl":null,"prio":null},
			{"id":"../14","name":"evil.example.com","type":"A","content":"203.0.113.6","ttl":"600"},
			{"id":"15","name":"_sip._tcp.example.com","type":"SRV","content":"10 5060 sip.example.com","ttl":"600","prio":"5"}]}`))
	}))
	defer srv.Close()
	porkbunAPI = srv.URL
	recs, more, err := newPorkbun("pk1_good", "sk1_good").Records(ctx, z, "")
	if err != nil || more || len(recs) != 3 {
		t.Fatalf("hostile %+v %v %v", recs, more, err)
	}
	if r := recs[0]; r.ID != "12" || r.Name != "example.com" || r.Content != "mail.example.net" || *r.Priority != 10 || r.TTL != 600 {
		t.Fatalf("mx %+v", r)
	}
	if r := recs[1]; r.ID != "13" || r.TTL != 0 || r.Priority != nil {
		t.Fatalf("a %+v", r)
	}
	if r := recs[2]; r.Type != "SRV" || r.Name != "_sip._tcp.example.com" || r.Content != "10 5060 sip.example.com" {
		t.Fatalf("srv %+v", r)
	}
}

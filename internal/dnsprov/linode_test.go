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

// fakeLinode is Linode's DNS Manager API as its docs describe it
// (https://techdocs.akamai.com/linode-api/reference/get-domain-records and
// siblings): bearer tokens with scopes, page/page_size paging (25 to 500),
// X-Filter, master and slave domains, relative names, TTLs rounded to the
// allowed values, CAA tag + target, {"errors":[{"field","reason"}]}.
type fakeLinode struct {
	mu      sync.Mutex
	domains []linodeFakeDomain
	records map[int64][]linodeRecord
	nextID  int64
	calls   []string
	filters []string
}

type linodeFakeDomain struct {
	ID     int64  `json:"id"`
	Domain string `json:"domain"`
	Type   string `json:"type"`
	Status string `json:"status"`
}

func newFakeLinode() *fakeLinode {
	return &fakeLinode{domains: []linodeFakeDomain{
		{ID: 1001, Domain: "example.com", Type: "master", Status: "active"},
		{ID: 1002, Domain: "example.org", Type: "master", Status: "active"},
		{ID: 1003, Domain: "copy.example", Type: "slave", Status: "active"},
	}, records: map[int64][]linodeRecord{}, nextID: 5000}
}

var linodeTTLs = []int{300, 3600, 7200, 14400, 28800, 57600, 86400, 172800, 345600, 604800, 1209600, 2419200}

// linodeRound rounds a TTL to the nearest allowed value, as Linode does.
func linodeRound(ttl int) int {
	if ttl == 0 {
		return 0
	}
	best := linodeTTLs[0]
	for _, v := range linodeTTLs {
		if linodeAbs(v-ttl) < linodeAbs(best-ttl) {
			best = v
		}
	}
	return best
}

func linodeAbs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func (f *fakeLinode) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
	send := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	fail := func(status int, field, reason string) {
		e := map[string]any{"reason": reason}
		if field != "" {
			e["field"] = field
		}
		send(status, map[string]any{"errors": []any{e}})
	}
	switch r.Header.Get("Authorization") {
	case "Bearer ln-good":
	case "Bearer ln-readonly":
		if r.Method != "GET" {
			fail(403, "", "Unauthorized")
			return
		}
	case "Bearer ln-noscope":
		fail(403, "", "Your OAuth token is not authorized to use this endpoint.")
		return
	default:
		fail(401, "", "Invalid Token")
		return
	}
	q := r.URL.Query()
	page, per := 1, 100
	if v := q.Get("page"); v != "" {
		page, _ = strconv.Atoi(v)
	}
	if v := q.Get("page_size"); v != "" {
		per, _ = strconv.Atoi(v)
	}
	if page < 1 || per < 25 || per > 500 {
		fail(400, "page_size", "Must be 25-500")
		return
	}
	var filter map[string]string
	if h := r.Header.Get("X-Filter"); h != "" {
		f.filters = append(f.filters, h)
		if err := json.Unmarshal([]byte(h), &filter); err != nil {
			fail(400, "X-Filter", "Invalid filter")
			return
		}
		for k := range filter {
			if k != "name" && k != "type" && k != "target" && k != "tag" {
				fail(400, "X-Filter", "Cannot filter on "+k)
				return
			}
		}
	}
	list := func(items []any) {
		pages := max(1, (len(items)+per-1)/per)
		lo, hi := min((page-1)*per, len(items)), min(page*per, len(items))
		send(200, map[string]any{"data": items[lo:hi], "page": page, "pages": pages, "results": len(items)})
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/v4"), "/"), "/")
	switch {
	case r.Method == "GET" && len(parts) == 1 && parts[0] == "domains":
		var out []any
		for _, d := range f.domains {
			out = append(out, map[string]any{"id": d.ID, "domain": d.Domain, "type": d.Type, "status": d.Status, "soa_email": "admin@" + d.Domain, "ttl_sec": 0, "tags": []string{}})
		}
		list(out)
	case len(parts) >= 3 && parts[0] == "domains" && parts[2] == "records":
		did, _ := strconv.ParseInt(parts[1], 10, 64)
		var dom *linodeFakeDomain
		for i := range f.domains {
			if f.domains[i].ID == did {
				dom = &f.domains[i]
			}
		}
		if dom == nil {
			fail(404, "", "Not found")
			return
		}
		recs := f.records[did]
		idx := -1
		if len(parts) == 4 {
			id, _ := strconv.ParseInt(parts[3], 10, 64)
			for i, x := range recs {
				if x.ID == id {
					idx = i
				}
			}
			if idx < 0 {
				fail(404, "", "Not found")
				return
			}
		}
		out := func(x linodeRecord) map[string]any {
			return map[string]any{"id": x.ID, "type": x.Type, "name": x.Name, "target": x.Target, "priority": x.Priority,
				"ttl_sec": x.TTL, "tag": x.Tag, "weight": 0, "port": 0, "service": nil, "protocol": nil,
				"created": "2018-01-01T00:01:01", "updated": "2018-01-01T00:01:01"}
		}
		switch r.Method {
		case "GET":
			var items []any
			for _, x := range recs {
				if n, ok := filter["name"]; ok && x.Name != n {
					continue
				}
				if t, ok := filter["type"]; ok && x.Type != t {
					continue
				}
				items = append(items, out(x))
			}
			list(items)
		case "POST", "PUT":
			var in map[string]any
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				fail(400, "", "Invalid JSON")
				return
			}
			var rec linodeRecord
			if r.Method == "PUT" {
				// additionalProperties: false
				for k := range in {
					if !contains([]string{"name", "target", "priority", "ttl_sec", "tag", "port", "weight", "service", "protocol"}, k) {
						fail(400, k, "Unknown field")
						return
					}
				}
				rec = recs[idx]
			} else {
				rec.Type = str(in["type"])
				if !contains([]string{"A", "AAAA", "NS", "MX", "CNAME", "TXT", "SRV", "PTR", "CAA"}, rec.Type) {
					fail(400, "type", "Must be one of A, AAAA, NS, MX, CNAME, TXT, SRV, PTR, CAA")
					return
				}
			}
			if v, ok := in["name"]; ok {
				rec.Name = str(v)
			}
			if v, ok := in["target"]; ok {
				rec.Target = str(v)
			}
			if v, ok := in["ttl_sec"]; ok {
				rec.TTL = linodeRound(num(v))
			}
			if v, ok := in["priority"]; ok && v != nil {
				n := num(v)
				if n < 0 || n > 255 {
					fail(400, "priority", "Must be between 0 and 255")
					return
				}
				rec.Priority = &n
			}
			if v, ok := in["tag"]; ok && v != nil {
				s := str(v)
				rec.Tag = &s
			}
			if strings.HasSuffix(rec.Name, ".") || strings.Contains(rec.Name, dom.Domain) || rec.Name == "@" {
				fail(400, "name", "Invalid name")
				return
			}
			if rec.Target == "" {
				fail(400, "target", "target is required")
				return
			}
			switch rec.Type {
			case "CNAME", "MX":
				rec.Target = strings.TrimSuffix(rec.Target, ".")
				if !strings.Contains(rec.Target, ".") {
					fail(400, "target", "Must be a valid domain")
					return
				}
				if rec.Type == "MX" && rec.Priority == nil {
					p := 0
					rec.Priority = &p
				}
			case "CAA":
				if rec.Tag == nil || !contains([]string{"issue", "issuewild", "iodef"}, *rec.Tag) {
					fail(400, "tag", "Must be one of issue, issuewild, iodef")
					return
				}
			}
			if r.Method == "POST" {
				f.nextID++
				rec.ID = f.nextID
				f.records[did] = append(recs, rec)
			} else {
				recs[idx] = rec
			}
			send(200, out(rec))
		case "DELETE":
			f.records[did] = append(recs[:idx:idx], recs[idx+1:]...)
			send(200, map[string]any{})
		}
	default:
		fail(404, "", "Not found")
	}
}

func withLinode(t *testing.T) *fakeLinode {
	fake := newFakeLinode()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	old := linodeAPI
	linodeAPI = srv.URL + "/v4"
	t.Cleanup(func() { linodeAPI = old })
	return fake
}

func TestLinode(t *testing.T) {
	withLinode(t)
	conformance(t, newLinode("ln-good"), newLinode("ln-bad-secret"), "ln-bad-secret")
}

func TestLinodePaging(t *testing.T) {
	fake := withLinode(t)
	for i := 0; i < 1200; i++ {
		fake.records[1001] = append(fake.records[1001], linodeRecord{ID: int64(i + 1), Type: "A", Name: fmt.Sprintf("h%d", i), Target: "203.0.113.1", TTL: 300})
	}
	p := newLinode("ln-good")
	z := Zone{ID: "1001", Name: "example.com"}
	fake.calls = nil
	recs, more, err := p.Records(context.Background(), z, "")
	if err != nil || more || len(recs) != 1200 || recs[1199].Name != "h1199.example.com" {
		t.Fatalf("%d records, more %v, %v", len(recs), more, err)
	}
	if len(fake.calls) != 3 || !strings.Contains(fake.calls[2], "page=3&page_size=500") {
		t.Fatalf("calls %q", fake.calls)
	}
	for i := 1200; i < MaxRecords+5; i++ {
		fake.records[1001] = append(fake.records[1001], linodeRecord{ID: int64(i + 1), Type: "A", Name: fmt.Sprintf("h%d", i), Target: "203.0.113.1", TTL: 300})
	}
	recs, more, err = p.Records(context.Background(), z, "")
	if err != nil || !more || len(recs) != MaxRecords {
		t.Fatalf("%d records, more %v, %v", len(recs), more, err)
	}
	// One name: Linode's X-Filter.
	fake.filters = nil
	recs, more, err = p.Records(context.Background(), z, "h4321.example.com")
	if err != nil || more || len(recs) != 1 || recs[0].ID != "4322" || len(fake.filters) != 1 || fake.filters[0] != `{"name":"h4321"}` {
		t.Fatalf("one name: %+v %v %v %q", recs, more, err, fake.filters)
	}
	for i := 0; i < 600; i++ {
		fake.domains = append(fake.domains, linodeFakeDomain{ID: int64(2000 + i), Domain: fmt.Sprintf("d%d.example", i), Type: "master", Status: "active"})
	}
	zones, err := p.Zones(context.Background())
	if err != nil || len(zones) != 602 {
		t.Fatalf("%d zones, %v", len(zones), err)
	}
	for _, z := range zones {
		if z.Name == "copy.example" {
			t.Fatalf("slave zone listed: %+v", z)
		}
	}
	if z := zones[0]; z.ID != "1001" || z.Name != "example.com" || z.Status != "active" {
		t.Fatalf("zone %+v", zones[0])
	}
}

func TestLinodeErrors(t *testing.T) {
	withLinode(t)
	ctx := context.Background()
	err := newLinode("ln-bad").Verify(ctx)
	if !IsKind(err, ErrAuth) || !strings.Contains(err.Error(), "Invalid Token") {
		t.Fatalf("bad token: %v", err)
	}
	err = newLinode("ln-noscope").Verify(ctx)
	if !IsKind(err, ErrDenied) || !strings.Contains(err.Error(), "not authorized") {
		t.Fatalf("no scope: %v", err)
	}
	// Domains Read Only: listing works, changes are refused.
	z := Zone{ID: "1001", Name: "example.com"}
	ro := newLinode("ln-readonly")
	if err := ro.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := ro.Create(ctx, z, Spec{Type: "A", Name: "example.com", Content: "203.0.113.1", TTL: 1}); !IsKind(err, ErrDenied) {
		t.Fatalf("read only: %v", err)
	}
	if _, _, err := newLinode("ln-good").Records(ctx, Zone{ID: "999", Name: "nope.example"}, ""); !IsKind(err, ErrNotFound) {
		t.Fatalf("unknown zone: %v", err)
	}
	// A field error names the field.
	_, err = newLinode("ln-good").Create(ctx, z, Spec{Type: "MX", Name: "example.com", Content: "mail.example.net", Priority: 300, TTL: 1})
	if err == nil || !strings.Contains(err.Error(), "priority: Must be between 0 and 255") {
		t.Fatalf("field error: %v", err)
	}
}

// TTLs, names, targets and CAA as Linode takes them.
func TestLinodeWire(t *testing.T) {
	fake := withLinode(t)
	ctx := context.Background()
	p := newLinode("ln-good")
	z := Zone{ID: "1001", Name: "example.com"}
	a, err := p.Create(ctx, z, Spec{Type: "A", Name: "example.com", Content: "203.0.113.1", TTL: 1})
	if err != nil || a.TTL != 1 || a.Name != "example.com" {
		t.Fatalf("a %+v %v", a, err)
	}
	txt, err := p.Create(ctx, z, Spec{Type: "TXT", Name: "_acme-challenge.example.com", Content: `"tok" "en"`, TTL: 120})
	if err != nil || txt.TTL != 300 || txt.Content != "token" {
		t.Fatalf("txt %+v %v", txt, err)
	}
	u, err := p.Update(ctx, z, *txt, Spec{Type: "TXT", Name: "_acme-challenge.example.com", Content: "token2", TTL: 4000})
	if err != nil || u.TTL != 3600 || u.Content != "token2" || u.ID != txt.ID {
		t.Fatalf("update %+v %v", u, err)
	}
	if _, err := p.Create(ctx, z, Spec{Type: "MX", Name: "example.com", Content: "mail.example.net", Priority: 10, TTL: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Create(ctx, z, Spec{Type: "CAA", Name: "example.com", Data: &CAAData{Tag: "issuewild", Value: "ca.example.net"}, TTL: 1}); err != nil {
		t.Fatal(err)
	}
	_, err = p.Create(ctx, z, Spec{Type: "CAA", Name: "example.com", Data: &CAAData{Flags: 128, Tag: "issue", Value: "ca.example.net"}, TTL: 1})
	if err == nil || !strings.Contains(err.Error(), "no flags") {
		t.Fatalf("CAA flags: %v", err)
	}
	got := map[string]linodeRecord{}
	for _, r := range fake.records[1001] {
		got[r.Type+" "+r.Name] = r
	}
	if r := got["A "]; r.TTL != 0 {
		t.Fatalf("a %+v", r)
	}
	if r := got["TXT _acme-challenge"]; r.Target != "token2" || r.TTL != 3600 {
		t.Fatalf("txt %+v", r)
	}
	if r := got["CAA "]; r.Tag == nil || *r.Tag != "issuewild" || r.Target != "ca.example.net" {
		t.Fatalf("caa %+v", r)
	}
	recs, _, err := p.Records(ctx, z, "example.com")
	if err != nil || len(recs) != 3 {
		t.Fatalf("%+v %v", recs, err)
	}
	for _, r := range recs {
		switch r.Type {
		case "MX":
			if r.Content != "mail.example.net" || r.Priority == nil || *r.Priority != 10 || r.TTL != 1 {
				t.Fatalf("mx %+v", r)
			}
		case "CAA":
			if r.Data == nil || *r.Data != (CAAData{Tag: "issuewild", Value: "ca.example.net"}) || r.Content != `0 issuewild "ca.example.net"` {
				t.Fatalf("caa %+v", r)
			}
		}
	}
	// The MX target went with its final dot.
	var sawDot bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		sawDot = str(in["target"]) == "mx.example.net."
		w.Write([]byte(`{"id":7,"type":"MX","name":"","target":"mx.example.net","priority":1,"ttl_sec":0}`))
	}))
	defer srv.Close()
	linodeAPI = srv.URL
	mx, err := newLinode("ln-good").Create(ctx, z, Spec{Type: "MX", Name: "example.com", Content: "mx.example.net", Priority: 1, TTL: 1})
	if err != nil || !sawDot || mx.Content != "mx.example.net" || mx.ID != "7" {
		t.Fatalf("mx %+v %v %v", mx, err, sawDot)
	}
}

package dnsprov

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeVultr is Vultr's DNS API as its docs describe it
// (https://www.vultr.com/api/#tag/dns): bearer keys, an IP allow list,
// cursor paging with meta.links.next, relative names, UUID-like IDs,
// quoted TXT data, PATCH answering 204, {"error"} answers.
type fakeVultr struct {
	mu        sync.Mutex
	domains   []string
	records   map[string][]vultrRecord // domain → records, names relative
	nextID    int
	ipBlocked bool
	calls     []string
}

func newFakeVultr() *fakeVultr {
	return &fakeVultr{domains: []string{"example.com", "example.org"}, records: map[string][]vultrRecord{}}
}

var vultrCAARe = regexp.MustCompile(`^\d+ (issue|issuewild|iodef) "[^"]*"$`)

// vultrCursor is the fake's opaque cursor for an offset ("=" and "+"
// included, so it must be escaped in the query).
func vultrCursor(off int) string {
	return base64.StdEncoding.EncodeToString([]byte("off=" + strconv.Itoa(off) + "~>"))
}

func (f *fakeVultr) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
	send := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if v != nil {
			json.NewEncoder(w).Encode(v)
		}
	}
	fail := func(status int, msg string) { send(status, map[string]any{"error": msg, "status": status}) }
	switch {
	case f.ipBlocked:
		fail(401, "Unauthorized IP address: 198.51.100.7")
		return
	case r.Header.Get("Authorization") == "Bearer vultr-subuser":
		fail(403, "Unauthorized: this user lacks the dns permission")
		return
	case r.Header.Get("Authorization") != "Bearer vultr-good":
		fail(401, "Invalid API token.")
		return
	}
	q := r.URL.Query()
	per, _ := strconv.Atoi(q.Get("per_page"))
	if per < 1 || per > 500 {
		per = 100
	}
	off := 0
	if c := q.Get("cursor"); c != "" {
		b, err := base64.StdEncoding.DecodeString(c)
		if err != nil || !strings.HasPrefix(string(b), "off=") {
			fail(400, "Invalid cursor")
			return
		}
		off, _ = strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(string(b), "off="), "~>"))
	}
	page := func(n int) (lo, hi int, meta map[string]any) {
		lo, hi = min(off, n), min(off+per, n)
		next := ""
		if hi < n {
			next = vultrCursor(hi)
		}
		return lo, hi, map[string]any{"total": n, "links": map[string]any{"next": next, "prev": ""}}
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/v2"), "/"), "/")
	switch {
	case r.Method == "GET" && len(parts) == 1 && parts[0] == "domains":
		var out []map[string]any
		for _, d := range f.domains {
			out = append(out, map[string]any{"domain": d, "date_created": "2020-10-10T01:56:20+00:00", "dns_sec": "disabled"})
		}
		lo, hi, meta := page(len(out))
		send(200, map[string]any{"domains": out[lo:hi], "meta": meta})
	case len(parts) >= 3 && parts[0] == "domains" && parts[2] == "records":
		dom := parts[1]
		if !contains(f.domains, dom) {
			fail(404, "Invalid domain.")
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
				fail(404, "Invalid record.")
				return
			}
		}
		switch r.Method {
		case "GET":
			lo, hi, meta := page(len(recs))
			send(200, map[string]any{"records": recs[lo:hi], "meta": meta})
		case "POST", "PATCH":
			var in map[string]any
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				fail(400, "Invalid JSON")
				return
			}
			var rec vultrRecord
			if r.Method == "PATCH" {
				if _, ok := in["type"]; ok {
					fail(400, "type cannot be changed")
					return
				}
				rec = recs[idx]
			} else {
				rec.Type = str(in["type"])
				if rec.Type == "" || in["name"] == nil || str(in["data"]) == "" {
					fail(400, "name, type and data are required")
					return
				}
				rec.TTL = 300
			}
			if v, ok := in["name"]; ok {
				rec.Name = str(v)
			}
			if v, ok := in["data"]; ok {
				rec.Data = str(v)
			}
			if v, ok := in["ttl"]; ok {
				rec.TTL = num(v)
			}
			if v, ok := in["priority"]; ok {
				n := num(v)
				rec.Priority = &n
			}
			if rec.Name == "@" || strings.HasSuffix(rec.Name, ".") || strings.Contains(rec.Name, dom) {
				fail(400, "Unable to add record: invalid name")
				return
			}
			switch rec.Type {
			case "TXT":
				inner := strings.TrimSuffix(strings.TrimPrefix(rec.Data, `"`), `"`)
				if strings.Contains(inner, `"`) {
					fail(400, "Unable to add record: Quotes may only appear at the beginning and end of the data")
					return
				}
				rec.Data = `"` + inner + `"` // Vultr lists TXT data quoted
			case "MX":
				if rec.Priority == nil {
					fail(400, "Unable to add record: priority is required for MX records")
					return
				}
			case "CAA":
				if !vultrCAARe.MatchString(rec.Data) {
					fail(400, "Unable to add record: invalid CAA data")
					return
				}
			}
			if r.Method == "PATCH" {
				recs[idx] = rec
				send(204, nil)
				return
			}
			f.nextID++
			rec.ID = fmt.Sprintf("cb676a46-66fd-4dfb-b839-%012d", f.nextID)
			if rec.Type != "MX" && rec.Type != "SRV" {
				p := 0 // Vultr answers 0 where the priority does not apply
				rec.Priority = &p
			}
			f.records[dom] = append(recs, rec)
			send(201, map[string]any{"record": rec})
		case "DELETE":
			f.records[dom] = append(recs[:idx:idx], recs[idx+1:]...)
			send(204, nil)
		default:
			fail(405, "Method not allowed")
		}
	default:
		fail(404, "Not found")
	}
}

func withVultr(t *testing.T) *fakeVultr {
	fake := newFakeVultr()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	old := vultrAPI
	vultrAPI = srv.URL + "/v2"
	t.Cleanup(func() { vultrAPI = old })
	return fake
}

func TestVultr(t *testing.T) {
	withVultr(t)
	conformance(t, newVultr("vultr-good"), newVultr("vultr-bad-secret"), "vultr-bad-secret")
}

func TestVultrPaging(t *testing.T) {
	fake := withVultr(t)
	for i := 0; i < 1200; i++ {
		fake.records["example.com"] = append(fake.records["example.com"], vultrRecord{ID: fmt.Sprintf("id-%d", i), Type: "A", Name: fmt.Sprintf("h%d", i), Data: "203.0.113.1", TTL: 300})
	}
	p := newVultr("vultr-good")
	z := Zone{ID: "example.com", Name: "example.com"}
	fake.calls = nil
	recs, more, err := p.Records(context.Background(), z, "")
	if err != nil || more || len(recs) != 1200 || recs[1199].Name != "h1199.example.com" {
		t.Fatalf("%d records, more %v, %v", len(recs), more, err)
	}
	if len(fake.calls) != 3 || !strings.Contains(fake.calls[1], "cursor="+url.QueryEscape(vultrCursor(500))) {
		t.Fatalf("calls %q", fake.calls)
	}
	// One name: Vultr has no filter, the client filters.
	recs, more, err = p.Records(context.Background(), z, "h700.example.com")
	if err != nil || more || len(recs) != 1 || recs[0].ID != "id-700" {
		t.Fatalf("one name: %+v %v %v", recs, more, err)
	}
	for i := 1200; i < MaxRecords+5; i++ {
		fake.records["example.com"] = append(fake.records["example.com"], vultrRecord{ID: fmt.Sprintf("id-%d", i), Type: "A", Name: fmt.Sprintf("h%d", i), Data: "203.0.113.1", TTL: 300})
	}
	recs, more, err = p.Records(context.Background(), z, "")
	if err != nil || !more || len(recs) != MaxRecords {
		t.Fatalf("%d records, more %v, %v", len(recs), more, err)
	}
	for i := 0; i < 600; i++ {
		fake.domains = append(fake.domains, fmt.Sprintf("d%d.example", i))
	}
	zones, err := p.Zones(context.Background())
	if err != nil || len(zones) != 602 || zones[601].Name != "d599.example" {
		t.Fatalf("%d zones, %v", len(zones), err)
	}
}

func TestVultrErrors(t *testing.T) {
	fake := withVultr(t)
	ctx := context.Background()
	err := newVultr("vultr-bad").Verify(ctx)
	if !IsKind(err, ErrAuth) || !strings.Contains(err.Error(), "Invalid API token") {
		t.Fatalf("bad key: %v", err)
	}
	if err := newVultr("vultr-subuser").Verify(ctx); !IsKind(err, ErrDenied) {
		t.Fatalf("sub-user: %v", err)
	}
	// The account's API access control: 401, but the key is fine.
	fake.ipBlocked = true
	err = newVultr("vultr-good").Verify(ctx)
	if !IsKind(err, ErrDenied) || !strings.Contains(err.Error(), "Unauthorized IP address") || why(err) != WhyIP {
		t.Fatalf("IP: %v", err)
	}
	fake.ipBlocked = false
	if err := newVultr("vultr-subuser").Verify(ctx); why(err) != "" {
		t.Fatalf("a sub-user without the DNS permission is not an address problem: %v", err)
	}
	z := Zone{ID: "example.com", Name: "example.com"}
	if _, _, err := newVultr("vultr-good").Records(ctx, z, ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := newVultr("vultr-good").Records(ctx, Zone{ID: "nope.example", Name: "nope.example"}, ""); !IsKind(err, ErrNotFound) {
		t.Fatalf("unknown zone: %v", err)
	}
}

// What goes over the wire: quoted TXT, CAA in zone-file form, MX without
// the final dot, "" for the apex, PATCH without the type.
func TestVultrWire(t *testing.T) {
	fake := withVultr(t)
	ctx := context.Background()
	p := newVultr("vultr-good")
	z := Zone{ID: "example.com", Name: "example.com"}
	long := strings.Repeat("k", MaxTXT-len("v=DKIM1; p=")) // 2048 bytes of text
	t1, err := p.Create(ctx, z, Spec{Type: "TXT", Name: "_acme-challenge.example.com", Content: "tok", TTL: 60})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Create(ctx, z, Spec{Type: "TXT", Name: "example.com", Content: `"v=DKIM1; " "p=` + long + `"`, TTL: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Create(ctx, z, Spec{Type: "CAA", Name: "example.com", Data: &CAAData{Flags: 128, Tag: "issuewild", Value: "ca.example.net"}, TTL: 1}); err != nil {
		t.Fatal(err)
	}
	mx, err := p.Create(ctx, z, Spec{Type: "MX", Name: "example.com", Content: "mail.example.net", Priority: 5, TTL: 3600})
	if err != nil || mx.Priority == nil || *mx.Priority != 5 {
		t.Fatalf("mx %+v %v", mx, err)
	}
	got := map[string]vultrRecord{}
	for _, r := range fake.records["example.com"] {
		got[r.Type+" "+r.Name] = r
	}
	if r := got["TXT _acme-challenge"]; r.Data != `"tok"` || r.TTL != 120 {
		t.Fatalf("txt %+v", r)
	}
	if r := got["TXT "]; r.Data != `"v=DKIM1; p=`+long+`"` || r.TTL != 300 {
		t.Fatalf("long txt %.40q… ttl %d", r.Data, r.TTL)
	}
	if r := got["CAA "]; r.Data != `128 issuewild "ca.example.net"` {
		t.Fatalf("caa %+v", r)
	}
	if r := got["MX "]; r.Data != "mail.example.net" || r.Priority == nil || *r.Priority != 5 {
		t.Fatalf("mx %+v", r)
	}
	recs, _, err := p.Records(ctx, z, "example.com")
	if err != nil || len(recs) != 3 {
		t.Fatalf("%+v %v", recs, err)
	}
	for _, r := range recs {
		switch r.Type {
		case "TXT":
			if r.Content != "v=DKIM1; p="+long || r.Priority != nil {
				t.Fatalf("txt %+v", r)
			}
		case "CAA":
			if r.Data == nil || *r.Data != (CAAData{Flags: 128, Tag: "issuewild", Value: "ca.example.net"}) || r.Content != `128 issuewild "ca.example.net"` {
				t.Fatalf("caa %+v", r)
			}
		}
	}
	// Update: Vultr answers 204, the record is what was sent.
	u, err := p.Update(ctx, z, *t1, Spec{Type: "TXT", Name: "_acme-challenge.example.com", Content: "tok2", TTL: 600})
	if err != nil || u.ID != t1.ID || u.Content != "tok2" || u.TTL != 600 || u.Name != "_acme-challenge.example.com" {
		t.Fatalf("update %+v %v", u, err)
	}
	// A quote inside a TXT text: Vultr's refusal, with its message.
	_, err = p.Create(ctx, z, Spec{Type: "TXT", Name: "q.example.com", Content: `say "hi"`, TTL: 1})
	if err == nil || !strings.Contains(err.Error(), "Quotes may only appear") {
		t.Fatalf("quote: %v", err)
	}
	// Hostile listing: an ID the panel cannot use is skipped.
	fake.records["example.com"] = append(fake.records["example.com"], vultrRecord{ID: "../../x", Type: "A", Name: "evil", Data: "203.0.113.66"})
	recs, _, _ = p.Records(ctx, z, "evil.example.com")
	if len(recs) != 0 {
		t.Fatalf("hostile id listed: %+v", recs)
	}
}

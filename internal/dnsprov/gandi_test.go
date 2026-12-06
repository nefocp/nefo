package dnsprov

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeGandi is Gandi's LiveDNS API as its docs describe it
// (https://api.gandi.net/docs/livedns/): bearer personal access tokens
// (refused with 403), domains by name, record sets with relative names and
// zone-file values, page/per_page paging with Total-Count, PATCH of a
// set's values, {"code","message","object","cause"} errors.
type fakeGandi struct {
	mu      sync.Mutex
	domains []string
	sets    map[string]map[string]*gandiRRSet // domain → "name/TYPE" → set
	calls   []string
}

func newFakeGandi() *fakeGandi {
	return &fakeGandi{domains: []string{"example.com", "example.org"}, sets: map[string]map[string]*gandiRRSet{}}
}

var (
	fakeGandiQuoted = regexp.MustCompile(`^("([^"\\]|\\.)*"\s*)+$`)
	fakeGandiString = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)
	fakeGandiCAA    = regexp.MustCompile(`^\d+ [a-z]+ ".*"$`)
	fakeGandiASCII  = regexp.MustCompile(`^[\x20-\x7E]+$`)
)

// check refuses what the real API refuses: names, TTLs, value forms.
func (f *fakeGandi) check(domain, name, typ string, ttl *int, values []string) string {
	if name == "" || strings.HasSuffix(name, ".") || name == domain || strings.HasSuffix(name, "."+domain) {
		return "rrset_name: invalid name"
	}
	if ttl != nil && (*ttl < 300 || *ttl > 2592000) {
		return "rrset_ttl: must be between 300 and 2592000"
	}
	if len(values) == 0 {
		return "rrset_values: must not be empty"
	}
	seen := map[string]bool{}
	for _, v := range values {
		if seen[v] || !fakeGandiASCII.MatchString(v) {
			return "rrset_values: invalid value " + v
		}
		seen[v] = true
		switch typ {
		case "TXT":
			if !fakeGandiQuoted.MatchString(v) {
				return "rrset_values: TXT values must be quoted"
			}
			for _, part := range fakeGandiString.FindAllString(v, -1) {
				if len(TXTText(part)) > 255 {
					return "rrset_values: TXT string longer than 255 characters"
				}
			}
		case "CNAME", "MX":
			if f := strings.Fields(v); len(f) == 0 || !strings.HasSuffix(f[len(f)-1], ".") {
				return "rrset_values: the target must end with a dot"
			}
		case "CAA":
			if !fakeGandiCAA.MatchString(v) {
				return "rrset_values: bad CAA value"
			}
		}
	}
	return ""
}

func fakeGandiOut(s *gandiRRSet, domain string) map[string]any {
	return map[string]any{"rrset_name": s.Name, "rrset_type": s.Type, "rrset_ttl": s.TTL, "rrset_values": s.Values,
		"rrset_href": "https://api.test/v5/livedns/domains/" + domain + "/records/" + s.Name + "/" + s.Type}
}

func (f *fakeGandi) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	send := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if v != nil {
			json.NewEncoder(w).Encode(v)
		}
	}
	fail := func(status int, msg string) {
		kind := map[int][2]string{400: {"HTTPBadRequest", "Bad Request"}, 401: {"HTTPUnauthorized", "Unauthorized"},
			403: {"HTTPForbidden", "Forbidden"}, 404: {"HTTPNotFound", "Not Found"}, 409: {"HTTPConflict", "Conflict"}}[status]
		send(status, map[string]any{"code": status, "message": msg, "object": kind[0], "cause": kind[1]})
	}
	auth := r.Header.Get("Authorization")
	switch {
	case strings.HasPrefix(auth, "Apikey "):
		fail(401, "Bad authentication attempt because of a wrong API Key.")
		return
	case auth != "Bearer gandi-good" && auth != "Bearer gandi-read":
		fail(403, "The access token is expired, revoked or has not enough permission.")
		return
	case auth == "Bearer gandi-read" && r.Method != "GET":
		fail(403, "Access was denied to this resource: the token lacks the permission to manage the domain's technical configuration.")
		return
	}
	if (r.Method == "POST" || r.Method == "PUT" || r.Method == "PATCH") && r.Header.Get("Content-Type") != "application/json" {
		fail(400, "Content-Type must be application/json")
		return
	}
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	per, _ := strconv.Atoi(q.Get("per_page"))
	if page < 1 {
		page = 1
	}
	if per < 1 {
		per = 100
	}
	paged := func(n int) (int, int) {
		w.Header().Set("Total-Count", strconv.Itoa(n))
		return min((page-1)*per, n), min(page*per, n)
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/v5/livedns"), "/"), "/")
	if parts[0] != "domains" {
		fail(404, "The resource could not be found.")
		return
	}
	if len(parts) == 1 {
		if r.Method != "GET" {
			fail(404, "The resource could not be found.")
			return
		}
		lo, hi := paged(len(f.domains))
		out := []any{}
		for _, d := range f.domains[lo:hi] {
			out = append(out, map[string]any{"fqdn": d, "domain_href": "https://api.test/v5/livedns/domains/" + d,
				"domain_records_href": "https://api.test/v5/livedns/domains/" + d + "/records"})
		}
		send(200, out)
		return
	}
	domain := parts[1]
	if !slices.Contains(f.domains, domain) || len(parts) < 3 || parts[2] != "records" || len(parts) > 5 {
		fail(404, "The resource could not be found.")
		return
	}
	if f.sets[domain] == nil {
		f.sets[domain] = map[string]*gandiRRSet{}
	}
	sets := f.sets[domain]
	var in struct {
		Values []string `json:"rrset_values"`
		TTL    *int     `json:"rrset_ttl"`
		Add    []string `json:"add_rrset_values"`
		Remove []string `json:"remove_rrset_values"`
	}
	if r.Method != "GET" && r.Method != "DELETE" {
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(400, "Invalid JSON")
			return
		}
	}
	switch len(parts) {
	case 3: // the whole zone
		if r.Method != "GET" {
			fail(404, "The resource could not be found.")
			return
		}
		var keys []string
		for k, s := range sets {
			if t := q.Get("rrset_type"); t == "" || s.Type == t {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		lo, hi := paged(len(keys))
		out := []any{}
		for _, k := range keys[lo:hi] {
			out = append(out, fakeGandiOut(sets[k], domain))
		}
		send(200, out)
	case 4: // the sets of one name
		if r.Method != "GET" {
			fail(404, "The resource could not be found.")
			return
		}
		out := []any{}
		for _, s := range sets {
			if s.Name == parts[3] {
				out = append(out, fakeGandiOut(s, domain))
			}
		}
		send(200, out)
	case 5: // one set
		name, typ := parts[3], parts[4]
		key := name + "/" + typ
		s := sets[key]
		if s == nil && r.Method != "POST" && r.Method != "PUT" {
			fail(404, "The resource could not be found.")
			return
		}
		switch r.Method {
		case "GET":
			send(200, fakeGandiOut(s, domain))
		case "POST", "PUT":
			if msg := f.check(domain, name, typ, in.TTL, in.Values); msg != "" {
				fail(400, msg)
				return
			}
			ttl := gandiDefaultTTL
			if in.TTL != nil {
				ttl = *in.TTL
			}
			if s != nil && r.Method == "POST" {
				if slices.Equal(s.Values, in.Values) {
					send(200, map[string]any{"message": "DNS Record Created"})
				} else {
					fail(409, "A record with that name / type pair already exists")
				}
				return
			}
			sets[key] = &gandiRRSet{Name: name, Type: typ, TTL: ttl, Values: in.Values}
			send(201, map[string]any{"message": "DNS Record Created"})
		case "PATCH":
			values := slices.Clone(s.Values)
			for _, v := range in.Remove {
				i := slices.Index(values, v)
				if i < 0 {
					fail(400, "rrset_values: "+v+" is not in the record set")
					return
				}
				values = slices.Delete(values, i, i+1)
			}
			values = append(values, in.Add...)
			ttl := s.TTL
			if in.TTL != nil {
				ttl = *in.TTL
			}
			if len(values) == 0 {
				delete(sets, key)
				send(204, nil)
				return
			}
			if msg := f.check(domain, name, typ, &ttl, values); msg != "" {
				fail(400, msg)
				return
			}
			s.Values, s.TTL = values, ttl
			send(200, fakeGandiOut(s, domain))
		case "DELETE":
			delete(sets, key)
			send(204, nil)
		default:
			fail(404, "The resource could not be found.")
		}
	}
}

func withGandi(t *testing.T) *fakeGandi {
	fake := newFakeGandi()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	old := gandiAPI
	gandiAPI = srv.URL + "/v5/livedns"
	t.Cleanup(func() { gandiAPI = old })
	return fake
}

func (f *fakeGandi) set(key string) *gandiRRSet {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sets["example.com"][key]
}

func (f *fakeGandi) count(call string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == call {
			n++
		}
	}
	return n
}

func TestGandi(t *testing.T) {
	fake := withGandi(t)
	conformance(t, newGandi("gandi-good"), newGandi("gandi-bad-secret"), "gandi-bad-secret")
	// DNS-01's TXT records were added and removed value by value.
	const acme = "/v5/livedns/domains/example.com/records/_acme-challenge/TXT"
	if fake.count("POST "+acme) != 1 || fake.count("PATCH "+acme) != 3 || fake.count("PUT "+acme) != 0 {
		t.Fatalf("calls %q", fake.calls)
	}
}

func TestGandiPaging(t *testing.T) {
	fake := withGandi(t)
	for i := 0; i < 150; i++ {
		fake.domains = append(fake.domains, fmt.Sprintf("zone%03d.test", i))
	}
	p := newGandi("gandi-good")
	zones, err := p.Zones(context.Background())
	if err != nil || len(zones) != 152 || zones[0].ID != "example.com" || zones[151].Name != "zone149.test" {
		t.Fatalf("%d zones, %v", len(zones), err)
	}
	if fake.count("GET /v5/livedns/domains") != 2 {
		t.Fatalf("calls %q", fake.calls)
	}

	z := Zone{ID: "example.com", Name: "example.com"}
	sets := map[string]*gandiRRSet{}
	for i := 0; i < 250; i++ {
		sets[fmt.Sprintf("h%03d/A", i)] = &gandiRRSet{Name: fmt.Sprintf("h%03d", i), Type: "A", TTL: 300, Values: []string{"203.0.113.1"}}
	}
	fake.sets["example.com"] = sets
	recs, more, err := p.Records(context.Background(), z, "")
	if err != nil || more || len(recs) != 250 || recs[0].Name != "h000.example.com" || recs[0].TTL != 300 {
		t.Fatalf("%d records, more %v, %v", len(recs), more, err)
	}
	recs, more, err = p.Records(context.Background(), z, "h042.example.com")
	if err != nil || more || len(recs) != 1 || recs[0].Content != "203.0.113.1" {
		t.Fatalf("%+v, more %v, %v", recs, more, err)
	}
	for i := 0; i < 100; i++ {
		s := &gandiRRSet{Name: fmt.Sprintf("m%03d", i), Type: "TXT", TTL: 300}
		for j := 0; j < 50; j++ {
			s.Values = append(s.Values, fmt.Sprintf(`"v%d"`, j))
		}
		sets[s.Name+"/TXT"] = s
	}
	recs, more, err = p.Records(context.Background(), z, "")
	if err != nil || !more || len(recs) != MaxRecords {
		t.Fatalf("%d records, more %v, %v", len(recs), more, err)
	}
}

func TestGandiErrors(t *testing.T) {
	withGandi(t)
	ctx := context.Background()
	z := Zone{ID: "example.com", Name: "example.com"}
	err := newGandi("gandi-expired-token").Verify(ctx)
	if !IsKind(err, ErrDenied) || !strings.Contains(err.Error(), "expired") || strings.Contains(err.Error(), "gandi-expired-token") {
		t.Fatalf("expired token: %v", err)
	}
	ro := newGandi("gandi-read")
	if err := ro.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = ro.Create(ctx, z, Spec{Type: "A", Name: "x.example.com", Content: "203.0.113.1", TTL: 1})
	if !IsKind(err, ErrDenied) || !strings.Contains(err.Error(), "technical configuration") {
		t.Fatalf("read-only token: %v", err)
	}
	p := newGandi("gandi-good")
	if _, _, err := p.Records(ctx, Zone{ID: "gone.test", Name: "gone.test"}, ""); !IsKind(err, ErrNotFound) || !strings.Contains(err.Error(), "could not be found") {
		t.Fatalf("unknown domain: %v", err)
	}
	if _, err := p.Create(ctx, Zone{ID: "gone.test", Name: "gone.test"}, Spec{Type: "A", Name: "gone.test", Content: "203.0.113.1", TTL: 1}); !IsKind(err, ErrNotFound) {
		t.Fatalf("unknown domain: %v", err)
	}
}

func TestGandiValues(t *testing.T) {
	fake := withGandi(t)
	ctx := context.Background()
	p := newGandi("gandi-good")
	z := Zone{ID: "example.com", Name: "example.com"}

	// "Automatic" is Gandi's default of 3 hours; short TTLs are raised to
	// 300; adding a value keeps the set's TTL.
	if _, err := p.Create(ctx, z, Spec{Type: "A", Name: "auto.example.com", Content: "203.0.113.1", TTL: 1}); err != nil {
		t.Fatal(err)
	}
	if s := fake.set("auto/A"); s == nil || s.TTL != 10800 {
		t.Fatalf("%+v", s)
	}
	if _, err := p.Create(ctx, z, Spec{Type: "A", Name: "auto.example.com", Content: "203.0.113.2", TTL: 1}); err != nil {
		t.Fatal(err)
	}
	if s := fake.set("auto/A"); s.TTL != 10800 || strings.Join(s.Values, ",") != "203.0.113.1,203.0.113.2" {
		t.Fatalf("%+v", s)
	}
	recs, _, _ := p.Records(ctx, z, "auto.example.com")
	if _, err := p.Update(ctx, z, recs[0], Spec{Type: "A", Name: "auto.example.com", Content: "203.0.113.1", TTL: 60}); err != nil {
		t.Fatal(err)
	}
	if s := fake.set("auto/A"); s.TTL != 300 || len(s.Values) != 2 {
		t.Fatalf("%+v", s)
	}
	// Replacing a value rewrites the set in one request.
	recs, _, _ = p.Records(ctx, z, "auto.example.com")
	if _, err := p.Update(ctx, z, recs[1], Spec{Type: "A", Name: "auto.example.com", Content: "203.0.113.3", TTL: 1}); err != nil {
		t.Fatal(err)
	}
	if s := fake.set("auto/A"); strings.Join(s.Values, ",") != "203.0.113.1,203.0.113.3" || fake.count("PUT /v5/livedns/domains/example.com/records/auto/A") != 1 {
		t.Fatalf("%+v %q", s, fake.calls)
	}

	// Wildcards, the apex and the value forms.
	for _, s := range []Spec{
		{Type: "A", Name: "*.example.com", Content: "203.0.113.2", TTL: 300},
		{Type: "MX", Name: "example.com", Content: "mail.example.net", Priority: 10, TTL: 1},
		{Type: "CNAME", Name: "www.example.com", Content: "example.com", TTL: 1},
		{Type: "CAA", Name: "example.com", Data: &CAAData{Flags: 0, Tag: "issue", Value: "letsencrypt.org"}, TTL: 1},
		{Type: "TXT", Name: "example.com", Content: `v=spf1 include:"x" \ -all`, TTL: 1},
	} {
		if _, err := p.Create(ctx, z, s); err != nil {
			t.Fatalf("%+v: %v", s, err)
		}
	}
	for key, want := range map[string]string{
		"*/A": "203.0.113.2", "@/MX": "10 mail.example.net.", "www/CNAME": "example.com.",
		"@/CAA": `0 issue "letsencrypt.org"`, "@/TXT": `"v=spf1 include:\"x\" \\ -all"`,
	} {
		if s := fake.set(key); s == nil || strings.Join(s.Values, ",") != want {
			t.Errorf("%s: %+v, want %s", key, s, want)
		}
	}
	recs, _, _ = p.Records(ctx, z, "example.com")
	for _, r := range recs {
		if r.Type == "TXT" && r.Content != `v=spf1 include:"x" \ -all` {
			t.Fatalf("txt %q", r.Content)
		}
	}
	recs, _, _ = p.Records(ctx, z, "*.example.com")
	if len(recs) != 1 {
		t.Fatalf("%+v", recs)
	}
	if err := p.Delete(ctx, z, recs[0]); err != nil || fake.set("*/A") != nil {
		t.Fatalf("delete wildcard: %v", err)
	}
	// Values Gandi gives unquoted (TXT) or without the final dot are read
	// as they are.
	fake.sets["example.com"]["raw/TXT"] = &gandiRRSet{Name: "raw", Type: "TXT", TTL: 300, Values: []string{"some-text-value"}}
	fake.sets["example.com"]["raw/CNAME"] = &gandiRRSet{Name: "raw", Type: "CNAME", Values: []string{"www.example.net"}}
	recs, _, _ = p.Records(ctx, z, "raw.example.com")
	if len(recs) != 2 || recs[0].Type != "CNAME" || recs[0].Content != "www.example.net" || recs[0].TTL != gandiDefaultTTL ||
		recs[1].Content != "some-text-value" {
		t.Fatalf("%+v", recs)
	}
}

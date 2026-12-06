package dnsprov

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeDO is DigitalOcean's domain API as its docs describe it
// (https://docs.digitalocean.com/reference/api/reference/domain-records/):
// bearer tokens, relative record names, page/per_page paging with
// meta.total, {"id","message"} errors.
type fakeDO struct {
	mu      sync.Mutex
	domains []string
	records map[string][]doRecord // domain → records, names relative
	nextID  int64
	calls   []string
}

func newFakeDO() *fakeDO {
	return &fakeDO{domains: []string{"example.com", "example.org"}, records: map[string][]doRecord{}, nextID: 100}
}

func (f *fakeDO) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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
	fail := func(status int, id, msg string) { send(status, map[string]any{"id": id, "message": msg}) }
	if r.Header.Get("Authorization") != "Bearer do-good" {
		fail(401, "unauthorized", "Unable to authenticate you")
		return
	}
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	per, _ := strconv.Atoi(q.Get("per_page"))
	if page < 1 {
		page = 1
	}
	if per < 1 || per > 200 {
		per = 20
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/v2"), "/"), "/")
	switch {
	case r.Method == "GET" && len(parts) == 1 && parts[0] == "domains":
		var out []map[string]any
		for _, d := range f.domains {
			out = append(out, map[string]any{"name": d, "ttl": 1800, "zone_file": "$ORIGIN " + d + ".\n"})
		}
		lo, hi := min((page-1)*per, len(out)), min(page*per, len(out))
		send(200, map[string]any{"domains": out[lo:hi], "links": map[string]any{}, "meta": map[string]any{"total": len(out)}})
	case len(parts) >= 3 && parts[0] == "domains" && parts[2] == "records":
		dom := parts[1]
		if !contains(f.domains, dom) {
			fail(404, "not_found", "The resource you were accessing could not be found.")
			return
		}
		recs := f.records[dom]
		var id int64 = -1
		if len(parts) == 4 {
			id, _ = strconv.ParseInt(parts[3], 10, 64)
		}
		idx := -1
		for i, x := range recs {
			if x.ID == id {
				idx = i
			}
		}
		if len(parts) == 4 && idx < 0 {
			fail(404, "not_found", "The resource you were accessing could not be found.")
			return
		}
		switch r.Method {
		case "GET":
			name := q.Get("name")
			var out []doRecord
			for _, x := range recs {
				full := Absolute(x.Name, dom)
				if name == "" || full == name {
					out = append(out, x)
				}
			}
			lo, hi := min((page-1)*per, len(out)), min(page*per, len(out))
			send(200, map[string]any{"domain_records": out[lo:hi], "links": map[string]any{}, "meta": map[string]any{"total": len(out)}})
		case "POST", "PUT":
			var in map[string]any
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				fail(422, "unprocessable_entity", "bad json")
				return
			}
			rec := doRecord{Type: str(in["type"]), Name: str(in["name"]), Data: str(in["data"]), TTL: num(in["ttl"]), Tag: str(in["tag"])}
			if strings.HasSuffix(rec.Name, ".") || strings.Contains(rec.Name, dom) {
				fail(422, "unprocessable_entity", "Name should be relative")
				return
			}
			if rec.TTL < 30 {
				fail(422, "unprocessable_entity", "TTL must be at least 30")
				return
			}
			if rec.Type == "TXT" && strings.HasPrefix(rec.Data, `"`) {
				fail(422, "unprocessable_entity", "quoted")
				return
			}
			if rec.Type == "CNAME" || rec.Type == "MX" {
				if !strings.HasSuffix(rec.Data, ".") {
					fail(422, "unprocessable_entity", "Data needs a trailing dot")
					return
				}
				rec.Data = strings.TrimSuffix(rec.Data, ".") // DigitalOcean answers without it
			}
			if p, ok := in["priority"]; ok && p != nil {
				n := num(p)
				rec.Priority = &n
			}
			if fl, ok := in["flags"]; ok && fl != nil {
				n := num(fl)
				rec.Flags = &n
			}
			status := 201
			if r.Method == "POST" {
				f.nextID++
				rec.ID = f.nextID
				f.records[dom] = append(recs, rec)
			} else {
				rec.ID = id
				recs[idx] = rec
				status = 200
			}
			send(status, map[string]any{"domain_record": rec})
		case "DELETE":
			f.records[dom] = append(recs[:idx:idx], recs[idx+1:]...)
			send(204, nil)
		}
	default:
		fail(404, "not_found", "no route")
	}
}

func str(v any) string { s, _ := v.(string); return s }
func num(v any) int    { f, _ := v.(float64); return int(f) }
func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func withDO(t *testing.T) *fakeDO {
	fake := newFakeDO()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	old := digitaloceanAPI
	digitaloceanAPI = srv.URL + "/v2"
	t.Cleanup(func() { digitaloceanAPI = old })
	return fake
}

func TestDigitalOcean(t *testing.T) {
	withDO(t)
	conformance(t, newDigitalOcean("do-good"), newDigitalOcean("do-bad-secret"), "do-bad-secret")
}

func TestDigitalOceanPaging(t *testing.T) {
	fake := withDO(t)
	for i := 0; i < 450; i++ {
		fake.records["example.com"] = append(fake.records["example.com"], doRecord{ID: int64(i + 1), Type: "A", Name: fmt.Sprintf("h%d", i), Data: "203.0.113.1", TTL: 300})
	}
	p := newDigitalOcean("do-good")
	z := Zone{ID: "example.com", Name: "example.com"}
	recs, more, err := p.Records(context.Background(), z, "")
	if err != nil || more || len(recs) != 450 {
		t.Fatalf("%d records, more %v, %v", len(recs), more, err)
	}
	if recs[0].Name != "h0.example.com" {
		t.Fatalf("name %q", recs[0].Name)
	}
	for i := 450; i < MaxRecords+5; i++ {
		fake.records["example.com"] = append(fake.records["example.com"], doRecord{ID: int64(i + 1), Type: "A", Name: fmt.Sprintf("h%d", i), Data: "203.0.113.1", TTL: 300})
	}
	recs, more, err = p.Records(context.Background(), z, "")
	if err != nil || !more || len(recs) != MaxRecords {
		t.Fatalf("%d records, more %v, %v", len(recs), more, err)
	}
	zones, err := p.Zones(context.Background())
	var names []string
	for _, z := range zones {
		names = append(names, z.Name)
	}
	sort.Strings(names)
	if err != nil || strings.Join(names, ",") != "example.com,example.org" {
		t.Fatalf("zones %v %v", names, err)
	}
}

// Answers are not trusted: no redirects, no huge bodies, no secrets in
// errors.
func TestDigitalOceanHostileAnswers(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("followed a redirect with %q", r.Header.Get("Authorization"))
	}))
	defer other.Close()
	mode := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "redirect":
			http.Redirect(w, r, other.URL+"/steal", http.StatusFound)
		case "huge":
			w.Write([]byte(`{"domains":[{"name":"`))
			w.Write([]byte(strings.Repeat("a", maxBody+10)))
		case "echo":
			w.WriteHeader(403)
			w.Write([]byte(`{"id":"forbidden","message":"token do-secret-123 lacks\n scope domain:read` + strings.Repeat("x", 500) + `"}`))
		}
	}))
	defer srv.Close()
	old := digitaloceanAPI
	digitaloceanAPI = srv.URL
	defer func() { digitaloceanAPI = old }()
	p := newDigitalOcean("do-secret-123")
	ctx := context.Background()

	mode = "redirect"
	if err := p.Verify(ctx); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("redirect: %v", err)
	}
	mode = "huge"
	if _, err := p.Zones(ctx); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("huge: %v", err)
	}
	mode = "echo"
	err := p.Verify(ctx)
	if !IsKind(err, ErrDenied) || strings.Contains(err.Error(), "do-secret-123") || len(err.Error()) > 340 || strings.Contains(err.Error(), "\n") {
		t.Fatalf("echo: %v", err)
	}
}

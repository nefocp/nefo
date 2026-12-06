package dnsprov

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeHetzner is the Hetzner Cloud API's DNS part as its docs describe it
// (https://docs.hetzner.cloud/reference/cloud#tag/zone-rrsets): bearer
// tokens, numeric zone IDs (or names) in URLs, record sets with relative
// names and zone-file values, page/per_page paging (at most 50) with
// meta.pagination, asynchronous actions that lock the zone while they run,
// {"error":{"code","message"}} errors.
type fakeHetzner struct {
	mu      sync.Mutex
	zones   []fakeHZZone
	sets    map[int64]map[string]*hetznerRRSet // zone → "name/TYPE" → set
	actions map[int64]*fakeHZAction
	nextAct int64
	polls   int // how many times an action is asked for before it ends
	locked  int // how many changes are refused as locked (someone else's action)
	calls   []string
}

type fakeHZZone struct {
	ID         int64
	Name, Mode string
	Delegation string
}

type fakeHZAction struct {
	zone int64
	left int
	err  string
}

func newFakeHetzner() *fakeHetzner {
	f := &fakeHetzner{
		zones: []fakeHZZone{
			{ID: 42, Name: "example.com", Mode: "primary", Delegation: "valid"},
			{ID: 43, Name: "example.org", Mode: "primary", Delegation: "invalid"},
			{ID: 44, Name: "secondary.net", Mode: "secondary"},
		},
		sets: map[int64]map[string]*hetznerRRSet{}, actions: map[int64]*fakeHZAction{}, nextAct: 1000, polls: 1,
	}
	ttl := 3600
	f.sets[42] = map[string]*hetznerRRSet{
		"@/SOA": {Name: "@", Type: "SOA", TTL: &ttl, Records: []hetznerRecord{{Value: "hydrogen.ns.hetzner.com. dns.hetzner.com. 2024010100 86400 10800 3600000 3600"}}},
		"@/NS": {Name: "@", Type: "NS", TTL: &ttl, Records: []hetznerRecord{
			{Value: "hydrogen.ns.hetzner.com."}, {Value: "oxygen.ns.hetzner.com."}, {Value: "helium.ns.hetzner.de."}}},
	}
	return f
}

var fakeHZQuoted = regexp.MustCompile(`^("([^"\\]|\\.)*"\s*)+$`)

// check refuses what the real API refuses (names, TTLs, value forms).
func (f *fakeHetzner) check(zone, name, typ string, ttl *int, recs []hetznerRecord) string {
	if name == "" || name != strings.ToLower(name) || strings.HasSuffix(name, ".") || name == zone || strings.HasSuffix(name, "."+zone) {
		return "invalid input in field 'name'"
	}
	if ttl != nil && *ttl < 60 {
		return "invalid input in field 'ttl': must be at least 60"
	}
	if len(recs) == 0 || len(recs) > 50 {
		return "invalid input in field 'records'"
	}
	seen := map[string]bool{}
	for _, r := range recs {
		v := r.Value
		if seen[v] {
			return "invalid input in field 'records': values must be distinct"
		}
		seen[v] = true
		switch typ {
		case "TXT":
			if !fakeHZQuoted.MatchString(v) {
				return "invalid input in field 'records': TXT value must be quoted"
			}
			for _, part := range regexp.MustCompile(`"(?:[^"\\]|\\.)*"`).FindAllString(v, -1) {
				if len(TXTText(part)) > 255 {
					return "invalid input in field 'records': TXT string longer than 255 characters"
				}
			}
		case "CNAME", "MX":
			if f := strings.Fields(v); len(f) == 0 || !strings.HasSuffix(f[len(f)-1], ".") {
				return "invalid input in field 'records': target must be absolute"
			}
		case "CAA":
			if !regexp.MustCompile(`^\d+ [a-z]+ ".*"$`).MatchString(v) {
				return "invalid input in field 'records': bad CAA value"
			}
		}
	}
	return ""
}

func (f *fakeHetzner) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	send := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	fail := func(status int, code, msg string) {
		send(status, map[string]any{"error": map[string]any{"code": code, "message": msg, "details": nil}})
	}
	token := r.Header.Get("Authorization")
	if token != "Bearer hz-good" && token != "Bearer hz-read" {
		fail(401, "unauthorized", "unable to authenticate")
		return
	}
	if token == "Bearer hz-read" && r.Method != "GET" {
		fail(403, "forbidden", "insufficient permissions for this request")
		return
	}
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	per, _ := strconv.Atoi(q.Get("per_page"))
	if page < 1 {
		page = 1
	}
	if per < 1 || per > 50 {
		per = 25 // "for invalid values, the default is used"
	}
	paged := func(n int) (lo, hi int, meta map[string]any) {
		last := max(1, (n+per-1)/per)
		var next, prev any
		if page < last {
			next = page + 1
		}
		if page > 1 {
			prev = page - 1
		}
		lo, hi = min((page-1)*per, n), min(page*per, n)
		return lo, hi, map[string]any{"pagination": map[string]any{"page": page, "per_page": per,
			"previous_page": prev, "next_page": next, "last_page": last, "total_entries": n}}
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/v1"), "/"), "/")
	switch {
	case r.Method == "GET" && len(parts) == 1 && parts[0] == "zones":
		var out []map[string]any
		for _, z := range f.zones {
			if m := q.Get("mode"); m != "" && z.Mode != m {
				continue
			}
			out = append(out, map[string]any{"id": z.ID, "name": z.Name, "mode": z.Mode, "status": "ok", "ttl": 3600,
				"created": "2026-01-30T23:55:00Z", "labels": map[string]any{}, "protection": map[string]any{"delete": false},
				"record_count": 3, "registrar": "other", "primary_nameservers": []any{},
				"authoritative_nameservers": map[string]any{"assigned": []string{"hydrogen.ns.hetzner.com.", "oxygen.ns.hetzner.com.", "helium.ns.hetzner.de."},
					"delegated": []string{}, "delegation_last_check": nil, "delegation_status": z.Delegation}})
		}
		sort.Slice(out, func(i, j int) bool { return out[i]["name"].(string) < out[j]["name"].(string) })
		lo, hi, meta := paged(len(out))
		send(200, map[string]any{"zones": out[lo:hi], "meta": meta})
	case r.Method == "GET" && len(parts) == 3 && parts[0] == "zones" && parts[1] == "actions":
		id, _ := strconv.ParseInt(parts[2], 10, 64)
		a := f.actions[id]
		if a == nil {
			fail(404, "not_found", "action not found")
			return
		}
		a.left--
		send(200, map[string]any{"action": f.action(id)})
	case len(parts) >= 3 && parts[0] == "zones" && parts[2] == "rrsets":
		zi := slices.IndexFunc(f.zones, func(z fakeHZZone) bool { return strconv.FormatInt(z.ID, 10) == parts[1] || z.Name == parts[1] })
		if zi < 0 {
			fail(404, "not_found", "zone not found")
			return
		}
		zone := f.zones[zi]
		if zone.Mode != "primary" {
			fail(422, "incorrect_zone_mode", "this operation is not supported for this zone's mode")
			return
		}
		if f.sets[zone.ID] == nil {
			f.sets[zone.ID] = map[string]*hetznerRRSet{}
		}
		f.rrsets(zone, parts[3:], r, q, send, fail, paged)
	default:
		fail(404, "not_found", "no route")
	}
}

// action is an action as the API shows it.
func (f *fakeHetzner) action(id int64) map[string]any {
	a := f.actions[id]
	out := map[string]any{"id": id, "command": "change", "status": "running", "progress": 50, "started": "2026-01-30T23:55:00Z",
		"finished": nil, "resources": []any{map[string]any{"id": a.zone, "type": "zone"}}, "error": nil}
	if a.left <= 0 {
		out["status"], out["progress"] = "success", 100
		if a.err != "" {
			out["status"], out["error"] = "error", map[string]any{"code": "invalid_input", "message": a.err}
		}
	}
	return out
}

func (f *fakeHetzner) start(zone int64, err string) map[string]any {
	f.nextAct++
	f.actions[f.nextAct] = &fakeHZAction{zone: zone, left: f.polls, err: err}
	return f.action(f.nextAct)
}

func fakeHZSet(zone int64, s *hetznerRRSet) map[string]any {
	return map[string]any{"id": s.Name + "/" + s.Type, "name": s.Name, "type": s.Type, "ttl": s.TTL, "records": s.Records,
		"labels": map[string]any{}, "protection": map[string]any{"change": false}, "zone": zone}
}

func (f *fakeHetzner) rrsets(zone fakeHZZone, rest []string, r *http.Request, q url.Values,
	send func(int, any), fail func(int, string, string), paged func(int) (int, int, map[string]any)) {
	sets := f.sets[zone.ID]
	if r.Method != "GET" {
		if f.locked > 0 {
			f.locked--
			fail(423, "locked", "the item you are trying to access is locked (there is already an action running)")
			return
		}
		for _, a := range f.actions {
			if a.zone == zone.ID && a.left > 0 {
				fail(423, "locked", "the item you are trying to access is locked (there is already an action running)")
				return
			}
		}
	}
	var in struct {
		Name    string          `json:"name"`
		Type    string          `json:"type"`
		TTL     *int            `json:"ttl"`
		Records []hetznerRecord `json:"records"`
	}
	var raw map[string]json.RawMessage
	if r.Method == "POST" {
		body, _ := io.ReadAll(r.Body)
		if json.Unmarshal(body, &in) != nil || json.Unmarshal(body, &raw) != nil {
			fail(400, "json_error", "invalid JSON input")
			return
		}
	}
	failLater := func(recs []hetznerRecord) string {
		for _, x := range recs {
			if strings.Contains(x.Value, "fail-later") {
				return "record value rejected by the name servers"
			}
		}
		return ""
	}
	switch {
	case len(rest) == 0 && r.Method == "GET":
		var keys []string
		for k, s := range sets {
			if n := q.Get("name"); n != "" && s.Name != n {
				continue
			}
			if t := q["type"]; len(t) > 0 && !slices.Contains(t, s.Type) {
				continue
			}
			keys = append(keys, k)
		}
		sort.Strings(keys)
		lo, hi, meta := paged(len(keys))
		out := []any{}
		for _, k := range keys[lo:hi] {
			out = append(out, fakeHZSet(zone.ID, sets[k]))
		}
		send(200, map[string]any{"rrsets": out, "meta": meta})
	case len(rest) == 0 && r.Method == "POST":
		if msg := f.check(zone.Name, in.Name, in.Type, in.TTL, in.Records); msg != "" {
			fail(422, "invalid_input", msg)
			return
		}
		key := in.Name + "/" + in.Type
		if sets[key] != nil {
			fail(409, "uniqueness_error", "rrset already exists")
			return
		}
		s := &hetznerRRSet{Name: in.Name, Type: in.Type, TTL: in.TTL, Records: in.Records}
		errText := failLater(in.Records)
		if errText == "" {
			sets[key] = s
		}
		send(201, map[string]any{"rrset": fakeHZSet(zone.ID, s), "action": f.start(zone.ID, errText)})
	case len(rest) == 2 || len(rest) == 4 && rest[2] == "actions":
		key := rest[0] + "/" + rest[1]
		s := sets[key]
		act := ""
		if len(rest) == 4 {
			act = rest[3]
		}
		if s == nil && act != "add_records" {
			fail(404, "not_found", "rrset not found")
			return
		}
		switch {
		case r.Method == "GET" && act == "":
			send(200, map[string]any{"rrset": fakeHZSet(zone.ID, s)})
		case r.Method == "DELETE" && act == "":
			delete(sets, key)
			send(201, map[string]any{"action": f.start(zone.ID, "")})
		case r.Method == "POST" && act == "add_records":
			if s == nil {
				s = &hetznerRRSet{Name: rest[0], Type: rest[1], TTL: in.TTL}
			} else if in.TTL != nil && s.TTL != nil && *in.TTL != *s.TTL {
				fail(422, "invalid_input", "ttl differs from the rrset's ttl")
				return
			}
			recs := append(slices.Clone(s.Records), in.Records...)
			if msg := f.check(zone.Name, s.Name, s.Type, s.TTL, recs); msg != "" {
				fail(422, "invalid_input", msg)
				return
			}
			errText := failLater(in.Records)
			if errText == "" {
				s.Records = recs
				sets[key] = s
			}
			send(201, map[string]any{"action": f.start(zone.ID, errText)})
		case r.Method == "POST" && act == "remove_records":
			recs := slices.Clone(s.Records)
			for _, x := range in.Records {
				i := slices.IndexFunc(recs, func(y hetznerRecord) bool { return y.Value == x.Value })
				if i < 0 {
					fail(422, "invalid_input", "record "+x.Value+" not found")
					return
				}
				recs = slices.Delete(recs, i, i+1)
			}
			if len(recs) == 0 {
				delete(sets, key)
			} else {
				s.Records = recs
			}
			send(201, map[string]any{"action": f.start(zone.ID, "")})
		case r.Method == "POST" && act == "set_records":
			if msg := f.check(zone.Name, s.Name, s.Type, s.TTL, in.Records); msg != "" {
				fail(422, "invalid_input", msg)
				return
			}
			errText := failLater(in.Records)
			if errText == "" {
				s.Records = in.Records
			}
			send(201, map[string]any{"action": f.start(zone.ID, errText)})
		case r.Method == "POST" && act == "change_ttl":
			if _, ok := raw["ttl"]; !ok {
				fail(422, "invalid_input", "invalid input in field 'ttl': is required")
				return
			}
			if in.TTL != nil && *in.TTL < 60 {
				fail(422, "invalid_input", "invalid input in field 'ttl': must be at least 60")
				return
			}
			s.TTL = in.TTL
			send(201, map[string]any{"action": f.start(zone.ID, "")})
		default:
			fail(404, "not_found", "no route")
		}
	default:
		fail(404, "not_found", "no route")
	}
}

func withHetzner(t *testing.T) *fakeHetzner {
	fake := newFakeHetzner()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	oldAPI, oldPoll, oldWait := hetznerAPI, hetznerPoll, hetznerActionWait
	hetznerAPI, hetznerPoll, hetznerActionWait = srv.URL+"/v1", time.Millisecond, 5*time.Second
	t.Cleanup(func() { hetznerAPI, hetznerPoll, hetznerActionWait = oldAPI, oldPoll, oldWait })
	return fake
}

func (f *fakeHetzner) set(key string) *hetznerRRSet {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sets[42][key]
}

func (f *fakeHetzner) values(key string) []string {
	s := f.set(key)
	if s == nil {
		return nil
	}
	var out []string
	for _, r := range s.Records {
		out = append(out, r.Value)
	}
	sort.Strings(out)
	return out
}

func (f *fakeHetzner) took(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func (f *fakeHetzner) exact(call string) int {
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

func TestHetzner(t *testing.T) {
	fake := withHetzner(t)
	conformance(t, newHetzner("hz-good"), newHetzner("hz-bad-secret"), "hz-bad-secret")
	// DNS-01's TXT records were added and removed value by value.
	if fake.took("POST /v1/zones/42/rrsets/_acme-challenge/TXT/actions/add_records") != 1 ||
		fake.took("POST /v1/zones/42/rrsets/_acme-challenge/TXT/actions/remove_records") != 2 {
		t.Fatalf("calls %q", fake.calls)
	}
	// Every change was waited for.
	if fake.took("GET /v1/zones/actions/") == 0 {
		t.Fatal("actions not waited for")
	}
}

func TestHetznerZones(t *testing.T) {
	fake := withHetzner(t)
	for i := 0; i < 70; i++ {
		fake.zones = append(fake.zones, fakeHZZone{ID: int64(100 + i), Name: fmt.Sprintf("zone%02d.test", i), Mode: "primary"})
	}
	fake.zones = append(fake.zones, fakeHZZone{ID: 99, Name: "other-secondary.test", Mode: "secondary"})
	zones, err := newHetzner("hz-good").Zones(context.Background())
	if err != nil || len(zones) != 72 {
		t.Fatalf("%d zones, %v", len(zones), err)
	}
	if fake.took("GET /v1/zones") != 2 {
		t.Fatalf("calls %q", fake.calls)
	}
	for _, z := range zones {
		if strings.Contains(z.Name, "secondary") {
			t.Fatalf("secondary zone %+v", z)
		}
		switch z.Name {
		case "example.com":
			if z.ID != "42" || z.Status != "active" || strings.Join(z.NameServers, ",") != "hydrogen.ns.hetzner.com,oxygen.ns.hetzner.com,helium.ns.hetzner.de" {
				t.Fatalf("%+v", z)
			}
		case "example.org":
			if z.Status != "invalid" {
				t.Fatalf("%+v", z)
			}
		}
	}
}

func TestHetznerPaging(t *testing.T) {
	fake := withHetzner(t)
	p := newHetzner("hz-good")
	z := Zone{ID: "42", Name: "example.com"}
	ttl := 300
	for i := 0; i < 120; i++ {
		fake.sets[42][fmt.Sprintf("h%03d/A", i)] = &hetznerRRSet{Name: fmt.Sprintf("h%03d", i), Type: "A", TTL: &ttl, Records: []hetznerRecord{{Value: "203.0.113.1"}}}
	}
	recs, more, err := p.Records(context.Background(), z, "")
	if err != nil || more || len(recs) != 124 { // with SOA and three NS
		t.Fatalf("%d records, more %v, %v", len(recs), more, err)
	}
	recs, more, err = p.Records(context.Background(), z, "h007.example.com")
	if err != nil || more || len(recs) != 1 || recs[0].Name != "h007.example.com" || recs[0].Content != "203.0.113.1" || recs[0].TTL != 300 {
		t.Fatalf("%+v, more %v, %v", recs, more, err)
	}
	// Sets of many values, more than MaxRecords in all.
	for i := 0; i < 100; i++ {
		s := &hetznerRRSet{Name: fmt.Sprintf("m%03d", i), Type: "TXT"}
		for j := 0; j < 50; j++ {
			s.Records = append(s.Records, hetznerRecord{Value: fmt.Sprintf(`"v%d"`, j)})
		}
		fake.sets[42][s.Name+"/TXT"] = s
	}
	recs, more, err = p.Records(context.Background(), z, "")
	if err != nil || !more || len(recs) != MaxRecords {
		t.Fatalf("%d records, more %v, %v", len(recs), more, err)
	}
}

func TestHetznerErrors(t *testing.T) {
	withHetzner(t)
	ctx := context.Background()
	z := Zone{ID: "42", Name: "example.com"}
	err := newHetzner("hz-old-dns-console-token").Verify(ctx)
	if !IsKind(err, ErrAuth) || !strings.Contains(err.Error(), "unable to authenticate") || strings.Contains(err.Error(), "hz-old") {
		t.Fatalf("bad token: %v", err)
	}
	ro := newHetzner("hz-read")
	if err := ro.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = ro.Create(ctx, z, Spec{Type: "A", Name: "x.example.com", Content: "203.0.113.1", TTL: 1})
	if !IsKind(err, ErrDenied) || !strings.Contains(err.Error(), "insufficient permissions") {
		t.Fatalf("read-only token: %v", err)
	}
	p := newHetzner("hz-good")
	if _, _, err := p.Records(ctx, Zone{ID: "999", Name: "gone.test"}, ""); !IsKind(err, ErrNotFound) {
		t.Fatalf("unknown zone: %v", err)
	}
	if _, _, err := p.Records(ctx, Zone{ID: "44", Name: "secondary.net"}, ""); err == nil || !strings.Contains(err.Error(), "mode") {
		t.Fatalf("secondary zone: %v", err)
	}
}

func TestHetznerActions(t *testing.T) {
	fake := withHetzner(t)
	ctx := context.Background()
	p := newHetzner("hz-good")
	z := Zone{ID: "42", Name: "example.com"}

	// Actions that take a few polls: the next change waits for them
	// instead of finding the zone locked.
	fake.polls = 3
	for _, c := range []string{"one", "two", "three"} {
		if _, err := p.Create(ctx, z, Spec{Type: "TXT", Name: "_acme-challenge.example.com", Content: c, TTL: 120}); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(fake.values("_acme-challenge/TXT"), ","); got != `"one","three","two"` {
		t.Fatal(got)
	}

	// The zone locked by someone else's change: tried again (the fourth
	// plain create, after "one" and two refusals).
	fake.polls = 1
	fake.locked = 2
	if _, err := p.Create(ctx, z, Spec{Type: "A", Name: "locked.example.com", Content: "203.0.113.5", TTL: 1}); err != nil {
		t.Fatal(err)
	}
	if fake.exact("POST /v1/zones/42/rrsets") != 4 || fake.set("locked/A") == nil {
		t.Fatalf("calls %q", fake.calls)
	}

	// A change that fails once it runs is reported.
	_, err := p.Create(ctx, z, Spec{Type: "TXT", Name: "f.example.com", Content: "fail-later", TTL: 1})
	if err == nil || !strings.Contains(err.Error(), "rejected by the name servers") || fake.set("f/TXT") != nil {
		t.Fatalf("failed action: %v", err)
	}

	// A change still running after the wait counts as made.
	hetznerActionWait = 50 * time.Millisecond
	fake.polls = 1 << 30
	start := time.Now()
	if _, err := p.Create(ctx, z, Spec{Type: "A", Name: "slow.example.com", Content: "203.0.113.6", TTL: 1}); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 2*time.Second || fake.set("slow/A") == nil {
		t.Fatal("waited too long")
	}
	// The zone stays locked: the next change gives up with Hetzner's message.
	_, err = p.Create(ctx, z, Spec{Type: "A", Name: "next.example.com", Content: "203.0.113.7", TTL: 1})
	if err == nil || !strings.Contains(err.Error(), "locked") {
		t.Fatalf("locked: %v", err)
	}
}

func TestHetznerValues(t *testing.T) {
	fake := withHetzner(t)
	ctx := context.Background()
	p := newHetzner("hz-good")
	z := Zone{ID: "42", Name: "example.com"}

	// "Automatic" leaves the TTL to the zone; short TTLs are raised.
	if _, err := p.Create(ctx, z, Spec{Type: "A", Name: "auto.example.com", Content: "203.0.113.1", TTL: 1}); err != nil {
		t.Fatal(err)
	}
	if s := fake.set("auto/A"); s == nil || s.TTL != nil {
		t.Fatalf("%+v", s)
	}
	recs, _, _ := p.Records(ctx, z, "auto.example.com")
	if len(recs) != 1 || recs[0].TTL != 1 {
		t.Fatalf("%+v", recs)
	}
	if _, err := p.Update(ctx, z, recs[0], Spec{Type: "A", Name: "auto.example.com", Content: "203.0.113.1", TTL: 30}); err != nil {
		t.Fatal(err)
	}
	if s := fake.set("auto/A"); s.TTL == nil || *s.TTL != 60 {
		t.Fatalf("ttl %v", s.TTL)
	}

	// Wildcards, apex and the value forms.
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
		if got := strings.Join(fake.values(key), ","); got != want {
			t.Errorf("%s: %s, want %s", key, got, want)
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

	// Editing one value keeps the comments made in the Hetzner Console.
	ttl := 600
	fake.sets[42]["c/A"] = &hetznerRRSet{Name: "c", Type: "A", TTL: &ttl, Records: []hetznerRecord{{Value: "203.0.113.1", Comment: "web"}, {Value: "203.0.113.2", Comment: "db"}}}
	recs, _, _ = p.Records(ctx, z, "c.example.com")
	i := slices.IndexFunc(recs, func(r Record) bool { return r.Content == "203.0.113.1" })
	if _, err := p.Update(ctx, z, recs[i], Spec{Type: "A", Name: "c.example.com", Content: "203.0.113.3", TTL: 1}); err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprint(fake.set("c/A").Records)
	if got != "[{203.0.113.3 web} {203.0.113.2 db}]" || *fake.set("c/A").TTL != 600 {
		t.Fatalf("records %s", got)
	}
}

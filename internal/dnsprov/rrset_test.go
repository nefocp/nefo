package dnsprov

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
)

// memSets is a record-set API in memory, to test rrsetProvider alone.
type memSets struct {
	mu    sync.Mutex
	token string
	data  map[string]RRSet // name|type → set
	puts  int
}

func (m *memSets) check(token string) error {
	if token != "good" {
		return &Error{Provider: "Mem", Status: 401, Kind: ErrAuth, Text: "bad token"}
	}
	return nil
}

func (m *memSets) verify(context.Context) error { return m.check(m.token) }
func (m *memSets) zones(context.Context) ([]Zone, error) {
	if err := m.check(m.token); err != nil {
		return nil, err
	}
	return []Zone{{ID: "Z1", Name: "example.com", Status: "active"}}, nil
}
func (m *memSets) sets(_ context.Context, _ Zone, name string) ([]RRSet, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []RRSet
	for _, s := range m.data {
		if name == "" || s.Name == name {
			s.Values = slices.Clone(s.Values)
			out = append(out, s)
		}
	}
	sortSets(out)
	return out, false, nil
}
func (m *memSets) put(_ context.Context, _ Zone, set RRSet, old *RRSet) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := set.Name + "|" + set.Type
	if _, ok := m.data[key]; ok != (old != nil) {
		return &Error{Provider: "Mem", Status: 409, Text: "set exists / missing"}
	}
	m.data[key] = set
	m.puts++
	return nil
}
func (m *memSets) remove(_ context.Context, _ Zone, set RRSet) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, set.Name+"|"+set.Type)
	return nil
}

func TestRRSetProvider(t *testing.T) {
	good := &rrsetProvider{api: &memSets{token: "good", data: map[string]RRSet{}}, name: "Mem", defaultTTL: 300, minTTL: 60}
	bad := &rrsetProvider{api: &memSets{token: "bad"}, name: "Mem"}
	conformance(t, good, bad, "")
}

func TestRRSetValues(t *testing.T) {
	mem := &memSets{token: "good", data: map[string]RRSet{}}
	p := &rrsetProvider{api: mem, name: "Mem", defaultTTL: 300, minTTL: 60}
	ctx := context.Background()
	z := Zone{ID: "Z1", Name: "example.com"}
	p.Create(ctx, z, Spec{Type: "TXT", Name: "x.example.com", Content: "a", TTL: 600})
	p.Create(ctx, z, Spec{Type: "TXT", Name: "x.example.com", Content: "b", TTL: 1})
	// The same record twice is one value.
	p.Create(ctx, z, Spec{Type: "TXT", Name: "x.example.com", Content: `"a"`, TTL: 1})
	s := mem.data["x.example.com|TXT"]
	if strings.Join(s.Values, ",") != `"a","b"` || s.TTL != 600 {
		t.Fatalf("set %+v", s)
	}
	// A CNAME has one value.
	if _, err := p.Create(ctx, z, Spec{Type: "CNAME", Name: "c.example.com", Content: "example.com", TTL: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Create(ctx, z, Spec{Type: "CNAME", Name: "c.example.com", Content: "example.net", TTL: 1}); err == nil {
		t.Fatal("two CNAMEs")
	}
	// Renaming moves the record to another set.
	recs, _, _ := p.Records(ctx, z, "x.example.com")
	if _, err := p.Update(ctx, z, recs[0], Spec{Type: "TXT", Name: "y.example.com", Content: "a", TTL: 1}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(mem.data["x.example.com|TXT"].Values, ",") != `"b"` || strings.Join(mem.data["y.example.com|TXT"].Values, ",") != `"a"` {
		t.Fatalf("sets %+v", mem.data)
	}
	// A record that is gone.
	if err := p.Delete(ctx, z, recs[0]); !IsKind(err, ErrNotFound) {
		t.Fatalf("gone: %v", err)
	}
	// TTLs below the provider's minimum are raised.
	p.Create(ctx, z, Spec{Type: "A", Name: "a.example.com", Content: "203.0.113.1", TTL: 30})
	if mem.data["a.example.com|A"].TTL != 60 {
		t.Fatalf("ttl %d", mem.data["a.example.com|A"].TTL)
	}
}

func TestZoneValues(t *testing.T) {
	long := strings.Repeat("é", 200) // 400 bytes
	q := TXTQuoted(long)
	if TXTText(q) != long || strings.Count(q, `"`) != 4 {
		t.Fatalf("quoted %q", q)
	}
	for _, part := range strings.Split(q, `" "`) {
		if n := len(strings.Trim(part, `"`)); n > 255 {
			t.Fatalf("string of %d bytes", n)
		}
	}
	if got := TXTQuoted(`back\slash`); got != `"back\\slash"` || TXTText(got) != `back\slash` {
		t.Fatalf("escape %q", got)
	}
	if got := TXTQuoted(`"already" "quoted"`); got != `"already" "quoted"` {
		t.Fatal(got)
	}
	if got := TXTQuoted(""); got != `""` {
		t.Fatal(got)
	}
	// Not UTF-8 (the panel never sends it): still cut, never stuck.
	if got := TXTQuoted(strings.Repeat(string([]byte{0x80}), 600)); strings.Count(got, `"`) != 6 {
		t.Fatalf("binary %d", strings.Count(got, `"`))
	}
	for _, c := range []struct {
		s    Spec
		want string
	}{
		{Spec{Type: "A", Content: "203.0.113.1"}, "203.0.113.1"},
		{Spec{Type: "CNAME", Content: "Example.com"}, "example.com."},
		{Spec{Type: "MX", Content: "mail.example.com", Priority: 10}, "10 mail.example.com."},
		{Spec{Type: "TXT", Content: "v=spf1 -all"}, `"v=spf1 -all"`},
		{Spec{Type: "CAA", Data: &CAAData{Flags: 128, Tag: "issue", Value: "letsencrypt.org"}}, `128 issue "letsencrypt.org"`},
	} {
		if got := ZoneValue(c.s); got != c.want {
			t.Errorf("%+v: %q", c.s, got)
		}
		r := ParseZoneValue("x.example.com.", c.s.Type, c.want)
		if !SameContent(r, Spec{Type: c.s.Type, Content: c.s.Content, Priority: c.s.Priority, Data: c.s.Data}) {
			t.Errorf("%q read back as %+v", c.want, r)
		}
	}
	if r := ParseZoneValue("x", "MX", "garbage"); r.Content != "garbage" || r.Priority != nil {
		t.Fatalf("%+v", r)
	}
	if Absolute("@", "example.com") != "example.com" || Absolute("www", "example.com") != "www.example.com" ||
		Absolute("www.example.com.", "example.com") != "www.example.com" || Relative("example.com", "example.com") != "@" ||
		Relative("a.b.example.com", "example.com") != "a.b" {
		t.Fatal("names")
	}
}

func TestCheckCredentials(t *testing.T) {
	info := Lookup(DigitalOcean)
	if got, bad := CheckCredentials(info, map[string]string{"token": " abc "}); bad != "" || got["token"] != "abc" {
		t.Fatal(got, bad)
	}
	for _, in := range []map[string]string{{}, {"token": ""}, {"token": "a b"}, {"token": strings.Repeat("a", 513)},
		{"token": "a", "extra": "b"}, {"token": "a\x00"}, {"token": "é"}} {
		if _, bad := CheckCredentials(info, in); bad == "" {
			t.Errorf("accepted %q", in)
		}
	}
	if Hint("dop_v1_0123456789abcdef") != "…cdef" || Hint("short") != "…" {
		t.Fatal("hint")
	}
}

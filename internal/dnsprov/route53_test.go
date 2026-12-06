package dnsprov

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/sigv4"
)

// fakeR53 is Route 53's REST API as its docs describe it: Signature V4
// (checked by signing the request again), ListHostedZones with
// marker/NextMarker, ListResourceRecordSets that STARTS at name/type and
// pages with NextRecordName/NextRecordType, transactional change batches
// (CREATE refuses an existing set, DELETE needs the exact set), \ooo
// escapes in names and TXT values, and the documented error documents.
type fakeR53 struct {
	mu      sync.Mutex
	secrets map[string]string // access key ID → secret access key
	denied  map[string]bool   // access keys without IAM permissions
	zones   []*r53FakeZone
	calls   []string // method and URI of every request
	changes []string // "ACTION TYPE name" of every change made
	posts   []string // bodies of the change requests
}

type r53FakeZone struct {
	id, name string
	private  bool
	sets     []*r53FakeSet
}

type r53FakeSet struct {
	name   string   // decoded, lower case, without the final dot
	typ    string   // A, TXT…
	setID  string   // SetIdentifier, or ""
	ttl    int      // 0 for alias sets
	values []string // as Route 53 writes them
	alias  string   // the alias target, or ""
	extra  string   // more elements, such as "<Weight>10</Weight>"
}

func newFakeR53() *fakeR53 {
	f := &fakeR53{
		secrets: map[string]string{"AKIAGOOD": "good/secret+key", "AKIADENIED": "denied-secret"},
		denied:  map[string]bool{"AKIADENIED": true},
	}
	f.addZone("Z1EXAMPLE", "example.com", false)
	f.addZone("Z9PRIVATE", "example.com", true) // a private zone of the same name
	f.addZone("Z2NET", "example.net", false)
	return f
}

func (f *fakeR53) addZone(id, name string, private bool) *r53FakeZone {
	z := &r53FakeZone{id: id, name: name, private: private, sets: []*r53FakeSet{
		{name: name, typ: "SOA", ttl: 900, values: []string{"ns-2048.awsdns-64.net. hostmaster.example.com. 1 7200 900 1209600 86400"}},
		{name: name, typ: "NS", ttl: 172800, values: []string{"ns-2048.awsdns-64.com.", "ns-2049.awsdns-65.net.", "ns-2050.awsdns-66.org.", "ns-2051.awsdns-67.co.uk."}},
	}}
	f.zones = append(f.zones, z)
	return z
}

func (f *fakeR53) zone(id string) *r53FakeZone {
	for _, z := range f.zones {
		if z.id == id {
			return z
		}
	}
	return nil
}

func (f *fakeR53) set(zoneID, name, typ, setID string) *r53FakeSet {
	for _, s := range f.zone(zoneID).sets {
		if s.name == name && s.typ == typ && s.setID == setID {
			return s
		}
	}
	return nil
}

// r53FakeDecode reads a name with \ooo escapes.
func r53FakeDecode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return strings.TrimSuffix(strings.ToLower(b.String()), ".")
}

// r53FakeEncode writes a name as Route 53 does, with the final dot.
func r53FakeEncode(name string) string {
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "\\%03o", c)
		}
	}
	return b.String() + "."
}

// r53FakeSortKey orders names with the labels reversed.
func r53FakeSortKey(name string) string {
	labels := strings.Split(strings.TrimSuffix(r53FakeEncode(name), "."), ".")
	slices.Reverse(labels)
	return strings.Join(labels, ".") + "."
}

// r53FakeTXT reads a TXT value as Route 53 does and writes it back in its
// own form (a backslash as \134).
func r53FakeTXT(v string) (string, error) {
	for i := 0; i < len(v); i++ {
		if v[i] < ' ' || v[i] >= 0x7f {
			return "", fmt.Errorf("Invalid Resource Record: FATAL problem: InvalidCharacterString (Value contains unsupported characters) encountered with '%s'", v)
		}
	}
	var out []string
	for i := 0; i < len(v); {
		if v[i] == ' ' {
			i++
			continue
		}
		if v[i] != '"' {
			return "", fmt.Errorf("Invalid Resource Record: FATAL problem: InvalidQuotedString (Value should be enclosed in quotation marks) encountered with '%s'", v)
		}
		var b []byte
		closed := false
		for i++; i < len(v); {
			if v[i] == '"' {
				closed = true
				i++
				break
			}
			if v[i] == '\\' && i+1 < len(v) {
				if i+3 < len(v) {
					if n, err := strconv.ParseUint(v[i+1:i+4], 8, 8); err == nil {
						b = append(b, byte(n))
						i += 4
						continue
					}
				}
				b = append(b, v[i+1])
				i += 2
				continue
			}
			b = append(b, v[i])
			i++
		}
		if !closed {
			return "", fmt.Errorf("Invalid Resource Record: FATAL problem: InvalidQuotedString encountered with '%s'", v)
		}
		if len(b) > 255 {
			return "", fmt.Errorf("Invalid Resource Record: FATAL problem: CharacterStringTooLong (Value is too long) encountered with '%s'", v)
		}
		var q strings.Builder
		q.WriteByte('"')
		for _, c := range b {
			switch {
			case c == '"':
				q.WriteString(`\"`)
			case c == '\\':
				q.WriteString(`\134`)
			case c < ' ' || c >= 0x7f:
				fmt.Fprintf(&q, "\\%03o", c)
			default:
				q.WriteByte(c)
			}
		}
		q.WriteByte('"')
		out = append(out, q.String())
	}
	if len(out) == 0 {
		return "", fmt.Errorf("Invalid Resource Record: FATAL problem: empty TXT")
	}
	return strings.Join(out, " "), nil
}

func r53FakeValue(typ, v string) (string, error) {
	bad := fmt.Errorf("Invalid Resource Record: FATAL problem: invalid %s value '%s'", typ, v)
	switch typ {
	case "A":
		if ip := net.ParseIP(v); ip == nil || ip.To4() == nil {
			return "", bad
		}
	case "AAAA":
		if ip := net.ParseIP(v); ip == nil || ip.To4() != nil {
			return "", bad
		}
	case "CNAME":
		if v == "" || strings.ContainsAny(v, " \"") {
			return "", bad
		}
	case "MX":
		f := strings.Fields(v)
		if len(f) != 2 {
			return "", bad
		}
		if _, err := strconv.Atoi(f[0]); err != nil {
			return "", bad
		}
	case "TXT", "SPF":
		return r53FakeTXT(v)
	case "CAA":
		f := strings.SplitN(v, " ", 3)
		if len(f) != 3 || !strings.HasPrefix(f[2], `"`) || !strings.HasSuffix(f[2], `"`) {
			return "", bad
		}
	default:
		return "", bad
	}
	return v, nil
}

func xmlText(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

func (f *fakeR53) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	f.calls = append(f.calls, r.Method+" "+r.URL.RequestURI())
	send := func(status int, doc string) {
		w.Header().Set("Content-Type", "text/xml")
		w.Header().Set("X-Amz-Request-Id", "647cd254-e0d1-44a9-af61-1d6d86ea6b77")
		w.WriteHeader(status)
		io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?>`+"\n"+doc)
	}
	fail := func(status int, code, msg string) {
		send(status, fmt.Sprintf(`<ErrorResponse xmlns="%s"><Error><Type>Sender</Type><Code>%s</Code><Message>%s</Message></Error><RequestId>410c2a4b-e435-49c9-8382-3770d80d7d4c</RequestId></ErrorResponse>`,
			r53XMLNS, code, xmlText(msg)))
	}

	// Signature Version 4.
	auth := r.Header.Get("Authorization")
	const pre = "AWS4-HMAC-SHA256 Credential="
	slash := strings.IndexByte(auth, '/')
	if !strings.HasPrefix(auth, pre) || slash < 0 {
		fail(403, "MissingAuthenticationToken", "Missing Authentication Token")
		return
	}
	key := auth[len(pre):slash]
	secret, ok := f.secrets[key]
	if !ok {
		fail(403, "InvalidClientTokenId", "The security token included in the request is invalid.")
		return
	}
	sum := sha256.Sum256(body)
	hash := hex.EncodeToString(sum[:])
	t, err := time.Parse("20060102T150405Z", r.Header.Get("X-Amz-Date"))
	if err != nil || time.Since(t).Abs() > 5*time.Minute {
		fail(403, "IncompleteSignature", "Date must be in ISO-8601 'basic format'")
		return
	}
	again, _ := http.NewRequest(r.Method, "http://"+r.Host+r.URL.RequestURI(), nil)
	if ct := r.Header.Get("Content-Type"); ct != "" {
		again.Header.Set("Content-Type", ct)
	}
	sigv4.Sign(again, key, secret, "us-east-1", "route53", hash, t)
	if r.Header.Get("X-Amz-Content-Sha256") != hash || again.Header.Get("Authorization") != auth {
		fail(403, "SignatureDoesNotMatch", "The request signature we calculated does not match the signature you provided. Check your AWS Secret Access Key and signing method. Consult the service documentation for details.")
		return
	}
	if f.denied[key] {
		fail(403, "AccessDenied", "User: arn:aws:iam::123456789012:user/nefo is not authorized to perform: route53:ListHostedZones because no identity-based policy allows the route53:ListHostedZones action")
		return
	}

	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/2013-04-01"), "/"), "/")
	q := r.URL.Query()
	switch {
	case r.Method == "GET" && len(parts) == 1 && parts[0] == "hostedzone":
		max, _ := strconv.Atoi(q.Get("maxitems"))
		if max < 1 || max > 100 {
			max = 100
		}
		start := 0
		if m := q.Get("marker"); m != "" {
			start = slices.IndexFunc(f.zones, func(z *r53FakeZone) bool { return z.id == m })
			if start < 0 {
				fail(400, "InvalidInput", "Invalid marker")
				return
			}
		}
		end := min(start+max, len(f.zones))
		var b strings.Builder
		fmt.Fprintf(&b, `<ListHostedZonesResponse xmlns="%s"><HostedZones>`, r53XMLNS)
		for _, z := range f.zones[start:end] {
			fmt.Fprintf(&b, `<HostedZone><Id>/hostedzone/%s</Id><Name>%s</Name><CallerReference>ref-%s</CallerReference><Config><Comment>zone</Comment><PrivateZone>%v</PrivateZone></Config><ResourceRecordSetCount>%d</ResourceRecordSetCount></HostedZone>`,
				z.id, r53FakeEncode(z.name), z.id, z.private, len(z.sets))
		}
		fmt.Fprintf(&b, `</HostedZones><IsTruncated>%v</IsTruncated>`, end < len(f.zones))
		if end < len(f.zones) {
			fmt.Fprintf(&b, `<NextMarker>%s</NextMarker>`, f.zones[end].id)
		}
		fmt.Fprintf(&b, `<MaxItems>%d</MaxItems></ListHostedZonesResponse>`, max)
		send(200, b.String())
	case len(parts) == 3 && parts[0] == "hostedzone" && parts[2] == "rrset":
		z := f.zone(parts[1])
		if z == nil {
			fail(404, "NoSuchHostedZone", "No hosted zone found with ID: "+parts[1])
			return
		}
		switch r.Method {
		case "GET":
			f.listSets(z, q, send, fail)
		case "POST":
			f.posts = append(f.posts, string(body))
			f.change(z, body, send, fail)
		}
	default:
		fail(404, "UnknownOperationException", "Unknown operation")
	}
}

func (f *fakeR53) listSets(z *r53FakeZone, q map[string][]string, send func(int, string), fail func(int, string, string)) {
	get := func(k string) string {
		if v := q[k]; len(v) > 0 {
			return v[0]
		}
		return ""
	}
	name, typ, ident := get("name"), get("type"), get("identifier")
	if typ != "" && name == "" {
		fail(400, "InvalidInput", "Specifying a type without a name is not allowed")
		return
	}
	max, _ := strconv.Atoi(get("maxitems"))
	if max < 1 || max > 300 {
		max = 300
	}
	sets := slices.Clone(z.sets)
	sort.SliceStable(sets, func(i, j int) bool {
		a, b := sets[i], sets[j]
		if ka, kb := r53FakeSortKey(a.name), r53FakeSortKey(b.name); ka != kb {
			return ka < kb
		}
		if a.typ != b.typ {
			return a.typ < b.typ
		}
		return a.setID < b.setID
	})
	if name != "" {
		key := r53FakeSortKey(r53FakeDecode(name))
		sets = slices.DeleteFunc(sets, func(s *r53FakeSet) bool {
			k := r53FakeSortKey(s.name)
			return k < key || k == key && (s.typ < typ || s.typ == typ && s.setID < ident)
		})
	}
	page := sets[:min(max, len(sets))]
	var b strings.Builder
	fmt.Fprintf(&b, `<ListResourceRecordSetsResponse xmlns="%s"><ResourceRecordSets>`, r53XMLNS)
	for _, s := range page {
		fmt.Fprintf(&b, `<ResourceRecordSet><Name>%s</Name><Type>%s</Type>`, xmlText(r53FakeEncode(s.name)), s.typ)
		if s.setID != "" {
			fmt.Fprintf(&b, `<SetIdentifier>%s</SetIdentifier>`, xmlText(s.setID))
		}
		b.WriteString(s.extra)
		if s.alias != "" {
			fmt.Fprintf(&b, `<AliasTarget><HostedZoneId>Z2FDTNDATAQYW2</HostedZoneId><DNSName>%s</DNSName><EvaluateTargetHealth>false</EvaluateTargetHealth></AliasTarget>`, s.alias)
		} else {
			fmt.Fprintf(&b, `<TTL>%d</TTL><ResourceRecords>`, s.ttl)
			for _, v := range s.values {
				fmt.Fprintf(&b, `<ResourceRecord><Value>%s</Value></ResourceRecord>`, xmlText(v))
			}
			b.WriteString(`</ResourceRecords>`)
		}
		b.WriteString(`</ResourceRecordSet>`)
	}
	fmt.Fprintf(&b, `</ResourceRecordSets><IsTruncated>%v</IsTruncated>`, len(sets) > max)
	if len(sets) > max {
		next := sets[max]
		fmt.Fprintf(&b, `<NextRecordName>%s</NextRecordName><NextRecordType>%s</NextRecordType>`, xmlText(r53FakeEncode(next.name)), next.typ)
		if next.setID != "" {
			fmt.Fprintf(&b, `<NextRecordIdentifier>%s</NextRecordIdentifier>`, xmlText(next.setID))
		}
	}
	fmt.Fprintf(&b, `<MaxItems>%d</MaxItems></ListResourceRecordSetsResponse>`, max)
	send(200, b.String())
}

func (f *fakeR53) change(z *r53FakeZone, body []byte, send func(int, string), fail func(int, string, string)) {
	var req struct {
		XMLName xml.Name
		Changes []struct {
			Action string `xml:"Action"`
			Set    struct {
				Name   string   `xml:"Name"`
				Type   string   `xml:"Type"`
				TTL    *int     `xml:"TTL"`
				SetID  string   `xml:"SetIdentifier"`
				Values []string `xml:"ResourceRecords>ResourceRecord>Value"`
				Alias  *struct {
					DNSName string `xml:"DNSName"`
				} `xml:"AliasTarget"`
			} `xml:"ResourceRecordSet"`
		} `xml:"ChangeBatch>Changes>Change"`
	}
	doc := string(body)
	if err := xml.Unmarshal(body, &req); err != nil || req.XMLName.Local != "ChangeResourceRecordSetsRequest" || req.XMLName.Space != r53XMLNS || len(req.Changes) == 0 {
		fail(400, "InvalidInput", "Invalid XML ; cvc-elt.1: Cannot find the declaration of element")
		return
	}
	// "The XML elements in your request must appear in the order listed."
	if !(strings.Index(doc, "<Name>") < strings.Index(doc, "<Type>") && strings.Index(doc, "<Type>") < strings.Index(doc, "<TTL>") &&
		strings.Index(doc, "<TTL>") < strings.Index(doc, "<ResourceRecords>")) {
		fail(400, "InvalidInput", "Invalid XML ; cvc-complex-type.2.4.a: Invalid content")
		return
	}
	batch := func(msg string) {
		send(400, fmt.Sprintf(`<InvalidChangeBatch xmlns="%s"><Messages><Message>%s</Message></Messages><RequestId>b25f48e8-84fd-11e6-80d9-574e0c4664cb</RequestId></InvalidChangeBatch>`, r53XMLNS, xmlText(msg)))
	}
	// Transactional: work on a copy.
	work := make([]*r53FakeSet, len(z.sets))
	for i, s := range z.sets {
		c := *s
		work[i] = &c
	}
	var done []string
	for _, c := range req.Changes {
		s := c.Set
		name := r53FakeDecode(s.Name)
		if name != z.name && !strings.HasSuffix(name, "."+z.name) {
			batch(fmt.Sprintf("RRSet with DNS name %s is not permitted in zone %s.", s.Name, z.name))
			return
		}
		var vals []string
		for _, v := range s.Values {
			cv, err := r53FakeValue(s.Type, v)
			if err != nil {
				batch(err.Error())
				return
			}
			vals = append(vals, cv)
		}
		if s.Alias == nil && (s.TTL == nil || len(vals) == 0) {
			fail(400, "InvalidInput", "Invalid request: Expected exactly one of [AliasTarget, all of [TTL, and ResourceRecords]]")
			return
		}
		if s.Type == "CNAME" && len(vals) > 1 {
			batch("RRSet of type CNAME with DNS name " + s.Name + " has more than one value")
			return
		}
		ttl := 0
		if s.TTL != nil {
			ttl = *s.TTL
		}
		idx := slices.IndexFunc(work, func(x *r53FakeSet) bool { return x.name == name && x.typ == s.Type && x.setID == s.SetID })
		where := fmt.Sprintf("[name='%s', type='%s']", r53FakeEncode(name), s.Type)
		check := func() bool {
			for i, x := range work {
				if x.name != name || i == idx {
					continue
				}
				if x.typ == s.Type {
					batch("Tried to create resource record set " + where + " but a non-simple resource record set with the same name and type exists")
					return false
				}
				if (x.typ == "CNAME") != (s.Type == "CNAME") {
					batch(fmt.Sprintf("RRSet of type %s with DNS name %s is not permitted because a conflicting RRSet of type %s with the same DNS name already exists in zone %s.", s.Type, r53FakeEncode(name), x.typ, r53FakeEncode(z.name)))
					return false
				}
			}
			return true
		}
		switch c.Action {
		case "CREATE":
			if idx >= 0 {
				batch("Tried to create resource record set " + where + " but it already exists")
				return
			}
			if !check() {
				return
			}
			work = append(work, &r53FakeSet{name: name, typ: s.Type, setID: s.SetID, ttl: ttl, values: vals})
		case "UPSERT":
			if !check() {
				return
			}
			if idx >= 0 {
				// Route 53 replaces the whole set, an alias with it.
				work[idx] = &r53FakeSet{name: name, typ: s.Type, setID: s.SetID, ttl: ttl, values: vals}
			} else {
				work = append(work, &r53FakeSet{name: name, typ: s.Type, setID: s.SetID, ttl: ttl, values: vals})
			}
		case "DELETE":
			if idx < 0 {
				batch("Tried to delete resource record set " + where + " but it was not found")
				return
			}
			cur := work[idx]
			a, b := slices.Clone(cur.values), slices.Clone(vals)
			slices.Sort(a)
			slices.Sort(b)
			if cur.alias != "" || cur.ttl != ttl || !slices.Equal(a, b) {
				batch("Tried to delete resource record set " + where + " but the values provided do not match the current values")
				return
			}
			work = slices.Delete(work, idx, idx+1)
		default:
			fail(400, "InvalidInput", "Invalid action "+c.Action)
			return
		}
		done = append(done, c.Action+" "+s.Type+" "+name)
	}
	z.sets = work
	f.changes = append(f.changes, done...)
	send(200, fmt.Sprintf(`<ChangeResourceRecordSetsResponse xmlns="%s"><ChangeInfo><Id>/change/C2682N5HXP0BZ4</Id><Status>PENDING</Status><SubmittedAt>2026-12-06T10:00:00.000Z</SubmittedAt></ChangeInfo></ChangeResourceRecordSetsResponse>`, r53XMLNS))
}

func withR53(t *testing.T) *fakeR53 {
	fake := newFakeR53()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	old := route53API
	route53API = srv.URL + "/2013-04-01"
	t.Cleanup(func() { route53API = old })
	return fake
}

func TestRoute53(t *testing.T) {
	withR53(t)
	conformance(t, newRoute53("AKIAGOOD", "good/secret+key"), newRoute53("AKIAGOOD", "wrong-secret-xyz"), "wrong-secret-xyz")
}

func TestRoute53Info(t *testing.T) {
	info := Lookup(Route53)
	if info == nil || info.Name != "Amazon Route 53" || len(info.Fields) != 2 ||
		info.Fields[0] != (Field{Key: "access_key_id"}) || info.Fields[1] != (Field{Key: "secret_access_key", Secret: true}) {
		t.Fatalf("%+v", info)
	}
	if _, ok := info.New(map[string]string{"access_key_id": "a", "secret_access_key": "b"}).(*rrsetProvider); !ok {
		t.Fatal("not a record-set provider")
	}
}

func TestRoute53Errors(t *testing.T) {
	withR53(t)
	ctx := context.Background()
	err := newRoute53("AKIAUNKNOWN", "whatever-secret").Verify(ctx)
	if !IsKind(err, ErrAuth) || !strings.Contains(err.Error(), "InvalidClientTokenId") {
		t.Fatalf("unknown key: %v", err)
	}
	err = newRoute53("AKIAGOOD", "wrong-secret-xyz").Verify(ctx)
	if !IsKind(err, ErrAuth) || !strings.Contains(err.Error(), "SignatureDoesNotMatch") || strings.Contains(err.Error(), "wrong-secret-xyz") {
		t.Fatalf("wrong secret: %v", err)
	}
	err = newRoute53("AKIADENIED", "denied-secret").Verify(ctx)
	if !IsKind(err, ErrDenied) || !strings.Contains(err.Error(), "not authorized to perform: route53:ListHostedZones") {
		t.Fatalf("denied: %v", err)
	}
	p := newRoute53("AKIAGOOD", "good/secret+key")
	if _, _, err := p.Records(ctx, Zone{ID: "ZNOPE", Name: "nope.example"}, ""); !IsKind(err, ErrNotFound) {
		t.Fatalf("no zone: %v", err)
	}
	// Route 53's own refusal of a change keeps its message.
	z := Zone{ID: "Z1EXAMPLE", Name: "example.com"}
	if _, err := p.Create(ctx, z, Spec{Type: "CNAME", Name: "www.example.com", Content: "example.org", TTL: 1}); err != nil {
		t.Fatal(err)
	}
	_, err = p.Create(ctx, z, Spec{Type: "A", Name: "www.example.com", Content: "203.0.113.1", TTL: 1})
	if !IsKind(err, ErrOther) || !strings.Contains(err.Error(), "InvalidChangeBatch: RRSet of type A") {
		t.Fatalf("conflict: %v", err)
	}
}

func TestRoute53Paging(t *testing.T) {
	fake := withR53(t)
	ctx := context.Background()
	for i := 0; i < 230; i++ {
		fake.addZone(fmt.Sprintf("Z%04dPAGE", i), fmt.Sprintf("zone%d.example", i), i%10 == 0)
	}
	p := newRoute53("AKIAGOOD", "good/secret+key")
	zones, err := p.Zones(ctx)
	if err != nil || len(zones) != 2+230-23 {
		t.Fatalf("%d zones, %v", len(zones), err)
	}
	for _, z := range zones {
		if fake.zone(z.ID).private {
			t.Fatalf("private zone %+v", z)
		}
	}
	if z := zones[0]; z.ID != "Z1EXAMPLE" || z.Name != "example.com" || z.Status != "active" {
		t.Fatalf("%+v", zones[0])
	}
	pages := 0
	for _, c := range fake.calls {
		if strings.HasPrefix(c, "GET /2013-04-01/hostedzone?") {
			pages++
		}
	}
	if pages != 3 || !slices.Contains(fake.calls, "GET /2013-04-01/hostedzone?marker=Z0097PAGE&maxitems=100") {
		t.Fatalf("%d pages: %v", pages, fake.calls)
	}

	z := Zone{ID: "Z1EXAMPLE", Name: "example.com"}
	ex := fake.zone("Z1EXAMPLE")
	for i := 0; i < 650; i++ {
		ex.sets = append(ex.sets, &r53FakeSet{name: fmt.Sprintf("h%d.example.com", i), typ: "A", ttl: 300, values: []string{"203.0.113.1"}})
	}
	fake.calls = nil
	recs, more, err := p.Records(ctx, z, "")
	if err != nil || more || len(recs) != 650+5 { // and SOA, 4 NS
		t.Fatalf("%d records, more %v, %v", len(recs), more, err)
	}
	if len(fake.calls) != 3 {
		t.Fatalf("calls %v", fake.calls)
	}
	// The name is where the list starts; the provider stops after it.
	fake.calls = nil
	recs, more, err = p.Records(ctx, z, "h7.example.com")
	if err != nil || more || len(recs) != 1 || recs[0].Name != "h7.example.com" || recs[0].Content != "203.0.113.1" || recs[0].TTL != 300 {
		t.Fatalf("%+v %v %v", recs, more, err)
	}
	if len(fake.calls) != 1 || !strings.Contains(fake.calls[0], "name=h7.example.com.") {
		t.Fatalf("calls %v", fake.calls)
	}
	for i := 650; i < MaxRecords; i++ {
		ex.sets = append(ex.sets, &r53FakeSet{name: fmt.Sprintf("h%d.example.com", i), typ: "A", ttl: 300, values: []string{"203.0.113.1"}})
	}
	recs, more, err = p.Records(ctx, z, "")
	if err != nil || !more || len(recs) != MaxRecords {
		t.Fatalf("%d records, more %v, %v", len(recs), more, err)
	}
}

// Alias and routing-policy sets are listed read-only and never written.
func TestRoute53ReadOnly(t *testing.T) {
	fake := withR53(t)
	ctx := context.Background()
	zn := fake.zone("Z2NET")
	zn.sets = append(zn.sets,
		&r53FakeSet{name: "example.net", typ: "A", alias: "d111111abcdef8.cloudfront.net."},
		&r53FakeSet{name: "example.net", typ: "AAAA", alias: "d111111abcdef8.cloudfront.net."},
		&r53FakeSet{name: "w.example.net", typ: "A", setID: "one", extra: "<Weight>10</Weight>", ttl: 60, values: []string{"203.0.113.5"}},
		&r53FakeSet{name: "w.example.net", typ: "A", setID: "two", extra: "<Weight>20</Weight>", ttl: 60, values: []string{"203.0.113.6"}},
		&r53FakeSet{name: "w.example.net", typ: "TXT", ttl: 300, values: []string{`"v=spf1 -all"`}},
		&r53FakeSet{name: "geo.example.net", typ: "CNAME", setID: "eu", extra: "<GeoLocation><ContinentCode>EU</ContinentCode></GeoLocation>", ttl: 60, values: []string{"eu.example.org."}},
		&r53FakeSet{name: "hc.example.net", typ: "A", extra: "<HealthCheckId>abcdef11-2222-3333-4444-555555fedcba</HealthCheckId>", ttl: 60, values: []string{"203.0.113.9"}},
		&r53FakeSet{name: "odd.example.net", typ: "TXT", extra: "<Futuristic>yes</Futuristic>", ttl: 60, values: []string{`"x"`}},
	)
	p := newRoute53("AKIAGOOD", "good/secret+key")
	z := Zone{ID: "Z2NET", Name: "example.net"}
	recs, _, err := p.Records(ctx, z, "")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	ids := map[string]bool{}
	for _, r := range recs {
		if r.Type != "SOA" && r.Type != "NS" {
			got = append(got, r.Type+" "+r.Name+" "+r.Content)
		}
		if ids[r.ID] {
			t.Fatalf("ID %s twice", r.ID)
		}
		ids[r.ID] = true
	}
	sort.Strings(got)
	want := []string{
		"A (ALIAS) example.net → d111111abcdef8.cloudfront.net",
		"A (HEALTH CHECK) hc.example.net 203.0.113.9",
		"A (WEIGHTED) w.example.net 203.0.113.5 (set: one)",
		"A (WEIGHTED) w.example.net 203.0.113.6 (set: two)",
		"AAAA (ALIAS) example.net → d111111abcdef8.cloudfront.net",
		"CNAME (GEOLOCATION) geo.example.net eu.example.org. (set: eu)",
		`TXT (FUTURISTIC) odd.example.net "x"`,
		"TXT w.example.net v=spf1 -all",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("records:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	posts := len(fake.posts)
	for _, r := range recs {
		if strings.Contains(r.Type, "(") {
			if err := p.Delete(ctx, z, r); err == nil {
				t.Fatalf("deleted %+v", r)
			}
			if _, err := p.Update(ctx, z, r, Spec{Type: r.Type, Name: r.Name, Content: "203.0.113.99", TTL: 1}); err == nil {
				t.Fatalf("changed %+v", r)
			}
		}
	}
	if len(fake.posts) != posts {
		t.Fatalf("sent %v", fake.posts[posts:])
	}
	// A plain A record where an alias or weighted sets are: CREATE, which
	// Route 53 refuses; the alias stays.
	if _, err := p.Create(ctx, z, Spec{Type: "A", Name: "example.net", Content: "203.0.113.7", TTL: 1}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("over the alias: %v", err)
	}
	if _, err := p.Create(ctx, z, Spec{Type: "A", Name: "w.example.net", Content: "203.0.113.7", TTL: 1}); err == nil {
		t.Fatal("over the weighted sets")
	}
	if s := fake.set("Z2NET", "example.net", "A", ""); s == nil || s.alias != "d111111abcdef8.cloudfront.net." {
		t.Fatalf("alias %+v", s)
	}
	// The plain TXT set next to the weighted sets is a set like any other.
	if _, err := p.Create(ctx, z, Spec{Type: "TXT", Name: "w.example.net", Content: "second", TTL: 1}); err != nil {
		t.Fatal(err)
	}
	if s := fake.set("Z2NET", "w.example.net", "TXT", ""); strings.Join(s.values, ",") != `"v=spf1 -all","second"` || s.ttl != 300 {
		t.Fatalf("set %+v", s)
	}
	recs, _, _ = p.Records(ctx, z, "w.example.net")
	for _, r := range recs {
		if r.Type == "TXT" && r.Content == "second" {
			if err := p.Delete(ctx, z, r); err != nil {
				t.Fatal(err)
			}
		}
	}
	if s := fake.set("Z2NET", "w.example.net", "A", "one"); s == nil || s.values[0] != "203.0.113.5" || s.extra != "<Weight>10</Weight>" {
		t.Fatalf("weighted %+v", s)
	}
	if got := strings.Join(fake.changes, ", "); got != "UPSERT TXT w.example.net, UPSERT TXT w.example.net" {
		t.Fatalf("changes %s", got)
	}
}

// Names and TXT values in Route 53's escaped forms.
func TestRoute53Values(t *testing.T) {
	fake := withR53(t)
	ctx := context.Background()
	p := newRoute53("AKIAGOOD", "good/secret+key")
	z := Zone{ID: "Z1EXAMPLE", Name: "example.com"}

	// A wildcard is \052 in Route 53's names.
	w, err := p.Create(ctx, z, Spec{Type: "A", Name: "*.example.com", Content: "203.0.113.20", TTL: 600})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fake.posts[0], `<Name>\052.example.com.</Name>`) || fake.set("Z1EXAMPLE", "*.example.com", "A", "") == nil {
		t.Fatalf("sent %s", fake.posts[0])
	}
	recs, _, err := p.Records(ctx, z, "*.example.com")
	if err != nil || len(recs) != 1 || recs[0].Name != "*.example.com" || recs[0].ID != w.ID || recs[0].TTL != 600 {
		t.Fatalf("%+v %v", recs, err)
	}
	if err := p.Delete(ctx, z, recs[0]); err != nil {
		t.Fatal(err)
	}

	// TXT: quotes, backslashes, control and non-ASCII characters, 2048
	// bytes; only printable ASCII goes on the wire.
	odd := "say \"hi\" \\ exämple\ttab ✓"
	long := strings.Repeat("é", 1000) + strings.Repeat("k", 48)
	for _, text := range []string{odd, long} {
		r, err := p.Create(ctx, z, Spec{Type: "TXT", Name: "t.example.com", Content: text, TTL: 1})
		if err != nil {
			t.Fatal(err)
		}
		body := fake.posts[len(fake.posts)-1]
		for i := 0; i < len(body); i++ {
			if body[i] >= 0x7f {
				t.Fatalf("byte %#x sent", body[i])
			}
		}
		recs, _, err := p.Records(ctx, z, "t.example.com")
		if err != nil || len(recs) != 1 || TXTText(recs[0].Content) != text || recs[0].ID != r.ID {
			t.Fatalf("%q: %+v %v", text, recs, err)
		}
		if err := p.Delete(ctx, z, recs[0]); err != nil {
			t.Fatal(err)
		}
	}
	if sent := strings.ReplaceAll(fake.posts[2], "&#34;", `"`); !strings.Contains(sent, `<Value>"say \"hi\" \\ ex\303\244mple\011tab \342\234\223"</Value>`) {
		t.Fatalf("sent %s", fake.posts[2])
	}

	// A set written elsewhere keeps its values byte-for-byte when the panel
	// adds, changes and removes one next to them.
	ex := fake.zone("Z1EXAMPLE")
	theirs := `"ex\344mple" "\"q\"" "back\134slash"`
	ex.sets = append(ex.sets, &r53FakeSet{name: "s.example.com", typ: "TXT", ttl: 3600, values: []string{theirs}})
	if _, err := p.Create(ctx, z, Spec{Type: "TXT", Name: "s.example.com", Content: "mine", TTL: 1}); err != nil {
		t.Fatal(err)
	}
	s := fake.set("Z1EXAMPLE", "s.example.com", "TXT", "")
	if len(s.values) != 2 || s.values[0] != theirs || s.values[1] != `"mine"` || s.ttl != 3600 {
		t.Fatalf("set %+v", s)
	}
	recs, _, _ = p.Records(ctx, z, "s.example.com")
	if len(recs) != 2 || recs[0].Content != "ex\xe4mple\"q\"back\\slash" || recs[1].Content != "mine" {
		t.Fatalf("%+v", recs)
	}
	mine := recs[1]
	if _, err := p.Update(ctx, z, mine, Spec{Type: "TXT", Name: "s.example.com", Content: "changed", TTL: 1}); err != nil {
		t.Fatal(err)
	}
	if s := fake.set("Z1EXAMPLE", "s.example.com", "TXT", ""); s.values[0] != theirs || s.values[1] != `"changed"` {
		t.Fatalf("set %+v", s)
	}
	recs, _, _ = p.Records(ctx, z, "s.example.com")
	for _, r := range recs {
		if err := p.Delete(ctx, z, r); err != nil {
			t.Fatal(err)
		}
	}
	if fake.set("Z1EXAMPLE", "s.example.com", "TXT", "") != nil {
		t.Fatal("set left")
	}
	want := "CREATE A *.example.com, DELETE A *.example.com, CREATE TXT t.example.com, DELETE TXT t.example.com, " +
		"CREATE TXT t.example.com, DELETE TXT t.example.com, UPSERT TXT s.example.com, UPSERT TXT s.example.com, " +
		"UPSERT TXT s.example.com, DELETE TXT s.example.com"
	if got := strings.Join(fake.changes, ", "); got != want {
		t.Fatalf("changes\n%s\nwant\n%s", got, want)
	}
}

// Answers are not trusted: paging that does not move on stops, and a secret
// echoed in an error is removed.
func TestRoute53HostileAnswers(t *testing.T) {
	mode := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "zones":
			fmt.Fprintf(w, `<ListHostedZonesResponse><HostedZones><HostedZone><Id>/hostedzone/ZA</Id><Name>a.example.</Name></HostedZone></HostedZones><IsTruncated>true</IsTruncated><NextMarker>ZA</NextMarker></ListHostedZonesResponse>`)
		case "sets":
			fmt.Fprintf(w, `<ListResourceRecordSetsResponse><ResourceRecordSets><ResourceRecordSet><Name>a.example.</Name><Type>A</Type><TTL>60</TTL><ResourceRecords><ResourceRecord><Value>203.0.113.1</Value></ResourceRecord></ResourceRecords></ResourceRecordSet></ResourceRecordSets><IsTruncated>true</IsTruncated><NextRecordName>a.example.</NextRecordName><NextRecordType>A</NextRecordType></ListResourceRecordSetsResponse>`)
		case "echo":
			w.WriteHeader(403)
			fmt.Fprintf(w, `<ErrorResponse><Error><Code>AccessDenied</Code><Message>secret r53-secret-123 is not allowed`+"\n"+`here</Message></Error></ErrorResponse>`)
		case "json":
			fmt.Fprintf(w, `{"HostedZones":[]}`)
		}
	}))
	defer srv.Close()
	old := route53API
	route53API = srv.URL
	defer func() { route53API = old }()
	p := newRoute53("AKIAX", "r53-secret-123")
	ctx := context.Background()
	mode = "zones"
	if _, err := p.Zones(ctx); err == nil || !strings.Contains(err.Error(), "unexpected answer") {
		t.Fatalf("zones: %v", err)
	}
	mode = "sets"
	if _, _, err := p.Records(ctx, Zone{ID: "ZA", Name: "a.example"}, ""); err == nil || !strings.Contains(err.Error(), "unexpected answer") {
		t.Fatalf("sets: %v", err)
	}
	mode = "echo"
	err := p.Verify(ctx)
	if !IsKind(err, ErrDenied) || strings.Contains(err.Error(), "r53-secret-123") || strings.Contains(err.Error(), "\n") || !strings.Contains(err.Error(), "AccessDenied: secret … is not allowed here") {
		t.Fatalf("echo: %v", err)
	}
	mode = "json"
	if err := p.Verify(ctx); err == nil {
		t.Fatal("a JSON answer was taken")
	}
}

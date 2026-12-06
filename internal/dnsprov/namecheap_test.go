package dnsprov

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeNC is Namecheap's XML API as its docs and SDK describe it: form
// parameters, HTTP 200 answers with Status="ERROR" and numbered errors,
// getList paged with Page/PageSize/TotalItems, getHosts with relative
// names, and setHosts that replaces every host of the domain, gives every
// host a new HostId and resets the mail mode when EmailType is left out.
type fakeNC struct {
	mu      sync.Mutex
	keys    map[string]string // ApiUser → ApiKey
	noAPI   map[string]bool   // users without API access
	ip      string            // the whitelisted address
	domains []*ncFakeDomain
	nextID  int
	limited bool         // answer HTTP 405, as Namecheap does past its rate limit
	calls   []url.Values // every request's parameters
	queries []string     // every request's URL query
	sets    []url.Values // the setHosts requests
}

type ncFakeDomain struct {
	name      string
	ourDNS    bool
	emailType string
	hosts     []ncFakeHost
	children  string // more elements in the getHosts answer
	hostsErr  string // "number|message" answered to getHosts and setHosts
}

type ncFakeHost struct {
	id                              int
	name, typ, address, mxpref, ttl string
	extra                           string // more attributes, such as ` IsActive="false"`
	noTTL                           bool
}

func newFakeNC() *fakeNC {
	f := &fakeNC{keys: map[string]string{"nefo": "nc-good-key", "noapi": "noapi-key", "echo": "echo-key-12345"},
		noAPI: map[string]bool{"noapi": true}, ip: "203.0.113.50", nextID: 1000}
	f.add(&ncFakeDomain{name: "example.com", ourDNS: true})
	f.add(&ncFakeDomain{name: "example.org", ourDNS: true, emailType: "MX", hosts: []ncFakeHost{
		{name: "@", typ: "A", address: "203.0.113.10", ttl: "1799"},
		{name: "www", typ: "CNAME", address: "example.org.", ttl: "1800"},
		{name: "go", typ: "URL301", address: "https://www.example.org/landing?a=1&b=2", ttl: "1799"},
		{name: "old", typ: "URL", address: "http://example.net/", ttl: "1799"},
		{name: "framed", typ: "FRAME", address: "http://example.net/frame", ttl: "1799"},
		{name: "@", typ: "MX", address: "mx1.mail.example.net.", mxpref: "10", ttl: "1799"},
		{name: "@", typ: "MX", address: "mx2.mail.example.net.", mxpref: "20", ttl: "3600"},
		{name: "@", typ: "TXT", address: "v=spf1 include:_spf.example.net ~all", ttl: "1799"},
		{name: "odd", typ: "TXT", address: `"quoted" & <tag> é ' \ end`, ttl: "300"},
		{name: "@", typ: "CAA", address: `0 issue "letsencrypt.org"`, ttl: "1799"},
		{name: "@", typ: "CAA", address: "0 iodef mailto:hostmaster@example.org", ttl: "1799"},
		{name: "sub", typ: "NS", address: "ns1.other.example.", ttl: "1800"},
		{name: "*", typ: "A", address: "203.0.113.11", ttl: "60"},
		{name: "al", typ: "ALIAS", address: "target.example.net.", ttl: "300"},
	}})
	f.add(&ncFakeDomain{name: "fwd.example", ourDNS: true, emailType: "FWD", hosts: []ncFakeHost{
		{name: "@", typ: "A", address: "203.0.113.12", ttl: "1799"},
		{name: "@", typ: "TXT", address: "v=spf1 include:spf.efwd.registrar-servers.com ~all", ttl: "1799",
			extra: ` AssociatedAppTitle="FWD" FriendlyName="SPF Record" IsActive="true" IsDDNSEnabled="false"`},
	}})
	f.add(&ncFakeDomain{name: "example.co.uk", ourDNS: true})
	f.add(&ncFakeDomain{name: "external.example", hostsErr: "2030288|Cannot complete this command as this domain is not using proper DNS servers"})
	// Domains whose hosts cannot be written back.
	f.add(&ncFakeDomain{name: "legacy.example", hosts: []ncFakeHost{{name: "@", typ: "A", address: "203.0.113.13", ttl: "1799"}}})
	f.add(&ncFakeDomain{name: "srv.example", ourDNS: true, hosts: []ncFakeHost{{name: "_sip._tcp", typ: "SRV", address: "10 5 5060 sip.example.net.", ttl: "1799"}}})
	f.add(&ncFakeDomain{name: "inactive.example", ourDNS: true, hosts: []ncFakeHost{{name: "@", typ: "MX", address: "mx.example.net.", mxpref: "10", ttl: "1799",
		extra: ` AssociatedAppTitle="" FriendlyName="" IsActive="false" IsDDNSEnabled="false"`}}})
	f.add(&ncFakeDomain{name: "ddns.example", ourDNS: true, hosts: []ncFakeHost{{name: "home", typ: "A", address: "198.51.100.1", ttl: "60",
		extra: ` AssociatedAppTitle="" FriendlyName="" IsActive="true" IsDDNSEnabled="true"`}}})
	f.add(&ncFakeDomain{name: "unknown.example", ourDNS: true, children: `<SrvRecord Name="_sip" Priority="10"/>`})
	f.add(&ncFakeDomain{name: "nottl.example", ourDNS: true, hosts: []ncFakeHost{{name: "@", typ: "A", address: "203.0.113.14", noTTL: true}}})
	return f
}

func (f *fakeNC) add(d *ncFakeDomain) {
	for i := range d.hosts {
		f.nextID++
		d.hosts[i].id = f.nextID
	}
	f.domains = append(f.domains, d)
}

func (f *fakeNC) domain(name string) *ncFakeDomain {
	for _, d := range f.domains {
		if d.name == name {
			return d
		}
	}
	return nil
}

func ncEsc(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

func (f *fakeNC) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	f.queries = append(f.queries, r.URL.RawQuery)
	p, _ := url.ParseQuery(string(body))
	f.calls = append(f.calls, p)
	if f.limited {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	command := p.Get("Command")
	answer := func(status, errs, result string) {
		w.Header().Set("Content-Type", "text/xml; charset=utf-8")
		fmt.Fprintf(w, `<?xml version="1.0" encoding="utf-8"?>
<ApiResponse Status="%s" xmlns="http://api.namecheap.com/xml.response">
  <Errors>%s</Errors>
  <Warnings />
  <RequestedCommand>%s</RequestedCommand>
  %s
  <Server>PHX01APIEXT02</Server>
  <GMTTimeDifference>--5:00</GMTTimeDifference>
  <ExecutionTime>0.042</ExecutionTime>
</ApiResponse>`, status, errs, ncEsc(strings.ToLower(command)), result)
	}
	fail := func(num, msg string) {
		answer("ERROR", fmt.Sprintf(`<Error Number="%s">%s</Error>`, num, ncEsc(msg)), "")
	}
	ok := func(result string) {
		answer("OK", "", fmt.Sprintf(`<CommandResponse Type="%s">%s</CommandResponse>`, ncEsc(command), result))
	}
	user, key := p.Get("ApiUser"), p.Get("ApiKey")
	switch {
	case r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded":
		fail("1010104", "Parameter Command is missing")
		return
	case user == "echo" && key == f.keys["echo"]:
		fail("1011102", "API Key "+key+" is invalid")
		return
	case key == "" || f.keys[user] != key || f.noAPI[user]:
		fail("1011102", "API Key is invalid or API access has not been enabled")
		return
	case p.Get("UserName") != user:
		fail("1016103", "Parameter UserName is unauthorized")
		return
	case p.Get("ClientIp") != f.ip:
		fail("1011150", "Invalid request IP: "+p.Get("ClientIp"))
		return
	}
	switch strings.ToLower(command) {
	case "namecheap.domains.getlist":
		page, _ := strconv.Atoi(p.Get("Page"))
		size, _ := strconv.Atoi(p.Get("PageSize"))
		if page < 1 {
			page = 1
		}
		if size < 10 || size > 100 {
			fail("2011170", "Parameter PageSize is invalid")
			return
		}
		lo, hi := min((page-1)*size, len(f.domains)), min(page*size, len(f.domains))
		var b strings.Builder
		b.WriteString("<DomainGetListResult>")
		for i, d := range f.domains[lo:hi] {
			fmt.Fprintf(&b, `<Domain ID="%d" Name="%s" User="nefo" Created="02/15/2016" Expires="02/15/2027" IsExpired="false" IsLocked="false" AutoRenew="true" WhoisGuard="ENABLED" IsPremium="false" IsOurDNS="%v"/>`,
				lo+i+1, d.name, d.ourDNS)
		}
		fmt.Fprintf(&b, "</DomainGetListResult><Paging><TotalItems>%d</TotalItems><CurrentPage>%d</CurrentPage><PageSize>%d</PageSize></Paging>", len(f.domains), page, size)
		ok(b.String())
	case "namecheap.domains.dns.gethosts", "namecheap.domains.dns.sethosts":
		d := f.domain(strings.ToLower(p.Get("SLD") + "." + p.Get("TLD")))
		if d == nil {
			fail("2019166", "Domain not found")
			return
		}
		if num, msg, found := strings.Cut(d.hostsErr, "|"); found {
			fail(num, msg)
			return
		}
		if strings.EqualFold(command, "namecheap.domains.dns.gethosts") {
			var b strings.Builder
			fmt.Fprintf(&b, `<DomainDNSGetHostsResult Domain="%s" EmailType="%s" IsUsingOurDNS="%v">`, d.name, d.emailType, d.ourDNS)
			for _, h := range d.hosts {
				extra := h.extra
				if extra == "" {
					extra = ` AssociatedAppTitle="" FriendlyName="" IsActive="true" IsDDNSEnabled="false"`
				}
				mx := h.mxpref
				if mx == "" {
					mx = "10"
				}
				ttl := ` TTL="` + h.ttl + `"`
				if h.noTTL {
					ttl = ""
				}
				fmt.Fprintf(&b, `<host HostId="%d" Name="%s" Type="%s" Address="%s" MXPref="%s"%s%s />`, h.id, ncEsc(h.name), h.typ, ncEsc(h.address), mx, ttl, extra)
			}
			b.WriteString(d.children + "</DomainDNSGetHostsResult>")
			ok(b.String())
			return
		}
		f.sets = append(f.sets, p)
		if !d.ourDNS {
			fail("2030288", "Cannot complete this command as this domain is not using proper DNS servers")
			return
		}
		email := p.Get("EmailType")
		var hosts []ncFakeHost
		for i := 1; p.Has("HostName" + strconv.Itoa(i)); i++ {
			k := strconv.Itoa(i)
			h := ncFakeHost{name: p.Get("HostName" + k), typ: p.Get("RecordType" + k), address: p.Get("Address" + k), mxpref: p.Get("MXPref" + k), ttl: p.Get("TTL" + k)}
			if h.ttl == "" {
				h.ttl = "1800"
			}
			if t, err := strconv.Atoi(h.ttl); err != nil || t < 60 || t > 60000 {
				fail("2011500", "Invalid TTL "+h.ttl)
				return
			}
			switch h.typ {
			case "A", "AAAA", "ALIAS", "CNAME", "NS", "TXT", "MXE":
			case "MX":
				if _, err := strconv.Atoi(h.mxpref); err != nil || email != "MX" {
					fail("2011501", "MX records need MXPref and EmailType MX")
					return
				}
			case "URL", "URL301", "FRAME":
				if !strings.HasPrefix(h.address, "http://") && !strings.HasPrefix(h.address, "https://") {
					fail("2011502", "URL records need a protocol")
					return
				}
			case "CAA":
				if len(strings.Fields(h.address)) < 3 {
					fail("2011503", "Invalid CAA record")
					return
				}
			default:
				fail("2011504", "Invalid RecordType "+h.typ)
				return
			}
			if h.name == "" || h.address == "" {
				fail("2011505", "HostName and Address are required")
				return
			}
			f.nextID++
			h.id = f.nextID
			hosts = append(hosts, h)
		}
		if email == "" {
			email = "NONE"
		}
		d.hosts, d.emailType = hosts, email
		ok(fmt.Sprintf(`<DomainDNSSetHostsResult Domain="%s" IsSuccess="true"><Warnings /></DomainDNSSetHostsResult>`, d.name))
	default:
		fail("1011104", "Parameter Command is invalid")
	}
}

func withNC(t *testing.T) *fakeNC {
	fake := newFakeNC()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	old := namecheapAPI
	namecheapAPI = srv.URL + "/xml.response"
	t.Cleanup(func() { namecheapAPI = old })
	return fake
}

func ncGood() *namecheap { return newNamecheap("nefo", "nc-good-key", "203.0.113.50") }

// ncSent are the hosts of a setHosts request, one line each.
func ncSent(p url.Values) []string {
	var out []string
	for i := 1; p.Has("HostName" + strconv.Itoa(i)); i++ {
		k := strconv.Itoa(i)
		mx := "-"
		if p.Has("MXPref" + k) {
			mx = p.Get("MXPref" + k)
		}
		out = append(out, strings.Join([]string{p.Get("HostName" + k), p.Get("RecordType" + k), p.Get("Address" + k), mx, p.Get("TTL" + k)}, "|"))
	}
	return out
}

// ncHad are a fake domain's hosts as ncSent writes them.
func ncHad(d *ncFakeDomain) []string {
	var out []string
	for _, h := range d.hosts {
		mx := h.mxpref
		if mx == "" {
			mx = "10" // getHosts reports MXPref="10" for every host
		}
		out = append(out, strings.Join([]string{h.name, h.typ, h.address, mx, h.ttl}, "|"))
	}
	return out
}

func TestNamecheap(t *testing.T) {
	fake := withNC(t)
	conformance(t, ncGood(), newNamecheap("nefo", "nc-bad-key-123", "203.0.113.50"), "nc-bad-key-123")
	for i, q := range fake.queries {
		if q != "" {
			t.Fatalf("request %d has a query string %q", i, q)
		}
	}
	if len(fake.sets) == 0 {
		t.Fatal("no setHosts")
	}
}

func TestNamecheapInfo(t *testing.T) {
	info := Lookup(Namecheap)
	if info == nil || info.Name != "Namecheap" || info.MinTTL != 60 || info.DefaultTTL != 1799 ||
		!slices.Equal(info.Fields, []Field{{Key: "api_user"}, {Key: "api_key", Secret: true}, {Key: "client_ip"}}) {
		t.Fatalf("%+v", info)
	}
	if p, ok := info.New(map[string]string{"api_user": "u", "api_key": "k", "client_ip": "203.0.113.1"}).(*namecheap); !ok || p.ip != "203.0.113.1" {
		t.Fatal("new")
	}
}

func TestNamecheapErrors(t *testing.T) {
	fake := withNC(t)
	ctx := context.Background()
	err := newNamecheap("nefo", "nc-good-key", "198.51.100.7").Verify(ctx)
	if !IsKind(err, ErrDenied) || err.Error() != "Namecheap API: Invalid request IP: 198.51.100.7 (error 1011150)" || why(err) != WhyIP {
		t.Fatalf("ip: %v", err)
	}
	if err := newNamecheap("noapi", "noapi-key", "203.0.113.50").Verify(ctx); !IsKind(err, ErrAuth) || !strings.Contains(err.Error(), "API access has not been enabled") || why(err) != WhyAPIOff {
		t.Fatalf("no API access: %v", err)
	}
	err = newNamecheap("echo", "echo-key-12345", "203.0.113.50").Verify(ctx)
	if !IsKind(err, ErrAuth) || strings.Contains(err.Error(), "echo-key-12345") {
		t.Fatalf("echo: %v", err)
	}
	var e *Error
	if !errors.As(err, &e) || e.Status != 200 {
		t.Fatalf("status: %+v", e)
	}
	p := ncGood()
	_, _, err = p.Records(ctx, Zone{ID: "nope.example", Name: "nope.example"}, "")
	if !IsKind(err, ErrNotFound) || !strings.Contains(err.Error(), "Domain not found (error 2019166)") {
		t.Fatalf("not found: %v", err)
	}
	_, _, err = p.Records(ctx, Zone{ID: "external.example", Name: "external.example"}, "")
	if !IsKind(err, ErrOther) || !strings.Contains(err.Error(), "not using proper DNS servers") {
		t.Fatalf("external: %v", err)
	}
	fake.limited = true
	if err := p.Verify(ctx); err == nil || !strings.Contains(err.Error(), "too many requests") {
		t.Fatalf("limited: %v", err)
	}
}

// setHosts replaces every host: a change keeps all the others as they are,
// and the domain's mail mode.
func TestNamecheapKeepsOtherHosts(t *testing.T) {
	fake := withNC(t)
	ctx := context.Background()
	p := ncGood()
	z := Zone{ID: "example.org", Name: "example.org"}
	d := fake.domain("example.org")
	before := ncHad(d)

	recs, more, err := p.Records(ctx, z, "")
	if err != nil || more || len(recs) != 14 {
		t.Fatalf("%d records, %v %v", len(recs), more, err)
	}
	var got []string
	for _, r := range recs {
		s := r.Type + " " + r.Name + " " + r.Content
		if r.Priority != nil {
			s += " prio=" + strconv.Itoa(*r.Priority)
		}
		if r.Data != nil {
			s += fmt.Sprintf(" caa=%d/%s/%s", r.Data.Flags, r.Data.Tag, r.Data.Value)
		}
		got = append(got, s+" ttl="+strconv.Itoa(r.TTL))
	}
	want := []string{
		"A example.org 203.0.113.10 ttl=1799",
		"CNAME www.example.org example.org ttl=1800",
		"URL301 go.example.org https://www.example.org/landing?a=1&b=2 ttl=1799",
		"URL old.example.org http://example.net/ ttl=1799",
		"FRAME framed.example.org http://example.net/frame ttl=1799",
		"MX example.org mx1.mail.example.net prio=10 ttl=1799",
		"MX example.org mx2.mail.example.net prio=20 ttl=3600",
		"TXT example.org v=spf1 include:_spf.example.net ~all ttl=1799",
		`TXT odd.example.org "quoted" & <tag> é ' \ end ttl=300`,
		`CAA example.org 0 issue "letsencrypt.org" caa=0/issue/letsencrypt.org ttl=1799`,
		`CAA example.org 0 iodef "mailto:hostmaster@example.org" caa=0/iodef/mailto:hostmaster@example.org ttl=1799`,
		"NS sub.example.org ns1.other.example ttl=1800",
		"A *.example.org 203.0.113.11 ttl=60",
		"ALIAS al.example.org target.example.net ttl=300",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("records:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// An unrelated record: every other host goes back byte-for-byte, with
	// EmailType=MX.
	r, err := p.Create(ctx, z, Spec{Type: "A", Name: "new.example.org", Content: "203.0.113.99", TTL: 1})
	if err != nil {
		t.Fatal(err)
	}
	sent := fake.sets[len(fake.sets)-1]
	if all := ncSent(sent); !slices.Equal(all[:14], before) || all[14] != "new|A|203.0.113.99|-|1799" || len(all) != 15 {
		t.Fatalf("sent\n%s\nhad\n%s", strings.Join(all, "\n"), strings.Join(before, "\n"))
	}
	if sent.Get("EmailType") != "MX" || d.emailType != "MX" {
		t.Fatalf("EmailType %q", sent.Get("EmailType"))
	}
	if r.ID != strconv.Itoa(d.hosts[14].id) || r.Name != "new.example.org" || r.TTL != 1799 {
		t.Fatalf("created %+v", r)
	}

	// Changing one TXT record keeps its place and the others.
	recs, _, _ = p.Records(ctx, z, "odd.example.org")
	before = ncHad(d)
	if _, err := p.Update(ctx, z, recs[0], Spec{Type: "TXT", Name: "odd.example.org", Content: "changed", TTL: 600}); err != nil {
		t.Fatal(err)
	}
	all := ncSent(fake.sets[len(fake.sets)-1])
	if all[8] != "odd|TXT|changed|-|600" || !slices.Equal(all[:8], before[:8]) || !slices.Equal(all[9:], before[9:]) {
		t.Fatalf("sent\n%s", strings.Join(all, "\n"))
	}

	// Deleting a URL redirect removes only it.
	recs, _, _ = p.Records(ctx, z, "go.example.org")
	before = ncHad(d)
	if err := p.Delete(ctx, z, recs[0]); err != nil {
		t.Fatal(err)
	}
	all = ncSent(fake.sets[len(fake.sets)-1])
	if !slices.Equal(all, slices.Delete(slices.Clone(before), 2, 3)) {
		t.Fatalf("sent\n%s", strings.Join(all, "\n"))
	}

	// Email forwarding: the mail mode and Namecheap's own SPF record stay,
	// until the panel writes an MX record.
	fz := Zone{ID: "fwd.example", Name: "fwd.example"}
	fd := fake.domain("fwd.example")
	before = ncHad(fd)
	if _, err := p.Create(ctx, fz, Spec{Type: "TXT", Name: "_dmarc.fwd.example", Content: "v=DMARC1; p=none", TTL: 1}); err != nil {
		t.Fatal(err)
	}
	sent = fake.sets[len(fake.sets)-1]
	if all := ncSent(sent); !slices.Equal(all[:2], before) || sent.Get("EmailType") != "FWD" {
		t.Fatalf("sent %v", sent)
	}
	if _, err := p.Create(ctx, fz, Spec{Type: "MX", Name: "fwd.example", Content: "mx.example.net", Priority: 5, TTL: 1}); err != nil {
		t.Fatal(err)
	}
	sent = fake.sets[len(fake.sets)-1]
	if all := ncSent(sent); all[3] != "@|MX|mx.example.net.|5|1799" || sent.Get("EmailType") != "MX" {
		t.Fatalf("sent %v", sent)
	}

	// The domain's own SLD and TLD.
	if _, err := p.Create(ctx, Zone{ID: "example.co.uk", Name: "example.co.uk"}, Spec{Type: "CAA", Name: "example.co.uk",
		Data: &CAAData{Flags: 0, Tag: "issuewild", Value: ";"}, TTL: 300}); err != nil {
		t.Fatal(err)
	}
	sent = fake.sets[len(fake.sets)-1]
	if sent.Get("SLD") != "example" || sent.Get("TLD") != "co.uk" || ncSent(sent)[0] != `@|CAA|0 issuewild ";"|-|300` {
		t.Fatalf("sent %v", sent)
	}
}

// Nothing is written to a domain whose hosts cannot all be written back.
func TestNamecheapRefuses(t *testing.T) {
	fake := withNC(t)
	ctx := context.Background()
	p := ncGood()
	for domain, why := range map[string]string{
		"legacy.example":   "does not use Namecheap's DNS servers",
		"srv.example":      "it has a record of type SRV that the API cannot write back",
		"inactive.example": "it has an inactive record of type MX (inactive.example)",
		"ddns.example":     "a dynamic DNS record (home.ddns.example)",
		"unknown.example":  "a <SrvRecord> the panel cannot read",
		"nottl.example":    "a record of type A without a name, address or TTL",
	} {
		z := Zone{ID: domain, Name: domain}
		_, err := p.Create(ctx, z, Spec{Type: "TXT", Name: "_acme-challenge." + domain, Content: "token", TTL: 1})
		if !IsKind(err, ErrOther) || !strings.Contains(err.Error(), "the panel does not change the records of "+domain+": ") || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v", domain, err)
		}
		if _, _, err := p.Records(ctx, z, ""); err != nil {
			t.Errorf("%s: list: %v", domain, err)
		}
	}
	if len(fake.sets) != 0 {
		t.Fatalf("sent %v", fake.sets)
	}
	recs, _, _ := p.Records(ctx, Zone{ID: "srv.example", Name: "srv.example"}, "")
	if len(recs) != 1 || recs[0].Type != "SRV" || recs[0].Name != "_sip._tcp.srv.example" {
		t.Fatalf("%+v", recs)
	}
}

// HostIds change with every setHosts: a record is found by its content when
// its ID no longer is it.
func TestNamecheapStaleIDs(t *testing.T) {
	fake := withNC(t)
	ctx := context.Background()
	p := ncGood()
	z := Zone{ID: "example.com", Name: "example.com"}
	for _, c := range []string{"a", "b"} {
		if _, err := p.Create(ctx, z, Spec{Type: "TXT", Name: "_acme-challenge.example.com", Content: c, TTL: 60}); err != nil {
			t.Fatal(err)
		}
	}
	recs, _, _ := p.Records(ctx, z, "")
	ra, rb := recs[0], recs[1]
	stale := ra
	stale.ID = rb.ID // the ID is now another record's
	if err := p.Delete(ctx, z, stale); err != nil {
		t.Fatal(err)
	}
	d := fake.domain("example.com")
	if len(d.hosts) != 1 || d.hosts[0].address != "b" {
		t.Fatalf("hosts %+v", d.hosts)
	}
	sets := len(fake.sets)
	rb.Content = "changed elsewhere"
	if err := p.Delete(ctx, z, rb); !IsKind(err, ErrNotFound) || len(fake.sets) != sets {
		t.Fatalf("changed: %v", err)
	}
}

func TestNamecheapPaging(t *testing.T) {
	fake := withNC(t)
	ctx := context.Background()
	base := len(fake.domains)
	for i := 0; i < 250; i++ {
		fake.add(&ncFakeDomain{name: fmt.Sprintf("d%03d.example", i), ourDNS: i%5 != 0})
	}
	fake.calls = nil
	zones, err := ncGood().Zones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := 0
	for _, d := range fake.domains {
		if d.ourDNS {
			want++
		}
	}
	if len(zones) != want || want != 9+200 || zones[0].Name != "example.com" || zones[len(zones)-1].Name != "d249.example" {
		t.Fatalf("%d zones (want %d), base %d", len(zones), want, base)
	}
	if len(fake.calls) != 3 || fake.calls[2].Get("Page") != "3" || fake.calls[2].Get("PageSize") != "100" {
		t.Fatalf("calls %v", fake.calls)
	}
	big := &ncFakeDomain{name: "big.example", ourDNS: true}
	for i := 0; i < MaxRecords+5; i++ {
		big.hosts = append(big.hosts, ncFakeHost{name: fmt.Sprintf("h%d", i), typ: "A", address: "203.0.113.1", ttl: "1799"})
	}
	fake.add(big)
	recs, more, err := ncGood().Records(ctx, Zone{ID: "big.example", Name: "big.example"}, "")
	if err != nil || !more || len(recs) != MaxRecords {
		t.Fatalf("%d records, more %v, %v", len(recs), more, err)
	}
	recs, more, err = ncGood().Records(ctx, Zone{ID: "big.example", Name: "big.example"}, "h7.big.example")
	if err != nil || more || len(recs) != 1 || recs[0].Content != "203.0.113.1" {
		t.Fatalf("%+v %v %v", recs, more, err)
	}
}

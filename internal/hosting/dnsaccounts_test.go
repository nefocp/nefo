package hosting

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/nefocp/nefo/internal/dnsprov"
	"github.com/nefocp/nefo/internal/store"
)

// setCFToken makes token the only Cloudflare account ("" removes it).
func setCFToken(t *testing.T, m *Manager, token string) {
	t.Helper()
	ctx := context.Background()
	accts, err := m.store.DNSAccounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range accts {
		if a.Provider == dnsprov.Cloudflare {
			m.store.DeleteDNSAccount(ctx, a.ID)
		}
	}
	if token != "" {
		if err := m.store.CreateDNSAccount(ctx, &store.DNSAccount{Provider: dnsprov.Cloudflare, Credentials: map[string]string{"token": token}}); err != nil {
			t.Fatal(err)
		}
	}
}

// memDNS is a DNS provider in memory: the zones, the records, and the
// calls made. Its accounts are DigitalOcean ones whose token picks the
// memDNS (see withMemDNS); the token "bad" is refused.
type memDNS struct {
	mu      sync.Mutex
	zones   []dnsprov.Zone
	records map[string][]dnsprov.Record // zone ID → records
	nextID  int
	calls   []string
	// failCreate makes Create fail after adding the record (the answer
	// was lost).
	failCreate bool
}

type memClient struct {
	f     *memDNS
	token string
}

func newMemDNS(zones ...string) *memDNS {
	f := &memDNS{records: map[string][]dnsprov.Record{}}
	for _, z := range zones {
		f.zones = append(f.zones, dnsprov.Zone{ID: z, Name: z, Status: "active"})
	}
	return f
}

// withMemDNS makes DigitalOcean accounts use fakes: the account whose token
// is a key of fakes uses that fake.
func withMemDNS(t *testing.T, fakes map[string]*memDNS) {
	old := newDNSProvider
	newDNSProvider = func(info *dnsprov.Info, creds map[string]string) dnsprov.Provider {
		if f := fakes[creds["token"]]; f != nil {
			return &memClient{f, creds["token"]}
		}
		return &memClient{newMemDNS(), "bad"}
	}
	t.Cleanup(func() { newDNSProvider = old })
}

var errMemAuth = &dnsprov.Error{Provider: "DigitalOcean", Status: 401, Kind: dnsprov.ErrAuth, Text: "Unable to authenticate you"}

func (c *memClient) call(what string) error {
	c.f.calls = append(c.f.calls, what)
	if c.token == "bad" {
		return errMemAuth
	}
	return nil
}

func (c *memClient) Verify(ctx context.Context) error {
	c.f.mu.Lock()
	defer c.f.mu.Unlock()
	return c.call("verify")
}

func (c *memClient) Zones(ctx context.Context) ([]dnsprov.Zone, error) {
	c.f.mu.Lock()
	defer c.f.mu.Unlock()
	if err := c.call("zones"); err != nil {
		return nil, err
	}
	return slices.Clone(c.f.zones), nil
}

func (c *memClient) Records(ctx context.Context, z dnsprov.Zone, name string) ([]dnsprov.Record, bool, error) {
	c.f.mu.Lock()
	defer c.f.mu.Unlock()
	if err := c.call("records " + z.ID + " " + name); err != nil {
		return nil, false, err
	}
	var out []dnsprov.Record
	for _, r := range c.f.records[z.ID] {
		if name == "" || r.Name == name {
			out = append(out, r)
		}
	}
	return out, false, nil
}

func (c *memClient) rec(id string, s dnsprov.Spec) dnsprov.Record {
	r := dnsprov.Record{ID: id, Type: s.Type, Name: s.Name, Content: s.Content, TTL: s.TTL, Data: s.Data}
	if s.Type == "MX" {
		p := s.Priority
		r.Priority = &p
	}
	if s.Type == "CAA" && s.Data != nil {
		r.Content = dnsprov.CAAContent(*s.Data)
	}
	return r
}

func (c *memClient) Create(ctx context.Context, z dnsprov.Zone, s dnsprov.Spec) (*dnsprov.Record, error) {
	c.f.mu.Lock()
	defer c.f.mu.Unlock()
	if err := c.call(fmt.Sprintf("create %s %s %s ttl=%d", s.Type, s.Name, s.Content, s.TTL)); err != nil {
		return nil, err
	}
	if s.Proxied {
		return nil, errors.New("proxied sent to a provider without a proxy")
	}
	c.f.nextID++
	r := c.rec(fmt.Sprint(c.f.nextID), s)
	c.f.records[z.ID] = append(c.f.records[z.ID], r)
	if c.f.failCreate {
		return nil, errors.New("connection reset")
	}
	return &r, nil
}

func (c *memClient) Update(ctx context.Context, z dnsprov.Zone, old dnsprov.Record, s dnsprov.Spec) (*dnsprov.Record, error) {
	c.f.mu.Lock()
	defer c.f.mu.Unlock()
	if err := c.call(fmt.Sprintf("update %s %s %s ttl=%d", s.Type, s.Name, s.Content, s.TTL)); err != nil {
		return nil, err
	}
	recs := c.f.records[z.ID]
	i := slices.IndexFunc(recs, func(r dnsprov.Record) bool { return r.ID == old.ID })
	if i < 0 {
		return nil, &dnsprov.Error{Provider: "DigitalOcean", Status: 404, Kind: dnsprov.ErrNotFound, Text: "not found"}
	}
	recs[i] = c.rec(old.ID, s)
	return &recs[i], nil
}

func (c *memClient) Delete(ctx context.Context, z dnsprov.Zone, old dnsprov.Record) error {
	c.f.mu.Lock()
	defer c.f.mu.Unlock()
	if err := c.call("delete " + old.Type + " " + old.Name + " " + old.Content); err != nil {
		return err
	}
	recs := c.f.records[z.ID]
	i := slices.IndexFunc(recs, func(r dnsprov.Record) bool { return r.ID == old.ID })
	if i < 0 {
		return &dnsprov.Error{Provider: "DigitalOcean", Status: 404, Kind: dnsprov.ErrNotFound, Text: "not found"}
	}
	c.f.records[z.ID] = slices.Delete(recs, i, i+1)
	return nil
}

func (f *memDNS) add(zone, typ, name, content string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	id := fmt.Sprint(f.nextID)
	f.records[zone] = append(f.records[zone], dnsprov.Record{ID: id, Type: typ, Name: name, Content: content, TTL: 1800})
	return id
}

// list returns the contents of a name's records of a type, sorted.
func (f *memDNS) list(typ, name string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, recs := range f.records {
		for _, r := range recs {
			if r.Type == typ && r.Name == name {
				out = append(out, r.Content)
			}
		}
	}
	sort.Strings(out)
	return out
}

func addAccount(t *testing.T, m *Manager, provider, label string, creds map[string]string) int64 {
	t.Helper()
	a := &store.DNSAccount{Provider: provider, Label: label, Credentials: creds}
	if err := m.store.CreateDNSAccount(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	return a.ID
}

// A zone in more than one account: the account saved first is used,
// unless its zone is not active there; the DNS page and the account's
// check say which.
func TestDNSSharedZones(t *testing.T) {
	ctx := context.Background()
	m, _ := dnsTest(t, "good-token") // account 1: Cloudflare, example.com and example.org (pending)
	withMemDNS(t, map[string]*memDNS{"copy-token": newMemDNS("example.com", "example.org", "example.net")})
	copyID := addAccount(t, m, "digitalocean", "Copy", map[string]string{"token": "copy-token"})

	list, err := m.DNSZones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, z := range list.Zones {
		s := "-"
		if z.Shared != nil {
			s = strings.Join(z.Shared.Accounts, "+") + " uses " + z.Shared.UsedBy
		}
		got = append(got, z.Name+" "+z.AccountName+": "+s)
	}
	want := []string{
		"example.com Cloudflare: Cloudflare+DigitalOcean (Copy) uses Cloudflare",
		"example.com DigitalOcean (Copy): Cloudflare+DigitalOcean (Copy) uses Cloudflare",
		"example.net DigitalOcean (Copy): -",
		"example.org Cloudflare: Cloudflare+DigitalOcean (Copy) uses DigitalOcean (Copy)",
		"example.org DigitalOcean (Copy): Cloudflare+DigitalOcean (Copy) uses DigitalOcean (Copy)",
	}
	if !slices.Equal(got, want) {
		t.Errorf("zones:\n%s", strings.Join(got, "\n"))
	}
	res, err := m.TestDNSAccount(ctx, copyID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Zones, ",") != "example.com,example.net,example.org" || len(res.Shared) != 2 ||
		res.Shared[0].Zone != "example.com" || res.Shared[0].UsedBy != "Cloudflare" || res.Shared[1].UsedBy != "DigitalOcean (Copy)" {
		t.Errorf("check: %+v", res)
	}
	// What certificates use is what the warnings say.
	site := &store.Site{Domain: "www.example.com", Aliases: []string{"shop.example.org"}, SysUser: "www_example_com"}
	if err := m.store.CreateSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	sd, err := m.SiteDNSProviders(ctx, site.ID)
	if err != nil || len(sd.Names) != 2 || sd.Names[0].Account != "Cloudflare" || sd.Names[1].Account != "DigitalOcean (Copy)" {
		t.Errorf("site: %+v %v", sd, err)
	}
}

// The refusals the UI explains with what to change.
func TestDNSUserErrors(t *testing.T) {
	acct := func(provider, label string) *dnsAccount {
		return &dnsAccount{DNSAccount: &store.DNSAccount{Provider: provider, Label: label}, info: dnsprov.Lookup(provider)}
	}
	refusal := func(kind dnsprov.ErrKind, why dnsprov.Why, text string) error {
		return &dnsprov.Error{Provider: "x", Kind: kind, Why: why, Text: text}
	}
	for _, c := range []struct {
		acct         *dnsAccount
		err          error
		code, detail string
	}{
		{acct("namecheap", ""), refusal(dnsprov.ErrDenied, dnsprov.WhyIP, "Invalid request IP: 198.51.100.7 (error 1011150)"),
			"dns_provider_ip", "Namecheap: Invalid request IP: 198.51.100.7 (error 1011150)"},
		{acct("vultr", "Main"), refusal(dnsprov.ErrDenied, dnsprov.WhyIP, "Unauthorized IP address: 198.51.100.7"),
			"dns_provider_ip", "Vultr (Main): Unauthorized IP address: 198.51.100.7"},
		{acct("porkbun", ""), refusal(dnsprov.ErrDenied, dnsprov.WhyAPIOff, "Domain is not opted in to API access."),
			"dns_porkbun_api_off", "Porkbun: Domain is not opted in to API access."},
		{acct("namecheap", ""), refusal(dnsprov.ErrAuth, dnsprov.WhyAPIOff, "API Key is invalid or API access has not been enabled (error 1011102)"),
			"dns_namecheap_auth", "Namecheap: API Key is invalid or API access has not been enabled (error 1011102)"},
		{acct("hetzner", ""), refusal(dnsprov.ErrAuth, "", "invalid token"), "dns_provider_auth", "Hetzner: invalid token"},
		{acct("gandi", ""), refusal(dnsprov.ErrDenied, "", "Forbidden"), "dns_provider_denied", "Gandi: Forbidden"},
		{acct("linode", ""), refusal(dnsprov.ErrOther, "", "HTTP 500"), "dns_provider_error", "Akamai (Linode): HTTP 500"},
	} {
		code, detail := errCode(dnsUserError(c.acct, c.err, permZoneRead))
		if code != c.code || detail != c.detail {
			t.Errorf("%s %v: %s %q", c.acct.Provider, c.err, code, detail)
		}
	}
}

func TestDNSAccountsSettings(t *testing.T) {
	ctx := context.Background()
	m, _ := dnsTest(t, "good-token") // account 1: Cloudflare
	mem := newMemDNS("example.net")
	withMemDNS(t, map[string]*memDNS{"do-token-1234567890": mem})

	if _, err := m.AddDNSAccount(ctx, "digitalocean", "Main", map[string]string{"token": "bad"}); err == nil {
		t.Fatal("bad token saved")
	} else if code, detail := errCode(err); code != "dns_provider_auth" || detail != "DigitalOcean (Main): Unable to authenticate you" {
		t.Fatalf("bad token: %s %q", code, detail)
	}
	for _, c := range []struct {
		provider, label string
		creds           map[string]string
		code            string
	}{
		{"nope", "", map[string]string{"token": "x"}, "dns_provider_unknown"},
		{"digitalocean", "<script>", map[string]string{"token": "x"}, "dns_account_label"},
		{"digitalocean", strings.Repeat("a", 61), map[string]string{"token": "x"}, "dns_account_label"},
		{"digitalocean", "", map[string]string{}, "dns_credentials_invalid"},
		{"digitalocean", "", map[string]string{"token": "two words"}, "dns_credentials_invalid"},
		{"digitalocean", "", map[string]string{"token": "x", "other": "y"}, "dns_credentials_invalid"},
		{"namecheap", "", map[string]string{"api_user": "u", "api_key": "k", "client_ip": "10.0.0.1"}, "dns_credentials_invalid"},
	} {
		if _, err := m.AddDNSAccount(ctx, c.provider, c.label, c.creds); err == nil {
			t.Errorf("%+v saved", c)
		} else if code, _ := errCode(err); code != c.code {
			t.Errorf("%+v: %v", c, err)
		}
	}
	info, err := m.AddDNSAccount(ctx, "digitalocean", "  Main   one ", map[string]string{"token": " do-token-1234567890 "})
	if err != nil {
		t.Fatal(err)
	}
	if info.Label != "Main one" || info.Fields["token"] != "…7890" || info.Name != "DigitalOcean" {
		t.Fatalf("info %+v", info)
	}
	if _, err := m.AddDNSAccount(ctx, "digitalocean", "Again", map[string]string{"token": "do-token-1234567890"}); err == nil {
		t.Fatal("saved twice")
	} else if code, _ := errCode(err); code != "dns_account_exists" {
		t.Fatal(err)
	}
	list, err := m.DNSAccountList(ctx)
	if err != nil || len(list) != 2 || list[0].Provider != "cloudflare" || list[0].Fields["token"] != "…oken" || list[1].ID != info.ID {
		t.Fatalf("list %+v %v", list, err)
	}
	// The secrets are never in the list.
	for _, a := range list {
		for _, v := range a.Fields {
			if strings.Contains(v, "token-1234") || strings.Contains(v, "good-token") {
				t.Fatalf("secret listed: %+v", a)
			}
		}
	}
	if res, err := m.TestDNSAccount(ctx, info.ID); err != nil || strings.Join(res.Zones, ",") != "example.net" || len(res.Shared) != 0 {
		t.Fatalf("test: %+v %v", res, err)
	}
	// A new label only; then new credentials, which are checked.
	if got, err := m.UpdateDNSAccount(ctx, info.ID, "Shop", nil); err != nil || got.Label != "Shop" {
		t.Fatalf("label: %+v %v", got, err)
	}
	if _, err := m.UpdateDNSAccount(ctx, info.ID, "Shop", map[string]string{"token": "bad"}); err == nil {
		t.Fatal("bad token saved")
	}
	a, _ := m.store.DNSAccountByID(ctx, info.ID)
	if a.Credentials["token"] != "do-token-1234567890" || a.Label != "Shop" {
		t.Fatalf("after a refused change: %+v", a)
	}
	if _, err := m.UpdateDNSAccount(ctx, 999, "x", nil); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
	gone, err := m.DeleteDNSAccount(ctx, info.ID)
	if err != nil || gone.Label != "Shop" {
		t.Fatal(gone, err)
	}
	if _, err := m.DeleteDNSAccount(ctx, info.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
	// At most maxDNSAccounts.
	for i := 0; i < maxDNSAccounts-1; i++ {
		addAccount(t, m, "digitalocean", fmt.Sprint(i), map[string]string{"token": fmt.Sprint("t", i)})
	}
	if _, err := m.AddDNSAccount(ctx, "digitalocean", "", map[string]string{"token": "do-token-1234567890"}); err == nil {
		t.Fatal("too many")
	} else if code, _ := errCode(err); code != "dns_too_many_accounts" {
		t.Fatal(err)
	}
}

// The settings of older versions: GET and PUT /api/settings/cloudflare
// work on the first Cloudflare account.
func TestCloudflareCompat(t *testing.T) {
	ctx := context.Background()
	m, _ := dnsTest(t, "")
	if st := m.Cloudflare(ctx); st.Configured {
		t.Fatalf("%+v", st)
	}
	if err := m.SetCloudflare(ctx, "wrong-token"); err == nil {
		t.Fatal("wrong token saved")
	} else if code, _ := errCode(err); code != "cloudflare_token_invalid" {
		t.Fatal(err)
	}
	if err := m.SetCloudflare(ctx, "good-token"); err != nil {
		t.Fatal(err)
	}
	st := m.Cloudflare(ctx)
	if !st.Configured || st.Hint != "…oken" || strings.Join(st.Zones, ",") != "example.com,example.org" {
		t.Fatalf("%+v", st)
	}
	if err := m.SetCloudflare(ctx, "read-token"); err != nil {
		t.Fatal(err)
	}
	if accts, _ := m.store.DNSAccounts(ctx); len(accts) != 1 || accts[0].Credentials["token"] != "read-token" {
		t.Fatalf("%+v", accts)
	}
	if err := m.SetCloudflare(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if accts, _ := m.store.DNSAccounts(ctx); len(accts) != 0 {
		t.Fatalf("%+v", accts)
	}
}

func TestDNSZonesOfEveryAccount(t *testing.T) {
	ctx := context.Background()
	m, _ := dnsTest(t, "good-token")
	mem := newMemDNS("example.net", "shop.example.com")
	withMemDNS(t, map[string]*memDNS{"mem": mem})
	do := addAccount(t, m, "digitalocean", "Main", map[string]string{"token": "mem"})
	bad := addAccount(t, m, "digitalocean", "Old", map[string]string{"token": "bad"})

	list, err := m.DNSZones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, z := range list.Zones {
		names = append(names, z.Name+"@"+z.Provider)
	}
	if strings.Join(names, ",") != "example.com@cloudflare,example.net@digitalocean,example.org@cloudflare,shop.example.com@digitalocean" {
		t.Fatalf("zones %v", names)
	}
	z := list.Zones[1]
	if z.ID != fmt.Sprintf("%d-example.net", do) || z.Proxy || z.Purge || z.MinTTL != 30 || z.AccountName != "DigitalOcean (Main)" {
		t.Fatalf("zone %+v", z)
	}
	if len(list.Accounts) != 3 || list.Accounts[1].Zones != 2 || list.Accounts[2].ID != bad || list.Accounts[2].Code != "dns_provider_auth" ||
		list.Accounts[2].Detail != "DigitalOcean (Old): Unable to authenticate you" {
		t.Fatalf("accounts %+v", list.Accounts)
	}

	// Records of a zone at another provider.
	ref := fmt.Sprintf("%d-example.net", do)
	rec, err := m.CreateDNSRecord(ctx, ref, RecordInput{Type: "A", Name: "www", Content: "203.0.113.5", TTL: 300})
	if err != nil || rec.Name != "www.example.net" {
		t.Fatalf("create %+v %v", rec, err)
	}
	for _, c := range []struct {
		in   RecordInput
		code string
	}{
		{RecordInput{Type: "A", Name: "x", Content: "203.0.113.5", Proxied: true}, "dns_proxy_unsupported"},
		{RecordInput{Type: "TXT", Name: "x", Content: "v", Proxied: true}, "dns_proxied_not_allowed"},
	} {
		if _, err := m.CreateDNSRecord(ctx, ref, c.in); err == nil {
			t.Errorf("%+v accepted", c.in)
		} else if code, _ := errCode(err); code != c.code {
			t.Errorf("%+v: %v", c.in, err)
		}
	}
	if _, _, err := m.PurgeCache(ctx, ref, true, nil); err == nil {
		t.Fatal("purged")
	} else if code, detail := errCode(err); code != "dns_feature_unsupported" || detail != "DigitalOcean" {
		t.Fatal(err)
	}
	old, upd, err := m.UpdateDNSRecord(ctx, ref, rec.ID, "www.example.net", RecordInput{Type: "A", Name: "www", Content: "203.0.113.6"})
	if err != nil || old.Content != "203.0.113.5" || upd.Content != "203.0.113.6" {
		t.Fatalf("update %+v %+v %v", old, upd, err)
	}
	// The name only narrows the search; a wrong one finds nothing.
	if _, err := m.DeleteDNSRecord(ctx, ref, rec.ID, "other.example.net"); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := m.DeleteDNSRecord(ctx, ref, rec.ID, ""); err != nil {
		t.Fatal(err)
	}
	if got := mem.list("A", "www.example.net"); len(got) != 0 {
		t.Fatal(got)
	}
	// IDs that are not record IDs, and other accounts' zones.
	if _, err := m.DeleteDNSRecord(ctx, ref, "../x", ""); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := m.DNSRecords(ctx, fmt.Sprintf("%d-example.com", do)); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := m.DNSRecords(ctx, fmt.Sprintf("%d-example.net", bad)); err == nil {
		t.Fatal("bad account listed")
	} else if code, _ := errCode(err); code != "dns_provider_auth" {
		t.Fatal(err)
	}

	// Every account failing: the first one's error.
	m2, _ := dnsTest(t, "wrong-token")
	addAccount(t, m2, "digitalocean", "", map[string]string{"token": "bad"})
	if _, err := m2.DNSZones(ctx); err == nil {
		t.Fatal("no error")
	} else if code, _ := errCode(err); code != "cloudflare_token_invalid" {
		t.Fatal(err)
	}
}

func TestZoneRefs(t *testing.T) {
	for ref, want := range map[string]string{
		"0000000000000000000000000000c0de": "0 0000000000000000000000000000c0de",
		"3-example.com":                    "3 example.com",
		"12-Z0123ABC":                      "12 Z0123ABC",
		"1-a-b.example":                    "1 a-b.example",
	} {
		a, z, ok := parseZoneRef(ref)
		if !ok || fmt.Sprint(a, " ", z) != want {
			t.Errorf("%s: %d %s %v", ref, a, z, ok)
		}
	}
	for _, ref := range []string{"", "-x", "0-x", "03-x", "3-", "3-../x", "3-a/b", "3-.x", "x-y", "99999999999999999999-x", "3-a b"} {
		if _, _, ok := parseZoneRef(ref); ok {
			t.Errorf("%q accepted", ref)
		}
	}
	zones := []zoneAt{
		{&dnsAccount{DNSAccount: &store.DNSAccount{ID: 1}}, dnsprov.Zone{Name: "example.com", Status: "pending"}},
		{&dnsAccount{DNSAccount: &store.DNSAccount{ID: 2}}, dnsprov.Zone{Name: "example.com", Status: "active"}},
		{&dnsAccount{DNSAccount: &store.DNSAccount{ID: 3}}, dnsprov.Zone{Name: "shop.example.com", Status: "active"}},
		{&dnsAccount{DNSAccount: &store.DNSAccount{ID: 4}}, dnsprov.Zone{Name: "example.com", Status: "active"}},
	}
	for name, want := range map[string]int64{"example.com": 2, "www.example.com": 2, "*.example.com": 2, "shop.example.com": 3,
		"*.shop.example.com": 3, "a.b.shop.example.com": 3, "notexample.com": 0, "com": 0} {
		got := int64(0)
		if z := zoneOf(zones, name); z != nil {
			got = z.acct.ID
		}
		if got != want {
			t.Errorf("%s: account %d, want %d", name, got, want)
		}
	}
}

func TestPointDNSAcrossProviders(t *testing.T) {
	ctx := context.Background()
	m, fake := dnsTest(t, "good-token")
	mem := newMemDNS("example.net")
	withMemDNS(t, map[string]*memDNS{"mem": mem})
	addAccount(t, m, "digitalocean", "", map[string]string{"token": "mem"})
	site := &store.Site{Domain: "example.com", SysUser: "example_com", Aliases: []string{"www.example.net", "example.net"}}
	if err := m.store.CreateSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	mem.add("example.net", "A", "example.net", "198.51.100.7")
	mem.add("example.net", "CNAME", "www.example.net", "example.net")
	addrs := ServerAddrs{Route4: "203.0.113.10", Local: []netip.Addr{netip.MustParseAddr("203.0.113.10")}}
	opts := PointOptions{Proxied: true, NoIPv6: true}
	plan, err := m.PlanPointDNS(ctx, site.ID, opts, addrs)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, ch := range plan.Changes {
		lines = append(lines, fmt.Sprintf("%s %s %s %s→%s %v", ch.Action, ch.Type, ch.Name, ch.Old, ch.New, ch.Proxied))
	}
	sort.Strings(lines)
	want := []string{
		"create A example.com →203.0.113.10 true",                  // Cloudflare: proxied
		"keep CNAME www.example.net example.net→example.net false", // to another name of the site
		"update A example.net 198.51.100.7→203.0.113.10 false",     // DigitalOcean: no proxy
	}
	sort.Strings(want)
	if strings.Join(lines, "\n") != strings.Join(want, "\n") || len(plan.Zones) != 2 {
		t.Fatalf("plan:\n%s\nzones %+v", strings.Join(lines, "\n"), plan.Zones)
	}
	n, err := m.ApplyPointDNS(ctx, site.ID, opts, addrs, plan.Hash, func(PointChange) {})
	if err != nil || n != 2 {
		t.Fatalf("applied %d: %v", n, err)
	}
	if got := mem.list("A", "example.net"); strings.Join(got, ",") != "203.0.113.10" {
		t.Fatal(got)
	}
	if got := fake.list("A", "example.com"); strings.Join(got, ",") != "203.0.113.10 proxied" {
		t.Fatal(got)
	}
	// The update kept the record's TTL.
	if !slices.Contains(mem.calls, "update A example.net 203.0.113.10 ttl=1800") {
		t.Fatalf("calls %v", mem.calls)
	}

	// An account that cannot list its zones is named in the plan.
	addAccount(t, m, "digitalocean", "Old", map[string]string{"token": "bad"})
	plan, err = m.PlanPointDNS(ctx, site.ID, opts, addrs)
	if err != nil || len(plan.Failed) != 1 || plan.Failed[0].Name != "DigitalOcean (Old)" {
		t.Fatalf("failed %+v %v", plan, err)
	}
}

func TestMailDNSAtOtherProvider(t *testing.T) {
	ctx := context.Background()
	m, _ := dnsTest(t, "")
	mem := newMemDNS("example.net")
	withMemDNS(t, map[string]*memDNS{"mem": mem})
	do := addAccount(t, m, "digitalocean", "", map[string]string{"token": "mem"})
	ref := fmt.Sprintf("%d-example.net", do)
	mem.add("example.net", "TXT", "example.net", "v=spf1 a -all")
	if _, err := m.PlanMailDNS(ctx, ref, MailOptions{Provider: "cloudflare"}, "", ""); err == nil {
		t.Fatal("Cloudflare Email Routing outside Cloudflare")
	} else if code, _ := errCode(err); code != "dns_mail_cloudflare_only" {
		t.Fatal(err)
	}
	o := MailOptions{Provider: "google", DMARCReport: "dmarc@example.net"}
	plan, err := m.PlanMailDNS(ctx, ref, o, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Zone.Provider != "digitalocean" || plan.SPF != "v=spf1 a include:_spf.google.com -all" {
		t.Fatalf("plan %+v", plan)
	}
	if _, err := m.ApplyMailDNS(ctx, ref, o, "", "", plan.Hash, func(MailChange) {}); err != nil {
		t.Fatal(err)
	}
	if got := mem.list("TXT", "example.net"); strings.Join(got, ",") != "v=spf1 a include:_spf.google.com -all" {
		t.Fatal(got)
	}
	if got := mem.list("MX", "example.net"); strings.Join(got, ",") != "smtp.google.com" {
		t.Fatal(got)
	}
	if got := mem.list("TXT", "_dmarc.example.net"); strings.Join(got, ",") != "v=DMARC1; p=none; rua=mailto:dmarc@example.net" {
		t.Fatal(got)
	}
	// Again: nothing to do.
	plan, _ = m.PlanMailDNS(ctx, ref, o, "", "")
	for _, ch := range plan.Changes {
		if ch.Action != "keep" {
			t.Errorf("second plan: %+v", ch)
		}
	}
}

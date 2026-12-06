package hosting

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/dnsprov"
	"github.com/nefocp/nefo/internal/store"
)

// memLog collects job log lines.
type memLog struct {
	mu    sync.Mutex
	lines []string
}

func (l *memLog) Write(p []byte) (int, error) { return len(p), nil }
func (l *memLog) Logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

func (l *memLog) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

// dns01Test sets up two DigitalOcean-like accounts in memory ("do1" holds
// example.com and finds its name servers through lookupNS, "do2" holds
// shop.example.org whose name servers the provider lists), an account
// whose token is refused, and name servers that answer from the fakes.
// It returns the manager, the fakes and the name servers asked, as
// "server name" lines.
func dns01Test(t *testing.T) (*Manager, *memDNS, *memDNS, func() []string) {
	t.Helper()
	return dns01TestOn(t, newTestManager(t))
}

func dns01TestOn(t *testing.T, m *Manager) (*Manager, *memDNS, *memDNS, func() []string) {
	t.Helper()
	do1 := newMemDNS("example.com")
	do2 := newMemDNS("example.org", "shop.example.org")
	do2.zones[1].NameServers = []string{"ns1.do2.test", "ns2.do2.test"}
	withMemDNS(t, map[string]*memDNS{"do1": do1, "do2": do2})
	addAccount(t, m, dnsprov.DigitalOcean, "first", map[string]string{"token": "do1"})
	addAccount(t, m, dnsprov.DigitalOcean, "refused", map[string]string{"token": "bad"})
	addAccount(t, m, dnsprov.DigitalOcean, "second", map[string]string{"token": "do2"})

	var mu sync.Mutex
	var asked []string
	oldTXT, oldNS, oldWait := lookupTXT, lookupNS, noNSWait
	t.Cleanup(func() { lookupTXT, lookupNS, noNSWait = oldTXT, oldNS, oldWait })
	lookupTXT = func(_ context.Context, server, name string) ([]string, error) {
		mu.Lock()
		asked = append(asked, server+" "+name)
		mu.Unlock()
		return append(do1.list("TXT", name), do2.list("TXT", name)...), nil
	}
	lookupNS = func(_ context.Context, zone string) ([]string, error) {
		if zone == "example.com" {
			return []string{"ns1.do1.test"}, nil
		}
		return nil, errors.New("no such host")
	}
	return m, do1, do2, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(asked)
	}
}

func TestDNS01Flow(t *testing.T) {
	ctx := context.Background()
	m, do1, do2, asked := dns01Test(t)
	var hide sync.Map // names whose record the CA does not see
	acme := newFakeACME(t, func(name string) []string {
		if _, ok := hide.Load(name); ok {
			return nil
		}
		return append(do1.list("TXT", name), do2.list("TXT", name)...)
	})
	m.acmeDirectory = acme.url("/dir")

	// A wildcard and its parent (the same record name), and a name in a
	// zone of the other account: each validated where its zone is.
	names := []string{"example.com", "*.example.com", "shop.example.org"}
	lg := &memLog{}
	solver, via, err := m.dnsSolverFor(ctx, names, lg)
	if err != nil {
		t.Fatal(err)
	}
	if via != "DigitalOcean (first), DigitalOcean (second)" {
		t.Errorf("via = %q", via)
	}
	if !strings.Contains(lg.text(), "the zones of DigitalOcean (refused) could not be listed") ||
		!strings.Contains(lg.text(), "(the provider did not accept the credentials: check them in Settings, DNS providers)") {
		t.Errorf("the refused account is not in the log:\n%s", lg.text())
	}
	chain, key, leaf, err := m.obtain(ctx, names, solver, lg)
	if err != nil {
		t.Fatalf("%v\n%s", err, lg.text())
	}
	if !slices.Equal(leaf.DNSNames, names) || len(key) == 0 {
		t.Fatalf("certificate for %v", leaf.DNSNames)
	}
	if b, _ := pem.Decode(chain); b == nil {
		t.Fatal("chain is not PEM")
	} else if c, err := x509.ParseCertificate(b.Bytes); err != nil || !c.Equal(leaf) {
		t.Fatalf("chain starts with another certificate: %v", err)
	}
	if want := []string{"example.com ok", "example.com ok", "shop.example.org ok"}; !slices.Equal(acme.checked, want) {
		t.Errorf("CA checks = %v, want %v", acme.checked, want)
	}
	// Each record was asked at its zone's name servers before the CA
	// was told to validate, and removed afterwards.
	q := asked()
	for _, want := range []string{"ns1.do1.test _acme-challenge.example.com", "ns1.do2.test _acme-challenge.shop.example.org", "ns2.do2.test _acme-challenge.shop.example.org"} {
		if !slices.Contains(q, want) {
			t.Errorf("not asked: %s (asked %v)", want, q)
		}
	}
	for _, f := range []*memDNS{do1, do2} {
		if left := f.records; len(left["example.com"])+len(left["shop.example.org"]) != 0 {
			t.Errorf("records left: %v", left)
		}
	}
	if !slices.ContainsFunc(do1.calls, func(c string) bool {
		return strings.HasPrefix(c, "create TXT _acme-challenge.example.com ") && strings.HasSuffix(c, " ttl=120")
	}) {
		t.Errorf("do1 calls = %v", do1.calls)
	}
	if n := countPrefix(do1.calls, "delete TXT _acme-challenge.example.com"); n != 2 {
		t.Errorf("do1 deleted %d records: %v", n, do1.calls)
	}
	if n := countPrefix(do2.calls, "delete TXT _acme-challenge.shop.example.org"); n != 1 {
		t.Errorf("do2 deleted %d records: %v", n, do2.calls)
	}
	if strings.Contains(strings.Join(do2.calls, "\n"), "_acme-challenge.example.com") {
		t.Errorf("example.com sent to the wrong account: %v", do2.calls)
	}

	// The CA does not see the record: the validation fails and the
	// record is removed all the same.
	hide.Store("_acme-challenge.shop.example.org", true)
	_, _, _, err = m.obtain(ctx, []string{"shop.example.org"}, solver, lg)
	if err == nil || !strings.Contains(err.Error(), "shop.example.org could not be validated") {
		t.Fatalf("err = %v", err)
	}
	if left := do2.list("TXT", "_acme-challenge.shop.example.org"); len(left) != 0 {
		t.Errorf("record left after a failed validation: %v", left)
	}
	if got := acme.checked[len(acme.checked)-1]; got != "shop.example.org failed" {
		t.Errorf("last CA check = %q", got)
	}
}

func countPrefix(list []string, prefix string) int {
	n := 0
	for _, s := range list {
		if strings.HasPrefix(s, prefix) {
			n++
		}
	}
	return n
}

func TestDNS01Cleanup(t *testing.T) {
	ctx := context.Background()
	m, do1, do2, _ := dns01Test(t)
	solver, _, err := m.dnsSolverFor(ctx, []string{"example.com", "a.shop.example.org"}, &memLog{})
	if err != nil {
		t.Fatal(err)
	}

	// The provider makes the record but the answer is lost: it is found
	// and removed.
	do1.failCreate = true
	lg := &memLog{}
	if _, err := solver.Present(ctx, "_acme-challenge.example.com", "v1", lg); err == nil || !strings.Contains(err.Error(), "connection reset") {
		t.Fatalf("err = %v", err)
	}
	if left := do1.list("TXT", "_acme-challenge.example.com"); len(left) != 0 {
		t.Errorf("record left after a failed create: %v", left)
	}
	do1.failCreate = false

	// The job is cancelled while waiting for the name servers: the
	// record is removed even though the context is done.
	lookupTXT = func(context.Context, string, string) ([]string, error) { return nil, nil }
	cctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	if _, err := solver.Present(cctx, "_acme-challenge.a.shop.example.org", "v2", lg); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	if left := do2.list("TXT", "_acme-challenge.a.shop.example.org"); len(left) != 0 {
		t.Errorf("record left after a cancelled wait: %v", left)
	}

	// No name servers found: wait a while, then go on.
	noNSWait = 10 * time.Millisecond
	do3 := newMemDNS("example.net")
	withMemDNS(t, map[string]*memDNS{"do1": do1, "do2": do2, "do3": do3})
	addAccount(t, m, dnsprov.DigitalOcean, "third", map[string]string{"token": "do3"})
	solver, _, err = m.dnsSolverFor(ctx, []string{"example.net"}, &memLog{})
	if err != nil {
		t.Fatal(err)
	}
	lg = &memLog{}
	cleanup, err := solver.Present(ctx, "_acme-challenge.example.net", "v3", lg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(lg.text(), "Could not find the name servers of example.net") {
		t.Errorf("log:\n%s", lg.text())
	}
	if got := do3.list("TXT", "_acme-challenge.example.net"); !slices.Equal(got, []string{"v3"}) {
		t.Errorf("records = %v", got)
	}
	cleanup()
	if left := do3.list("TXT", "_acme-challenge.example.net"); len(left) != 0 {
		t.Errorf("record left: %v", left)
	}
}

func TestDNSSolverFor(t *testing.T) {
	ctx := context.Background()
	m := newTestManager(t)
	if _, _, err := m.dnsSolverFor(ctx, []string{"example.com"}, &memLog{}); err == nil || !strings.Contains(err.Error(), "needs a DNS provider account") {
		t.Fatalf("no accounts: %v", err)
	}

	// One Cloudflare account, as before 0.27: its own solver, untouched.
	setCFToken(t, m, "cf-token")
	s, via, err := m.dnsSolverFor(ctx, []string{"example.com", "*.example.com"}, &memLog{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.(*cloudflare); !ok || via != "Cloudflare" {
		t.Fatalf("solver %T via %q", s, via)
	}

	// With more accounts, the longest zone wins: a.sub.example.com is in
	// sub.example.com (second account), b.example.com in example.com.
	parent := newMemDNS("example.com")
	child := newMemDNS("sub.example.com")
	withMemDNS(t, map[string]*memDNS{"p": parent, "c": child})
	setCFToken(t, m, "")
	addAccount(t, m, dnsprov.DigitalOcean, "parent", map[string]string{"token": "p"})
	addAccount(t, m, dnsprov.DigitalOcean, "child", map[string]string{"token": "c"})
	s, via, err = m.dnsSolverFor(ctx, []string{"b.example.com", "*.a.sub.example.com"}, &memLog{})
	if err != nil {
		t.Fatal(err)
	}
	ps := s.(*providerSolver)
	if ps.at["b.example.com"].zone.Name != "example.com" || ps.at["a.sub.example.com"].zone.Name != "sub.example.com" || via != "DigitalOcean (parent), DigitalOcean (child)" {
		t.Fatalf("at = %v, via %q", ps.at, via)
	}

	// A name in no zone: a clear error, naming the accounts that failed.
	addAccount(t, m, dnsprov.DigitalOcean, "refused", map[string]string{"token": "bad"})
	_, _, err = m.dnsSolverFor(ctx, []string{"example.com", "other.test"}, &memLog{})
	if err == nil || !strings.Contains(err.Error(), "no zone of the DNS provider accounts holds other.test") ||
		!strings.Contains(err.Error(), "DigitalOcean (refused)") || strings.Contains(err.Error(), "holds example.com") {
		t.Fatalf("err = %v", err)
	}
}

func TestCertificateTimeout(t *testing.T) {
	on, off := true, false
	plain := &store.Site{Domain: "example.com", Aliases: []string{"www.example.com"}}
	dns := &store.Site{Domain: "example.com", Aliases: []string{"www.example.com"}, SSLDNS: true}
	wild := &store.Site{Domain: "example.com", Aliases: []string{"*.example.com"}}
	for _, c := range []struct {
		site *store.Site
		opt  *bool
		want time.Duration
	}{
		{plain, nil, 10 * time.Minute},
		{plain, &on, 26 * time.Minute},
		{dns, nil, 26 * time.Minute},
		{dns, &off, 10 * time.Minute},
		{wild, &off, 26 * time.Minute}, // a wildcard needs DNS all the same
		{&store.Site{Domain: "example.com", SSLDNS: true, Aliases: []string{"a.example.com", "b.example.com", "c.example.com", "d.example.com", "e.example.com", "f.example.com", "g.example.com"}}, nil, time.Hour},
	} {
		if got := CertificateTimeout(c.site, IssueOptions{DNS: c.opt}); got != c.want {
			t.Errorf("%v %v: %v, want %v", c.site.Aliases, c.opt, got, c.want)
		}
	}
}

func TestSiteDNSProviders(t *testing.T) {
	ctx := context.Background()
	m := newTestManager(t)
	site := &store.Site{Domain: "example.com", Aliases: []string{"*.example.com", "shop.example.org", "other.test"}, SysUser: "example_com"}
	if err := m.store.CreateSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	if got, err := m.SiteDNSProviders(ctx, site.ID); err != nil || got.Configured || len(got.Names) != 0 {
		t.Fatalf("no accounts: %+v %v", got, err)
	}
	m, _, _, _ = dns01TestOn(t, m)
	got, err := m.SiteDNSProviders(ctx, site.ID)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, n := range got.Names {
		lines = append(lines, n.Name+" "+n.Zone+" "+n.Provider+" "+n.Account)
	}
	want := []string{
		"example.com example.com digitalocean DigitalOcean (first)",
		"*.example.com example.com digitalocean DigitalOcean (first)",
		"shop.example.org shop.example.org digitalocean DigitalOcean (second)",
		"other.test   ",
	}
	if !got.Configured || !slices.Equal(lines, want) {
		t.Errorf("names:\n%s", strings.Join(lines, "\n"))
	}
	if len(got.Failed) != 1 || got.Failed[0].Name != "DigitalOcean (refused)" || got.Failed[0].Code != "dns_provider_auth" {
		t.Errorf("failed = %+v", got.Failed)
	}
	if _, err := m.SiteDNSProviders(ctx, 999); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("missing site: %v", err)
	}
}

// While the records wait to reach the name servers, the operations lock is
// free: other websites' operations go on, and only a second request for the
// same website is kept out. Afterwards the website is read again: one that
// was deleted or got other names meanwhile gets no certificate. The records
// are removed in every case.
func TestDNS01ReleasesLock(t *testing.T) {
	ctx := context.Background()
	m, do1, do2, _ := dns01Test(t)
	acme := newFakeACME(t, func(name string) []string { return append(do1.list("TXT", name), do2.list("TXT", name)...) })
	m.acmeDirectory = acme.url("/dir")
	newSite := func(domain string, aliases ...string) *store.Site {
		t.Helper()
		s := &store.Site{Domain: domain, Aliases: aliases, SysUser: strings.ReplaceAll(domain, ".", "_"), SSLDNS: true}
		if err := m.store.CreateSite(ctx, s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	site := newSite("example.com", "*.example.com")
	other := newSite("other.test")

	// run validates site's certificate as IssueCertificate does (ops held,
	// the website marked), and calls during once the first record waits.
	inner := lookupTXT
	run := func(ctx context.Context, renewal bool, during func()) (*store.Site, *x509.Certificate, error) {
		t.Helper()
		var once sync.Once
		lookupTXT = func(c context.Context, server, name string) ([]string, error) {
			once.Do(during)
			return inner(c, server, name)
		}
		defer func() { lookupTXT = inner }()
		m.ops.Lock()
		defer m.ops.Unlock()
		if !m.certStart(site.ID) {
			t.Fatal("website already marked")
		}
		defer m.certDone(site.ID)
		cur, _, _, leaf, err := m.validateDNS(ctx, site, &memLog{}, renewal)
		if left := do1.list("TXT", "_acme-challenge.example.com"); len(left) != 0 {
			t.Errorf("records left: %v", left)
		}
		return cur, leaf, err
	}
	// within fails the test if fn does not return within two seconds, as
	// it would not while the operations lock is held.
	within := func(what string, fn func()) {
		t.Helper()
		done := make(chan struct{})
		go func() { fn(); close(done) }()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("%s waited for the certificate", what)
		}
	}

	cur, leaf, err := run(ctx, false, func() {
		within("another website's operation", func() {
			if err := m.tryLock(); err != nil {
				t.Errorf("tryLock: %v", err)
				return
			}
			m.ops.Unlock()
			m.recordCustomReminder(ctx, other.ID) // takes ops
		})
		if !m.CertificateBusy(site.ID) || m.CertificateBusy(other.ID) {
			t.Error("the website is not marked, or the other one is")
		}
		if err := m.renew(ctx, site.ID); !errors.Is(err, errCertSkipped) {
			t.Errorf("renewal during the request: %v", err)
		}
	})
	if err != nil || cur.ID != site.ID || !slices.Equal(leaf.DNSNames, []string{"example.com", "*.example.com"}) {
		t.Fatalf("certificate: %v %v", err, leaf)
	}
	if o, _ := m.store.SiteByID(ctx, other.ID); o.SSLAttemptAt.IsZero() {
		t.Error("the other website's operation did not happen")
	}
	if m.CertificateBusy(site.ID) {
		t.Error("still marked")
	}

	// The website's names change meanwhile.
	_, _, err = run(ctx, false, func() {
		within("changing the names", func() {
			s, _ := m.store.SiteByID(ctx, site.ID)
			s.Aliases = []string{"www.example.com"}
			m.ops.Lock()
			defer m.ops.Unlock()
			m.store.UpdateSite(ctx, s)
		})
	})
	if err == nil || !strings.Contains(err.Error(), "the names of example.com changed") {
		t.Fatalf("names changed: %v", err)
	}

	// Cancelled while waiting (the job's Cancel button): an error, and ops
	// is held again for the caller to release.
	cctx, cancel := context.WithCancel(ctx)
	_, _, err = run(cctx, false, cancel)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}

	// Deleted meanwhile: an error for a request, a skip for a renewal.
	if err := m.store.DeleteSite(ctx, site.ID); err != nil {
		t.Fatal(err)
	}
	for _, renewal := range []bool{false, true} {
		site = newSite("example.com", "www.example.com")
		_, _, err = run(ctx, renewal, func() {
			within("deleting the website", func() {
				m.ops.Lock()
				defer m.ops.Unlock()
				m.store.DeleteSite(ctx, site.ID)
			})
		})
		if renewal && !errors.Is(err, errCertSkipped) || !renewal && (err == nil || !strings.Contains(err.Error(), "example.com was deleted")) {
			t.Fatalf("deleted (renewal %v): %v", renewal, err)
		}
	}
}

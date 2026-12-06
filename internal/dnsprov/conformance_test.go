package dnsprov

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// conformance checks the contract every provider keeps, against a fake of
// its API built from the provider's documentation. The fake starts with the
// zone example.com and no records in it (other zones may exist); good has
// working credentials, bad credentials the fake refuses, whose secret is
// badSecret.
func conformance(t *testing.T, good, bad Provider, badSecret string) {
	t.Helper()
	ctx := context.Background()

	err := bad.Verify(ctx)
	if !IsKind(err, ErrAuth) && !IsKind(err, ErrDenied) {
		t.Fatalf("bad credentials: %v", err)
	}
	if badSecret != "" && strings.Contains(err.Error(), badSecret) {
		t.Fatalf("the secret is in the error: %v", err)
	}
	if err := good.Verify(ctx); err != nil {
		t.Fatalf("verify: %v", err)
	}
	zones, err := good.Zones(ctx)
	if err != nil {
		t.Fatalf("zones: %v", err)
	}
	i := slices.IndexFunc(zones, func(z Zone) bool { return z.Name == "example.com" })
	if i < 0 {
		t.Fatalf("zones %+v", zones)
	}
	z := zones[i]
	if !ZoneIDRe.MatchString(z.ID) {
		t.Fatalf("zone id %q", z.ID)
	}

	list := func(name string) []string {
		t.Helper()
		recs, more, err := good.Records(ctx, z, name)
		if err != nil {
			t.Fatalf("records %q: %v", name, err)
		}
		if more {
			t.Fatalf("records %q: more", name)
		}
		var out []string
		for _, r := range recs {
			if !RecordIDRe.MatchString(r.ID) {
				t.Fatalf("record id %q of %+v", r.ID, r)
			}
			if name != "" && r.Name != name {
				t.Fatalf("asked for %s, got %+v", name, r)
			}
			if r.Type == "SOA" || r.Type == "NS" {
				continue
			}
			s := r.Type + " " + r.Name + " " + r.Content
			if r.Type == "TXT" {
				s = r.Type + " " + r.Name + " " + TXTText(r.Content)
			}
			if r.Priority != nil {
				s += " prio=" + itoa(*r.Priority)
			}
			if r.Data != nil {
				s += " caa=" + itoa(r.Data.Flags) + "/" + r.Data.Tag + "/" + r.Data.Value
			}
			out = append(out, s)
		}
		sort.Strings(out)
		return out
	}
	want := func(name string, exp ...string) {
		t.Helper()
		sort.Strings(exp)
		if got := list(name); strings.Join(got, "\n") != strings.Join(exp, "\n") {
			t.Fatalf("records of %q:\n%s\nwant\n%s", name, strings.Join(got, "\n"), strings.Join(exp, "\n"))
		}
	}
	create := func(s Spec) *Record {
		t.Helper()
		r, err := good.Create(ctx, z, s)
		if err != nil {
			t.Fatalf("create %+v: %v", s, err)
		}
		if r == nil || !RecordIDRe.MatchString(r.ID) || r.Name != s.Name || r.Type != s.Type {
			t.Fatalf("created %+v from %+v", r, s)
		}
		return r
	}
	del := func(r *Record) {
		t.Helper()
		if err := good.Delete(ctx, z, *r); err != nil {
			t.Fatalf("delete %+v: %v", r, err)
		}
	}

	// A record, changed.
	a := create(Spec{Type: "A", Name: "www.example.com", Content: "203.0.113.10", TTL: 600})
	want("www.example.com", "A www.example.com 203.0.113.10")
	recs, _, _ := good.Records(ctx, z, "www.example.com")
	a2, err := good.Update(ctx, z, recs[0], Spec{Type: "A", Name: "www.example.com", Content: "203.0.113.11", TTL: 1})
	if err != nil || a2.Content != "203.0.113.11" {
		t.Fatalf("update: %+v %v", a2, err)
	}
	want("www.example.com", "A www.example.com 203.0.113.11")
	_ = a

	// Two TXT records of one name, as DNS-01 makes for example.com and
	// *.example.com: deleting one keeps the other.
	t1 := create(Spec{Type: "TXT", Name: "_acme-challenge.example.com", Content: "token-one_-AZ09", TTL: 120})
	t2 := create(Spec{Type: "TXT", Name: "_acme-challenge.example.com", Content: "token-two", TTL: 120})
	want("_acme-challenge.example.com", "TXT _acme-challenge.example.com token-one_-AZ09", "TXT _acme-challenge.example.com token-two")
	del(t1)
	want("_acme-challenge.example.com", "TXT _acme-challenge.example.com token-two")
	del(t2)
	want("_acme-challenge.example.com")

	// The e-mail helper's records.
	create(Spec{Type: "MX", Name: "example.com", Content: "mail.example.net", Priority: 10, TTL: 1})
	create(Spec{Type: "TXT", Name: "example.com", Content: "v=spf1 include:_spf.google.com ~all", TTL: 1})
	long := strings.Repeat("k", 300)
	create(Spec{Type: "TXT", Name: "google._domainkey.example.com", Content: "v=DKIM1; p=" + long, TTL: 1})
	create(Spec{Type: "CNAME", Name: "blog.example.com", Content: "example.com", TTL: 1})
	want("example.com", "MX example.com mail.example.net prio=10", "TXT example.com v=spf1 include:_spf.google.com ~all")
	want("google._domainkey.example.com", "TXT google._domainkey.example.com v=DKIM1; p="+long)
	want("blog.example.com", "CNAME blog.example.com example.com")

	// MX: another priority and host.
	recs, _, _ = good.Records(ctx, z, "example.com")
	mx := recs[slices.IndexFunc(recs, func(r Record) bool { return r.Type == "MX" })]
	if _, err := good.Update(ctx, z, mx, Spec{Type: "MX", Name: "example.com", Content: "smtp.google.com", Priority: 1, TTL: 1}); err != nil {
		t.Fatal(err)
	}
	want("example.com", "MX example.com smtp.google.com prio=1", "TXT example.com v=spf1 include:_spf.google.com ~all")

	// CAA.
	create(Spec{Type: "CAA", Name: "example.com", Data: &CAAData{Flags: 0, Tag: "issue", Value: "letsencrypt.org"}, TTL: 1})
	want("example.com", "CAA example.com 0 issue \"letsencrypt.org\" caa=0/issue/letsencrypt.org",
		"MX example.com smtp.google.com prio=1", "TXT example.com v=spf1 include:_spf.google.com ~all")

	// Everything, with full names; then empty again.
	all, more, err := good.Records(ctx, z, "")
	if err != nil || more {
		t.Fatalf("all: %v %v", more, err)
	}
	n := 0
	for _, r := range all {
		if r.Type == "SOA" || r.Type == "NS" {
			continue
		}
		if !strings.HasSuffix(r.Name, "example.com") {
			t.Fatalf("name %q", r.Name)
		}
		n++
		r := r
		del(&r)
	}
	if n != 6 { // A, MX, SPF, DKIM, CNAME, CAA
		t.Fatalf("%d records", n)
	}
	want("")
}

func itoa(n int) string { return strconv.Itoa(n) }

// why returns why a provider refused, as its answer says ("" if not).
func why(err error) Why {
	var e *Error
	if errors.As(err, &e) {
		return e.Why
	}
	return ""
}

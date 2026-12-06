package rdap

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// The fixtures in testdata are real answers, fetched once on 6 December
// 2026: dns.json is a few services of IANA's bootstrap file, the others the
// registries' answers about example.com (Verisign), wikipedia.org (Public
// Interest Registry), bbc.co.uk (Nominet) and google.dev (Google).

func fixture(t *testing.T, name string) *os.File {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func TestParseBootstrap(t *testing.T) {
	b, err := ParseBootstrap(fixture(t, "dns.json"))
	if err != nil {
		t.Fatal(err)
	}
	if b.Published.IsZero() {
		t.Error("no publication date")
	}
	for domain, want := range map[string]string{
		"example.com":   "https://rdap.verisign.com/com/v1/",
		"wikipedia.org": "https://rdap.publicinterestregistry.org/rdap/",
		"bbc.co.uk":     "https://rdap.nominet.uk/uk/",
		"google.dev":    "https://pubapi.registry.google/rdap/",
		"Example.COM":   "https://rdap.verisign.com/com/v1/",
	} {
		if got, err := b.Server(domain); err != nil || got != want {
			t.Errorf("%s: %q, %v; want %q", domain, got, err, want)
		}
	}
	for _, domain := range []string{"nefo.io", "example.vn", "localhost", ""} {
		if _, err := b.Server(domain); !errors.Is(err, ErrNoRDAP) {
			t.Errorf("%s: %v, want ErrNoRDAP", domain, err)
		}
	}
	var nilBoot *Bootstrap
	if _, err := nilBoot.Server("example.com"); !errors.Is(err, ErrNoRDAP) {
		t.Error("no bootstrap: not ErrNoRDAP")
	}
}

func TestParseBootstrapKeepsHTTPSOnly(t *testing.T) {
	b, err := ParseBootstrap(strings.NewReader(`{"publication":"2026-12-02T20:00:03Z","services":[
		[["aaa","BBB."],["http://rdap.example/","https://rdap.example/x"]],
		[["ccc"],["http://only-http.example/"]],
		[["ddd"],["https://user:pw@rdap.example/"]],
		[["e/f","g h",""],["https://rdap.example/"]],
		[["short"]]]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Servers) != 2 || b.Servers["aaa"] != "https://rdap.example/x/" || b.Servers["bbb"] != "https://rdap.example/x/" {
		t.Errorf("servers: %v", b.Servers)
	}
	if _, err := ParseBootstrap(strings.NewReader(`{"services":[]}`)); err == nil {
		t.Error("an empty file: accepted")
	}
	if _, err := ParseBootstrap(strings.NewReader(`<html>`)); err == nil {
		t.Error("not JSON: accepted")
	}
}

func TestParseDomain(t *testing.T) {
	for _, c := range []struct {
		file, domain, expires string
	}{
		{"rdap-com.json", "example.com", "2027-08-13T04:00:00Z"},
		{"rdap-org.json", "wikipedia.org", "2027-01-13T00:12:14Z"},
		{"rdap-uk.json", "bbc.co.uk", "2034-12-13T03:49:48Z"},
		{"rdap-dev.json", "google.dev", "2027-06-13T22:30:20.594Z"},
	} {
		d, err := ParseDomain(fixture(t, c.file), c.domain)
		if err != nil {
			t.Errorf("%s: %v", c.file, err)
			continue
		}
		want, _ := time.Parse(time.RFC3339Nano, c.expires)
		if !d.Expires.Equal(want) || len(d.Status) == 0 {
			t.Errorf("%s: %+v, want expiry %v", c.file, d, want)
		}
	}
	// The answer must be about the domain asked for.
	if _, err := ParseDomain(fixture(t, "rdap-com.json"), "example.net"); err == nil {
		t.Error("answer about another domain: accepted")
	}
	for _, body := range []string{
		`{"objectClassName":"entity","ldhName":"example.com"}`,
		`[1,2]`,
		`{"objectClassName":"domain","ldhName":"example.com","events":[{"eventAction":"expiration","eventDate":"soon"}]}`,
		`{"objectClassName":"domain","ldhName":"example.com","events":[{"eventAction":"expiration","eventDate":"0001-01-01T00:00:00Z"}]}`,
	} {
		if _, err := ParseDomain(strings.NewReader(body), "example.com"); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
	if _, err := ParseDomain(strings.NewReader(`{"objectClassName":"domain","ldhName":"EXAMPLE.COM.","events":[{"eventAction":"registration","eventDate":"2020-01-01T00:00:00Z"}]}`), "example.com"); !errors.Is(err, ErrNoDate) {
		t.Errorf("no expiration event: %v", err)
	}
	// A date without a time zone, which some registries send, is UTC.
	d, err := ParseDomain(strings.NewReader(`{"objectClassName":"domain","ldhName":"example.com","events":[{"eventAction":"expiration","eventDate":"2027-03-01T10:00:00"}]}`), "example.com")
	if err != nil || !d.Expires.Equal(time.Date(2027, 3, 1, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("date without zone: %+v %v", d, err)
	}
}

func TestClient(t *testing.T) {
	big := strings.Repeat(" ", maxAnswer+10) + "{}"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") == "" || !strings.HasPrefix(r.Header.Get("User-Agent"), "Nefo-RDAP/") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/dns.json":
			http.ServeFile(w, r, "testdata/dns.json")
		case "/rdap/domain/example.com":
			http.ServeFile(w, r, "testdata/rdap-com.json")
		case "/rdap/domain/big.com":
			w.Write([]byte(big))
		case "/rdap/domain/broken.com":
			w.WriteHeader(http.StatusInternalServerError)
		case "/rdap/domain/slow.com":
			time.Sleep(300 * time.Millisecond)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	old := bootstrapURL
	bootstrapURL = srv.URL + "/dns.json"
	defer func() { bootstrapURL = old }()
	c := &Client{HTTP: srv.Client(), Timeout: 200 * time.Millisecond}
	ctx := context.Background()
	b, err := c.FetchBootstrap(ctx)
	if err != nil || b.Servers["com"] == "" {
		t.Fatalf("bootstrap: %v %v", b, err)
	}
	base := srv.URL + "/rdap/"
	d, err := c.Lookup(ctx, base, "example.com")
	if err != nil || d.Expires.Year() != 2027 {
		t.Errorf("lookup: %+v %v", d, err)
	}
	if _, err := c.Lookup(ctx, base, "unknown.com"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
	for _, name := range []string{"big.com", "broken.com", "slow.com", "a/b.com", "a?.com", ""} {
		if _, err := c.Lookup(ctx, base, name); err == nil {
			t.Errorf("%q: no error", name)
		}
	}
}

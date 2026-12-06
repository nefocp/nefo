// Package rdap looks up the registration expiry of a domain with RDAP, the
// Registration Data Access Protocol (RFC 9083, 9224): IANA's bootstrap
// file says which registry's RDAP server answers for each top-level
// domain, and that server's answer about the domain lists its expiration
// event. Registries without RDAP (several country domains, such as .io or
// .vn at the end of 2026) are reported as such: there is no WHOIS
// fallback, whose answers have no common format.
package rdap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// bootstrapURL is IANA's bootstrap file for domain names. Tests replace it.
var bootstrapURL = "https://data.iana.org/rdap/dns.json"

// Limits of what is read from the network.
const (
	maxBootstrap = 1 << 20   // bytes of the bootstrap file (about 70 KB in 2026)
	maxAnswer    = 256 << 10 // bytes of a registry's answer (2 to 12 KB usually)
	maxDomain    = 253
	userAgent    = "Nefo-RDAP/1.0"
)

var (
	// ErrNoRDAP: the domain's registry has no RDAP server in the bootstrap file.
	ErrNoRDAP = errors.New("this domain's registry has no RDAP service")
	// ErrNotFound: the registry does not know the domain (HTTP 404).
	ErrNotFound = errors.New("the registry does not know this domain")
	// ErrNoDate: the registry answered without an expiration event.
	ErrNoDate = errors.New("the registry's answer has no expiry date")
)

// Bootstrap maps top-level domains to the base address of their registry's
// RDAP server.
type Bootstrap struct {
	Published time.Time         `json:"published"`
	Servers   map[string]string `json:"servers"` // "com" → "https://rdap.verisign.com/com/v1/"
}

// ParseBootstrap reads IANA's dns.json: {"services": [[["com", "net"],
// ["https://…/"]], …]}. Only https:// servers are kept (the first one of
// each entry), with a "/" at the end.
func ParseBootstrap(r io.Reader) (*Bootstrap, error) {
	var raw struct {
		Publication string       `json:"publication"`
		Services    [][][]string `json:"services"`
	}
	if err := json.NewDecoder(io.LimitReader(r, maxBootstrap)).Decode(&raw); err != nil {
		return nil, fmt.Errorf("read the RDAP bootstrap file: %w", err)
	}
	b := &Bootstrap{Servers: map[string]string{}}
	b.Published, _ = time.Parse(time.RFC3339, raw.Publication)
	for _, svc := range raw.Services {
		if len(svc) < 2 {
			continue
		}
		base := ""
		for _, u := range svc[1] {
			if p, err := url.Parse(u); err == nil && p.Scheme == "https" && p.Host != "" && p.User == nil &&
				p.RawQuery == "" && p.Fragment == "" && len(u) <= 512 {
				base = strings.TrimSuffix(u, "/") + "/"
				break
			}
		}
		if base == "" {
			continue
		}
		for _, tld := range svc[0] {
			tld = strings.ToLower(strings.Trim(tld, "."))
			if tld != "" && len(tld) <= 63 && !strings.ContainsAny(tld, "./ ") {
				b.Servers[tld] = base
			}
		}
	}
	if len(b.Servers) == 0 {
		return nil, errors.New("the RDAP bootstrap file lists no server")
	}
	return b, nil
}

// Server returns the RDAP base address for a domain, by its top-level
// domain, or ErrNoRDAP.
func (b *Bootstrap) Server(domain string) (string, error) {
	i := strings.LastIndexByte(domain, '.')
	if b == nil || i < 0 {
		return "", ErrNoRDAP
	}
	if s, ok := b.Servers[strings.ToLower(domain[i+1:])]; ok {
		return s, nil
	}
	return "", ErrNoRDAP
}

// Domain is what a registry said about a domain.
type Domain struct {
	Name    string    // as the registry wrote it
	Expires time.Time // the expiration event
	Status  []string  // "client transfer prohibited", "redemption period"…
}

// ParseDomain reads a registry's answer about domain: an RDAP domain object
// whose ldhName is domain, with an "expiration" event.
func ParseDomain(r io.Reader, domain string) (Domain, error) {
	var raw struct {
		ObjectClassName string   `json:"objectClassName"`
		LDHName         string   `json:"ldhName"`
		Status          []string `json:"status"`
		Events          []struct {
			Action string `json:"eventAction"`
			Date   string `json:"eventDate"`
		} `json:"events"`
	}
	if err := json.NewDecoder(io.LimitReader(r, maxAnswer)).Decode(&raw); err != nil {
		return Domain{}, fmt.Errorf("read the registry's answer: %w", err)
	}
	if raw.ObjectClassName != "domain" || !strings.EqualFold(strings.TrimSuffix(raw.LDHName, "."), domain) {
		return Domain{}, fmt.Errorf("the registry answered about %q, not %s", short(raw.LDHName), domain)
	}
	d := Domain{Name: raw.LDHName}
	for _, s := range raw.Status {
		if len(d.Status) < 20 {
			d.Status = append(d.Status, short(s))
		}
	}
	for _, e := range raw.Events {
		if e.Action != "expiration" {
			continue
		}
		t, err := parseDate(e.Date)
		if err != nil {
			return Domain{}, fmt.Errorf("the registry's expiry date %q: %w", short(e.Date), err)
		}
		d.Expires = t
		return d, nil
	}
	return d, ErrNoDate
}

// parseDate reads an RFC 3339 date, as RDAP requires, or one without a time
// zone (UTC), which some registries send.
func parseDate(s string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			if t.Year() < 1985 || t.Year() > 2200 {
				return time.Time{}, errors.New("out of range")
			}
			return t.UTC(), nil
		}
	}
	return time.Time{}, errors.New("not a date")
}

// short keeps a value from an answer printable and short, for messages.
func short(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 80 {
		return string(r[:79]) + "…"
	}
	return s
}

// Client fetches the bootstrap file and asks registries. HTTP must follow
// only https:// redirects and refuse local addresses (the panel gives it
// the webhooks' guarded dialer).
type Client struct {
	HTTP    *http.Client
	Timeout time.Duration // of each request; 15 seconds when 0
}

func (c *Client) get(ctx context.Context, u string, limit int64) ([]byte, int, error) {
	t := c.Timeout
	if t <= 0 {
		t = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, t)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/rdap+json, application/json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if int64(len(b)) > limit {
		return nil, resp.StatusCode, fmt.Errorf("the answer is larger than %d KB", limit>>10)
	}
	return b, resp.StatusCode, nil
}

// FetchBootstrap downloads IANA's bootstrap file.
func (c *Client) FetchBootstrap(ctx context.Context) (*Bootstrap, error) {
	b, code, err := c.get(ctx, bootstrapURL, maxBootstrap)
	if err != nil {
		return nil, fmt.Errorf("download the RDAP bootstrap file: %w", err)
	}
	if code != http.StatusOK {
		return nil, fmt.Errorf("download the RDAP bootstrap file: HTTP %d", code)
	}
	return ParseBootstrap(strings.NewReader(string(b)))
}

// Lookup asks the RDAP server at base about domain, a lower-case ASCII
// (punycode) name.
func (c *Client) Lookup(ctx context.Context, base, domain string) (Domain, error) {
	if domain == "" || len(domain) > maxDomain || strings.ContainsAny(domain, "/?#%@ \\") {
		return Domain{}, fmt.Errorf("not a domain name: %q", short(domain))
	}
	b, code, err := c.get(ctx, base+"domain/"+domain, maxAnswer)
	switch {
	case err != nil:
		return Domain{}, err
	case code == http.StatusNotFound:
		return Domain{}, ErrNotFound
	case code != http.StatusOK:
		return Domain{}, fmt.Errorf("the registry answered HTTP %d", code)
	}
	return ParseDomain(strings.NewReader(string(b)), domain)
}

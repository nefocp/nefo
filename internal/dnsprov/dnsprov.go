// Package dnsprov talks to the DNS hosting providers whose API the panel
// can use: their zones and records, for the DNS page, "point this website
// here", the e-mail helper and DNS-01 validation of certificates.
//
// Each provider implements Provider with plain net/http and encoding/json
// (or encoding/xml): no SDKs. What a provider answers is not trusted: the
// answers are size-limited, lists are paged up to MaxZones and MaxRecords,
// requests time out, redirects are never followed, and error texts never
// carry the credentials.
//
// Cloudflare's client lives in internal/hosting (cloudflare*.go), which
// adapts it to Provider; its metadata is here with the others.
package dnsprov

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

// Limits on what the panel reads from a provider.
const (
	MaxZones   = 1000
	MaxRecords = 5000 // records listed per zone; the DNS page says when there are more
	MaxTXT     = 2048 // the longest TXT content the panel writes
)

// Zone is a DNS zone (a domain) at a provider.
type Zone struct {
	// ID is the provider's handle of the zone: an identifier, a number or
	// the domain name itself. It only contains [A-Za-z0-9._-].
	ID     string
	Name   string // lower case, without the final dot
	Status string // "active", or the provider's word for a zone that does not answer yet
	Plan   string // optional
	// NameServers are the zone's name servers as the provider says, or
	// nil; DNS-01 then asks the DNS for them.
	NameServers []string
}

// CAAData is the content of a CAA record.
type CAAData struct {
	Flags int    `json:"flags"`
	Tag   string `json:"tag"`
	Value string `json:"value"`
}

// Record is one record of a zone, as the DNS page shows it.
type Record struct {
	// ID identifies the record at the provider. Providers that keep record
	// sets instead of records (Route 53, Hetzner, Gandi) make one up from
	// the name, type and content (see RRSetID).
	ID        string   `json:"id"`
	Type      string   `json:"type"`
	Name      string   `json:"name"` // the full name, without the final dot
	Content   string   `json:"content"`
	Proxied   bool     `json:"proxied"`
	Proxiable bool     `json:"proxiable"`
	TTL       int      `json:"ttl"` // 1 is "automatic" (Cloudflare)
	Priority  *int     `json:"priority,omitempty"`
	Data      *CAAData `json:"data,omitempty"` // CAA only
	Comment   string   `json:"comment,omitempty"`
}

// Spec is a record to create, or the new state of one, already checked by
// the panel (internal/hosting checkRecord).
type Spec struct {
	Type string // A, AAAA, CNAME, TXT, MX or CAA
	Name string // the full name in the zone, lower case, without the final dot
	// Content: an address for A and AAAA; a host name without the final
	// dot for CNAME and MX; for TXT the text as the administrator typed it,
	// plain or "quoted strings" (see TXTText and TXTQuoted); "" for CAA.
	Content  string
	TTL      int // seconds (60 to 86400), or 1 for the provider's default
	Priority int // MX
	Proxied  bool
	Data     *CAAData // CAA
}

// Provider is a DNS hosting provider's API, with one account's credentials.
type Provider interface {
	// Verify checks that the credentials work.
	Verify(ctx context.Context) error
	// Zones lists the zones the credentials can manage, at most MaxZones.
	Zones(ctx context.Context) ([]Zone, error)
	// Records lists a zone's records: all of them, or those of one full
	// name. At most MaxRecords; more reports that there are more.
	Records(ctx context.Context, z Zone, name string) (recs []Record, more bool, err error)
	// Create adds a record. A TXT record is added next to the others of
	// its name, never in their place.
	Create(ctx context.Context, z Zone, s Spec) (*Record, error)
	// Update changes the record old (from Records) to s; the type stays.
	Update(ctx context.Context, z Zone, old Record, s Spec) (*Record, error)
	// Delete removes the record old (from Records), and nothing else.
	Delete(ctx context.Context, z Zone, old Record) error
}

// ErrKind says why a provider refused a request.
type ErrKind int

const (
	ErrOther    ErrKind = iota
	ErrAuth             // the credentials are wrong, expired or deleted
	ErrDenied           // the credentials lack a permission, or the IP address is not allowed
	ErrNotFound         // the zone or record does not exist
)

// Why says more about a refusal, when the provider's answer tells, so
// that the panel can say what to change.
type Why string

const (
	WhyIP     Why = "ip"      // the provider does not accept requests from this server's address
	WhyAPIOff Why = "api_off" // API access is off for the account or the domain
)

// Error is a provider's refusal. Text is the provider's own message,
// shortened, never with the credentials.
type Error struct {
	Provider string // the provider's name, such as "DigitalOcean"
	Status   int    // the HTTP status, or 0
	Kind     ErrKind
	Why      Why // "" when the answer does not say
	Text     string
}

func (e *Error) Error() string { return e.Provider + " API: " + e.Text }

// IsKind reports whether err is a provider's refusal of this kind.
func IsKind(err error, k ErrKind) bool {
	var e *Error
	return errors.As(err, &e) && e.Kind == k
}

// Field is a credential a provider needs.
type Field struct {
	Key    string `json:"key"`    // such as "token" or "secret_access_key"
	Secret bool   `json:"secret"` // never shown again once saved
}

// Info describes a provider for the settings page and the DNS page.
type Info struct {
	Kind   string  `json:"kind"`
	Name   string  `json:"name"`
	Fields []Field `json:"fields"`
	// Features only some providers have.
	Proxy bool `json:"proxy"` // records can go through the provider's proxy (Cloudflare's orange cloud)
	Purge bool `json:"purge"` // the provider's cache can be purged
	// MinTTL is the shortest TTL the provider accepts; DefaultTTL the one
	// the panel sets for "automatic" (1 when the provider has its own
	// automatic TTL).
	MinTTL     int `json:"min_ttl"`
	DefaultTTL int `json:"default_ttl"`
	// Wait is how long DNS-01 waits for a new TXT record to appear on the
	// zone's name servers.
	Wait time.Duration `json:"-"`
	// TokenURL is where the administrator creates the credentials.
	TokenURL string `json:"token_url"`
	// New makes a client with the credentials (already checked against
	// Fields). Cloudflare's is nil here: internal/hosting makes it.
	New func(creds map[string]string) Provider `json:"-"`
}

// The providers' kinds, as stored with each account.
const (
	Cloudflare   = "cloudflare"
	DigitalOcean = "digitalocean"
	Hetzner      = "hetzner"
	Vultr        = "vultr"
	Linode       = "linode"
	Route53      = "route53"
	Porkbun      = "porkbun"
	Namecheap    = "namecheap"
	Gandi        = "gandi"
)

// providers is every provider the panel knows, in the order the settings
// page offers them. Each provider's file registers itself in init.
var providers = []*Info{
	{Kind: Cloudflare, Name: "Cloudflare", Fields: []Field{{Key: "token", Secret: true}}, Proxy: true, Purge: true,
		MinTTL: 60, DefaultTTL: 1, Wait: 3 * time.Minute, TokenURL: "https://dash.cloudflare.com/profile/api-tokens"},
}

// register adds a provider; the files of the providers call it from init.
func register(i *Info) {
	if i.Wait == 0 {
		i.Wait = 3 * time.Minute
	}
	providers = append(providers, i)
	slices.SortStableFunc(providers, func(a, b *Info) int { return order(a.Kind) - order(b.Kind) })
}

// order is the place of a provider on the settings page.
func order(kind string) int {
	return slices.Index([]string{Cloudflare, DigitalOcean, Hetzner, Vultr, Linode, Route53, Porkbun, Namecheap, Gandi}, kind)
}

// Providers returns every provider the panel knows.
func Providers() []*Info { return providers }

// Lookup returns a provider's description, or nil.
func Lookup(kind string) *Info {
	for _, p := range providers {
		if p.Kind == kind {
			return p
		}
	}
	return nil
}

// CheckCredentials trims the credentials and checks that every field the
// provider needs is there, and nothing else: each at most 512 characters of
// printable ASCII without spaces. It returns the cleaned credentials, or
// the key of the first field that is wrong.
func CheckCredentials(info *Info, in map[string]string) (map[string]string, string) {
	out := map[string]string{}
	for _, f := range info.Fields {
		v := strings.TrimSpace(in[f.Key])
		if v == "" || len(v) > 512 {
			return nil, f.Key
		}
		for i := 0; i < len(v); i++ {
			if v[i] <= ' ' || v[i] >= 0x7f {
				return nil, f.Key
			}
		}
		out[f.Key] = v
	}
	for k := range in {
		if !slices.ContainsFunc(info.Fields, func(f Field) bool { return f.Key == k }) {
			return nil, k
		}
	}
	return out, ""
}

// Hint is the end of a secret, for the settings page: "…abcd".
func Hint(secret string) string {
	if len(secret) <= 8 {
		return "…"
	}
	return "…" + secret[len(secret)-4:]
}

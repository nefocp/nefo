package dnsprov

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Helpers for names and contents, shared by the providers.

// ZoneIDRe matches the zone handles the panel accepts from a provider (and
// in URLs): identifiers, numbers and domain names.
var ZoneIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,254}$`)

// RecordIDRe matches the record identifiers the panel accepts.
var RecordIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,99}$`)

// Fqdn lower-cases a name and drops the final dot.
func Fqdn(s string) string { return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".") }

// Relative returns name relative to zone: "@" for the zone itself, "www"
// for www.example.com.
func Relative(name, zone string) string {
	name, zone = Fqdn(name), Fqdn(zone)
	if name == zone {
		return "@"
	}
	return strings.TrimSuffix(name, "."+zone)
}

// Absolute turns a name that a provider gave relative to zone ("@", "",
// "www") into the full name. A name that ends with a dot, or already ends
// with the zone, is taken as it is.
func Absolute(name, zone string) string {
	zone = Fqdn(zone)
	n := strings.ToLower(strings.TrimSpace(name))
	switch {
	case n == "" || n == "@":
		return zone
	case strings.HasSuffix(n, "."):
		return strings.TrimSuffix(n, ".")
	case n == zone || strings.HasSuffix(n, "."+zone):
		return n
	}
	return n + "." + zone
}

// TXTText is a TXT record's text as a resolver reads it: its "quoted"
// strings joined, or the content itself when it has no quotes.
func TXTText(content string) string {
	s := strings.TrimSpace(content)
	if !strings.HasPrefix(s, `"`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '"' {
			continue
		}
		for i++; i < len(s) && s[i] != '"'; i++ {
			if s[i] == '\\' && i+1 < len(s) {
				i++
			}
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// TXTQuoted is a TXT content in zone-file form: content that is already
// "quoted strings" stays as it is; plain text is cut into strings of at
// most 255 bytes, each quoted, with " and \ escaped.
func TXTQuoted(content string) string {
	s := strings.TrimSpace(content)
	if strings.HasPrefix(s, `"`) {
		return s
	}
	var parts []string
	for len(s) > 0 || len(parts) == 0 {
		n := min(255, len(s))
		// Escapes count as one byte of the string; cut on a character
		// boundary.
		for n < len(s) && n > 0 && s[n]&0xc0 == 0x80 {
			n--
		}
		if n == 0 {
			n = min(255, len(s)) // not UTF-8: cut anywhere
		}
		chunk := s[:n]
		s = s[n:]
		chunk = strings.ReplaceAll(chunk, `\`, `\\`)
		chunk = strings.ReplaceAll(chunk, `"`, `\"`)
		parts = append(parts, `"`+chunk+`"`)
	}
	return strings.Join(parts, " ")
}

// RRSetID makes up a record's ID for providers that keep record sets
// (Route 53, Hetzner, Gandi): the same name, type and content give the
// same ID.
func RRSetID(name, typ, content string) string {
	sum := sha256.Sum256([]byte(Fqdn(name) + "\x00" + strings.ToUpper(typ) + "\x00" + content))
	return hex.EncodeToString(sum[:16])
}

// ZoneValue is a record's value in zone-file form, as record-set APIs take
// it: "203.0.113.10", "mail.example.com.", "10 mail.example.com.",
// "\"v=spf1 -all\"", "0 issue \"letsencrypt.org\"".
func ZoneValue(s Spec) string {
	switch s.Type {
	case "CNAME":
		return Fqdn(s.Content) + "."
	case "MX":
		return fmt.Sprintf("%d %s.", s.Priority, Fqdn(s.Content))
	case "TXT":
		return TXTQuoted(s.Content)
	case "CAA":
		if s.Data != nil {
			return fmt.Sprintf("%d %s %q", s.Data.Flags, s.Data.Tag, s.Data.Value)
		}
	}
	return s.Content
}

// ParseZoneValue turns a value in zone-file form into a record of the
// name and type (without ID and TTL). A value it cannot read is kept as
// the content.
func ParseZoneValue(name, typ, value string) Record {
	r := Record{Type: strings.ToUpper(typ), Name: Fqdn(name), Content: strings.TrimSpace(value)}
	switch r.Type {
	case "CNAME", "NS", "PTR":
		r.Content = Fqdn(r.Content)
	case "MX":
		f := strings.Fields(r.Content)
		if len(f) == 2 {
			if p, err := strconv.Atoi(f[0]); err == nil && p >= 0 && p <= 65535 {
				r.Priority = &p
				r.Content = Fqdn(f[1])
			}
		}
	case "TXT", "SPF":
		r.Content = TXTText(r.Content)
	case "CAA":
		f := strings.SplitN(r.Content, " ", 3)
		if len(f) == 3 {
			if fl, err := strconv.Atoi(f[0]); err == nil {
				v := f[2]
				if uq, err := strconv.Unquote(v); err == nil {
					v = uq
				} else {
					v = strings.Trim(v, `"`)
				}
				r.Data = &CAAData{Flags: fl, Tag: strings.ToLower(f[1]), Value: v}
				r.Content = fmt.Sprintf("%d %s %q", fl, r.Data.Tag, v)
			}
		}
	}
	return r
}

// CAAContent is a CAA record's content as the DNS page shows it.
func CAAContent(d CAAData) string { return fmt.Sprintf("%d %s %q", d.Flags, d.Tag, d.Value) }

// SameContent reports whether a record has the content of the spec.
func SameContent(r Record, s Spec) bool {
	if r.Type != s.Type {
		return false
	}
	switch s.Type {
	case "TXT":
		return TXTText(r.Content) == TXTText(s.Content)
	case "MX":
		return Fqdn(r.Content) == Fqdn(s.Content) && r.Priority != nil && *r.Priority == s.Priority
	case "CNAME":
		return Fqdn(r.Content) == Fqdn(s.Content)
	case "CAA":
		return r.Data != nil && s.Data != nil && *r.Data == *s.Data
	}
	return strings.EqualFold(r.Content, s.Content)
}

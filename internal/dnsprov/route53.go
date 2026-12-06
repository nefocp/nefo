package dnsprov

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/sigv4"
)

// Amazon Route 53, REST API 2013-04-01 (XML), signed with AWS Signature
// Version 4 (region us-east-1, service route53).
// Docs: https://docs.aws.amazon.com/Route53/latest/APIReference/API_ListHostedZones.html ,
// https://docs.aws.amazon.com/Route53/latest/APIReference/API_ListResourceRecordSets.html ,
// https://docs.aws.amazon.com/Route53/latest/APIReference/API_ChangeResourceRecordSets.html ,
// https://docs.aws.amazon.com/Route53/latest/APIReference/API_GetHostedZone.html ,
// https://docs.aws.amazon.com/Route53/latest/APIReference/CommonErrors.html ,
// https://docs.aws.amazon.com/Route53/latest/DeveloperGuide/api-requests-rest-responses.html ,
// https://docs.aws.amazon.com/Route53/latest/DeveloperGuide/DomainNameFormat.html ,
// https://docs.aws.amazon.com/Route53/latest/DeveloperGuide/ResourceRecordTypes.html
//   - GET /hostedzone?marker=&maxitems= (at most 100) → <ListHostedZonesResponse>
//     <HostedZones><HostedZone><Id>/hostedzone/Z…</Id><Name>example.com.</Name>
//     <Config><PrivateZone>false</PrivateZone></Config>…, <IsTruncated>,
//     <NextMarker> (the ID of the next page's first zone).
//   - GET /hostedzone/{id}/rrset?name=&type=&identifier=&maxitems= (at most
//     300): name, type and identifier say where the list STARTS (sets are
//     sorted by name with the labels reversed, then by type); they are no
//     filter. <IsTruncated>, <NextRecordName>, <NextRecordType>,
//     <NextRecordIdentifier>.
//   - POST /hostedzone/{id}/rrset/ <ChangeResourceRecordSetsRequest> with
//     CREATE, UPSERT or DELETE changes; a DELETE must give the set exactly as
//     it is. The answer's <ChangeInfo> is PENDING until every Route 53 name
//     server has the change ("generally within 60 seconds", then INSYNC).
//     The panel does not wait for INSYNC (GetChange): DNS-01 waits until the
//     zone's name servers answer with the new TXT record.
//   - Names come back with \ooo (octal) escapes for every character other
//     than a-z, 0-9, - and _ (\052 is *). TXT values are "quoted" strings of
//     at most 255 bytes, \" for a quote, \ooo for bytes outside printable
//     ASCII.
//   - Errors: <ErrorResponse><Error><Type/><Code/><Message/></Error>
//     <RequestId/></ErrorResponse>, or <InvalidChangeBatch><Messages>
//     <Message/>…; InvalidClientTokenId and SignatureDoesNotMatch (403) for
//     wrong keys, AccessDenied (403) for a missing IAM permission,
//     NoSuchHostedZone (404).
//
// Alias sets, sets with a routing policy (a SetIdentifier: weighted, latency,
// geolocation, failover, multivalue, IP-based), a health check or a traffic
// policy are listed read-only, with a type such as "A (ALIAS)" or
// "A (WEIGHTED)" that the panel does not edit, and are never written: a new
// set is made with CREATE, which Route 53 refuses when such a set has the
// name and type, and only plain sets are changed (UPSERT) or deleted.

// route53API is the API's base URL; tests point it at a fake server.
var route53API = "https://route53.amazonaws.com/2013-04-01"

// r53XMLNS is the namespace of Route 53's XML documents.
const r53XMLNS = "https://route53.amazonaws.com/doc/2013-04-01/"

func init() {
	register(&Info{Kind: Route53, Name: "Amazon Route 53",
		Fields: []Field{{Key: "access_key_id"}, {Key: "secret_access_key", Secret: true}},
		// Route 53 takes TTLs from 0; 60 is the panel's shortest. 300 is the
		// console's default.
		MinTTL: 60, DefaultTTL: 300,
		// Changes reach every Route 53 name server "generally within 60
		// seconds".
		Wait:     3 * time.Minute,
		TokenURL: "https://console.aws.amazon.com/iam/home#/users",
		New:      func(c map[string]string) Provider { return newRoute53(c["access_key_id"], c["secret_access_key"]) }})
}

type route53 struct{ api *api }

func newRoute53(keyID, secret string) Provider {
	r := &route53{api: &api{
		name: "Amazon Route 53",
		base: route53API,
		auth: func(req *http.Request, body []byte) {
			req.Header.Set("Accept", "application/xml")
			sum := sha256.Sum256(body)
			sigv4.Sign(req, keyID, secret, "us-east-1", "route53", hex.EncodeToString(sum[:]), time.Now())
		},
		errText: func(_ int, body []byte) string {
			code, msg := r53Error(body)
			if code != "" && msg != "" {
				return code + ": " + msg
			}
			return code + msg
		},
		secrets: []string{secret},
	}}
	return &rrsetProvider{api: r, name: r.api.name, defaultTTL: 300, minTTL: 60}
}

// r53Kinds are the error codes whose kind the HTTP status does not say.
var r53Kinds = map[string]ErrKind{
	"InvalidClientTokenId":        ErrAuth,
	"SignatureDoesNotMatch":       ErrAuth,
	"IncompleteSignature":         ErrAuth,
	"UnrecognizedClientException": ErrAuth,
	"InvalidSignatureException":   ErrAuth,
	"ExpiredToken":                ErrAuth,
	"ExpiredTokenException":       ErrAuth,
	"AuthFailure":                 ErrAuth,
	"AccessDenied":                ErrDenied,
	"AccessDeniedException":       ErrDenied,
	"NotAuthorized":               ErrDenied,
	"OptInRequired":               ErrDenied,
	"NoSuchHostedZone":            ErrNotFound,
	"HostedZoneNotFound":          ErrNotFound,
}

// r53Error reads the code and message of an error answer.
func r53Error(body []byte) (code, msg string) {
	var e struct {
		XMLName xml.Name
		Code    string `xml:"Code"`
		Message string `xml:"Message"`
		Error   struct {
			Code    string `xml:"Code"`
			Message string `xml:"Message"`
		} `xml:"Error"`
		Messages []string `xml:"Messages>Message"`
	}
	if xml.Unmarshal(body, &e) != nil {
		return "", ""
	}
	code, msg = e.Error.Code, e.Error.Message
	if code == "" && msg == "" {
		code, msg = e.Code, e.Message
	}
	if len(e.Messages) > 0 {
		var m []string
		for _, s := range e.Messages {
			if s = strings.TrimSpace(s); s != "" {
				m = append(m, s)
			}
		}
		msg = strings.Join(m, "; ")
	}
	if code == "" && msg != "" && e.XMLName.Local != "ErrorResponse" && e.XMLName.Local != "Error" {
		code = e.XMLName.Local // <InvalidChangeBatch>
	}
	return strings.TrimSpace(code), strings.TrimSpace(msg)
}

// call sends a request with an XML body (in, unless nil) and decodes the
// XML answer into out (unless nil).
func (r *route53) call(ctx context.Context, method, path string, in, out any) error {
	var body []byte
	if in != nil {
		b, err := xml.Marshal(in)
		if err != nil {
			return err
		}
		body = append([]byte(xml.Header), b...)
	}
	status, data, err := r.api.raw(ctx, method, path, "application/xml", body)
	if err != nil {
		var e *Error
		if errors.As(err, &e) {
			code, _ := r53Error(data)
			if k, ok := r53Kinds[code]; ok {
				e.Kind = k
			}
		}
		return err
	}
	if out != nil {
		if err := xml.Unmarshal(data, out); err != nil {
			return fmt.Errorf("%s API: unexpected answer (HTTP %d)", r.api.name, status)
		}
	}
	return nil
}

func (r *route53) unexpected(what string) error {
	return fmt.Errorf("%s API: unexpected answer (%s)", r.api.name, what)
}

func r53True(s string) bool { return strings.EqualFold(strings.TrimSpace(s), "true") }

func (r *route53) verify(ctx context.Context) error {
	var out struct {
		XMLName xml.Name `xml:"ListHostedZonesResponse"`
	}
	return r.call(ctx, http.MethodGet, "/hostedzone?maxitems=1", nil, &out)
}

func (r *route53) zones(ctx context.Context) ([]Zone, error) {
	const per = 100
	zones := []Zone{}
	seen := map[string]bool{}
	marker := ""
	// Private zones are skipped, so read a few more pages than MaxZones
	// needs.
	for page := 0; page < 3*MaxZones/per; page++ {
		q := url.Values{"maxitems": {strconv.Itoa(per)}}
		if marker != "" {
			q.Set("marker", marker)
		}
		var out struct {
			XMLName xml.Name `xml:"ListHostedZonesResponse"`
			Zones   []struct {
				ID      string `xml:"Id"`
				Name    string `xml:"Name"`
				Private string `xml:"Config>PrivateZone"`
			} `xml:"HostedZones>HostedZone"`
			IsTruncated string `xml:"IsTruncated"`
			NextMarker  string `xml:"NextMarker"`
		}
		if err := r.call(ctx, http.MethodGet, "/hostedzone?"+sigv4.CanonicalQuery(q), nil, &out); err != nil {
			return nil, err
		}
		for _, z := range out.Zones {
			id := strings.TrimPrefix(strings.TrimSpace(z.ID), "/hostedzone/")
			name := r53DecodeName(z.Name)
			if r53True(z.Private) || !ZoneIDRe.MatchString(id) || name == "" || seen[id] {
				continue
			}
			seen[id] = true
			zones = append(zones, Zone{ID: id, Name: name, Status: "active"})
			if len(zones) >= MaxZones {
				return zones, nil
			}
		}
		if !r53True(out.IsTruncated) {
			return zones, nil
		}
		next := strings.TrimSpace(out.NextMarker)
		if next == "" || next == marker || len(next) > 64 || !ZoneIDRe.MatchString(next) {
			return nil, r.unexpected("NextMarker")
		}
		marker = next
	}
	return zones, nil
}

// r53Set is a record set as Route 53 lists it.
type r53Set struct {
	Name   string   `xml:"Name"`
	Type   string   `xml:"Type"`
	TTL    string   `xml:"TTL"`
	Values []string `xml:"ResourceRecords>ResourceRecord>Value"`
	SetID  string   `xml:"SetIdentifier"`
	Alias  *struct {
		DNSName string `xml:"DNSName"`
	} `xml:"AliasTarget"`
	// Extra are the elements a plain set does not have: Weight, Region,
	// GeoLocation, Failover, HealthCheckId, TrafficPolicyInstanceId…
	Extra []struct {
		XMLName xml.Name
	} `xml:",any"`
}

// r53Policies name the elements that make a set read-only.
var r53Policies = map[string]string{
	"Weight":                  "WEIGHTED",
	"Region":                  "LATENCY",
	"GeoLocation":             "GEOLOCATION",
	"GeoProximityLocation":    "GEOPROXIMITY",
	"Failover":                "FAILOVER",
	"MultiValueAnswer":        "MULTIVALUE",
	"CidrRoutingConfig":       "IP-BASED",
	"HealthCheckId":           "HEALTH CHECK",
	"TrafficPolicyInstanceId": "TRAFFIC POLICY",
}

// rrset turns a listed set into the panel's form. A set the panel must not
// change gets a type such as "A (ALIAS)" or "A (WEIGHTED)", and values that
// say what it is.
func (s r53Set) rrset() RRSet {
	typ := strings.ToUpper(Clean(s.Type, 16))
	ttl, _ := strconv.Atoi(strings.TrimSpace(s.TTL))
	set := RRSet{Name: r53DecodeName(s.Name), Type: typ, TTL: ttl}
	var labels []string
	add := func(l string) {
		if !slices.Contains(labels, l) {
			labels = append(labels, l)
		}
	}
	if s.Alias != nil {
		add("ALIAS")
	}
	policy := false
	for _, x := range s.Extra {
		if l, ok := r53Policies[x.XMLName.Local]; ok {
			add(l)
		} else {
			add(strings.ToUpper(Clean(x.XMLName.Local, 32)))
		}
		policy = true
	}
	if s.SetID != "" && !policy {
		add("ROUTING POLICY")
	}
	if len(labels) == 0 {
		for _, v := range s.Values {
			set.Values = append(set.Values, r53FromValue(typ, v))
		}
		return set
	}
	set.Type = typ + " (" + strings.Join(labels, ", ") + ")"
	suffix := ""
	if s.SetID != "" {
		suffix = " (set: " + Clean(s.SetID, 128) + ")"
	}
	if s.Alias != nil {
		set.Values = []string{"→ " + r53DecodeName(s.Alias.DNSName) + suffix}
	} else {
		for _, v := range s.Values {
			set.Values = append(set.Values, v+suffix)
		}
	}
	return set
}

var r53TypeRe = regexp.MustCompile(`^[A-Za-z0-9]{1,10}$`)

// r53Printable reports whether s is 1 to n bytes of printable ASCII
// without spaces.
func r53Printable(s string, n int) bool {
	if s == "" || len(s) > n {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] <= ' ' || s[i] >= 0x7f {
			return false
		}
	}
	return true
}

func (r *route53) sets(ctx context.Context, z Zone, name string) ([]RRSet, bool, error) {
	const per = 300
	name = Fqdn(name)
	q := url.Values{"maxitems": {strconv.Itoa(per)}}
	if name != "" {
		q.Set("name", r53EncodeName(name)+".")
	}
	sets := []RRSet{}
	values := 0
	seen := map[string]bool{}
	for page := 0; page < MaxRecords/per+3; page++ {
		var out struct {
			XMLName     xml.Name `xml:"ListResourceRecordSetsResponse"`
			Sets        []r53Set `xml:"ResourceRecordSets>ResourceRecordSet"`
			IsTruncated string   `xml:"IsTruncated"`
			NextName    string   `xml:"NextRecordName"`
			NextType    string   `xml:"NextRecordType"`
			NextID      string   `xml:"NextRecordIdentifier"`
		}
		if err := r.call(ctx, http.MethodGet, "/hostedzone/"+pathEscape(z.ID)+"/rrset?"+sigv4.CanonicalQuery(q), nil, &out); err != nil {
			return nil, false, err
		}
		for _, s := range out.Sets {
			set := s.rrset()
			if name != "" && set.Name != name {
				// The list started at the name: the sets of the name are
				// behind us.
				return sets, false, nil
			}
			if set.Name == "" || len(set.Values) == 0 {
				continue
			}
			sets = append(sets, set)
			values += len(set.Values)
		}
		if !r53True(out.IsTruncated) {
			return sets, false, nil
		}
		if values >= MaxRecords {
			return sets, true, nil
		}
		nn, nt, ni := strings.TrimSpace(out.NextName), strings.TrimSpace(out.NextType), strings.TrimSpace(out.NextID)
		key := nn + "\x00" + nt + "\x00" + ni
		if !r53Printable(nn, 1024) || !r53TypeRe.MatchString(nt) || ni != "" && !r53Printable(ni, 128) || seen[key] {
			return nil, false, r.unexpected("NextRecordName")
		}
		seen[key] = true
		q.Set("name", nn)
		q.Set("type", nt)
		if ni != "" {
			q.Set("identifier", ni)
		} else {
			q.Del("identifier")
		}
	}
	return sets, true, nil
}

// The change request, with the elements in the documented order.
type r53ChangeRequest struct {
	XMLName xml.Name    `xml:"https://route53.amazonaws.com/doc/2013-04-01/ ChangeResourceRecordSetsRequest"`
	Changes []r53Change `xml:"ChangeBatch>Changes>Change"`
}

type r53Change struct {
	Action string    `xml:"Action"`
	Set    r53SetOut `xml:"ResourceRecordSet"`
}

type r53SetOut struct {
	Name    string     `xml:"Name"`
	Type    string     `xml:"Type"`
	TTL     int        `xml:"TTL"`
	Records []r53Value `xml:"ResourceRecords>ResourceRecord"`
}

type r53Value struct {
	Value string `xml:"Value"`
}

// put creates a set with CREATE, which Route 53 refuses when an alias or a
// routing-policy set has the name and type (UPSERT would replace it), and
// changes a plain set with UPSERT.
func (r *route53) put(ctx context.Context, z Zone, set RRSet, old *RRSet) error {
	if old == nil {
		return r.change(ctx, z, "CREATE", set)
	}
	return r.change(ctx, z, "UPSERT", set)
}

// remove deletes the set, given exactly as it is.
func (r *route53) remove(ctx context.Context, z Zone, set RRSet) error {
	return r.change(ctx, z, "DELETE", set)
}

func (r *route53) change(ctx context.Context, z Zone, action string, s RRSet) error {
	switch s.Type {
	case "A", "AAAA", "CNAME", "TXT", "MX", "CAA":
	default:
		return &Error{Provider: r.api.name, Text: "the panel does not change " + s.Type + " record sets"}
	}
	if len(s.Values) == 0 {
		return &Error{Provider: r.api.name, Text: "a record set needs a value"}
	}
	out := r53SetOut{Name: r53EncodeName(s.Name) + ".", Type: s.Type, TTL: s.TTL}
	for _, v := range s.Values {
		out.Records = append(out.Records, r53Value{r53ToValue(s.Type, v)})
	}
	req := r53ChangeRequest{Changes: []r53Change{{Action: action, Set: out}}}
	return r.call(ctx, http.MethodPost, "/hostedzone/"+pathEscape(z.ID)+"/rrset/", req, nil)
}

// r53DecodeName reads a name as Route 53 writes it: lower case, without the
// final dot, escapes of printable characters decoded (\052 is *). Escapes
// of a dot, a backslash, a space or an unprintable byte stay as they are.
func r53DecodeName(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && r53Octal(s[i+1]) && r53Octal(s[i+2]) && r53Octal(s[i+3]) {
			n := int(s[i+1]-'0')*64 + int(s[i+2]-'0')*8 + int(s[i+3]-'0')
			if n > ' ' && n < 0x7f && n != '.' && n != '\\' {
				b.WriteByte(byte(n))
			} else {
				b.WriteString(s[i : i+4])
			}
			i += 3
			continue
		}
		b.WriteByte(s[i])
	}
	return Fqdn(b.String())
}

// r53EncodeName writes a name as Route 53 does: characters other than a-z,
// 0-9, -, _ and the dots between labels as \ooo; escapes that are already
// there stay.
func r53EncodeName(name string) string {
	name = Fqdn(name)
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c == '\\' && i+3 < len(name) && r53Octal(name[i+1]) && r53Octal(name[i+2]) && r53Octal(name[i+3]):
			b.WriteString(name[i : i+4])
			i += 3
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "\\%03o", c)
		}
	}
	return b.String()
}

func r53Octal(c byte) bool { return c >= '0' && c <= '7' }

// r53Strings reads "quoted" strings. With octal, \ooo is a byte (Route 53's
// form); otherwise a backslash takes the next character as it is (TXTText's
// reading). ok is false when s is not only quoted strings.
func r53Strings(s string, octal bool) (out []string, ok bool) {
	s = strings.TrimSpace(s)
	for i := 0; i < len(s); {
		if s[i] == ' ' || s[i] == '\t' {
			i++
			continue
		}
		if s[i] != '"' {
			return nil, false
		}
		var b []byte
		closed := false
		for i++; i < len(s); {
			c := s[i]
			if c == '"' {
				closed = true
				i++
				break
			}
			if c == '\\' && i+1 < len(s) {
				if octal && i+3 < len(s) && r53Octal(s[i+1]) && r53Octal(s[i+2]) && r53Octal(s[i+3]) {
					if n := int(s[i+1]-'0')*64 + int(s[i+2]-'0')*8 + int(s[i+3]-'0'); n <= 0xff {
						b = append(b, byte(n))
						i += 4
						continue
					}
				}
				b = append(b, s[i+1])
				i += 2
				continue
			}
			b = append(b, c)
			i++
		}
		if !closed {
			return nil, false
		}
		out = append(out, string(b))
	}
	return out, len(out) > 0
}

// r53FromValue is a plain set's value in the panel's zone-file form (see
// ZoneValue): TXT strings with Route 53's octal escapes decoded.
func r53FromValue(typ, v string) string {
	if typ != "TXT" && typ != "SPF" {
		return v
	}
	parts, ok := r53Strings(v, true)
	if !ok {
		return v
	}
	for i, p := range parts {
		p = strings.ReplaceAll(p, `\`, `\\`)
		parts[i] = `"` + strings.ReplaceAll(p, `"`, `\"`) + `"`
	}
	return strings.Join(parts, " ")
}

// r53ToValue is a value in zone-file form as Route 53 takes it: TXT strings
// of at most 255 bytes, \" and \\ escaped, bytes outside printable ASCII as
// \ooo. Other values go as they are.
func r53ToValue(typ, v string) string {
	s := strings.TrimSpace(v)
	if typ != "TXT" && typ != "SPF" || !strings.HasPrefix(s, `"`) {
		return v
	}
	parts, ok := r53Strings(s, false)
	if !ok {
		parts = []string{TXTText(s)}
	}
	var out []string
	for _, p := range parts {
		for first := true; first || p != ""; first = false {
			n := min(255, len(p))
			for n < len(p) && n > 0 && p[n]&0xc0 == 0x80 {
				n--
			}
			if n == 0 {
				n = min(255, len(p)) // not UTF-8: cut anywhere
			}
			var b strings.Builder
			b.WriteByte('"')
			for i := 0; i < n; i++ {
				switch c := p[i]; {
				case c == '"' || c == '\\':
					b.WriteByte('\\')
					b.WriteByte(c)
				case c < ' ' || c >= 0x7f:
					fmt.Fprintf(&b, "\\%03o", c)
				default:
					b.WriteByte(c)
				}
			}
			b.WriteByte('"')
			out = append(out, b.String())
			p = p[n:]
		}
	}
	return strings.Join(out, " ")
}

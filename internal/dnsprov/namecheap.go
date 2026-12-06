package dnsprov

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Namecheap's XML API.
// Docs: https://www.namecheap.com/support/api/intro/ ,
// https://www.namecheap.com/support/api/global-parameters/ ,
// https://www.namecheap.com/support/api/methods/domains/get-list/ ,
// https://www.namecheap.com/support/api/methods/domains-dns/get-hosts/ ,
// https://www.namecheap.com/support/api/methods/domains-dns/set-hosts/ ,
// https://www.namecheap.com/support/api/error-codes/ ; and, for what the
// pages leave out, Namecheap's own Go SDK and Terraform provider
// (github.com/namecheap/go-namecheap-sdk, terraform-provider-namecheap).
//   - Every call is a POST to https://api.namecheap.com/xml.response with
//     the parameters in an application/x-www-form-urlencoded body (never in
//     the URL: the key is one of them): ApiUser, ApiKey, UserName, ClientIp
//     (the server's IPv4 address, whitelisted at Namecheap), Command.
//   - Answers are HTTP 200 <ApiResponse Status="OK"|"ERROR"><Errors><Error
//     Number="1011150">Invalid request IP: …</Error></Errors>
//     <CommandResponse>…; HTTP 405 means too many requests (about 20 a
//     minute).
//   - namecheap.domains.getList (ListType=ALL, Page, PageSize 10 to 100) →
//     <DomainGetListResult><Domain Name="example.com" IsOurDNS="true"
//     IsExpired="false" …/></DomainGetListResult><Paging><TotalItems/>
//     <CurrentPage/><PageSize/></Paging>.
//   - namecheap.domains.dns.getHosts (SLD, TLD) → <DomainDNSGetHostsResult
//     Domain="example.com" EmailType="MX" IsUsingOurDNS="true"><host
//     HostId="12" Name="@" Type="A" Address="203.0.113.10" MXPref="10"
//     TTL="1799" AssociatedAppTitle="" FriendlyName="" IsActive="true"
//     IsDDNSEnabled="false"/>… (the docs print <Host>, the API answers
//     <host>; both are read). Names are relative ("@", "www").
//   - namecheap.domains.dns.setHosts (SLD, TLD, HostName1, RecordType1,
//     Address1, MXPref1, TTL1, HostName2…, EmailType) REPLACES every record
//     of the domain: a host left out is deleted. EmailType is the domain's
//     mail mode: MX for custom MX records (which need it), MXE, FWD
//     (forwarding), OX (Private Email). Types: A, AAAA, ALIAS, CAA, CNAME,
//     MX, MXE, NS, TXT, URL, URL301, FRAME. TTL 60 to 60000; "Automatic" is
//     1799. A CAA address is `0 issue "letsencrypt.org"`.
//
// So every change reads the hosts afresh, changes one, and writes back every
// other host exactly as getHosts gave it, with the domain's EmailType. It
// sends nothing when the domain does not use Namecheap's DNS, or has a host
// that setHosts cannot write back as it is (another type, an inactive or
// dynamic-DNS record, something unreadable). HostIds may change with each
// setHosts, so a record is found by its HostId when that host still has the
// record's name, type and content, else by its name, type and content.
//
// Errors: 1011102 (wrong key, or API access not enabled) → ErrAuth; 1011150
// (Invalid request IP: the address is not whitelisted) → ErrDenied; 2019166
// (domain not found) → ErrNotFound; 2030288 (the domain does not use
// Namecheap's DNS servers).

// namecheapAPI is the API's address; tests point it at a fake server.
var namecheapAPI = "https://api.namecheap.com/xml.response"

func init() {
	register(&Info{Kind: Namecheap, Name: "Namecheap",
		Fields: []Field{{Key: "api_user"}, {Key: "api_key", Secret: true}, {Key: "client_ip"}},
		MinTTL: 60, DefaultTTL: 1799,
		// Namecheap does not say how soon its name servers answer with a
		// new record; ACME clients wait up to an hour. Wait the longest the
		// panel allows.
		Wait:     8 * time.Minute,
		TokenURL: "https://ap.www.namecheap.com/settings/tools/apiaccess/",
		New: func(c map[string]string) Provider {
			return newNamecheap(c["api_user"], c["api_key"], c["client_ip"])
		}})
}

type namecheap struct {
	api           *api
	user, key, ip string
}

func newNamecheap(user, key, ip string) *namecheap {
	return &namecheap{user: user, key: key, ip: ip, api: &api{
		name: "Namecheap",
		base: namecheapAPI,
		auth: func(req *http.Request, _ []byte) { req.Header.Set("Accept", "application/xml") },
		errText: func(status int, body []byte) string {
			if status == http.StatusMethodNotAllowed {
				return "too many requests, try again in a minute"
			}
			var res ncResponse
			if xml.Unmarshal(body, &res) != nil {
				return ""
			}
			text, _, _ := ncErrors(res.Errors)
			return text
		},
		secrets: []string{key},
	}}
}

// ncWriteMu serializes the panel's read-change-write cycles: setHosts
// replaces a domain's records, so two at once would lose one change.
var ncWriteMu sync.Mutex

// ncAttrs are an element's attributes, read without regard to case.
type ncAttrs []xml.Attr

func (a ncAttrs) get(name string) (string, bool) {
	for _, x := range a {
		if strings.EqualFold(x.Name.Local, name) {
			return x.Value, true
		}
	}
	return "", false
}

func (a ncAttrs) val(name string) string { v, _ := a.get(name); return v }

type ncResponse struct {
	XMLName xml.Name  `xml:"ApiResponse"`
	Status  string    `xml:"Status,attr"`
	Errors  []ncError `xml:"Errors>Error"`
	Command struct {
		List *struct {
			Domains []struct {
				Attrs ncAttrs `xml:",any,attr"`
			} `xml:"Domain"`
		} `xml:"DomainGetListResult"`
		TotalItems string `xml:"Paging>TotalItems"`
		Hosts      *struct {
			Attrs    ncAttrs `xml:",any,attr"`
			Children []struct {
				XMLName xml.Name
				Attrs   ncAttrs `xml:",any,attr"`
			} `xml:",any"`
		} `xml:"DomainDNSGetHostsResult"`
		Set *struct {
			Attrs ncAttrs `xml:",any,attr"`
		} `xml:"DomainDNSSetHostsResult"`
	} `xml:"CommandResponse"`
}

type ncError struct {
	Number string `xml:"Number,attr"`
	Text   string `xml:",chardata"`
}

// ncWhy are the error numbers that say why.
var ncWhy = map[string]Why{
	"1011150": WhyIP, "1017150": WhyIP, "1017105": WhyIP, "1011105": WhyIP,
	"1011102": WhyAPIOff,
}

// ncKinds are the error numbers that say more than "refused".
var ncKinds = map[string]ErrKind{
	"1011102": ErrAuth, // API Key is invalid or API access has not been enabled
	"1010102": ErrAuth, // Parameter APIKey is missing
	"1017101": ErrAuth, // ApiUser is disabled or locked
	"1050900": ErrAuth, // Unknown error when validating APIUser
	"1019103": ErrAuth, // UserName is not available
	"1016103": ErrAuth, // UserName is unauthorized
	"1017103": ErrAuth, // UserName is disabled or locked
	"1011150": ErrDenied,
	"1017150": ErrDenied, // RequestIP is disabled or locked
	"1017105": ErrDenied, // ClientIP is disabled or locked
	"1011105": ErrDenied, // ClientIP is invalid
	"2030166": ErrDenied, // Edit permission for domain is not supported
	"2019166": ErrNotFound,
	"2016166": ErrNotFound, // Domain is not associated with your account
}

// ncErrors reads the errors of an answer: their text with their numbers,
// their kind and why. 1011102 is a wrong key or API access not turned on:
// Namecheap does not tell which.
func ncErrors(errs []ncError) (string, ErrKind, Why) {
	var texts []string
	kind, why := ErrOther, Why("")
	for _, e := range errs {
		num, text := strings.TrimSpace(e.Number), strings.TrimSpace(e.Text)
		k, ok := ncKinds[num]
		w := ncWhy[num]
		if !ok {
			switch l := strings.ToLower(text); {
			case strings.Contains(l, "invalid request ip"):
				k, w = ErrDenied, WhyIP
			case strings.Contains(l, "api access has not been enabled"):
				k, w = ErrAuth, WhyAPIOff
			case strings.Contains(l, "api key is invalid"):
				k = ErrAuth
			case strings.Contains(l, "not found"):
				k = ErrNotFound
			}
		}
		if kind == ErrOther {
			kind, why = k, w
		}
		if num != "" {
			text += " (error " + num + ")"
		}
		texts = append(texts, text)
	}
	return strings.Join(texts, "; "), kind, why
}

// call runs a command and returns its answer; an answer with
// Status="ERROR" is an *Error.
func (n *namecheap) call(ctx context.Context, command string, params url.Values) (*ncResponse, error) {
	form := url.Values{}
	for k, v := range params {
		form[k] = v
	}
	form.Set("ApiUser", n.user)
	form.Set("ApiKey", n.key)
	form.Set("UserName", n.user)
	form.Set("ClientIp", n.ip)
	form.Set("Command", command)
	status, data, err := n.api.raw(ctx, http.MethodPost, "", "application/x-www-form-urlencoded", []byte(form.Encode()))
	if err != nil {
		return nil, err
	}
	var res ncResponse
	if err := xml.Unmarshal(data, &res); err != nil {
		return nil, fmt.Errorf("%s API: unexpected answer (HTTP %d)", n.api.name, status)
	}
	if !strings.EqualFold(strings.TrimSpace(res.Status), "OK") || len(res.Errors) > 0 {
		text, kind, why := ncErrors(res.Errors)
		if text = n.api.clean(text); text == "" {
			text = "the command failed (status " + Clean(res.Status, 20) + ")"
		}
		return nil, &Error{Provider: n.api.name, Status: status, Kind: kind, Why: why, Text: text}
	}
	return &res, nil
}

func (n *namecheap) unexpected(what string) error {
	return fmt.Errorf("%s API: unexpected answer (%s)", n.api.name, what)
}

func ncTrue(s string) bool { return strings.EqualFold(strings.TrimSpace(s), "true") }

func (n *namecheap) Verify(ctx context.Context) error {
	res, err := n.call(ctx, "namecheap.domains.getList", url.Values{"ListType": {"ALL"}, "Page": {"1"}, "PageSize": {"10"}})
	if err == nil && res.Command.List == nil {
		err = n.unexpected("no domain list")
	}
	return err
}

func (n *namecheap) Zones(ctx context.Context) ([]Zone, error) {
	const per = 100
	zones := []Zone{}
	// Domains on other DNS servers are skipped, so read more pages than
	// MaxZones needs.
	for page := 1; page <= 3*MaxZones/per; page++ {
		res, err := n.call(ctx, "namecheap.domains.getList", url.Values{"ListType": {"ALL"}, "Page": {strconv.Itoa(page)}, "PageSize": {strconv.Itoa(per)}})
		if err != nil {
			return nil, err
		}
		list := res.Command.List
		if list == nil {
			return nil, n.unexpected("no domain list")
		}
		for _, d := range list.Domains {
			name := Fqdn(d.Attrs.val("Name"))
			if !ncTrue(d.Attrs.val("IsOurDNS")) || !strings.Contains(name, ".") || !ZoneIDRe.MatchString(name) ||
				slices.ContainsFunc(zones, func(z Zone) bool { return z.ID == name }) {
				continue
			}
			status := "active"
			if ncTrue(d.Attrs.val("IsExpired")) {
				status = "expired"
			}
			zones = append(zones, Zone{ID: name, Name: name, Status: status})
			if len(zones) >= MaxZones {
				return zones, nil
			}
		}
		total, _ := strconv.Atoi(strings.TrimSpace(res.Command.TotalItems))
		if len(list.Domains) < per || page*per >= total {
			break
		}
	}
	return zones, nil
}

// ncHost is a host record as getHosts gives it; the strings are written
// back as they are.
type ncHost struct {
	ID, Name, Type, Address, MXPref, TTL string
	hasMXPref                            bool
}

// ncZone is a domain's hosts.
type ncZone struct {
	emailType string
	hosts     []ncHost
	// problem says why the hosts cannot be written back, or is "".
	problem string
}

// ncWritable are the types setHosts takes.
var ncWritable = []string{"A", "AAAA", "ALIAS", "CAA", "CNAME", "MX", "MXE", "NS", "TXT", "URL", "URL301", "FRAME"}

// ncSplit cuts a domain into its SLD (the first label) and TLD (the rest).
func ncSplit(domain string) (sld, tld string) {
	sld, tld, _ = strings.Cut(Fqdn(domain), ".")
	return sld, tld
}

func (n *namecheap) hosts(ctx context.Context, z Zone) (*ncZone, error) {
	sld, tld := ncSplit(z.Name)
	if sld == "" || tld == "" {
		return nil, &Error{Provider: n.api.name, Kind: ErrNotFound, Text: "not a domain: " + z.Name}
	}
	res, err := n.call(ctx, "namecheap.domains.dns.getHosts", url.Values{"SLD": {sld}, "TLD": {tld}})
	if err != nil {
		return nil, err
	}
	r := res.Command.Hosts
	if r == nil {
		return nil, n.unexpected("no host list")
	}
	if d, ok := r.Attrs.get("Domain"); ok && Fqdn(d) != Fqdn(z.Name) {
		return nil, n.unexpected("the hosts of another domain")
	}
	zone := &ncZone{emailType: strings.TrimSpace(r.Attrs.val("EmailType"))}
	refuse := func(format string, a ...any) {
		if zone.problem == "" {
			zone.problem = fmt.Sprintf("the panel does not change the records of %s: ", z.Name) + fmt.Sprintf(format, a...) +
				"; every change through Namecheap's API rewrites all of the domain's records"
		}
	}
	if !ncTrue(r.Attrs.val("IsUsingOurDNS")) {
		refuse("the domain does not use Namecheap's DNS servers")
	}
	for _, c := range r.Children {
		if !strings.EqualFold(c.XMLName.Local, "host") {
			refuse("Namecheap listed a <%s> the panel cannot read", Clean(c.XMLName.Local, 40))
			continue
		}
		a := c.Attrs
		h := ncHost{ID: a.val("HostId"), Name: a.val("Name"), Type: a.val("Type"), Address: a.val("Address"), TTL: a.val("TTL")}
		h.MXPref, h.hasMXPref = a.get("MXPref")
		zone.hosts = append(zone.hosts, h)
		typ := strings.ToUpper(h.Type)
		_, hasAddress := a.get("Address")
		_, ttlErr := strconv.Atoi(h.TTL)
		_, prefErr := strconv.Atoi(h.MXPref)
		switch {
		case !slices.Contains(ncWritable, typ):
			refuse("it has a record of type %s that the API cannot write back", Clean(h.Type, 20))
		case h.Name == "" || !hasAddress || ttlErr != nil:
			refuse("Namecheap listed a record of type %s without a name, address or TTL", Clean(h.Type, 20))
		case typ == "MX" && prefErr != nil:
			refuse("Namecheap listed an MX record without a preference")
		case strings.EqualFold(a.val("IsActive"), "false"):
			refuse("it has an inactive record of type %s (%s) that the API cannot write back", Clean(h.Type, 20), Clean(Absolute(h.Name, z.Name), 100))
		case ncTrue(a.val("IsDDNSEnabled")):
			refuse("it has a dynamic DNS record (%s) that the API cannot write back", Clean(Absolute(h.Name, z.Name), 100))
		}
	}
	return zone, nil
}

// record is a host as the panel shows it.
func (n *namecheap) record(z Zone, h ncHost) Record {
	typ := strings.ToUpper(strings.TrimSpace(h.Type))
	name := Absolute(h.Name, z.Name)
	ttl, _ := strconv.Atoi(strings.TrimSpace(h.TTL))
	r := Record{ID: strings.TrimSpace(h.ID), Type: typ, Name: name, Content: h.Address, TTL: ttl}
	if !RecordIDRe.MatchString(r.ID) {
		r.ID = "nc-" + RRSetID(name, typ, h.Address)
	}
	switch typ {
	case "CNAME", "NS", "ALIAS":
		r.Content = Fqdn(h.Address)
	case "MX":
		r.Content = Fqdn(h.Address)
		if p, err := strconv.Atoi(strings.TrimSpace(h.MXPref)); err == nil && p >= 0 && p <= 65535 {
			r.Priority = &p
		}
	case "CAA":
		if c := ParseZoneValue(name, "CAA", h.Address); c.Data != nil {
			r.Data, r.Content = c.Data, c.Content
		}
	}
	return r
}

func (n *namecheap) Records(ctx context.Context, z Zone, name string) ([]Record, bool, error) {
	zone, err := n.hosts(ctx, z)
	if err != nil {
		return nil, false, err
	}
	name = Fqdn(name)
	recs := []Record{}
	for _, h := range zone.hosts {
		r := n.record(z, h)
		if name != "" && r.Name != name {
			continue
		}
		if len(recs) >= MaxRecords {
			return recs, true, nil
		}
		recs = append(recs, r)
	}
	return recs, false, nil
}

// ncTTL is a TTL Namecheap takes.
func ncTTL(t int) int {
	if t <= 1 {
		return 1799
	}
	return min(max(t, 60), 60000)
}

// host is a new host from a spec.
func (n *namecheap) host(z Zone, s Spec) (ncHost, error) {
	name := Fqdn(s.Name)
	if name != z.Name && !strings.HasSuffix(name, "."+z.Name) {
		return ncHost{}, &Error{Provider: n.api.name, Text: s.Name + " is not in " + z.Name}
	}
	h := ncHost{Name: Relative(name, z.Name), Type: s.Type, TTL: strconv.Itoa(ncTTL(s.TTL))}
	switch s.Type {
	case "A", "AAAA":
		h.Address = strings.TrimSpace(s.Content)
	case "CNAME":
		h.Address = Fqdn(s.Content) + "."
	case "MX":
		h.Address = Fqdn(s.Content) + "."
		h.MXPref, h.hasMXPref = strconv.Itoa(s.Priority), true
	case "TXT":
		h.Address = TXTText(s.Content)
	case "CAA":
		if s.Data == nil {
			return ncHost{}, &Error{Provider: n.api.name, Text: "a CAA record needs its data"}
		}
		h.Address = CAAContent(*s.Data)
	default:
		return ncHost{}, &Error{Provider: n.api.name, Text: "the panel does not write " + s.Type + " records"}
	}
	return h, nil
}

// same reports whether a host is the record r (its name, type and content).
func (n *namecheap) same(z Zone, h ncHost, r Record) bool {
	x := n.record(z, h)
	if x.Name != Fqdn(r.Name) || x.Type != strings.ToUpper(r.Type) || x.Content != r.Content {
		return false
	}
	return (x.Priority == nil) == (r.Priority == nil) && (x.Priority == nil || *x.Priority == *r.Priority)
}

// find returns the index of the host that is the record old.
func (n *namecheap) find(z Zone, zone *ncZone, old Record) (int, error) {
	if i := slices.IndexFunc(zone.hosts, func(h ncHost) bool { return h.ID == old.ID }); i >= 0 && n.same(z, zone.hosts[i], old) {
		return i, nil
	}
	if i := slices.IndexFunc(zone.hosts, func(h ncHost) bool { return n.same(z, h, old) }); i >= 0 {
		return i, nil
	}
	return -1, &Error{Provider: n.api.name, Status: 404, Kind: ErrNotFound, Text: "the record does not exist any more"}
}

// write reads the domain's hosts, lets change change them, and writes them
// all back. mx is set when the change writes an MX record.
func (n *namecheap) write(ctx context.Context, z Zone, mx bool, change func(*ncZone) error) error {
	ncWriteMu.Lock()
	defer ncWriteMu.Unlock()
	zone, err := n.hosts(ctx, z)
	if err != nil {
		return err
	}
	if zone.problem != "" {
		return &Error{Provider: n.api.name, Text: zone.problem}
	}
	if err := change(zone); err != nil {
		return err
	}
	sld, tld := ncSplit(z.Name)
	p := url.Values{"SLD": {sld}, "TLD": {tld}}
	hasMX := false
	for i, h := range zone.hosts {
		k := strconv.Itoa(i + 1)
		p.Set("HostName"+k, h.Name)
		p.Set("RecordType"+k, h.Type)
		p.Set("Address"+k, h.Address)
		p.Set("TTL"+k, h.TTL)
		if h.hasMXPref {
			p.Set("MXPref"+k, h.MXPref)
		}
		hasMX = hasMX || strings.EqualFold(h.Type, "MX")
	}
	// MX records need EmailType=MX; otherwise the domain keeps its mail
	// mode.
	email := zone.emailType
	if mx || email == "" && hasMX {
		email = "MX"
	}
	if email != "" {
		p.Set("EmailType", email)
	}
	res, err := n.call(ctx, "namecheap.domains.dns.setHosts", p)
	if err != nil {
		return err
	}
	if res.Command.Set == nil || !ncTrue(res.Command.Set.Attrs.val("IsSuccess")) {
		return &Error{Provider: n.api.name, Status: 200, Text: "Namecheap did not save the records"}
	}
	return nil
}

// written is the record a change wrote, with its HostId read back when
// Namecheap says it.
func (n *namecheap) written(ctx context.Context, z Zone, h ncHost) *Record {
	rec := n.record(z, h)
	rec.ID = "nc-" + RRSetID(rec.Name, rec.Type, h.Address)
	if zone, err := n.hosts(ctx, z); err == nil {
		if i := slices.IndexFunc(zone.hosts, func(x ncHost) bool { return n.same(z, x, rec) }); i >= 0 {
			rec = n.record(z, zone.hosts[i])
		}
	}
	return &rec
}

func (n *namecheap) Create(ctx context.Context, z Zone, s Spec) (*Record, error) {
	h, err := n.host(z, s)
	if err != nil {
		return nil, err
	}
	err = n.write(ctx, z, s.Type == "MX", func(zone *ncZone) error {
		zone.hosts = append(zone.hosts, h)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return n.written(ctx, z, h), nil
}

func (n *namecheap) Update(ctx context.Context, z Zone, old Record, s Spec) (*Record, error) {
	h, err := n.host(z, s)
	if err != nil {
		return nil, err
	}
	err = n.write(ctx, z, s.Type == "MX", func(zone *ncZone) error {
		i, err := n.find(z, zone, old)
		if err != nil {
			return err
		}
		zone.hosts[i] = h
		return nil
	})
	if err != nil {
		return nil, err
	}
	return n.written(ctx, z, h), nil
}

func (n *namecheap) Delete(ctx context.Context, z Zone, old Record) error {
	return n.write(ctx, z, false, func(zone *ncZone) error {
		i, err := n.find(z, zone, old)
		if err != nil {
			return err
		}
		zone.hosts = slices.Delete(zone.hosts, i, i+1)
		return nil
	})
}

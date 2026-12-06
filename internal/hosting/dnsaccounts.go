package hosting

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nefocp/nefo/internal/dnsprov"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

// DNS provider accounts: the credentials of each account at Cloudflare,
// DigitalOcean, Hetzner and the other providers of internal/dnsprov. The
// DNS page lists the zones of every account; "point DNS here", the e-mail
// helper and DNS-01 validation use the account whose zone holds a name.
// Older versions had one Cloudflare token (the setting cloudflare_token);
// store migration 31 turned it into the first account.

// maxDNSAccounts limits how many accounts the panel keeps.
const maxDNSAccounts = 20

// newDNSProvider makes a provider's client; tests replace it.
var newDNSProvider = func(info *dnsprov.Info, creds map[string]string) dnsprov.Provider { return info.New(creds) }

// dnsAccount is an account with its client.
type dnsAccount struct {
	*store.DNSAccount
	info *dnsprov.Info
	prov dnsprov.Provider
	cf   *cloudflare // Cloudflare accounts only
}

// title names the account: the provider, and the label if there is one.
func (a *dnsAccount) title() string {
	if a.Label != "" {
		return a.info.Name + " (" + a.Label + ")"
	}
	return a.info.Name
}

// client returns an account with its client, or an error for a provider
// this version does not know.
func dnsClient(a *store.DNSAccount) (*dnsAccount, error) {
	info := dnsprov.Lookup(a.Provider)
	if info == nil {
		return nil, fmt.Errorf("the DNS provider %q is not known to this version", a.Provider)
	}
	d := &dnsAccount{DNSAccount: a, info: info}
	if a.Provider == dnsprov.Cloudflare {
		d.cf = newCloudflare(a.Credentials["token"])
		d.prov = cfProvider{d.cf}
	} else {
		d.prov = newDNSProvider(info, a.Credentials)
	}
	return d, nil
}

// dnsAccounts returns every account the panel can use.
func (m *Manager) dnsAccounts(ctx context.Context) ([]*dnsAccount, error) {
	list, err := m.store.DNSAccounts(ctx)
	if err != nil {
		return nil, err
	}
	out := []*dnsAccount{}
	for _, a := range list {
		d, err := dnsClient(a)
		if err != nil {
			m.log.Warn("DNS account skipped", "id", a.ID, "err", err)
			continue
		}
		out = append(out, d)
	}
	return out, nil
}

// dnsAccount returns one account, or store.ErrNotFound.
func (m *Manager) dnsAccount(ctx context.Context, id int64) (*dnsAccount, error) {
	a, err := m.store.DNSAccountByID(ctx, id)
	if err != nil {
		return nil, err
	}
	d, err := dnsClient(a)
	if err != nil {
		return nil, store.ErrNotFound
	}
	return d, nil
}

// dnsUserError turns a provider's refusal into an error the UI explains.
// Cloudflare keeps its own messages, which name the missing permission.
// Network errors stay as they are.
func dnsUserError(a *dnsAccount, err error, perm string) error {
	if a.cf != nil {
		return cfUserError(err, perm)
	}
	var pe *dnsprov.Error
	if !errors.As(err, &pe) {
		return err
	}
	detail := a.title() + ": " + pe.Text
	switch {
	case pe.Why == dnsprov.WhyIP:
		return usererr.New("dns_provider_ip", detail)
	case pe.Why == dnsprov.WhyAPIOff && a.Provider == dnsprov.Porkbun:
		return usererr.New("dns_porkbun_api_off", detail)
	case pe.Kind == dnsprov.ErrAuth && a.Provider == dnsprov.Namecheap:
		// A wrong key, or API access not turned on: Namecheap's answer
		// is the same.
		return usererr.New("dns_namecheap_auth", detail)
	case pe.Kind == dnsprov.ErrAuth:
		return usererr.New("dns_provider_auth", detail)
	case pe.Kind == dnsprov.ErrDenied:
		return usererr.New("dns_provider_denied", detail)
	}
	return usererr.New("dns_provider_error", detail)
}

// dnsJobHints say what to change, after a refusal in a job's log (in
// English, as the rest of the log), for dnsUserError's codes.
var dnsJobHints = map[string]string{
	"dns_provider_ip":     "the provider refuses this server's IP address: allow it for the API at the provider",
	"dns_porkbun_api_off": "turn on API ACCESS for the domain at Porkbun: Domain Management, the domain's Details",
	"dns_namecheap_auth":  "check the API user and key, and that API access is on at Namecheap: Profile, Tools, Namecheap API Access",
	"dns_provider_auth":   "the provider did not accept the credentials: check them in Settings, DNS providers",
	"dns_provider_denied": "the credentials lack a permission: see the notes for the provider in Settings, DNS providers",
}

// dnsJobHint is the hint for a code, as " (hint)", or "".
func dnsJobHint(code string) string {
	if h := dnsJobHints[code]; h != "" {
		return " (" + h + ")"
	}
	return ""
}

// errState is an error as the UI shows it next to an account: a usererr
// code with its detail.
func errState(err error) (code, detail string) {
	var ue *usererr.Error
	if errors.As(err, &ue) {
		return ue.Code, ue.Detail
	}
	return "operation_failed", err.Error()
}

// ---- zones of every account ----

// zoneAt is a zone and the account that holds it.
type zoneAt struct {
	acct *dnsAccount
	zone dnsprov.Zone
}

// zoneRef is the zone's ID in the panel's API: the account's ID and the
// provider's zone handle, such as "3-example.com".
func zoneRef(acct int64, zoneID string) string { return strconv.FormatInt(acct, 10) + "-" + zoneID }

// parseZoneRef reads a zone ID of the panel's API. A bare Cloudflare zone
// ID (32 hexadecimal digits), as older versions used, is also accepted:
// acct is then 0.
func parseZoneRef(ref string) (acct int64, zoneID string, ok bool) {
	if cfIDRe.MatchString(ref) {
		return 0, ref, true
	}
	a, z, found := strings.Cut(ref, "-")
	n, err := strconv.ParseInt(a, 10, 64)
	if !found || err != nil || n <= 0 || a != strconv.FormatInt(n, 10) || !dnsprov.ZoneIDRe.MatchString(z) {
		return 0, "", false
	}
	return n, z, true
}

// DNSAccountState is how listing an account's zones went.
type DNSAccountState struct {
	ID       int64  `json:"id"`
	Provider string `json:"provider"`
	Name     string `json:"name"` // the provider and the account's label
	Zones    int    `json:"zones"`
	Code     string `json:"code,omitempty"` // an error, as a usererr code
	Detail   string `json:"detail,omitempty"`
}

// allZones lists the zones of every account, at the same time. An account
// that fails is reported in states with its error, and its zones are
// missing from the list.
func (m *Manager) allZones(ctx context.Context, accts []*dnsAccount) ([]zoneAt, []DNSAccountState) {
	type result struct {
		zones []dnsprov.Zone
		err   error
	}
	res := make([]result, len(accts))
	var wg sync.WaitGroup
	for i, a := range accts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			z, err := a.prov.Zones(ctx)
			res[i] = result{z, err}
		}()
	}
	wg.Wait()
	var zones []zoneAt
	states := []DNSAccountState{}
	for i, a := range accts {
		st := DNSAccountState{ID: a.ID, Provider: a.Provider, Name: a.title()}
		if err := res[i].err; err != nil {
			st.Code, st.Detail = errState(dnsUserError(a, err, permZoneRead))
		} else {
			for _, z := range res[i].zones {
				if len(zones) >= dnsprov.MaxZones || !dnsprov.ZoneIDRe.MatchString(z.ID) {
					continue
				}
				z.Name = dnsprov.Fqdn(z.Name)
				zones = append(zones, zoneAt{a, z})
				st.Zones++
			}
		}
		states = append(states, st)
	}
	return zones, states
}

// failed returns the error of the first account that could not list its
// zones, when no account could.
func failed(states []DNSAccountState) error {
	for _, s := range states {
		if s.Code == "" {
			return nil
		}
	}
	if len(states) == 0 {
		return nil
	}
	return accountErr(states[0])
}

// zoneOf returns the zone that holds name: the longest zone name that is
// name or a parent of it; for the same name (a zone in more than one
// account, see sharedZones), an active zone before others, then the
// account saved first.
func zoneOf(zones []zoneAt, name string) *zoneAt {
	name = dnsprov.Fqdn(strings.TrimPrefix(name, "*."))
	var best *zoneAt
	for i := range zones {
		z := &zones[i]
		if name != z.zone.Name && !strings.HasSuffix(name, "."+z.zone.Name) {
			continue
		}
		switch {
		case best == nil, len(z.zone.Name) > len(best.zone.Name):
			best = z
		case len(z.zone.Name) == len(best.zone.Name) && zoneActive(z.zone) && !zoneActive(best.zone):
			best = z
		}
	}
	return best
}

func zoneActive(z dnsprov.Zone) bool { return z.Status == "" || z.Status == "active" }

// SharedZone is a zone that more than one account holds: certificates and
// "point DNS here" use the zone in one of them (zoneOf), which the UI says.
type SharedZone struct {
	Zone     string   `json:"zone"`
	Accounts []string `json:"accounts"` // every account that holds it, saved first first
	UsedBy   string   `json:"used_by"`  // the account whose zone is used
}

// sharedZones returns the zones that more than one account holds, by name.
func sharedZones(zones []zoneAt) map[string]*SharedZone {
	byName := map[string][]*zoneAt{}
	for i := range zones {
		z := &zones[i]
		byName[z.zone.Name] = append(byName[z.zone.Name], z)
	}
	out := map[string]*SharedZone{}
	for name, list := range byName {
		var accts []string
		for _, z := range list {
			if t := z.acct.title(); !slices.Contains(accts, t) {
				accts = append(accts, t)
			}
		}
		if len(accts) < 2 {
			continue
		}
		out[name] = &SharedZone{Zone: name, Accounts: accts, UsedBy: zoneOf(zones, name).acct.title()}
	}
	return out
}

// ---- the accounts on the settings page ----

// DNSAccountInfo is an account as the settings page shows it: secret
// credentials only as their last characters.
type DNSAccountInfo struct {
	ID       int64             `json:"id"`
	Provider string            `json:"provider"`
	Name     string            `json:"name"` // the provider's name
	Label    string            `json:"label"`
	Fields   map[string]string `json:"fields"`
	Created  time.Time         `json:"created"`
}

func accountInfo(a *dnsAccount) DNSAccountInfo {
	out := DNSAccountInfo{ID: a.ID, Provider: a.Provider, Name: a.info.Name, Label: a.Label, Fields: map[string]string{}, Created: a.CreatedAt}
	for _, f := range a.info.Fields {
		v := a.Credentials[f.Key]
		if f.Secret {
			v = dnsprov.Hint(v)
		}
		out.Fields[f.Key] = v
	}
	return out
}

// DNSAccountList lists the accounts, without asking the providers anything.
func (m *Manager) DNSAccountList(ctx context.Context) ([]DNSAccountInfo, error) {
	accts, err := m.dnsAccounts(ctx)
	if err != nil {
		return nil, err
	}
	out := []DNSAccountInfo{}
	for _, a := range accts {
		out = append(out, accountInfo(a))
	}
	return out, nil
}

var labelRe = regexp.MustCompile(`^[\p{L}\p{N} ._'&()@+-]{0,60}$`)

// checkAccount checks an account's label and credentials, then asks the
// provider whether the credentials work.
func checkAccount(ctx context.Context, provider, label string, creds map[string]string) (*dnsAccount, error) {
	info := dnsprov.Lookup(provider)
	if info == nil {
		return nil, usererr.New("dns_provider_unknown", truncateText(provider, 30))
	}
	label = strings.Join(strings.Fields(label), " ")
	if !labelRe.MatchString(label) {
		return nil, usererr.New("dns_account_label")
	}
	clean, bad := dnsprov.CheckCredentials(info, creds)
	if bad != "" {
		return nil, usererr.New("dns_credentials_invalid", truncateText(bad, 40))
	}
	if ip, ok := clean["client_ip"]; ok {
		if a, err := netip.ParseAddr(ip); err != nil || !a.Is4() || !publicIPv4(a) {
			return nil, usererr.New("dns_credentials_invalid", "client_ip")
		}
	}
	a, err := dnsClient(&store.DNSAccount{Provider: provider, Label: label, Credentials: clean})
	if err != nil {
		return nil, usererr.New("dns_provider_unknown", provider)
	}
	if err := a.prov.Verify(ctx); err != nil {
		if a.cf != nil {
			var ue *usererr.Error
			if errors.As(err, &ue) {
				return nil, err
			}
			return nil, usererr.New("cloudflare_token_invalid", err.Error())
		}
		return nil, dnsUserError(a, err, permZoneRead)
	}
	return a, nil
}

// sameCredentials reports whether an account with these credentials is
// already saved.
func sameCredentials(accts []*dnsAccount, provider string, creds map[string]string, except int64) bool {
	return slices.ContainsFunc(accts, func(a *dnsAccount) bool {
		if a.ID == except || a.Provider != provider || len(a.Credentials) != len(creds) {
			return false
		}
		for k, v := range creds {
			if a.Credentials[k] != v {
				return false
			}
		}
		return true
	})
}

// AddDNSAccount checks the credentials with the provider and saves them.
func (m *Manager) AddDNSAccount(ctx context.Context, provider, label string, creds map[string]string) (*DNSAccountInfo, error) {
	accts, err := m.dnsAccounts(ctx)
	if err != nil {
		return nil, err
	}
	if len(accts) >= maxDNSAccounts {
		return nil, usererr.New("dns_too_many_accounts", strconv.Itoa(maxDNSAccounts))
	}
	a, err := checkAccount(ctx, provider, label, creds)
	if err != nil {
		return nil, err
	}
	if sameCredentials(accts, a.Provider, a.Credentials, 0) {
		return nil, usererr.New("dns_account_exists")
	}
	if err := m.store.CreateDNSAccount(ctx, a.DNSAccount); err != nil {
		return nil, err
	}
	info := accountInfo(a)
	return &info, nil
}

// UpdateDNSAccount changes an account's label, and its credentials when
// creds is not empty (checked with the provider first).
func (m *Manager) UpdateDNSAccount(ctx context.Context, id int64, label string, creds map[string]string) (*DNSAccountInfo, error) {
	cur, err := m.dnsAccount(ctx, id)
	if err != nil {
		return nil, err
	}
	if len(creds) == 0 {
		label = strings.Join(strings.Fields(label), " ")
		if !labelRe.MatchString(label) {
			return nil, usererr.New("dns_account_label")
		}
		cur.Label = label
	} else {
		a, err := checkAccount(ctx, cur.Provider, label, creds)
		if err != nil {
			return nil, err
		}
		accts, err := m.dnsAccounts(ctx)
		if err != nil {
			return nil, err
		}
		if sameCredentials(accts, a.Provider, a.Credentials, id) {
			return nil, usererr.New("dns_account_exists")
		}
		cur.Label, cur.Credentials = a.Label, a.Credentials
	}
	if err := m.store.UpdateDNSAccount(ctx, cur.DNSAccount); err != nil {
		return nil, err
	}
	cur, err = m.dnsAccount(ctx, id)
	if err != nil {
		return nil, err
	}
	info := accountInfo(cur)
	return &info, nil
}

// DeleteDNSAccount forgets an account and returns it.
func (m *Manager) DeleteDNSAccount(ctx context.Context, id int64) (*DNSAccountInfo, error) {
	a, err := m.dnsAccount(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := m.store.DeleteDNSAccount(ctx, id); err != nil {
		return nil, err
	}
	info := accountInfo(a)
	return &info, nil
}

// DNSAccountTest is what checking an account found: its zones, and those
// of them that another account holds too.
type DNSAccountTest struct {
	Zones  []string     `json:"zones"`
	Shared []SharedZone `json:"shared"`
}

// TestDNSAccount asks the provider for the account's zones. When there are
// other accounts, their zones are listed too, to find the zones that more
// than one account holds.
func (m *Manager) TestDNSAccount(ctx context.Context, id int64) (*DNSAccountTest, error) {
	accts, err := m.dnsAccounts(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(accts, func(a *dnsAccount) bool { return a.ID == id })
	if i < 0 {
		return nil, store.ErrNotFound
	}
	a := accts[i]
	if err := a.prov.Verify(ctx); err != nil {
		return nil, dnsUserError(a, err, permZoneRead)
	}
	out := &DNSAccountTest{Zones: []string{}, Shared: []SharedZone{}}
	zones, states := m.allZones(ctx, accts)
	if st := states[i]; st.Code != "" {
		return nil, accountErr(st)
	}
	shared := sharedZones(zones)
	for _, z := range zones {
		if z.acct != a {
			continue
		}
		out.Zones = append(out.Zones, z.zone.Name)
		if s := shared[z.zone.Name]; s != nil {
			out.Shared = append(out.Shared, *s)
		}
	}
	slices.Sort(out.Zones)
	slices.SortFunc(out.Shared, func(x, y SharedZone) int { return strings.Compare(x.Zone, y.Zone) })
	return out, nil
}

// accountErr is the error of an account that could not list its zones.
func accountErr(st DNSAccountState) error {
	if st.Code == "operation_failed" {
		return errors.New(st.Detail)
	}
	return usererr.New(st.Code, st.Detail)
}

// DNSAccountTitle names an account for the activity log.
func DNSAccountTitle(a *DNSAccountInfo) string {
	if a.Label != "" {
		return a.Name + " (" + a.Label + ")"
	}
	return a.Name
}

// ---- which account validates a website's certificate ----

// SiteDNSName is one name of a website and the zone that holds it.
type SiteDNSName struct {
	Name     string `json:"name"`
	Zone     string `json:"zone,omitempty"`     // "" when no account holds it
	Provider string `json:"provider,omitempty"` // the provider's kind
	Account  string `json:"account,omitempty"`  // the provider and the account's label
}

// SiteDNS says which account's zone holds each name of a website, for DNS
// validation of its certificate.
type SiteDNS struct {
	Configured bool              `json:"configured"` // at least one account is saved
	Names      []SiteDNSName     `json:"names"`
	Failed     []DNSAccountState `json:"failed"` // accounts whose zones could not be listed
}

// SiteDNSProviders works out SiteDNS for a website.
func (m *Manager) SiteDNSProviders(ctx context.Context, siteID int64) (*SiteDNS, error) {
	site, err := m.store.SiteByID(ctx, siteID)
	if err != nil {
		return nil, err
	}
	accts, err := m.dnsAccounts(ctx)
	if err != nil {
		return nil, err
	}
	out := &SiteDNS{Configured: len(accts) > 0, Names: []SiteDNSName{}, Failed: []DNSAccountState{}}
	if len(accts) == 0 {
		return out, nil
	}
	zones, states := m.allZones(ctx, accts)
	for _, s := range states {
		if s.Code != "" {
			out.Failed = append(out.Failed, s)
		}
	}
	for _, n := range site.Names() {
		sn := SiteDNSName{Name: n}
		if z := zoneOf(zones, n); z != nil {
			sn.Zone, sn.Provider, sn.Account = z.zone.Name, z.acct.Provider, z.acct.title()
		}
		out.Names = append(out.Names, sn)
	}
	return out, nil
}

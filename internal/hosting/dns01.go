package hosting

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/dnsprov"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/validate"
)

// DNS-01 validation through the DNS provider accounts: each name is
// validated at the account whose zone holds it (the longest zone name that
// is the name or a parent of it). The panel adds the _acme-challenge TXT
// record, asks the zone's own name servers until each answers with it, and
// only then tells the CA to validate; the record is removed afterwards,
// also when the validation fails.

// lookupNS asks the DNS for a zone's name servers; tests replace it.
var lookupNS = func(ctx context.Context, zone string) ([]string, error) {
	ns, err := net.DefaultResolver.LookupNS(ctx, zone)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, n := range ns {
		if h := dnsprov.Fqdn(n.Host); h != "" && !slices.Contains(out, h) {
			out = append(out, h)
		}
		if len(out) == 8 {
			break
		}
	}
	return out, nil
}

// noNSWait is how long DNS-01 waits when the zone's name servers cannot be
// found; tests shorten it.
var noNSWait = time.Minute

// CertificateTimeout is how long a certificate job for the site may run.
// DNS validation waits for each name's record to reach the zone's name
// servers, up to 8 minutes a name at the slowest providers; HTTP
// validation keeps the 10 minutes it always had.
func CertificateTimeout(site *store.Site, opts IssueOptions) time.Duration {
	dns := usesDNS(site)
	if opts.DNS != nil {
		dns = *opts.DNS || slices.ContainsFunc(site.Aliases, validate.IsWildcard)
	}
	if !dns {
		return 10 * time.Minute
	}
	return min(10*time.Minute+time.Duration(len(site.Names()))*8*time.Minute, time.Hour)
}

// dnsSolverFor returns the solver for the names of a certificate, and the
// providers it uses, for the log.
func (m *Manager) dnsSolverFor(ctx context.Context, names []string, lg Logger) (dnsSolver, string, error) {
	accts, err := m.dnsAccounts(ctx)
	if err != nil {
		return nil, "", err
	}
	if len(accts) == 0 {
		return nil, "", errors.New("DNS validation needs a DNS provider account: add one in Settings → DNS providers")
	}
	// One Cloudflare account, as older versions had: as it always was.
	if len(accts) == 1 && accts[0].cf != nil {
		return accts[0].cf, "Cloudflare", nil
	}
	zones, states := m.allZones(ctx, accts)
	var failedAccts []string
	for _, st := range states {
		if st.Code != "" {
			failedAccts = append(failedAccts, st.Name)
			lg.Logf("Warning: the zones of %s could not be listed: %s%s", st.Name, st.Detail, dnsJobHint(st.Code))
		}
	}
	s := &providerSolver{at: map[string]*zoneAt{}}
	var missing, via []string
	for _, n := range names {
		z := zoneOf(zones, n)
		if z == nil {
			missing = append(missing, n)
			continue
		}
		s.at[strings.TrimPrefix(n, "*.")] = z
		if t := z.acct.title(); !slices.Contains(via, t) {
			via = append(via, t)
		}
	}
	if len(missing) > 0 {
		msg := fmt.Sprintf("no zone of the DNS provider accounts holds %s: add the account of the domain's DNS in Settings → DNS providers", strings.Join(missing, ", "))
		if len(failedAccts) > 0 {
			msg += fmt.Sprintf(" (the zones of %s could not be listed)", strings.Join(failedAccts, ", "))
		}
		return nil, "", errors.New(msg)
	}
	return s, strings.Join(via, ", "), nil
}

// providerSolver publishes each name's record at its zone's account.
type providerSolver struct {
	at map[string]*zoneAt // by name, without "*."
}

func (s *providerSolver) Present(ctx context.Context, fqdn, value string, lg Logger) (func(), error) {
	name := strings.TrimPrefix(fqdn, "_acme-challenge.")
	z := s.at[name]
	if z == nil {
		return nil, fmt.Errorf("no DNS provider account holds %s", name)
	}
	if z.acct.cf != nil {
		return z.acct.cf.Present(ctx, fqdn, value, lg)
	}
	return presentAt(ctx, z, fqdn, value, lg)
}

// presentAt adds the TXT record fqdn=value in the zone, waits until the
// zone's name servers answer with it, and returns a function that removes
// it.
func presentAt(ctx context.Context, z *zoneAt, fqdn, value string, lg Logger) (func(), error) {
	p, zone, info := z.acct.prov, z.zone, z.acct.info
	spec := dnsprov.Spec{Type: "TXT", Name: fqdn, Content: value, TTL: max(120, info.MinTTL)}
	rec, err := p.Create(ctx, zone, spec)
	if err != nil {
		// The record may have been made even though the answer was lost.
		removeTXT(ctx, z, fqdn, value, lg)
		code, _ := errState(dnsUserError(z.acct, err, permDNSEdit))
		return nil, fmt.Errorf("add the DNS record %s at %s: %w%s", fqdn, z.acct.title(), err, dnsJobHint(code))
	}
	cleanup := func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if err := p.Delete(ctx, zone, *rec); err != nil {
			lg.Logf("Warning: could not delete the DNS record %s: %v", fqdn, err)
		}
	}
	servers := zone.NameServers
	if len(servers) == 0 {
		qctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		servers, err = lookupNS(qctx, zone.Name)
		cancel()
		if err != nil || len(servers) == 0 {
			lg.Logf("Could not find the name servers of %s; waiting %s for the record to spread", zone.Name, noNSWait)
			select {
			case <-ctx.Done():
				cleanup()
				return nil, ctx.Err()
			case <-time.After(noNSWait):
			}
			return cleanup, nil
		}
	}
	lg.Logf("Waiting until %s answer with the new DNS record", strings.Join(servers, ", "))
	if err := waitTXT(ctx, servers, fqdn, value, info.Wait); err != nil {
		cleanup()
		return nil, err
	}
	return cleanup, nil
}

// removeTXT deletes the TXT records fqdn=value of the zone, if any.
func removeTXT(ctx context.Context, z *zoneAt, fqdn, value string, lg Logger) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	recs, _, err := z.acct.prov.Records(ctx, z.zone, fqdn)
	if err != nil {
		return
	}
	for _, r := range recs {
		if r.Type == "TXT" && r.Name == fqdn && dnsprov.TXTText(r.Content) == value {
			if err := z.acct.prov.Delete(ctx, z.zone, r); err != nil {
				lg.Logf("Warning: could not delete the DNS record %s: %v", fqdn, err)
			}
		}
	}
}

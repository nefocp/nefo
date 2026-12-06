package api

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/nefocp/nefo/internal/store"
)

// addDNSAccount saves a DNS provider account without asking the provider.
func addDNSAccount(t *testing.T, e *testEnv, provider string, creds map[string]string) int64 {
	t.Helper()
	a := &store.DNSAccount{Provider: provider, Credentials: creds}
	if err := e.store.CreateDNSAccount(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	return a.ID
}

// The DNS routes need a session and an account, and check IDs before they
// ask a provider anything (the hosting package tests the providers' side).
func TestDNSRoutes(t *testing.T) {
	e := newEnv(t)
	if res, _ := e.do(t, "GET", "/api/dns/zones", nil, nil); res.StatusCode != 401 {
		t.Fatalf("without a session: %d", res.StatusCode)
	}
	e.login(t)
	if res, out := e.do(t, "GET", "/api/dns/zones", nil, nil); res.StatusCode != 400 || out["error"] != "dns_not_configured" {
		t.Fatalf("without an account: %d %v", res.StatusCode, out)
	}
	if res, out := e.do(t, "POST", "/api/sites/1/dns/plan", map[string]any{}, nil); res.StatusCode != 404 {
		t.Fatalf("plan for a missing site: %d %v", res.StatusCode, out)
	}
	cf := strconv.FormatInt(addDNSAccount(t, e, "cloudflare", map[string]string{"token": "token"}), 10)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/dns/zones/not-an-id/records"},
		{"GET", "/api/dns/zones/99-example.com/records"},
		{"GET", "/api/dns/zones/0-example.com/records"},
		{"DELETE", "/api/dns/zones/0000000000000000000000000000c0de/records/x"},
		{"DELETE", "/api/dns/zones/" + cf + "-0000000000000000000000000000c0de/records/x"},
		{"PUT", "/api/dns/zones/0000000000000000000000000000c0de/records/..%2f..%2fuser"},
		{"PUT", "/api/dns/zones/" + cf + "-..%2fuser/records/0000000000000000000000000000c0de"},
	} {
		var body any
		if c.method == "PUT" {
			body = map[string]any{"type": "A", "name": "www", "content": "203.0.113.10"}
		}
		if res, out := e.do(t, c.method, c.path, body, nil); res.StatusCode != 404 {
			t.Errorf("%s %s: %d %v", c.method, c.path, res.StatusCode, out)
		}
	}
	if res, out := e.do(t, "POST", "/api/dns/zones/0000000000000000000000000000c0de/purge", map[string]any{"everything": true, "extra": 1}, nil); res.StatusCode != 400 {
		t.Fatalf("unknown field: %d %v", res.StatusCode, out)
	}
}

// Settings → DNS providers: secret credentials never come back, read-only
// keys get no credential at all, bad input is refused before any provider
// is asked, and every change is in the audit log.
func TestDNSProviderRoutes(t *testing.T) {
	e := newEnv(t)
	if res, _ := e.do(t, "GET", "/api/settings/dns-providers", nil, nil); res.StatusCode != 401 {
		t.Fatalf("without a session: %d", res.StatusCode)
	}
	e.login(t)
	res, out := e.do(t, "GET", "/api/settings/dns-providers", nil, nil)
	if res.StatusCode != 200 || len(out["accounts"].([]any)) != 0 {
		t.Fatalf("no accounts: %d %v", res.StatusCode, out)
	}
	var kinds []string
	for _, p := range out["providers"].([]any) {
		p := p.(map[string]any)
		kinds = append(kinds, p["kind"].(string))
		if _, ok := p["fields"].([]any); !ok {
			t.Errorf("%s has no fields", p["kind"])
		}
	}
	if got := strings.Join(kinds, ","); got != "cloudflare,digitalocean,hetzner,vultr,linode,route53,porkbun,namecheap,gandi" {
		t.Errorf("providers = %s", got)
	}

	for _, c := range []struct {
		body map[string]any
		code string
	}{
		{map[string]any{"provider": "godaddy", "credentials": map[string]string{"token": "x"}}, "dns_provider_unknown"},
		{map[string]any{"provider": "digitalocean", "credentials": map[string]string{}}, "dns_credentials_invalid"},
		{map[string]any{"provider": "digitalocean", "credentials": map[string]string{"token": "a b"}}, "dns_credentials_invalid"},
		{map[string]any{"provider": "digitalocean", "credentials": map[string]string{"token": "abc", "extra": "1"}}, "dns_credentials_invalid"},
		{map[string]any{"provider": "digitalocean", "label": "<script>", "credentials": map[string]string{"token": "abc"}}, "dns_account_label"},
		{map[string]any{"provider": "namecheap", "credentials": map[string]string{"api_user": "u", "api_key": "k", "client_ip": "10.0.0.1"}}, "dns_credentials_invalid"},
	} {
		if res, out := e.do(t, "POST", "/api/settings/dns-providers", c.body, nil); res.StatusCode != 400 || out["error"] != c.code {
			t.Errorf("%v: %d %v", c.body, res.StatusCode, out)
		}
	}
	if res, out := e.do(t, "POST", "/api/settings/dns-providers", map[string]any{"provider": "digitalocean", "extra": 1}, nil); res.StatusCode != 400 {
		t.Errorf("unknown field: %d %v", res.StatusCode, out)
	}

	// Accounts saved earlier (as the update from 0.26 makes the
	// Cloudflare one): listed with the secrets' last characters only.
	cf := addDNSAccount(t, e, "cloudflare", map[string]string{"token": "cf-secret-token-1234"})
	r53 := addDNSAccount(t, e, "route53", map[string]string{"access_key_id": "AKIAEXAMPLEKEY", "secret_access_key": "aws/Secret+Key/wJalrXUtnFEMI9999"})
	res, out = e.do(t, "GET", "/api/settings/dns-providers", nil, nil)
	raw, _ := json.Marshal(out)
	if res.StatusCode != 200 || strings.Contains(string(raw), "cf-secret-token") || strings.Contains(string(raw), "wJalrXUtnFEMI") {
		t.Fatalf("secrets answered: %s", raw)
	}
	accts := out["accounts"].([]any)
	if len(accts) != 2 || accts[0].(map[string]any)["fields"].(map[string]any)["token"] != "…1234" ||
		accts[1].(map[string]any)["fields"].(map[string]any)["access_key_id"] != "AKIAEXAMPLEKEY" {
		t.Fatalf("accounts = %s", raw)
	}

	// A read-only key sees the accounts without any credential.
	ro, _ := e.createKey(t, map[string]any{"name": "monitor", "access": "read"})
	res, out = e.keyDo(t, "GET", "/api/settings/dns-providers", ro, nil, nil)
	raw, _ = json.Marshal(out)
	if res.StatusCode != 200 || strings.Contains(string(raw), "AKIA") || strings.Contains(string(raw), "1234") || len(out["accounts"].([]any)) != 2 {
		t.Fatalf("read-only: %d %s", res.StatusCode, raw)
	}
	if res, _ := e.keyDo(t, "DELETE", "/api/settings/dns-providers/"+strconv.FormatInt(cf, 10), ro, nil, nil); res.StatusCode != 403 {
		t.Fatalf("read-only delete: %d", res.StatusCode)
	}

	// The label alone changes without asking the provider.
	id := strconv.FormatInt(r53, 10)
	if res, out := e.do(t, "PUT", "/api/settings/dns-providers/"+id, map[string]any{"label": "Shop  account"}, nil); res.StatusCode != 200 || out["label"] != "Shop account" {
		t.Fatalf("label: %d %v", res.StatusCode, out)
	}
	if res, out := e.do(t, "PUT", "/api/settings/dns-providers/"+id, map[string]any{"label": "<b>"}, nil); res.StatusCode != 400 || out["error"] != "dns_account_label" {
		t.Fatalf("bad label: %d %v", res.StatusCode, out)
	}
	for _, p := range []string{"/api/settings/dns-providers/999", "/api/settings/dns-providers/abc", "/api/settings/dns-providers/0"} {
		if res, _ := e.do(t, "DELETE", p, nil, nil); res.StatusCode != 404 {
			t.Errorf("DELETE %s: %d", p, res.StatusCode)
		}
		if res, _ := e.do(t, "POST", p+"/test", nil, nil); res.StatusCode != 404 {
			t.Errorf("POST %s/test: %d", p, res.StatusCode)
		}
	}
	if res, _ := e.do(t, "DELETE", "/api/settings/dns-providers/"+id, nil, nil); res.StatusCode != 204 {
		t.Fatalf("delete: %d", res.StatusCode)
	}
	if res, _ := e.do(t, "GET", "/api/sites/1/dns-provider", nil, nil); res.StatusCode != 404 {
		t.Errorf("missing site: %d", res.StatusCode)
	}

	entries, err := e.store.RecentAudit(context.Background(), 20)
	if err != nil {
		t.Fatal(err)
	}
	var log []string
	for _, en := range entries {
		if strings.HasPrefix(en.Action, "dns_account") {
			log = append(log, en.Action+" "+en.Detail)
		}
	}
	if got := strings.Join(log, "; "); got != "dns_account_removed Amazon Route 53 (Shop account); dns_account_changed Amazon Route 53 (Shop account)" {
		t.Errorf("audit = %s", got)
	}
}

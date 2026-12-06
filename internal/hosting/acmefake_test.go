package hosting

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeACME is an ACME server (RFC 8555) as far as golang.org/x/crypto/acme
// uses it for an order with dns-01 challenges. It does not check the JWS
// signatures; it checks what matters here: when a challenge is accepted,
// the TXT record _acme-challenge.<name> must hold the key authorization's
// digest, read through txt (the fake DNS providers' records).
type fakeACME struct {
	t   *testing.T
	srv *httptest.Server
	txt func(name string) []string

	mu      sync.Mutex
	nonce   int
	thumb   string // the account key's JWK thumbprint
	authz   []*fakeAuthz
	orders  []*fakeOrder
	checked []string // "name ok" or "name failed", in order
	caKey   *ecdsa.PrivateKey
	caCert  *x509.Certificate
	caDER   []byte
}

type fakeAuthz struct {
	name     string
	wildcard bool
	status   string
	token    string
}

type fakeOrder struct {
	names  []string
	authz  []int
	status string
	cert   []byte
}

func newFakeACME(t *testing.T, txt func(name string) []string) *fakeACME {
	f := &fakeACME{t: t, txt: txt}
	f.caKey, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Fake ACME CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), IsCA: true,
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	f.caDER, _ = x509.CreateCertificate(rand.Reader, tmpl, tmpl, &f.caKey.PublicKey, f.caKey)
	f.caCert, _ = x509.ParseCertificate(f.caDER)
	f.srv = httptest.NewServer(f)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeACME) url(p string) string { return f.srv.URL + p }

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (f *fakeACME) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nonce++
	w.Header().Set("Replay-Nonce", fmt.Sprintf("nonce-%d", f.nonce))
	w.Header().Set("Cache-Control", "no-store")
	send := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	if r.URL.Path == "/dir" {
		send(200, map[string]any{"newNonce": f.url("/nonce"), "newAccount": f.url("/account"), "newOrder": f.url("/new-order"),
			"revokeCert": f.url("/revoke"), "keyChange": f.url("/key-change")})
		return
	}
	if r.URL.Path == "/nonce" {
		w.WriteHeader(http.StatusOK)
		return
	}
	if r.Method != http.MethodPost {
		send(405, map[string]any{"type": "urn:ietf:params:acme:error:malformed", "detail": "POST only"})
		return
	}
	var jws struct {
		Protected string `json:"protected"`
		Payload   string `json:"payload"`
	}
	if err := json.NewDecoder(r.Body).Decode(&jws); err != nil {
		send(400, map[string]any{"type": "urn:ietf:params:acme:error:malformed", "detail": err.Error()})
		return
	}
	protected, _ := base64.RawURLEncoding.DecodeString(jws.Protected)
	payload, _ := base64.RawURLEncoding.DecodeString(jws.Payload)
	var id int
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) == 2 {
		fmt.Sscan(parts[1], &id)
	}
	switch parts[0] {
	case "account":
		var h struct {
			JWK map[string]string `json:"jwk"`
		}
		json.Unmarshal(protected, &h)
		// RFC 7638: the required members in lexical order.
		sum := sha256.Sum256([]byte(fmt.Sprintf(`{"crv":"%s","kty":"%s","x":"%s","y":"%s"}`, h.JWK["crv"], h.JWK["kty"], h.JWK["x"], h.JWK["y"])))
		var in struct {
			OnlyReturnExisting bool `json:"onlyReturnExisting"`
		}
		json.Unmarshal(payload, &in)
		w.Header().Set("Location", f.url("/acct/1"))
		if in.OnlyReturnExisting {
			// A new client of a registered key looks its account up.
			if f.thumb != b64(sum[:]) {
				send(400, map[string]any{"type": "urn:ietf:params:acme:error:accountDoesNotExist", "detail": "no account"})
				return
			}
			send(200, map[string]any{"status": "valid"})
			return
		}
		f.thumb = b64(sum[:])
		send(201, map[string]any{"status": "valid"})
	case "new-order":
		var in struct {
			Identifiers []struct{ Type, Value string } `json:"identifiers"`
		}
		json.Unmarshal(payload, &in)
		o := &fakeOrder{status: "pending"}
		for _, ident := range in.Identifiers {
			o.names = append(o.names, ident.Value)
			name, wild := strings.CutPrefix(ident.Value, "*.")
			f.authz = append(f.authz, &fakeAuthz{name: name, wildcard: wild, status: "pending", token: fmt.Sprintf("tok%d_%s", len(f.authz), strings.ReplaceAll(name, ".", "-"))})
			o.authz = append(o.authz, len(f.authz)-1)
		}
		f.orders = append(f.orders, o)
		oid := len(f.orders) - 1
		w.Header().Set("Location", f.url(fmt.Sprintf("/order/%d", oid)))
		send(201, f.orderJSON(oid))
	case "authz":
		send(200, f.authzJSON(id))
	case "chal":
		a := f.authz[id]
		sum := sha256.Sum256([]byte(a.token + "." + f.thumb))
		want := b64(sum[:])
		if slices.Contains(f.txt("_acme-challenge."+a.name), want) {
			a.status = "valid"
			f.checked = append(f.checked, a.name+" ok")
		} else {
			a.status = "invalid"
			f.checked = append(f.checked, a.name+" failed")
		}
		send(200, f.chalJSON(id))
	case "order":
		send(200, f.orderJSON(id))
	case "finalize":
		o := f.orders[id]
		var in struct {
			CSR string `json:"csr"`
		}
		json.Unmarshal(payload, &in)
		der, _ := base64.RawURLEncoding.DecodeString(in.CSR)
		csr, err := x509.ParseCertificateRequest(der)
		if err != nil || !slices.Equal(csr.DNSNames, o.names) {
			send(400, map[string]any{"type": "urn:ietf:params:acme:error:badCSR", "detail": "the CSR's names are not the order's"})
			return
		}
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(int64(100 + id)), Subject: pkix.Name{CommonName: o.names[0]}, DNSNames: o.names,
			NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(90 * 24 * time.Hour)}
		o.cert, _ = x509.CreateCertificate(rand.Reader, tmpl, f.caCert, csr.PublicKey, f.caKey)
		o.status = "valid"
		w.Header().Set("Location", f.url(fmt.Sprintf("/order/%d", id)))
		send(200, f.orderJSON(id))
	case "cert":
		w.Header().Set("Content-Type", "application/pem-certificate-chain")
		pem.Encode(w, &pem.Block{Type: "CERTIFICATE", Bytes: f.orders[id].cert})
		pem.Encode(w, &pem.Block{Type: "CERTIFICATE", Bytes: f.caDER})
	default:
		send(404, map[string]any{"type": "urn:ietf:params:acme:error:malformed", "detail": "no route " + r.URL.Path})
	}
}

func (f *fakeACME) chalJSON(id int) map[string]any {
	a := f.authz[id]
	return map[string]any{"type": "dns-01", "url": f.url(fmt.Sprintf("/chal/%d", id)), "token": a.token, "status": a.status}
}

func (f *fakeACME) authzJSON(id int) map[string]any {
	a := f.authz[id]
	v := map[string]any{"identifier": map[string]any{"type": "dns", "value": a.name}, "status": a.status, "wildcard": a.wildcard,
		"challenges": []any{f.chalJSON(id), map[string]any{"type": "http-01", "url": f.url("/chal-http"), "token": "x", "status": "pending"}}}
	if a.status == "invalid" {
		v["challenges"].([]any)[0].(map[string]any)["error"] = map[string]any{"type": "urn:ietf:params:acme:error:unauthorized", "detail": "No TXT record found at _acme-challenge." + a.name}
	}
	return v
}

func (f *fakeACME) orderJSON(id int) map[string]any {
	o := f.orders[id]
	var urls []string
	ready := true
	for _, a := range o.authz {
		urls = append(urls, f.url(fmt.Sprintf("/authz/%d", a)))
		if f.authz[a].status != "valid" {
			ready = false
		}
		if f.authz[a].status == "invalid" {
			o.status = "invalid"
		}
	}
	if o.status == "pending" && ready {
		o.status = "ready"
	}
	var ids []any
	for _, n := range o.names {
		ids = append(ids, map[string]any{"type": "dns", "value": n})
	}
	v := map[string]any{"status": o.status, "identifiers": ids, "authorizations": urls, "finalize": f.url(fmt.Sprintf("/finalize/%d", id))}
	if o.status == "valid" {
		v["certificate"] = f.url(fmt.Sprintf("/cert/%d", id))
	}
	return v
}

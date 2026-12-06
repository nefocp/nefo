package wptoolkit

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

func TestLoginToken(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		tok, err := newLoginToken()
		if err != nil {
			t.Fatal(err)
		}
		if !selectorRe.MatchString(tok.selector) || !secretRe.MatchString(tok.secret) {
			t.Fatalf("token %q", tok)
		}
		// The plugin's pattern for what the browser posts.
		if !regexp.MustCompile(`^([a-f0-9]{16})\.([A-Za-z0-9_-]{43})$`).MatchString(tok.String()) {
			t.Fatalf("token string %q", tok)
		}
		raw, err := base64.RawURLEncoding.DecodeString(tok.secret)
		if err != nil || len(raw) != 32 {
			t.Fatalf("secret is not 256 bits: %q", tok.secret)
		}
		if seen[tok.selector] || seen[tok.secret] {
			t.Fatal("a token came twice")
		}
		seen[tok.selector], seen[tok.secret] = true, true
	}
}

func TestLoginHash(t *testing.T) {
	// What the plugin computes: hash('sha256', "nefo-login\n" . NEFO_LOGIN_SITE . "\n" . (int) $t['u'] . "\n" . $secret).
	sum := sha256.Sum256([]byte("nefo-login\nexample.com\n7\nsecret"))
	if got := loginHash("example.com", 7, "secret"); got != hex.EncodeToString(sum[:]) {
		t.Fatalf("hash = %s", got)
	}
	base := loginHash("example.com", 7, "secret")
	for _, other := range []string{
		loginHash("other.com", 7, "secret"),   // bound to the site
		loginHash("example.com", 8, "secret"), // bound to the user
		loginHash("example.com", 7, "secreT"),
	} {
		if other == base {
			t.Fatal("hash does not depend on all its inputs")
		}
	}
	// The same input line by line in the plugin's source.
	if !strings.Contains(loginPluginSource, `hash( 'sha256', "nefo-login\n" . NEFO_LOGIN_SITE . "\n" . (int) $t['u'] . "\n" . $m[2] )`) {
		t.Fatal("the plugin hashes differently")
	}
}

func TestRenderLoginPlugin(t *testing.T) {
	b, err := renderLoginPlugin("shop.example.com")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, want := range []string{
		"<?php\n",
		"define( 'NEFO_LOGIN_VERSION', '" + loginPluginVersion + "' );",
		"define( 'NEFO_LOGIN_SITE', 'shop.example.com' );",
		"Version: " + loginPluginVersion,
		"if ( ! defined( 'ABSPATH' ) ) {",
		// only our requests, only POST, the field the panel sends
		"if ( ! isset( $_GET['" + loginQuery + "'] ) ) {",
		"'POST' !== $_SERVER['REQUEST_METHOD']",
		"$_POST['" + LoginField + "']",
		"$name = 'nefo_login_' . $m[1];",
		// expiry, constant-time compare, one use, administrators only
		"time() > (int) $t['e']",
		"hash_equals( $t['h'], $want )",
		"if ( 1 !== (int) $deleted ) {",
		"in_array( 'administrator', (array) $user->roles, true )",
		"wp_set_auth_cookie( $user->ID, false );",
		"header( 'Referrer-Policy: no-referrer' );",
		"nocache_headers();",
		"add_action( 'init', 'nefo_login_handle', -1000000 );",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("plugin lacks %q", want)
		}
	}
	if strings.Contains(src, "{{") {
		t.Error("a placeholder was left")
	}
	// The comparison comes before the delete, so a wrong guess cannot use
	// up someone's token; the delete comes before the sign-in.
	if i, j, k := strings.Index(src, "hash_equals"), strings.Index(src, "1 !== (int) $deleted"), strings.Index(src, "wp_set_auth_cookie"); !(i < j && j < k) {
		t.Error("checks out of order")
	}
	// PHP 5.6 still runs old sites: no ?? and no PHP 7 constants.
	if strings.Contains(src, "??") || strings.Contains(src, "PHP_INT_MIN") {
		t.Error("the plugin needs a newer PHP")
	}
	for _, bad := range []string{"", "a'b.com", "x.com');system('id", "../x"} {
		if _, err := renderLoginPlugin(bad); err == nil {
			t.Errorf("rendered for %q", bad)
		}
	}
}

func mkWordPress(t *testing.T, k *Toolkit, site *store.Site) string {
	t.Helper()
	wpc := filepath.Join(k.public(site), "wp-content")
	if err := os.MkdirAll(filepath.Join(wpc, "plugins"), 0o755); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(wpc, "mu-plugins", loginPluginFile)
}

func TestInstallLoginPlugin(t *testing.T) {
	r := &fakeRunner{}
	k, _ := newKit(t, r)
	site := newSite(t, k, "example.com", "example_com")

	// Not a WordPress folder yet.
	_, err := k.InstallLoginPlugin(site)
	var ue *usererr.Error
	if !errors.As(err, &ue) || ue.Code != "wp_content_missing" {
		t.Fatalf("without wp-content: %v", err)
	}

	file := mkWordPress(t, k, site)
	if inst, cur := k.LoginPluginState(site); inst || cur {
		t.Fatal("plugin reported before it was installed")
	}
	changed, err := k.InstallLoginPlugin(site)
	if err != nil || !changed {
		t.Fatalf("install: %v %v", changed, err)
	}
	want, _ := renderLoginPlugin("example.com")
	if got := readFile(t, file); got != string(want) {
		t.Fatal("wrong content")
	}
	if fi, _ := os.Stat(file); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o644 {
		t.Fatalf("mode %v", fi.Mode())
	}
	if inst, cur := k.LoginPluginState(site); !inst || !cur {
		t.Fatal("state after install")
	}
	if changed, err := k.InstallLoginPlugin(site); err != nil || changed {
		t.Fatalf("second install wrote again: %v %v", changed, err)
	}

	// An older plugin (or one the site changed) is rewritten at start;
	// a site without the plugin gets none.
	writeFile(t, file, "<?php // old")
	if inst, cur := k.LoginPluginState(site); !inst || cur {
		t.Fatal("old plugin taken for current")
	}
	if changed, err := k.RefreshLoginPlugin(site); err != nil || !changed || readFile(t, file) != string(want) {
		t.Fatalf("refresh: %v %v", changed, err)
	}
	other := newSite(t, k, "other.com", "other_com")
	otherFile := mkWordPress(t, k, other)
	if changed, err := k.RefreshLoginPlugin(other); err != nil || changed {
		t.Fatalf("refresh added a plugin: %v %v", changed, err)
	}
	if _, err := os.Stat(otherFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("plugin added to a site without it")
	}

	// Off: the file goes and the tokens are cleaned up.
	if err := k.RemoveLoginPlugin(context.Background(), site); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("plugin still there")
	}
	if lines := r.wpLines(); len(lines) != 1 || lines[0] != "eval-file -" || !strings.Contains(r.calls[0].stdin, "esc_like('nefo_login_')") {
		t.Fatalf("cleanup: %q", lines)
	}
	if err := k.RemoveLoginPlugin(context.Background(), site); err != nil {
		t.Fatalf("second remove: %v", err)
	}
}

// loginAnswer is wp-cli storing a token: it checks the script's input
// like the PHP does and prints the result.
func loginAnswer(t *testing.T, got *map[string]any, out string) func(c call) (string, error) {
	return func(c call) (string, error) {
		if c.wpLine() != "eval-file -" {
			return "", cliFail("unexpected " + c.wpLine())
		}
		m := regexp.MustCompile(`base64_decode\('([A-Za-z0-9+/=]+)'\)`).FindStringSubmatch(c.stdin)
		if m == nil {
			t.Fatalf("no input in script:\n%s", c.stdin)
		}
		b, _ := base64.StdEncoding.DecodeString(m[1])
		if err := json.Unmarshal(b, got); err != nil {
			t.Fatal(err)
		}
		return out, nil
	}
}

func TestLogin(t *testing.T) {
	r := &fakeRunner{}
	k, _ := newKit(t, r)
	site := newSite(t, k, "example.com", "example_com")
	site.Aliases = []string{"www.example.com"}
	var in map[string]any
	r.answer = loginAnswer(t, &in, "Warning: noise from a plugin\npanel-wp-ok {\"user\":\"boss\",\"url\":\"https:\\/\\/www.example.com\\/\"}\n")

	l, err := k.Login(context.Background(), site, 3)
	if err != nil {
		t.Fatal(err)
	}
	if l.URL != "https://www.example.com/?nefo-login" || l.Field != "nefo_login" || l.User != "boss" || l.ExpiresIn != 60 {
		t.Fatalf("login = %+v", l)
	}
	sel, secret, ok := strings.Cut(l.Token, ".")
	if !ok || !selectorRe.MatchString(sel) || !secretRe.MatchString(secret) {
		t.Fatalf("token %q", l.Token)
	}
	// The site gets the hash, the selector and the expiry, never the secret.
	if in["selector"] != sel || in["hash"] != loginHash("example.com", 3, secret) || in["site"] != "example.com" ||
		in["user"] != float64(3) || in["version"] != loginPluginVersion {
		t.Fatalf("stored %v", in)
	}
	if exp := int64(in["expires"].(float64)); exp != k.now().Add(60*time.Second).Unix() {
		t.Fatalf("expires %d", exp)
	}
	for _, c := range r.calls {
		if strings.Contains(c.stdin, secret) || strings.Contains(strings.Join(c.args, " "), secret) ||
			strings.Contains(strings.Join(c.args, " "), in["hash"].(string)) {
			t.Fatal("the secret or its hash reached wp-cli's command line or input")
		}
		if c.user() != "example_com" {
			t.Fatalf("ran as %q", c.user())
		}
	}
	// Each sign-in gets a new token.
	l2, err := k.Login(context.Background(), site, 3)
	if err != nil || l2.Token == l.Token {
		t.Fatalf("second token: %v", err)
	}

	for _, tc := range []struct {
		out, code string
		err       error
	}{
		{err: cliFail("This user is not an administrator."), code: "wp_not_admin"},
		{err: cliFail("The sign-in plugin did not load."), code: "wp_login_plugin_not_loaded"},
		{out: "panel-wp-ok {\"user\":\"boss\",\"url\":\"https:\\/\\/evil.com\\/\"}\n", code: "wp_login_address"},
		{out: "nothing\n"},
		{err: cliFail("Error establishing a database connection.")},
	} {
		r.answer = func(c call) (string, error) { return tc.out, tc.err }
		_, err := k.Login(context.Background(), site, 3)
		var ue *usererr.Error
		if tc.code != "" && (!errors.As(err, &ue) || ue.Code != tc.code) {
			t.Errorf("%q %v: got %v, want %s", tc.out, tc.err, err, tc.code)
		}
		if err == nil {
			t.Errorf("%q %v: no error", tc.out, tc.err)
		}
	}
	if _, err := k.Login(context.Background(), site, 0); err == nil {
		t.Fatal("user 0 accepted")
	}
}

func TestLoginURL(t *testing.T) {
	site := &store.Site{Domain: "example.com", Aliases: []string{"www.example.com"}}
	forced := &store.Site{Domain: "example.com", SSL: true, ForceHTTPS: true}
	for _, tc := range []struct {
		site      *store.Site
		raw, want string
	}{
		{site, "https://example.com/", "https://example.com/?nefo-login"},
		{site, "http://example.com", "http://example.com/?nefo-login"},
		{site, "https://WWW.Example.com/", "https://www.example.com/?nefo-login"},
		{site, "https://example.com/wp", "https://example.com/wp/?nefo-login"},
		{site, "http://example.com:8080/", "http://example.com:8080/?nefo-login"},
		{forced, "http://example.com/", "https://example.com/?nefo-login"}, // a redirect would drop the POST
		{site, "https://evil.com/", ""},
		{site, "https://example.com.evil.com/", ""},
		{site, "https://user:pw@example.com/", ""},
		{site, "javascript:alert(1)//example.com/", ""},
		{site, "ftp://example.com/", ""},
		{site, "//example.com/", ""},
		{site, "https://example.com/a b/", ""},
		{site, "https://example.com/../x/", ""},
		{site, "https://example.com/?x=1\"><script>", "https://example.com/?nefo-login"}, // the query is never taken
		{site, "https://example.com:99999/", ""},
		{site, "", ""},
	} {
		got, err := loginURL(tc.site, tc.raw)
		if got != tc.want || (tc.want == "") != (err != nil) {
			t.Errorf("loginURL(%q) = %q, %v; want %q", tc.raw, got, err, tc.want)
		}
	}
}

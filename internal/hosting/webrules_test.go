package hosting

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

func ruleErr(err error) string {
	var ue *usererr.Error
	if errors.As(err, &ue) {
		return ue.Code
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func TestNormalizeProtectPath(t *testing.T) {
	for in, want := range map[string]string{
		"/":                            "/",
		"/wp-admin/":                   "/wp-admin",
		" /wp-admin ":                  "/wp-admin",
		"/a/b.c/d_e~f-g":               "/a/b.c/d_e~f-g",
		"/report.pdf":                  "/report.pdf",
		"/" + strings.Repeat("a", 199): "/" + strings.Repeat("a", 199),
	} {
		if got, ok := NormalizeProtectPath(in); !ok || got != want {
			t.Errorf("%q: got %q %v, want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{
		"", "wp-admin", "//", "/a//b", "/a/./b", "/./a", "/..", "/a/../b", "/a..b",
		"/.well-known/acme-challenge/", "/.well-known", "/.panel/deploy/1", "/.panel", "/a/.git",
		"/a b", "/a\tb", "/a\nb", "/a\rb", "/a;b", `/a"b`, "/a'b", "/a$b", "/a{b}", "/a%70", "/a?b", "/a#b",
		`/a\b`, "/a*", "/é", "/a\x00", "/" + strings.Repeat("a", 200),
	} {
		if got, ok := NormalizeProtectPath(in); ok {
			t.Errorf("%q accepted as %q", in, got)
		}
	}
}

func TestNormalizeRedirectFrom(t *testing.T) {
	for _, c := range []struct {
		in     string
		prefix bool
		want   string
	}{
		{"/old", false, "/old"},
		{"/old/", false, "/old/"},
		{"/old/", true, "/old"},
		{"/", true, "/"},
		{"/", false, "/"},
		{"/caf%c3%a9", false, "/caf%C3%A9"},
		{"/.well-known/security.txt", false, "/.well-known/security.txt"},
		{"/.panelx", true, "/.panelx"},
	} {
		if got, ok := normalizeRedirectFrom(c.in, c.prefix); !ok || got != c.want {
			t.Errorf("%q prefix=%v: got %q %v, want %q", c.in, c.prefix, got, ok, c.want)
		}
	}
	for _, c := range []struct {
		in     string
		prefix bool
	}{
		{"", false}, {"old", false}, {"/a//b", false}, {"/a/../b", false}, {"/a/./b", true},
		{"/.well-known/acme-challenge/x", false}, {"/.well-known/acme-challenge", true}, {"/.well-known", true},
		{"/.panel/deploy/1", false}, {"/.panel", true}, {"/.panel", false},
		{"/a b", false}, {"/a?b", false}, {"/a#b", false}, {`/a"b`, false}, {"/a$b", false}, {"/a{b}", false},
		{"/a;b", false}, {"/a\nb", false}, {"/a%zz", false}, {"/a%", false}, {`/a\b`, false},
		{"/" + strings.Repeat("a", 200), false},
	} {
		if got, ok := normalizeRedirectFrom(c.in, c.prefix); ok {
			t.Errorf("%q prefix=%v accepted as %q", c.in, c.prefix, got)
		}
	}
}

func TestParseRedirectTo(t *testing.T) {
	for in, want := range map[string]string{
		"https://example.org":                 "https://example.org",
		"HTTPS://Example.ORG/Path":            "https://example.org/Path",
		"http://a.example:8080/x?y=1&z=a/b?c": "http://a.example:8080/x?y=1&z=a/b?c",
		"https://example.org?x=1":             "https://example.org?x=1",
		"/new":                                "/new",
		"/new/?a=%20b":                        "/new/?a=%20b",
		"/a:b@c!d,e+f=g&h~i":                  "/a:b@c!d,e+f=g&h~i",
	} {
		if got, ok := parseRedirectTo(in); !ok || got.String() != want {
			t.Errorf("%q: got %q %v, want %q", in, got.String(), ok, want)
		}
	}
	for _, in := range []string{
		"", "new", "//evil.example", "///evil.example", "javascript:alert(1)", "ftp://example.org", "https://",
		"https://exa mple.org", "https://example.org/a b", `https://example.org/"x`, "https://example.org/'x",
		"https://example.org/$host", "https://example.org/${x}", "https://example.org/{x}", "https://example.org/a;b",
		"https://example.org/#x", `https://example.org/a\b`, "https://example.org\r\nSet-Cookie: x=1",
		"https://example.org/\nx", "https://user@example.org/", "https://user:pw@example.org/", "https://ex_ample.org",
		"http://[::1]/", "https://example.org:99999/", "https://example.org:0/", "https://example.org:/x",
		"/a`b", "/a<b>", "/a|b", "/a^b", "/a%zz", "https://example.org/%", "/x?" + "\x00",
		"https://-example.org", "https://example.org/" + strings.Repeat("a", 1000),
	} {
		if got, ok := parseRedirectTo(in); ok {
			t.Errorf("%q accepted as %q", in, got.String())
		}
	}
}

func TestCheckRedirects(t *testing.T) {
	names := []string{"example.com", "www.example.com", "*.example.com"}
	ok := func(r store.RedirectRule) store.RedirectRule {
		t.Helper()
		out, err := checkRedirects([]store.RedirectRule{r}, names)
		if err != nil {
			t.Fatalf("%+v: %v", r, err)
		}
		return out[0]
	}
	if r := ok(store.RedirectRule{From: "/blog/", Prefix: true, Rest: true, To: "https://blog.example.org/", KeepQuery: true}); r.From != "/blog" ||
		r.To != "https://blog.example.org" || r.Code != 301 || !r.Rest {
		t.Fatalf("normalized %+v", r)
	}
	if r := ok(store.RedirectRule{From: "/a", Rest: true, To: "/b", Code: 308, Host: "WWW.Example.com."}); r.Rest || r.Host != "www.example.com" || r.Code != 308 {
		t.Fatalf("normalized %+v", r)
	}
	// Not loops: another host, another port, a rule for another name.
	ok(store.RedirectRule{From: "/a", To: "https://other.example/a", Code: 301})
	ok(store.RedirectRule{From: "/a", To: "https://example.com:8443/a", Code: 301})
	ok(store.RedirectRule{From: "/", Prefix: true, Rest: true, Host: "www.example.com", To: "https://example.com", Code: 301})
	ok(store.RedirectRule{From: "/a", Prefix: true, To: "/ab", Code: 301})
	for _, c := range []struct {
		r    store.RedirectRule
		code string
	}{
		{store.RedirectRule{From: "/a", To: "/a"}, "redirect_loop"},
		{store.RedirectRule{From: "/a", To: "/a?x=1"}, "redirect_loop"},
		{store.RedirectRule{From: "/a", Prefix: true, To: "/a/b"}, "redirect_loop"},
		{store.RedirectRule{From: "/", Prefix: true, To: "https://example.com/x"}, "redirect_loop"},
		{store.RedirectRule{From: "/a", To: "https://www.example.com:443/a"}, "redirect_loop"},
		{store.RedirectRule{From: "/a", Host: "example.com", To: "http://example.com/a"}, "redirect_loop"},
		{store.RedirectRule{From: "/caf%c3%a9", To: "/caf%C3%A9"}, "redirect_loop"},
		{store.RedirectRule{From: "/a", To: "/b", Host: "other.example"}, "invalid_redirect_host"},
		{store.RedirectRule{From: "/a", To: "/b", Host: "*.example.com"}, "invalid_redirect_host"},
		{store.RedirectRule{From: "/a", To: "/b", Code: 303}, "invalid_redirect_code"},
		{store.RedirectRule{From: "/a", To: "/b", Code: 200}, "invalid_redirect_code"},
		{store.RedirectRule{From: "/.well-known/acme-challenge/x", To: "/b"}, "invalid_redirect_from"},
		{store.RedirectRule{From: "/a", To: "javascript:x"}, "invalid_redirect_to"},
	} {
		if _, err := checkRedirects([]store.RedirectRule{c.r}, names); ruleErr(err) != c.code {
			t.Errorf("%+v: %v, want %s", c.r, err, c.code)
		}
	}
	many := make([]store.RedirectRule, maxRedirects+1)
	for i := range many {
		many[i] = store.RedirectRule{From: "/a", To: "/b"}
	}
	if _, err := checkRedirects(many, names); ruleErr(err) != "redirect_too_many" {
		t.Fatalf("101 rules: %v", err)
	}
}

func TestCheckProtect(t *testing.T) {
	h1, _ := bcrypt.GenerateFromPassword([]byte("first-password"), 4)
	old := []store.ProtectedPath{{ID: "abc", Path: "/wp-admin", Users: []store.AuthUser{{Name: "ann", Hash: string(h1)}, {Name: "bob", Hash: string(h1)}}}}
	// Ann keeps her password, Bob gets a new one, Carl is new; the path's
	// trailing slash goes.
	got, err := checkProtect([]ProtectInput{{ID: "abc", Path: "/WP-Admin/", Except: []string{"/WP-Admin/admin-ajax.php", ""},
		Users: []ProtectUserInput{{Name: "ann"}, {Name: "bob", Password: "second-password"}, {Name: "carl", Password: "third-password"}}}}, old)
	if err != nil {
		t.Fatal(err)
	}
	p := got[0]
	if p.ID != "abc" || p.Path != "/WP-Admin" || !reflect.DeepEqual(p.Except, []string{"/WP-Admin/admin-ajax.php"}) || len(p.Users) != 3 {
		t.Fatalf("got %+v", p)
	}
	if p.Users[0].Hash != string(h1) || bcrypt.CompareHashAndPassword([]byte(p.Users[1].Hash), []byte("second-password")) != nil ||
		bcrypt.CompareHashAndPassword([]byte(p.Users[2].Hash), []byte("third-password")) != nil {
		t.Fatalf("hashes %+v", p.Users)
	}
	// An unknown ID is a new folder: its users need passwords.
	if _, err := checkProtect([]ProtectInput{{ID: "zzz", Path: "/wp-admin", Users: []ProtectUserInput{{Name: "ann"}}}}, old); ruleErr(err) != "protect_password_needed" {
		t.Fatalf("new folder without password: %v", err)
	}
	if got, err := checkProtect([]ProtectInput{{ID: "zzz", Path: "/x", Users: []ProtectUserInput{{Name: "ann", Password: "12345678"}}}}, old); err != nil ||
		got[0].ID == "zzz" || !protectIDRe.MatchString(got[0].ID) {
		t.Fatalf("new folder: %+v %v", got, err)
	}
	pw := []ProtectUserInput{{Name: "ann", Password: "12345678"}}
	for _, c := range []struct {
		in   []ProtectInput
		code string
	}{
		{[]ProtectInput{{Path: "/a b", Users: pw}}, "invalid_protect_path"},
		{[]ProtectInput{{Path: "/.well-known/acme-challenge", Users: pw}}, "invalid_protect_path"},
		{[]ProtectInput{{Path: "/.panel/deploy/7", Users: pw}}, "invalid_protect_path"},
		{[]ProtectInput{{Path: "/a", Users: pw}, {Path: "/A/", Users: pw}}, "protect_path_twice"},
		{[]ProtectInput{{Path: "/a"}}, "protect_no_users"},
		{[]ProtectInput{{Path: "/a", Users: []ProtectUserInput{{Name: "a:b", Password: "12345678"}}}}, "invalid_auth_user"},
		{[]ProtectInput{{Path: "/a", Users: []ProtectUserInput{{Name: "a\nroot", Password: "12345678"}}}}, "invalid_auth_user"},
		{[]ProtectInput{{Path: "/a", Users: []ProtectUserInput{{Name: "ann", Password: "short"}}}}, "invalid_auth_password"},
		{[]ProtectInput{{Path: "/a", Users: []ProtectUserInput{{Name: "ann", Password: strings.Repeat("x", 73)}}}}, "invalid_auth_password"},
		{[]ProtectInput{{Path: "/a", Users: append(pw, pw...)}}, "protect_user_twice"},
		{[]ProtectInput{{Path: "/a", Except: []string{"/b"}, Users: pw}}, "invalid_protect_except"},
		{[]ProtectInput{{Path: "/a", Except: []string{"/a"}, Users: pw}}, "invalid_protect_except"},
		{[]ProtectInput{{Path: "/a", Except: []string{"/a/.env"}, Users: pw}}, "invalid_protect_except"},
		{[]ProtectInput{{Path: "/a", Except: []string{"/a/1", "/a/2", "/a/3", "/a/4", "/a/5", "/a/6"}, Users: pw}}, "invalid_protect_except"},
	} {
		if _, err := checkProtect(c.in, old); ruleErr(err) != c.code {
			t.Errorf("%+v: %v, want %s", c.in, err, c.code)
		}
	}
	many := make([]ProtectInput, maxProtectPaths+1)
	for i := range many {
		many[i] = ProtectInput{Path: "/p" + string(rune('a'+i)), Users: pw}
	}
	if _, err := checkProtect(many, nil); ruleErr(err) != "protect_too_many" {
		t.Fatalf("21 folders: %v", err)
	}
	users := make([]ProtectUserInput, maxProtectUsers+1)
	for i := range users {
		users[i] = ProtectUserInput{Name: "u" + string(rune('a'+i)), Password: "12345678"}
	}
	if _, err := checkProtect([]ProtectInput{{Path: "/a", Users: users}}, nil); ruleErr(err) != "protect_too_many_users" {
		t.Fatalf("21 users: %v", err)
	}
}

func TestCloneRedirectTargets(t *testing.T) {
	from := &store.Site{Domain: "src.example", Aliases: []string{"www.src.example", "old.example"}}
	in := []store.RedirectRule{
		{From: "/a", To: "https://src.example/new?x=1", Code: 301, KeepQuery: true},                 // the domain
		{From: "/b", Prefix: true, Rest: true, To: "http://www.src.example:8080/p", Code: 302},      // an alias, a port
		{From: "/c", Host: "src.example", To: "https://old.example", Code: 308},                     // for the domain, to an alias
		{From: "/d", Host: "old.example", To: "https://src.example/x", Code: 301},                   // for an alias: left as it is
		{From: "/e", To: "/relative?q=1", Code: 301},                                                // relative
		{From: "/f", To: "https://other.example/p", Code: 301},                                      // another host
		{From: "/g", To: "https://sub.src.example/p", Code: 301},                                    // not one of the names
		{From: "/h", To: "https://src.example.evil.example/p", Code: 301},                           // nor this
		{From: "/i", Host: "src.example", Prefix: true, To: "https://www.src.example/i", Code: 301}, // a loop on the copy
		{From: "/j", To: "HTTPS://SRC.EXAMPLE/Up?Q=A", Code: 301},                                   // case
	}
	orig := slices.Clone(in)
	out, notes := CloneRedirectTargets(in, from, "copy.example")
	if !reflect.DeepEqual(in, orig) {
		t.Fatal("the input changed")
	}
	want := []string{
		"https://copy.example/new?x=1", "http://copy.example:8080/p", "https://copy.example", "https://src.example/x",
		"/relative?q=1", "https://other.example/p", "https://sub.src.example/p", "https://src.example.evil.example/p",
		"https://copy.example/i", "https://copy.example/Up?Q=A",
	}
	for i, r := range out {
		if r.To != want[i] {
			t.Errorf("%s: %q, want %q", r.From, r.To, want[i])
		}
		r.To = orig[i].To
		if r != orig[i] {
			t.Errorf("%s: more than the target changed: %+v", r.From, r)
		}
	}
	if len(notes) != 5 || notes[0] != "The redirect rule for /a now sends to https://copy.example/new?x=1 (was https://src.example/new?x=1)" {
		t.Errorf("notes %q", notes)
	}
	// On the copy (no aliases), the rules check as before but /i, which now
	// sends to itself.
	for _, r := range out {
		if r.Host == "old.example" {
			continue // ImportRules leaves it out
		}
		if r.Host != "" {
			r.Host = "copy.example"
		}
		_, err := checkRedirect(r, []string{"copy.example"})
		if wantErr := map[bool]string{true: "redirect_loop", false: ""}[r.From == "/i"]; ruleErr(err) != wantErr {
			t.Errorf("%s on the copy: %v, want %q", r.From, err, wantErr)
		}
	}
}

// New passwords of protected folders are hashed at cost 5, wherever they are
// set; a hash made before (cost 10) still opens and stays as it is until its
// password is set again.
func TestAuthCost(t *testing.T) {
	cost := func(what, h, pw string) {
		t.Helper()
		if c, err := bcrypt.Cost([]byte(h)); err != nil || c != 5 || bcrypt.CompareHashAndPassword([]byte(h), []byte(pw)) != nil {
			t.Errorf("%s: cost %d (%v), want 5 and the password to verify", what, c, err)
		}
	}
	h, err := authHash("app-admin-password")
	if err != nil {
		t.Fatal(err)
	}
	cost("authHash (the app's admin password on /)", h, "app-admin-password")

	b10, _ := bcrypt.GenerateFromPassword([]byte("old-password-10"), 10)
	h10 := string(b10)
	if !bcryptHashRe.MatchString(h10) || bcrypt.CompareHashAndPassword(b10, []byte("old-password-10")) != nil {
		t.Fatalf("a cost-10 hash: %q", h10)
	}
	old := []store.ProtectedPath{{ID: "abc", Path: "/", Users: []store.AuthUser{{Name: "ann", Hash: h10}, {Name: "bob", Hash: h10}}}}

	// Folder users: Ann's password left empty ("Unchanged") keeps her
	// cost-10 hash byte for byte; Bob's new one and Carl's are cost 5.
	got, err := checkProtect([]ProtectInput{{ID: "abc", Path: "/", Users: []ProtectUserInput{
		{Name: "ann"}, {Name: "bob", Password: "bob-new-password"}, {Name: "carl", Password: "carl-password"}}}}, old)
	if err != nil {
		t.Fatal(err)
	}
	if u := got[0].Users; u[0].Hash != h10 {
		t.Errorf("ann: %q, want the cost-10 hash kept", u[0].Hash)
	} else {
		cost("folder user, a new password", u[1].Hash, "bob-new-password")
		cost("folder user, a new user", u[2].Hash, "carl-password")
	}

	// The API of older versions (/access): no password keeps the hash; a
	// new one is cost 5.
	rules := &store.SiteRules{Protect: old}
	if r, err := legacyRootAuth(rules, "ann", ""); err != nil || rootUsers(r)[0].Hash != h10 {
		t.Errorf("legacy, unchanged: %+v %v", r, err)
	}
	r, err := legacyRootAuth(rules, "ann", "ann-new-password")
	if err != nil || len(rootUsers(r)) != 2 || rootUsers(r)[0].Name != "ann" || rootUsers(r)[1].Hash != h10 {
		t.Fatalf("legacy, new password (Bob kept): %+v %v", r, err)
	}
	cost("legacy /access password", rootUsers(r)[0].Hash, "ann-new-password")

	// The kept cost-10 hash goes to the web server's file as it is.
	m := newTestManager(t)
	m.paths.Nginx, m.paths.Apache, m.paths.OLS = t.TempDir(), t.TempDir(), t.TempDir()
	if err := m.writeAuthFiles("example.com", got); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(m.authFile("example.com")); !strings.HasPrefix(string(b), "ann:"+h10+"\n") {
		t.Errorf("auth file %q", b)
	}
}

// Folders and redirect rules from a backup or a copy: what fails the
// checks is left out, never written.
func TestCheckImportedProtect(t *testing.T) {
	good := store.AuthUser{Name: "ann", Hash: goldenUser[0].Hash}
	got, notes := checkImportedProtect([]store.ProtectedPath{
		{ID: "a1", Path: "/ok/", Users: []store.AuthUser{good, {Name: "evil", Hash: "x\nroot:$2a$..."}, {Name: "bad name", Hash: good.Hash}}},
		{ID: "a1", Path: "/OK", Users: []store.AuthUser{good}},
		{ID: "a3", Path: "/../etc", Users: []store.AuthUser{good}},
		{ID: "a4", Path: "/nousers", Users: []store.AuthUser{{Name: "x", Hash: "plain"}}},
		{ID: "BAD ID", Path: "/second", Except: []string{"/elsewhere", "/second/x.php"}, Users: []store.AuthUser{good}},
	})
	if len(got) != 2 || got[0].Path != "/ok" || len(got[0].Users) != 1 || got[1].ID == "BAD ID" ||
		!reflect.DeepEqual(got[1].Except, []string{"/second/x.php"}) || len(notes) != 6 {
		t.Fatalf("got %+v\nnotes %q", got, notes)
	}
}

func TestLegacyRootAuth(t *testing.T) {
	h := goldenUser[0].Hash
	old := &store.SiteRules{SiteID: 1, Protect: []store.ProtectedPath{
		{ID: "r", Path: "/", Users: []store.AuthUser{{Name: "guest", Hash: h}}},
		{ID: "w", Path: "/wp-admin", Users: []store.AuthUser{{Name: "admin", Hash: h}}},
	}, Redirects: []store.RedirectRule{{From: "/a", To: "/b", Code: 301}}}
	// The same user without a password: nothing changes.
	if got, err := legacyRootAuth(old, "guest", ""); err != nil || got != old {
		t.Fatalf("unchanged: %+v %v", got, err)
	}
	// A new name for the only user keeps its password (as before 0.28).
	got, err := legacyRootAuth(old, "visitor", "")
	if err != nil || len(rootUsers(got)) != 1 || rootUsers(got)[0] != (store.AuthUser{Name: "visitor", Hash: h}) || len(got.Protect) != 2 || len(got.Redirects) != 1 {
		t.Fatalf("renamed: %+v %v", got, err)
	}
	// A new user with a password replaces the only one.
	got, err = legacyRootAuth(old, "other", "new-password")
	if err != nil || len(rootUsers(got)) != 1 || rootUsers(got)[0].Name != "other" || got.Protect[1].Path != "/wp-admin" {
		t.Fatalf("replaced: %+v %v", got, err)
	}
	// "" removes "/" only.
	got, err = legacyRootAuth(old, "", "")
	if err != nil || len(got.Protect) != 1 || got.Protect[0].Path != "/wp-admin" || len(got.Redirects) != 1 {
		t.Fatalf("removed: %+v %v", got, err)
	}
	// No "/" yet: a password is needed.
	if _, err := legacyRootAuth(&store.SiteRules{}, "guest", ""); ruleErr(err) != "invalid_auth_password" {
		t.Fatalf("no password: %v", err)
	}
	if got, err := legacyRootAuth(&store.SiteRules{}, "guest", "12345678"); err != nil || RootAuthUser(got) != "guest" {
		t.Fatalf("new: %+v %v", got, err)
	}
	if _, err := legacyRootAuth(old, "a:b", "12345678"); ruleErr(err) != "invalid_auth_user" {
		t.Fatalf("bad name: %v", err)
	}
	// With several users, a new one is added.
	two := withRootUser(withRootUser(&store.SiteRules{}, store.AuthUser{Name: "a", Hash: h}), store.AuthUser{Name: "b", Hash: h})
	if len(rootUsers(two)) != 1 {
		t.Fatalf("replace the only user: %+v", two)
	}
	two.Protect[0].Users = append(two.Protect[0].Users, store.AuthUser{Name: "c", Hash: h})
	if got := withRootUser(two, store.AuthUser{Name: "d", Hash: h}); len(rootUsers(got)) != 3 {
		t.Fatalf("add a user: %+v", got)
	}
}

func testRules(r store.SiteRules) vhostData {
	d := baseVhost()
	d.ID, d.PHPSocket = 42, "/run/php/panel-example_com.sock"
	buildRules(func(p string) string {
		if p == "/" {
			return "/etc/nginx/panel/auth/example.com.htpasswd"
		}
		return "/etc/nginx/panel/auth/example.com.d/" + authPathName(p)
	}, &store.Site{Domain: d.Domain}, &r, &d)
	return d
}

// Nested folders: the longest decides; exceptions fall back to the next
// shorter folder, or none; an exception a longer folder holds is that
// folder's.
func TestBuildRulesNesting(t *testing.T) {
	d := testRules(store.SiteRules{Protect: []store.ProtectedPath{
		{Path: "/", Except: []string{"/feed.xml", "/a/b/c.php"}, Users: goldenUser},
		{Path: "/a", Except: []string{"/a/open.php", "/a/b/x.php"}, Users: goldenUser},
		{Path: "/a/b", Users: goldenUser},
		{Path: "/z", Except: []string{"/z/y.php"}, Users: goldenUser},
	}})
	if d.AuthFile == "" || !reflect.DeepEqual(d.AuthExcept, []string{"/feed.xml"}) || len(d.Protect) != 3 {
		t.Fatalf("got %+v", d)
	}
	ab, a, z := d.Protect[0], d.Protect[1], d.Protect[2]
	if ab.Path != "/a/b" || a.Path != "/a" || z.Path != "/z" {
		t.Fatalf("order %+v", d.Protect)
	}
	if !reflect.DeepEqual(a.Except, []string{"/a/open.php"}) || a.Fallback != d.AuthFile || a.FallbackRealm != "Restricted" || a.FallbackOLSRealm != "site" {
		t.Fatalf("/a %+v", a)
	}
	m := d.NginxAuthMap()
	var res []string
	for _, e := range m {
		res = append(res, e.Re+" "+e.File+" "+e.Realm)
	}
	want := []string{
		"~*^/a/b(?:/|$) /etc/nginx/panel/auth/example.com.d/" + authPathName("/a/b") + " Restricted /a/b",
		"~*^/a/open\\.php$ /etc/nginx/panel/auth/example.com.htpasswd Restricted",
		"~*^/a(?:/|$) /etc/nginx/panel/auth/example.com.d/" + authPathName("/a") + " Restricted /a",
		"~*^/z/y\\.php$ /etc/nginx/panel/auth/example.com.htpasswd Restricted",
		"~*^/z(?:/|$) /etc/nginx/panel/auth/example.com.d/" + authPathName("/z") + " Restricted /z",
		"~*^/feed\\.xml$  ",
	}
	if !reflect.DeepEqual(res, want) {
		t.Fatalf("map:\n%s\nwant:\n%s", strings.Join(res, "\n"), strings.Join(want, "\n"))
	}
	// Apache: shortest first, so the longest folder's file is the last
	// merged; the exceptions as lookaheads.
	var ap []string
	for _, p := range d.ApacheProtect() {
		ap = append(ap, p.Regex)
	}
	if !reflect.DeepEqual(ap, []string{`(?i)^/(?!(?:feed\.xml)$)`, `(?i)^/z(?:/(?!(?:y\.php)$)|$)`, `(?i)^/a(?:/(?!(?:open\.php)$)|$)`, `(?i)^/a/b(?:/|$)`}) {
		t.Fatalf("apache %q", ap)
	}
	// Without "/", an exception is open.
	d = testRules(store.SiteRules{Protect: []store.ProtectedPath{{Path: "/wp-admin", Except: []string{"/wp-admin/admin-ajax.php"}, Users: goldenUser}}})
	if e := d.NginxAuthMap()[0]; e.File != "" || e.Realm != "" {
		t.Fatalf("open exception %+v", e)
	}
	// "/" alone keeps the lines of older versions.
	d = testRules(store.SiteRules{Protect: []store.ProtectedPath{{Path: "/", Users: goldenUser}}})
	if d.NginxAuthMap() != nil || d.RootAuth() == "" || len(d.ApacheProtect()) != 0 {
		t.Fatalf("root only %+v", d)
	}
}

// Redirect rules as each server writes them.
func TestRedirectRender(t *testing.T) {
	for _, c := range []struct {
		r                        store.RedirectRule
		nginxRe, nginxTo, pathRe string
		apache, ols              string
		qsa                      bool
	}{
		{store.RedirectRule{From: "/old", To: "/new", Code: 301, KeepQuery: true},
			`^\S+ /old(?:\?|$)`, "/new$is_args$args", `/old(?:[\s?]|$)`, "/new", "/new", false},
		{store.RedirectRule{From: "/old", To: "/new", Code: 301},
			`^\S+ /old(?:\?|$)`, "/new", `/old(?:[\s?]|$)`, "/new?", "/new?", false},
		{store.RedirectRule{From: "/b", Prefix: true, Rest: true, To: "https://x.example/p", Code: 308, KeepQuery: true},
			`^\S+ /b(/[^?]*)?(?:\?|$)`, "https://x.example/p$1$is_args$args", `/b(/[^\s?]*)?(?:[\s?]|$)`, "https://x.example/p%1", "https://x.example/p%1", false},
		{store.RedirectRule{From: "/q", To: "https://x.example/?a=1", Code: 307, KeepQuery: true},
			`^\S+ /q(?:\?|$)`, "https://x.example/?a=1$panel_redirect_args", `/q(?:[\s?]|$)`, "https://x.example/?a=1", "https://x.example/?a=1", true},
		{store.RedirectRule{From: "/%C3%A9", To: "/a%20b?c=%2F", Code: 302},
			`^\S+ /%C3%A9(?:\?|$)`, "/a%20b?c=%2F", `/%C3%A9(?:[\s?]|$)`, `/a\%20b?c=\%2F`, `/a\%2520b?c=\%252F`, false},
		{store.RedirectRule{From: "/", Prefix: true, Host: "www.example.com", Rest: true, To: "https://example.com", Code: 301, KeepQuery: true},
			`^www\.example\.com (/[^?]*)`, "https://example.com$1$is_args$args", `(/[^\s?]*)`, "https://example.com%1", "https://example.com%1", false},
		// To "/" with the rest: the rest without its leading slashes and
		// backslashes, after "/".
		{store.RedirectRule{From: "/go", Prefix: true, Rest: true, To: "/", Code: 301, KeepQuery: true},
			`^\S+ /go(?:/[/\x5c]*([^?]*))?(?:\?|$)`, "/$1$is_args$args", `/go(?:/[/\x5c]*([^\s?]*))?(?:[\s?]|$)`, "/%1", "/%1", false},
		{store.RedirectRule{From: "/go", Prefix: true, Rest: true, To: "/?a=1", Code: 302, KeepQuery: true},
			`^\S+ /go(?:/[/\x5c]*([^?]*))?(?:\?|$)`, "/$1?a=1$panel_redirect_args", `/go(?:/[/\x5c]*([^\s?]*))?(?:[\s?]|$)`, "/%1?a=1", "/%1?a=1", true},
		// Without the rest, "/" is a plain target.
		{store.RedirectRule{From: "/go", Prefix: true, To: "/", Code: 301},
			`^\S+ /go(?:/[^?]*)?(?:\?|$)`, "/", `/go(?:/[^\s?]*)?(?:[\s?]|$)`, "/?", "/?", false},
	} {
		x, ok := redirectFor(c.r)
		if !ok || x.NginxRe != c.nginxRe || x.NginxTarget != c.nginxTo || x.PathRe != c.pathRe || x.ApacheTarget != c.apache ||
			x.OLSTarget != c.ols || x.QSA != c.qsa || x.check() != nil {
			t.Errorf("%+v:\ngot  %+v", c.r, x)
		}
	}
}

// Stored rules that did not go through the checks (a bug, a database
// edited by hand) are never written: the rule is left out, or the virtual
// host is refused.
func TestRulesInjection(t *testing.T) {
	for _, r := range []store.RedirectRule{
		{From: "/a", To: "/b\";\n  return 200 \"x", Code: 301},
		{From: "/a", To: "https://example.org/$host", Code: 301},
		{From: "/a", To: "https://example.org/{x}", Code: 301},
		{From: "/a\" ) { return 200; } if ($x ~ \"", To: "/b", Code: 301},
		{From: "/a b", To: "/b", Code: 301},
		{From: "/a", To: "/b\nRewriteRule ^ - [F]", Code: 301},
		{From: "/a", To: "/b [R=301,L]\nRewriteRule", Code: 301},
		{From: "/a", To: "/b", Code: 301, Host: "x.example [OR]\nRewriteCond"},
		{From: "/a", To: "/b", Code: 301, Host: "x\\.example"},
		{From: "/a", To: "/b", Code: 999},
		{From: "/a/", Prefix: true, To: "/b", Code: 301}, // not normalized
		{From: "/.well-known/acme-challenge/x", To: "/b", Code: 301},
		{From: "/a", To: "//evil.example", Code: 301},
		{From: "/a", To: "/b\r\nSet-Cookie: x=1", Code: 301},
		{From: "/a", To: "/b\nEND_rules\n}", Code: 301},
	} {
		if x, ok := redirectFor(r); ok {
			t.Errorf("%+v rendered as %+v", r, x)
		}
	}
	// A rendered rule changed after redirectFor: the check refuses it.
	good, _ := redirectFor(store.RedirectRule{From: "/a", To: "/b", Code: 301})
	for _, mod := range []func(*redirectRule){
		func(x *redirectRule) { x.NginxTarget = "/b\"; return 200 \"" },
		func(x *redirectRule) { x.NginxTarget = "/b$host" },
		func(x *redirectRule) { x.ApacheTarget = "/b [L]\nRewriteRule" },
		func(x *redirectRule) { x.OLSTarget = "/b\nEND_rules" },
		func(x *redirectRule) { x.NginxRe = "^a b c" },
		func(x *redirectRule) { x.PathRe = "/a\"" },
		func(x *redirectRule) { x.HostRe = "a b" },
		func(x *redirectRule) { x.HostRe = "a{2}" },
		func(x *redirectRule) { x.Code = 200 },
	} {
		x := good
		mod(&x)
		d := baseVhost()
		d.Redirects = []redirectRule{x}
		if _, err := renderVhost(d); err == nil {
			t.Errorf("%+v rendered", x)
		}
	}
	// Protected folders likewise.
	base := testRules(store.SiteRules{Protect: []store.ProtectedPath{{Path: "/a", Except: []string{"/a/b"}, Users: goldenUser}}})
	for _, mod := range []func(*vhostData){
		func(d *vhostData) { d.Protect[0].Path = "/a\" off; #" },
		func(d *vhostData) { d.Protect[0].Path = "/a b" },
		func(d *vhostData) { d.Protect[0].File = "/x;y" },
		func(d *vhostData) { d.Protect[0].Realm = "Restricted\"; x" },
		func(d *vhostData) { d.Protect[0].OLSRealm = "p1\n  realm x" },
		func(d *vhostData) { d.Protect[0].Except = []string{"/b"} },
		func(d *vhostData) { d.Protect[0].Except = []string{"/a/b$"} },
		func(d *vhostData) { d.Protect[0].FallbackRealm = "Restricted \"x" },
		func(d *vhostData) { d.AuthExcept = []string{"/x"} }, // without "/"
		func(d *vhostData) { d.Protect[0].Path = "/" },
	} {
		d := base
		d.Protect = append([]protectRule{}, base.Protect...)
		mod(&d)
		if _, err := renderVhost(d); err == nil {
			t.Errorf("%+v rendered", d.Protect)
		}
		if _, err := renderApacheVhost(apacheCase(d), ""); err == nil {
			t.Errorf("apache: %+v rendered", d.Protect)
		}
	}
}

func apacheCase(d vhostData) vhostData {
	d.LogDir, d.SnippetDir, d.EmptyRoot = "/var/log/apache2", "/etc/apache2/panel", "/var/lib/panel-acme"
	return d
}

// OpenLiteSpeed: the context of each folder follows what the public folder
// holds; protected folders without their contexts are refused.
func TestOLSProtectContexts(t *testing.T) {
	d := testRules(store.SiteRules{Protect: []store.ProtectedPath{
		{Path: "/", Except: []string{"/open.php", "/gone.php"}, Users: goldenUser},
		{Path: "/dir", Except: []string{"/dir/x.php"}, Users: goldenUser},
		{Path: "/file.txt", Users: goldenUser},
		{Path: "/missing", Except: []string{"/missing/y.php"}, Users: goldenUser},
	}})
	d.LogDir, d.SnippetDir, d.EmptyRoot, d.User = "/var/log/openlitespeed", "/usr/local/lsws/panel", "/var/lib/panel-acme", "example_com"
	kind := func(p string) string {
		return map[string]string{"/dir": "dir", "/dir/x.php": "file", "/file.txt": "file", "/open.php": "file", "/missing/y.php": "file"}[p]
	}
	v := olsVhost{vhostData: d, ErrorDir: olsErrorDir, Files: true}
	olsContexts(&v, kind)
	var uris []string
	for _, c := range v.OLSProtect {
		uris = append(uris, c.URI+" "+c.Location+" "+c.Realm)
	}
	want := []string{
		`/file.txt /var/www/example.com/public/file.txt p1`,
		`exp:^/missing(?:/|$) /var/lib/panel-acme/ p2`,
		`/dir/ /var/www/example.com/public/dir/ p3`,
	}
	if !reflect.DeepEqual(uris, want) {
		t.Fatalf("contexts:\n%s", strings.Join(uris, "\n"))
	}
	var ex []string
	for _, e := range v.OLSExcept {
		ex = append(ex, e.Re+" "+e.Realm)
	}
	if !reflect.DeepEqual(ex, []string{`^/dir/x\.php$ site`, `^/open\.php$ `}) {
		t.Fatalf("exceptions %q", ex)
	}
	if !reflect.DeepEqual(v.OLSCaseGuard, []string{`/file\.txt`, "/missing", "/dir"}) {
		t.Fatalf("case guard %q", v.OLSCaseGuard)
	}
	out, err := renderOLSVhost(v, "")
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	mustContain(t, s, "realm p3 {", "context /dir/ {", "RewriteRule ^/dir(?:/|$) - [NC,F]", "RewriteCond %{REQUEST_URI} !^/dir(?:/|$)",
		"context exp:^/open\\.php$ {")
	// Without olsContexts (a caller that forgot it): refused, never
	// rendered without the folders' contexts.
	v.OLSProtect = nil
	if _, err := renderOLSVhost(v, ""); err == nil {
		t.Fatal("rendered without the folders' contexts")
	}
	// A suspended website has none, and needs none.
	v.Disabled = true
	olsContexts(&v, kind)
	if _, err := renderOLSVhost(v, ""); err != nil || len(v.OLSProtect) != 0 {
		t.Fatalf("suspended: %v", err)
	}
}

// The .htaccess rules of a protected folder's subfolders are not used on
// OpenLiteSpeed (no rewrite rule runs in a protected folder).
func TestOLSHtaccessInProtected(t *testing.T) {
	d := testRules(store.SiteRules{Protect: []store.ProtectedPath{{Path: "/blog/admin", Users: goldenUser}}})
	d.LogDir, d.SnippetDir, d.EmptyRoot, d.User = "/var/log/openlitespeed", "/usr/local/lsws/panel", "/var/lib/panel-acme", "example_com"
	v := olsVhost{vhostData: d, ErrorDir: olsErrorDir, Files: true}
	v.Htaccess = olsHtaccess{Contexts: []olsHtContext{
		{URI: "/blog/", Location: d.Public + "/blog/", Rules: "RewriteRule ^x$ y.php [L]"},
		{URI: "/blog/admin/", Location: d.Public + "/blog/admin/", Rules: "RewriteRule ^a$ /index.php [L]"},
		{URI: "/blog/admin/sub/", Location: d.Public + "/blog/admin/sub/", Rules: "RewriteRule ^b$ /index.php [L]"},
	}}
	olsContexts(&v, func(p string) string { return "dir" })
	s := string(must(renderOLSVhost(v, "")))
	mustContain(t, s, "# The rewrite rules of "+d.Public+"/blog/.htaccess", "context /blog/admin/ {")
	mustNotContain(t, s, "RewriteRule ^a$ /index.php [L]", "RewriteRule ^b$ /index.php [L]")
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}

// The password files: one per folder, 0640, the stale ones removed.
func TestWriteAuthFiles(t *testing.T) {
	m := newTestManager(t)
	m.paths.Nginx, m.paths.Apache, m.paths.OLS = t.TempDir(), t.TempDir(), t.TempDir()
	h := goldenUser[0].Hash
	prot := []store.ProtectedPath{
		{Path: "/", Users: []store.AuthUser{{Name: "a", Hash: h}, {Name: "b", Hash: h}}},
		{Path: "/x", Users: []store.AuthUser{{Name: "c", Hash: h}, {Name: "bad\nname", Hash: h}, {Name: "d", Hash: "not a hash"}}},
		{Path: "/y", Users: []store.AuthUser{{Name: "e", Hash: h}}},
	}
	// A folder made under the panel's umask 0077: the files' folders end
	// up 0755 all the same, for the web server's workers.
	if err := os.MkdirAll(filepath.Dir(m.authDir("example.com")), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := m.writeAuthFiles("example.com", prot); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{filepath.Dir(m.authDir("example.com")), m.authDir("example.com")} {
		if fi, err := os.Stat(d); err != nil || (fi.Mode().Perm() != 0o755 && filepath.Separator == '/') {
			t.Fatalf("%s: %v %v", d, fi, err)
		}
	}
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }
	if got := read(m.authFile("example.com")); got != "a:"+h+"\nb:"+h+"\n" {
		t.Fatalf("root file %q", got)
	}
	if got := read(m.authPathFile("example.com", "/x")); got != "c:"+h+"\n" {
		t.Fatalf("/x file %q", got)
	}
	if fi, err := os.Stat(m.authPathFile("example.com", "/y")); err != nil || (fi.Mode().Perm() != 0o640 && filepath.Separator == '/') {
		t.Fatalf("/y file %v %v", fi, err)
	}
	// Without "/" and /y: their files go; without any, the folder goes.
	if err := m.writeAuthFiles("example.com", prot[1:2]); err != nil {
		t.Fatal(err)
	}
	if fileExists(m.authFile("example.com")) || fileExists(m.authPathFile("example.com", "/y")) || !fileExists(m.authPathFile("example.com", "/x")) {
		t.Fatal("stale files kept")
	}
	if err := m.writeAuthFiles("example.com", nil); err != nil {
		t.Fatal(err)
	}
	if fileExists(m.authDir("example.com")) {
		t.Fatal("empty folder kept")
	}
	m.writeAuthFiles("example.com", prot)
	if err := m.removeAuthFiles("example.com"); err != nil || fileExists(m.authFile("example.com")) || fileExists(m.authDir("example.com")) {
		t.Fatalf("remove: %v", err)
	}
}

// The API's view of the folders never holds a hash.
func TestProtectViews(t *testing.T) {
	v := protectViews([]store.ProtectedPath{{ID: "b", Path: "/z", Users: goldenUser}, {ID: "a", Path: "/", Users: goldenUser}})
	if len(v) != 2 || v[0].Path != "/" || !reflect.DeepEqual(v[1].Users, []string{"editor"}) || v[1].Except == nil {
		t.Fatalf("%+v", v)
	}
	if b := strings.Join(v[0].Users, ","); strings.Contains(b, "$2") {
		t.Fatal("hash in the view")
	}
	_ = context.Background
}

// To "/" with the rest of the path: stored as "/" (not ""), and rendered.
func TestRedirectRootTarget(t *testing.T) {
	names := []string{"example.com", "www.example.com"}
	for _, c := range []struct{ to, stored string }{
		{"/", "/"},
		{"/?a=1", "/?a=1"},
		{"/new/", "/new"},
		{"https://x.example/", "https://x.example"},
		{"https://x.example/p/", "https://x.example/p"},
	} {
		r, err := checkRedirect(store.RedirectRule{From: "/go/", Prefix: true, Rest: true, To: c.to, KeepQuery: true}, names)
		if err != nil || r.To != c.stored || r.From != "/go" {
			t.Errorf("%s: %+v %v", c.to, r, err)
			continue
		}
		if _, ok := redirectFor(r); !ok {
			t.Errorf("%s: stored %+v is not rendered", c.to, r)
		}
	}
	// "/" and everything under it, to "/": a loop.
	if _, err := checkRedirect(store.RedirectRule{From: "/", Prefix: true, Rest: true, To: "/"}, names); ruleErr(err) != "redirect_loop" {
		t.Errorf("/ to /: %v", err)
	}
	if _, ok := redirectFor(store.RedirectRule{From: "/", Prefix: true, Rest: true, To: "/", Code: 301}); ok {
		t.Error("/ to / rendered")
	}
}

// nginxLocation is the Location Nginx sends for a rendered rule and a
// request (host, path and query as sent), as the rule's "if" and "return"
// work it out; ok is false when the rule does not match.
func nginxLocation(x redirectRule, host, uri string) (string, bool) {
	m := regexp.MustCompile(x.NginxRe).FindStringSubmatch(host + " " + uri)
	if m == nil {
		return "", false
	}
	_, args, _ := strings.Cut(uri, "?")
	isArgs, panelArgs := "", ""
	if args != "" {
		isArgs, panelArgs = "?", "&"+args
	}
	loc := strings.ReplaceAll(x.NginxTarget, "$panel_redirect_args", panelArgs)
	loc = strings.ReplaceAll(loc, "$is_args$args", isArgs+args)
	one := ""
	if len(m) > 1 {
		one = m[1]
	}
	return strings.ReplaceAll(loc, "$1", one), true
}

// rewriteLocation is the Location Apache's or OpenLiteSpeed's RewriteRule
// sends: the target with %1 from the THE_REQUEST condition, then the query
// string (none after a final "?", appended with QSA, kept otherwise).
func rewriteLocation(x redirectRule, target, unescape, host, uri string) (string, bool) {
	if x.HostRe != "" && !regexp.MustCompile(`(?i)^`+x.HostRe+`(?::[0-9]+)?$`).MatchString(host) {
		return "", false
	}
	m := regexp.MustCompile(`^\S+\s+` + x.PathRe).FindStringSubmatch("GET " + uri + " HTTP/1.1")
	if m == nil {
		return "", false
	}
	one := ""
	if len(m) > 1 {
		one = m[1]
	}
	loc := strings.ReplaceAll(strings.ReplaceAll(target, "%1", one), unescape, "%")
	_, args, _ := strings.Cut(uri, "?")
	switch {
	case strings.HasSuffix(loc, "?") && !x.QSA:
		loc = strings.TrimSuffix(loc, "?")
	case x.QSA && args != "":
		loc += "&" + args
	case !strings.Contains(loc, "?") && args != "":
		loc += "?" + args
	}
	return loc, true
}

// The Location of every server for the rest of the path: never "//" or
// "/\" (another website for browsers) for a target of the website.
func TestRedirectLocations(t *testing.T) {
	root := store.RedirectRule{From: "/go", Prefix: true, Rest: true, To: "/", Code: 301, KeepQuery: true}
	rootNoQuery := root
	rootNoQuery.KeepQuery = false
	rootQuery := root
	rootQuery.To = "/?a=1"
	newPath := root
	newPath.To = "/new"
	abs := root
	abs.To = "https://x.example"
	for _, c := range []struct {
		r        store.RedirectRule
		uri, loc string // loc "": no redirect
	}{
		{root, "/go", "/"},
		{root, "/go/", "/"},
		{root, "/go?x=1", "/?x=1"},
		{root, "/go/a/b?x=1", "/a/b?x=1"},
		{root, "/go/a?x=1", "/a?x=1"},
		{root, "/go//evil.com/x", "/evil.com/x"},
		{root, "/go///evil.com", "/evil.com"},
		{root, "/go/%2F%2Fevil.com", "/%2F%2Fevil.com"},
		{root, `/go/\evil.com`, "/evil.com"},
		{root, `/go/\/\evil.com/x?y=1`, "/evil.com/x?y=1"},
		{root, "/go//", "/"},
		{root, "/gone", ""},
		{root, `/go\evil.com`, ""},
		{rootNoQuery, "/go/a?x=1", "/a"},
		{rootNoQuery, "/go//evil.com", "/evil.com"},
		{rootQuery, "/go/a?x=1", "/a?a=1&x=1"},
		{rootQuery, "/go//evil.com", "/evil.com?a=1"},
		// Other targets as before: the rest with its slash.
		{newPath, "/go//evil.com/x", "/new//evil.com/x"},
		{newPath, "/go/a?x=1", "/new/a?x=1"},
		{newPath, "/go", "/new"},
		{abs, "/go//evil.com", "https://x.example//evil.com"},
		{abs, "/go/a?x=1", "https://x.example/a?x=1"},
		{abs, "/go", "https://x.example"},
	} {
		stored, err := checkRedirect(c.r, []string{"example.com"})
		if err != nil {
			t.Fatalf("%+v: %v", c.r, err)
		}
		x, ok := redirectFor(stored)
		if !ok {
			t.Fatalf("%+v not rendered", stored)
		}
		for _, s := range []struct {
			server string
			loc    func() (string, bool)
		}{
			{"nginx", func() (string, bool) { return nginxLocation(x, "example.com", c.uri) }},
			{"apache", func() (string, bool) { return rewriteLocation(x, x.ApacheTarget, `\%`, "example.com", c.uri) }},
			{"openlitespeed", func() (string, bool) { return rewriteLocation(x, x.OLSTarget, `\%25`, "example.com", c.uri) }},
		} {
			loc, matched := s.loc()
			if want := c.loc != ""; matched != want || loc != c.loc {
				t.Errorf("%s %s → %s: %q (matched %v), want %q", s.server, stored.To, c.uri, loc, matched, c.loc)
			}
			if strings.HasPrefix(loc, "//") || strings.HasPrefix(loc, `/\`) {
				t.Errorf("%s %s → %s: Location %q leaves the website", s.server, stored.To, c.uri, loc)
			}
		}
	}
}

// Every rule the checks accept is written to every web server's
// configuration, as stored: none is left out on the way.
func TestAcceptedRulesRender(t *testing.T) {
	names := []string{"example.com", "www.example.com"}
	var rules []store.RedirectRule
	// The rules of the tests above.
	rules = append(rules,
		store.RedirectRule{From: "/blog/", Prefix: true, Rest: true, To: "https://blog.example.org/", KeepQuery: true},
		store.RedirectRule{From: "/a", Rest: true, To: "/b", Code: 308, Host: "WWW.Example.com."},
		store.RedirectRule{From: "/a", To: "https://other.example/a", Code: 301},
		store.RedirectRule{From: "/a", To: "https://example.com:8443/a", Code: 301},
		store.RedirectRule{From: "/", Prefix: true, Rest: true, Host: "www.example.com", To: "https://example.com", Code: 301},
		store.RedirectRule{From: "/a", Prefix: true, To: "/ab", Code: 301},
		store.RedirectRule{From: "/caf%c3%a9", To: "/cafe", Code: 301},
	)
	// And every combination of these.
	for _, from := range []string{"/", "/go", "/go/", "/a/b", "/caf%C3%A9", "/x.html"} {
		for _, prefix := range []bool{false, true} {
			for _, rest := range []bool{false, true} {
				for _, to := range []string{"/", "/?a=1", "/new", "/new/", "/new/?a=1&b=%2F", "https://x.example", "https://x.example/",
					"https://x.example/p/", "https://x.example:8443/?q=1", "http://example.com/other/", "https://www.example.com/"} {
					for _, host := range []string{"", "www.example.com"} {
						for _, keep := range []bool{false, true} {
							rules = append(rules, store.RedirectRule{From: from, Prefix: prefix, Rest: rest, To: to, Host: host, KeepQuery: keep, Code: 302})
						}
					}
				}
			}
		}
	}
	accepted := 0
	for _, in := range rules {
		r, err := checkRedirect(in, names)
		if err != nil {
			continue
		}
		accepted++
		if again, err := checkRedirect(r, names); err != nil || again != r {
			t.Errorf("%+v: stored %+v, checked again %+v %v", in, r, again, err)
		}
		x, ok := redirectFor(r)
		if !ok || x.check() != nil {
			t.Errorf("%+v: stored %+v is not rendered (%v)", in, r, x.check())
			continue
		}
		d := testRules(store.SiteRules{Redirects: []store.RedirectRule{r}})
		if len(d.Redirects) != 1 {
			t.Errorf("%+v: left out of the virtual host", r)
			continue
		}
		mustContain(t, string(must(renderVhost(d))), x.NginxRe, x.NginxTarget)
		mustContain(t, string(must(renderApacheVhost(apacheCase(d), ""))), x.PathRe, x.ApacheTarget)
		o := d
		o.LogDir, o.SnippetDir, o.EmptyRoot, o.User = "/var/log/openlitespeed", "/usr/local/lsws/panel", "/var/lib/panel-acme", "example_com"
		v := olsVhost{vhostData: o, ErrorDir: olsErrorDir, Files: true}
		olsContexts(&v, func(string) string { return "" })
		mustContain(t, string(must(renderOLSVhost(v, ""))), x.PathRe, x.OLSTarget)
	}
	if accepted < 300 {
		t.Fatalf("only %d rules accepted", accepted)
	}
}

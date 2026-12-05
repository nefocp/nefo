package hosting

import (
	"slices"
	"strings"
	"testing"
)

// OpenLiteSpeed splits a rewrite directive's arguments on every isspace
// byte and honours backslash escapes, and turns CacheKeyModify X into the
// rule "^" "-" [E="cache-key-mod:X"]. A line the panel reads one way and
// OpenLiteSpeed another could pass PHP_ADMIN_VALUE (extension=...) to the
// site's own PHP-FPM pool: every such line must be dropped.
func TestSanitizeHtaccessParserGaps(t *testing.T) {
	for _, bad := range []string{
		"RewriteRule ^x /y [E=PHP_ADMIN_VALUE:extension=/tmp/e.so]",
		"RewriteRule\f^x /y [E=PHP_ADMIN_VALUE:extension=/tmp/e.so]",   // form feed after the directive
		"RewriteRule ^x /y\v[E=PHP_ADMIN_VALUE:extension=/tmp/e.so]",   // vertical tab between arguments
		"RewriteRule ^x /y\r[E=PHP_ADMIN_VALUE:extension=/tmp/e.so]",   // carriage return inside the line
		"RewriteRule ^x\fhttp://panel_githook/git/1\f[P]",              // proxy behind form feeds
		"RewriteRule ^x /y [L]\x1f[E=PHP_ADMIN_VALUE:extension=/x.so]", // any other control byte
		"RewriteRule ^x /y [L]\x7f",
		`CacheKeyModify x",E=PHP_ADMIN_VALUE:extension=/tmp/e.so,E="y`, // OLS wraps it in E="cache-key-mod:..."
		`CacheKeyModify -qs:a",E=PHP_ADMIN_VALUE:extension=/tmp/e.so,E="b`,
		"CacheKeyModify -qs:a,E=PHP_ADMIN_VALUE:x",
		"CacheKeyModify -qs:a b",
		"CacheKeyModify -qs:%1",
		"CacheKeyModify +qs:x",
		"CacheKeyModify",
		// Escapes: the quote after x\ does not end the pattern for
		// OpenLiteSpeed, so the next quote does, and [E=...] is its flags.
		`RewriteRule "x\" "/y [E=PHP_ADMIN_VALUE:extension=/tmp/e.so]"`,
		`RewriteRule ^x /y [E=PHP_ADMIN\_VALUE:x]`,
		`RewriteRule ^x /y [E='PHP_ADMIN_VALUE:x']`,
		`RewriteRule ^x /y [L,E='a:,',E=PHP_ADMIN_VALUE:x]`,
		`RewriteRule ^x /y [E="a:b"]`,
		`RewriteRule ^x /y\`,
		`RewriteRule "^x /y`,
		`RewriteRule ^x "" [L]`,
		"RewriteRule ^x /y [L] [E=PHP_ADMIN_VALUE:x]",
	} {
		if out := sanitizeHtaccess([]byte(bad)); out != "" {
			t.Errorf("kept %q as %q", bad, out)
		}
	}
}

// The rules WordPress and the LiteSpeed Cache plugin write stay.
func TestSanitizeHtaccessKeepsPlugins(t *testing.T) {
	lscache := `# BEGIN LSCACHE
## LITESPEED WP CACHE PLUGIN - Do not edit the contents of this block! ##
<IfModule LiteSpeed>
RewriteEngine on
CacheLookup on
RewriteRule .* - [E=Cache-Control:no-autoflush]
RewriteRule litespeed/debug/.*\.log$ - [F,L]
RewriteRule \.litespeed_conf\.dat - [F,L]
RewriteCond %{REQUEST_URI} /wp-admin/admin-ajax\.php
RewriteCond %{QUERY_STRING} action=async_litespeed
RewriteRule .* - [E=noabort:1]
RewriteCond %{HTTP_USER_AGENT} Mobile|Android|Silk/|Kindle|BlackBerry|Opera\ Mini|Opera\ Mobi [NC]
RewriteRule .* - [E=Cache-Control:vary=%{ENV:LSCACHE_VARY_VALUE}+ismobile]
RewriteRule wp-content/.*/[^/]*(responsive|css|js|dynamic|loader|fonts)\.php - [E=cache-control:max-age=3600]
CacheKeyModify -qs:fbclid
CacheKeyModify -qs:gclid
CacheKeyModify	-qs:utm*
CacheKeyModify -qs:_ga
</IfModule>
## LITESPEED WP CACHE PLUGIN - Do not edit the contents of this block! ##
# END LSCACHE
`
	got := strings.Split(sanitizeHtaccess([]byte(strings.ReplaceAll(lscache, "\n", "\r\n"))), "\n")
	for _, want := range []string{
		"RewriteRule .* - [E=Cache-Control:no-autoflush]",
		"RewriteRule .* - [E=noabort:1]",
		`RewriteCond %{HTTP_USER_AGENT} Mobile|Android|Silk/|Kindle|BlackBerry|Opera\ Mini|Opera\ Mobi [NC]`,
		"RewriteRule .* - [E=Cache-Control:vary=%{ENV:LSCACHE_VARY_VALUE}+ismobile]",
		`RewriteRule wp-content/.*/[^/]*(responsive|css|js|dynamic|loader|fonts)\.php - [E=cache-control:max-age=3600]`,
		"CacheKeyModify -qs:fbclid",
		"CacheKeyModify\t-qs:utm*",
		"CacheKeyModify -qs:_ga",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("dropped %q; kept:\n%s", want, strings.Join(got, "\n"))
		}
	}
	for _, ok := range []string{
		`RewriteRule "^a\"b$" /c [L]`,
		`RewriteRule ^a\ b$ /c [L]`,
		"RewriteRule\t^x$\t/y\t[L]",
		"  RewriteRule ^x$ /y [L]  ",
	} {
		if out := sanitizeHtaccess([]byte(ok)); out != strings.Trim(ok, " ") {
			t.Errorf("dropped %q (%q)", ok, out)
		}
	}
}

func TestRewriteArgs(t *testing.T) {
	for in, want := range map[string][]string{
		`RewriteRule ^a$ /b [L]`:       {"RewriteRule", "^a$", "/b", "[L]"},
		`RewriteRule "^a b$" /c`:       {"RewriteRule", "^a b$", "/c"},
		`RewriteRule "^a\" b$" /c`:     {"RewriteRule", `^a\" b$`, "/c"},
		`RewriteRule ^a\ b$ /c`:        {"RewriteRule", `^a\ b$`, "/c"},
		"RewriteRule\v^a\f/b\r[L]":     {"RewriteRule", "^a", "/b", "[L]"},
		`RewriteRule "a"b`:             {"RewriteRule", "a", "b"},
		`RewriteRule 'a "b' c`:         {"RewriteRule", `a "b`, "c"},
		"RewriteRule ^a$ /b [L]  \t  ": {"RewriteRule", "^a$", "/b", "[L]"},
	} {
		got, ok := rewriteArgs(in)
		if !ok || !slices.Equal(got, want) {
			t.Errorf("%q: %q %v, want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{`RewriteRule "a`, `RewriteRule a\`, `RewriteRule "a\"`} {
		if got, ok := rewriteArgs(in); ok {
			t.Errorf("%q read as %q", in, got)
		}
	}
}

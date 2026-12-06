package hosting

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nefocp/nefo/internal/validate"
)

// The gzip part of Ubuntu 24.04's /etc/nginx/nginx.conf.
const ubuntuNginxConf = `http {
	##
	# Gzip Settings
	##

	gzip on;

	# gzip_vary on;
	# gzip_proxied any;
	# gzip_comp_level 6;
	# gzip_buffers 16 8k;
	# gzip_http_version 1.1;
	# gzip_types text/plain text/css application/json application/javascript text/xml application/xml application/xml+rss text/javascript;

	include /etc/nginx/conf.d/*.conf;
	include /etc/nginx/sites-enabled/*;
}
`

func names(lines []string) []string {
	var out []string
	for _, l := range lines {
		out = append(out, strings.Fields(l)[0])
	}
	return out
}

func TestGzipDirectives(t *testing.T) {
	all := []string{"gzip", "gzip_vary", "gzip_proxied", "gzip_comp_level", "gzip_min_length", "gzip_types"}
	for _, c := range []struct {
		name, conf string
		want       []string
	}{
		{"Ubuntu and Debian: gzip on, the rest commented out", ubuntuNginxConf, all[1:]},
		{"no gzip at all", "http {\n include /etc/nginx/conf.d/*.conf;\n}\n", all},
		{"the administrator set types and a level", "http {\n gzip on;\n gzip_types text/css; # mine\n\tgzip_comp_level 9;\n}\n",
			[]string{"gzip_vary", "gzip_proxied", "gzip_min_length"}},
		{"gzip off stays the administrator's choice", "gzip off;\n", all[1:]},
		{"a name inside a comment or a longer word does not count", "# gzip_vary on;\nmy_gzip_vary on;\n", all},
	} {
		if got := names(gzipDirectives(c.conf)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	for _, l := range gzipDirectives("") {
		if !strings.HasSuffix(l, ";") || strings.Contains(l, "text/html") {
			t.Errorf("bad directive %q", l)
		}
	}
}

// The hook file reads nginx.conf and the other files of conf.d, never itself.
func TestNginxHTTPConf(t *testing.T) {
	m := newTestManager(t)
	m.paths.Nginx = t.TempDir() // never the real /etc/nginx
	n := nginxServer{m}
	dir := m.paths.Nginx
	os.MkdirAll(filepath.Join(dir, "conf.d"), 0o755)
	os.WriteFile(filepath.Join(dir, "nginx.conf"), []byte("gzip on;\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "conf.d", "other.conf"), []byte("gzip_types text/css;\n"), 0o644)
	os.WriteFile(n.hookFile(), []byte("gzip_vary on;\n"), 0o644)
	got := names(gzipDirectives(n.httpConf()))
	if want := []string{"gzip_vary", "gzip_proxied", "gzip_comp_level", "gzip_min_length"}; !slices.Equal(got, want) {
		t.Fatalf("%v, want %v", got, want)
	}
}

// nginxNameFits reports whether Nginx (64-bit) can hash a server name of n
// characters with a server_names_hash_bucket_size of bucket, as
// ngx_hash_init checks it: the element (a pointer, then the name's length
// + 2 rounded up to 8) and a pointer must fit the bucket, which Nginx
// rounds up to the cache line (64 bytes).
func nginxNameFits(n, bucket int) bool {
	bucket = (bucket + 63) &^ 63
	return 8+((n+2+7)&^7)+8 <= bucket
}

// A website with a 58-character name failed "nginx -t" with Nginx's
// default bucket (64), and its creation answered 500. The hook sets a
// bucket that holds every name the panel accepts, unless another file of
// the http block sets one (a directive set twice is an error).
func TestServerNamesHashBucket(t *testing.T) {
	found := strings.Repeat("a", 54) + ".com"
	if len(found) != 58 || nginxNameFits(len(found), 64) || !nginxNameFits(46, 64) || nginxNameFits(47, 64) || !nginxNameFits(110, 128) {
		t.Fatal("the model of Nginx's check is wrong")
	}
	longest := strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 58) + ".io"
	if len(longest) != 253 || validate.Domain(longest) != nil || validate.Alias("www."+longest) == nil {
		t.Fatalf("the longest name the panel accepts is not %d characters", len(longest))
	}
	if !nginxNameFits(len(longest), namesHashBucket) || nginxNameFits(len(longest), 256) {
		t.Fatalf("bucket %d", namesHashBucket)
	}
	for _, on := range []bool{true, false} {
		out, err := render(hookTmpl, hookData{nginxFeatures: featuresFor("1.24.0", true), SitesDir: "/etc/nginx/panel/sites",
			SnippetDir: "/etc/nginx/panel", NamesHash: on})
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(string(out), "\nserver_names_hash_bucket_size 512;\n"); got != on {
			t.Errorf("NamesHash %v: directive %v in\n%s", on, got, out)
		}
	}

	m := newTestManager(t)
	m.paths.Nginx = t.TempDir() // never the real /etc/nginx
	n := nginxServer{m}
	dir := m.paths.Nginx
	os.MkdirAll(filepath.Join(dir, "conf.d"), 0o755)
	os.MkdirAll(filepath.Join(dir, "sites-enabled"), 0o755)
	write := func(rel, text string) { os.WriteFile(filepath.Join(dir, rel), []byte(text), 0o644) }
	// Ubuntu and Debian: commented out in nginx.conf.
	write("nginx.conf", "http {\n\t# server_names_hash_bucket_size 64;\n\tinclude /etc/nginx/conf.d/*.conf;\n\tinclude /etc/nginx/sites-enabled/*;\n}\n")
	write("sites-enabled/mine", "server {\n\tserver_name mine.test;\n}\n")
	os.WriteFile(n.hookFile(), []byte("server_names_hash_bucket_size 512;\n"), 0o644) // the hook itself doesn't count
	if !n.namesHashFree(n.httpConf()) {
		t.Error("not set anywhere, yet not free")
	}
	for _, rel := range []string{"nginx.conf", "conf.d/other.conf", "sites-enabled/mine"} {
		old, _ := os.ReadFile(filepath.Join(dir, rel))
		write(rel, string(old)+"server_names_hash_bucket_size 128;\n")
		if n.namesHashFree(n.httpConf()) {
			t.Errorf("set in %s, yet free", rel)
		}
		write(rel, string(old))
	}
}

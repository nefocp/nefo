package wptoolkit

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nefocp/nefo/internal/usererr"
)

func extAnswers(c call) (string, error) {
	switch w := c.wpLine(); {
	case strings.HasPrefix(w, "plugin list"):
		return pluginListJSON, nil
	case strings.HasPrefix(w, "theme list"):
		return themeListJSON + "\n", nil
	case strings.HasPrefix(w, "plugin install"), strings.HasPrefix(w, "theme install"),
		strings.HasPrefix(w, "plugin activate"), strings.HasPrefix(w, "plugin deactivate"),
		strings.HasPrefix(w, "theme activate"), strings.HasPrefix(w, "plugin delete"), strings.HasPrefix(w, "theme delete"),
		strings.HasPrefix(w, "plugin uninstall"):
		return "Success: done.\n", nil
	}
	return "", cliFail("unexpected " + c.wpLine())
}

func isCodeErr(err error, code string) bool {
	var ue *usererr.Error
	return errors.As(err, &ue) && ue.Code == code
}

func TestExtensions(t *testing.T) {
	r := &fakeRunner{answer: extAnswers}
	k, _ := newKit(t, r)
	site := newSite(t, k, "example.com", "example_com")
	plugins, themes, err := k.Extensions(context.Background(), site)
	if err != nil {
		t.Fatal(err)
	}
	// Must-use plugins and drop-ins are not managed here; "unavailable"
	// (needs a newer PHP) is no update.
	names := func(l []ExtensionInfo) (n []string) {
		for _, e := range l {
			n = append(n, e.Name+"/"+e.Status+"/"+e.UpdateVersion)
		}
		return n
	}
	if got := names(plugins); !slices.Equal(got, []string{"akismet/inactive/5.4", "hello/inactive/", "woocommerce/active/"}) {
		t.Fatalf("plugins %v", got)
	}
	if got := names(themes); !slices.Equal(got, []string{"twentytwentyfive/active/1.3", "twentytwentyfour/inactive/"}) {
		t.Fatalf("themes %v", got)
	}
	if !plugins[2].AutoUpdate || plugins[0].AutoUpdate {
		t.Fatal("auto_update")
	}
}

func TestCheckSlug(t *testing.T) {
	for _, ok := range []string{"akismet", "wordpress-seo", "w3-total-cache", "a"} {
		if CheckSlug(ok) != nil {
			t.Errorf("refused %q", ok)
		}
	}
	for _, bad := range []string{"", "-v", "--activate", "Akismet", "a b", "../x", "https://evil.com/x.zip", "x.zip", "/tmp/x", strings.Repeat("a", 101)} {
		if !isCodeErr(CheckSlug(bad), "wp_bad_slug") {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestInstallExtension(t *testing.T) {
	r := &fakeRunner{answer: extAnswers}
	k, _ := newKit(t, r)
	site := newSite(t, k, "example.com", "example_com")
	ctx := context.Background()
	if err := k.InstallExtension(ctx, site, "plugin", InstallSource{Slug: "akismet"}, true, &testLog{}); err != nil {
		t.Fatal(err)
	}
	if err := k.InstallExtension(ctx, site, "theme", InstallSource{Slug: "astra"}, false, &testLog{}); err != nil {
		t.Fatal(err)
	}
	name, err := k.SaveUpload(site, strings.NewReader("PK\x03\x04rest of the zip"))
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^nefo-upload-[0-9a-f]{16}\.zip$`).MatchString(name) {
		t.Fatalf("name %q", name)
	}
	saved := filepath.Join(k.tmp(site), name)
	if got := readFile(t, saved); got != "PK\x03\x04rest of the zip" {
		t.Fatalf("saved %q", got)
	}
	if fi, _ := os.Stat(saved); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
	if err := k.InstallExtension(ctx, site, "plugin", InstallSource{Zip: name}, false, &testLog{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(saved); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("upload left behind")
	}
	wantLines(t, r.wpLines(), []string{
		"plugin install akismet --activate",
		"theme install astra",
		"plugin install " + saved + " --force",
	})
	for _, c := range r.calls {
		if c.user() != "example_com" || c.method != "Stream" {
			t.Fatalf("ran %s as %q", c.method, c.user())
		}
	}

	// Refused before wp-cli runs.
	r.calls = nil
	for _, tc := range []struct {
		kind string
		src  InstallSource
	}{
		{"plugin", InstallSource{Slug: "--url=evil"}},
		{"plugin", InstallSource{Zip: "../../etc/passwd"}},
		{"plugin", InstallSource{Zip: "/tmp/x.zip"}},
		{"widget", InstallSource{Slug: "akismet"}},
	} {
		if err := k.InstallExtension(ctx, site, tc.kind, tc.src, false, &testLog{}); err == nil {
			t.Errorf("accepted %+v", tc)
		}
	}
	if len(r.wpLines()) != 0 {
		t.Fatalf("ran %v", r.wpLines())
	}
}

func TestSaveUploadChecks(t *testing.T) {
	k, _ := newKit(t, &fakeRunner{})
	site := newSite(t, k, "example.com", "example_com")
	if _, err := k.SaveUpload(site, strings.NewReader("<?php system($_GET[1]);")); !isCodeErr(err, "wp_not_zip") {
		t.Fatalf("not a zip: %v", err)
	}
	if _, err := k.SaveUpload(site, strings.NewReader("PK")); !isCodeErr(err, "wp_not_zip") {
		t.Fatalf("short: %v", err)
	}
	big := bytes.NewReader(append([]byte("PK\x03\x04"), make([]byte, MaxUpload)...))
	if _, err := k.SaveUpload(site, big); !isCodeErr(err, "wp_upload_too_large") {
		t.Fatalf("too large: %v", err)
	}
	// Nothing is left behind by a refused upload.
	if names, _ := os.ReadDir(k.tmp(site)); len(names) != 0 {
		t.Fatalf("left %v", names)
	}
}

func TestActivateAndDelete(t *testing.T) {
	r := &fakeRunner{answer: extAnswers}
	k, _ := newKit(t, r)
	site := newSite(t, k, "example.com", "example_com")
	ctx := context.Background()
	if err := k.SetPluginActive(ctx, site, "akismet", true); err != nil {
		t.Fatal(err)
	}
	if err := k.SetPluginActive(ctx, site, "woocommerce", false); err != nil {
		t.Fatal(err)
	}
	if err := k.ActivateTheme(ctx, site, "twentytwentyfour"); err != nil {
		t.Fatal(err)
	}
	// An active plugin is deactivated before its files go.
	if err := k.DeleteExtension(ctx, site, "plugin", "woocommerce", false, &testLog{}); err != nil {
		t.Fatal(err)
	}
	// With its data: wp plugin uninstall --deactivate runs the plugin's
	// uninstall routine, then deletes it. A theme has none.
	if err := k.DeleteExtension(ctx, site, "plugin", "woocommerce", true, &testLog{}); err != nil {
		t.Fatal(err)
	}
	if err := k.DeleteExtension(ctx, site, "plugin", "akismet", true, &testLog{}); err != nil {
		t.Fatal(err)
	}
	if err := k.DeleteExtension(ctx, site, "theme", "twentytwentyfour", true, &testLog{}); err != nil {
		t.Fatal(err)
	}
	var changes []string
	for _, l := range r.wpLines() {
		if !strings.Contains(l, " list ") {
			changes = append(changes, l)
		}
	}
	if !slices.Equal(changes, []string{
		"plugin activate akismet", "plugin deactivate woocommerce", "theme activate twentytwentyfour",
		"plugin deactivate woocommerce", "plugin delete woocommerce",
		"plugin uninstall --deactivate woocommerce", "plugin uninstall --deactivate akismet",
		"theme delete twentytwentyfour",
	}) {
		t.Fatalf("commands %q", changes)
	}

	// The active theme is not deleted; unknown names and must-use plugins
	// are refused, and nothing that looks like an option gets through.
	r.calls = nil
	if err := k.DeleteExtension(ctx, site, "theme", "twentytwentyfive", true, &testLog{}); !isCodeErr(err, "wp_theme_in_use") {
		t.Fatalf("active theme: %v", err)
	}
	for _, name := range []string{"panel-tweaks", "object-cache.php", "--all", "nope", "../x"} {
		for _, data := range []bool{false, true} {
			if err := k.DeleteExtension(ctx, site, "plugin", name, data, &testLog{}); !isCodeErr(err, "wp_extension_missing") {
				t.Errorf("delete %q (data %v): %v", name, data, err)
			}
		}
		if err := k.SetPluginActive(ctx, site, name, true); !isCodeErr(err, "wp_extension_missing") {
			t.Errorf("activate %q: %v", name, err)
		}
	}
	for _, l := range r.wpLines() {
		if !strings.Contains(l, " list ") {
			t.Fatalf("ran %q", l)
		}
	}
}

func TestDeleteArgs(t *testing.T) {
	for _, c := range []struct {
		kind, name string
		data       bool
		want       string
	}{
		{"plugin", "hello", false, "plugin delete hello"},
		{"plugin", "hello", true, "plugin uninstall --deactivate hello"},
		{"theme", "twentytwentyfour", false, "theme delete twentytwentyfour"},
		{"theme", "twentytwentyfour", true, "theme delete twentytwentyfour"},
	} {
		if got := strings.Join(deleteArgs(c.kind, c.name, c.data), " "); got != c.want {
			t.Errorf("deleteArgs(%s, %s, %v) = %q, want %q", c.kind, c.name, c.data, got, c.want)
		}
	}
}

func TestSearchEngines(t *testing.T) {
	r := &fakeRunner{answer: func(c call) (string, error) {
		if c.wpLine() == "option update blog_public 0" {
			return "", cliFail("Could not update option 'blog_public'.")
		}
		return "Success: Updated 'blog_public' option.\n", nil
	}}
	k, _ := newKit(t, r)
	site := newSite(t, k, "example.com", "example_com")
	if err := k.SetSearchEngines(context.Background(), site, true); err != nil {
		t.Fatal(err)
	}
	if err := k.SetSearchEngines(context.Background(), site, false); err == nil {
		t.Fatal("failure hidden")
	}
	// wp-cli says "unchanged" when the value is already set.
	r.answer = func(call) (string, error) { return "", cliFail("Value passed for 'blog_public' option is unchanged.") }
	if err := k.SetSearchEngines(context.Background(), site, false); err != nil {
		t.Fatal(err)
	}
	wantLines(t, r.wpLines(), []string{"option update blog_public 1", "option update blog_public 0", "option update blog_public 0"})
}

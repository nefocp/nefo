package wptoolkit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nefocp/nefo/internal/store"
)

const coreChecksumsOut = `Warning: File doesn't verify against checksum: wp-includes/version.php
Warning: File doesn't exist: wp-admin/about.php
Warning: File should not exist: wp-includes/evil.php
Warning: File should not exist: wp-admin/css/x.php
Warning: File should not exist: /etc/passwd
Warning: File should not exist: ../other/x.php
Error: WordPress installation doesn't verify against checksums.
`

// As wp-cli 2.12 prints it: the warnings (stderr) first, then the list
// (stdout) without a line break, then the error (stderr) on the same line.
const pluginChecksumsOut = `Warning: Could not retrieve the checksums for version 1.0 of plugin my-plugin, skipping.
Warning: Could not retrieve the checksums for plugin paid-plugin, skipping.
Warning: Must-use plugin 'nefo-login.php' appears to be a custom file or loader plugin and cannot be verified.
[{"plugin_name":"akismet","file":"akismet.php","message":"Checksum does not match"},{"plugin_name":"akismet","file":"extra.php","message":"File was added"},{"plugin_name":"hello","file":"readme.txt","message":"File is missing"},{"plugin_name":"bad","file":"../x","message":"File was added"}]Error: Only verified 1 of 4 plugins (2 failed, 2 skipped).
`

func TestParseCoreChecksums(t *testing.T) {
	issues, trunc, errText := parseCoreChecksums(coreChecksumsOut)
	want := []FileIssue{
		{"wp-includes/version.php", "modified"}, {"wp-admin/about.php", "missing"},
		{"wp-includes/evil.php", "added"}, {"wp-admin/css/x.php", "added"},
	}
	if !slices.Equal(issues, want) || trunc || errText != "" {
		t.Fatalf("got %v %v %q", issues, trunc, errText)
	}
	issues, _, errText = parseCoreChecksums("Success: WordPress installation verifies against checksums.\n")
	if len(issues) != 0 || issues == nil || errText != "" {
		t.Fatalf("clean: %v %q", issues, errText)
	}
	// The check itself failed: no verdict.
	_, _, errText = parseCoreChecksums("Warning: Couldn't get checksums from WordPress.org.\nError: Couldn't get checksums from WordPress.org.\n")
	if errText != "Couldn't get checksums from WordPress.org." {
		t.Fatalf("error %q", errText)
	}
	// Thousands of files: the list is cut.
	var b strings.Builder
	for i := range maxIssues + 10 {
		fmt.Fprintf(&b, "Warning: File should not exist: wp-includes/f%d.php\n", i)
	}
	issues, trunc, _ = parseCoreChecksums(b.String())
	if len(issues) != maxIssues || !trunc {
		t.Fatalf("not cut: %d %v", len(issues), trunc)
	}
}

func TestParsePluginChecksums(t *testing.T) {
	issues, skipped, trunc, errText := parsePluginChecksums(pluginChecksumsOut)
	want := []PluginIssue{
		{"akismet", "akismet.php", "modified"}, {"akismet", "extra.php", "added"}, {"hello", "readme.txt", "missing"},
	}
	if !slices.Equal(issues, want) || !slices.Equal(skipped, []string{"my-plugin", "paid-plugin"}) || trunc || errText != "" {
		t.Fatalf("got %v %v %v %q", issues, skipped, trunc, errText)
	}
	issues, skipped, _, errText = parsePluginChecksums("Success: Verified 2 of 2 plugins.\n")
	if len(issues) != 0 || len(skipped) != 0 || errText != "" {
		t.Fatalf("clean: %v %v %q", issues, skipped, errText)
	}
	_, _, _, errText = parsePluginChecksums("Error: Error establishing a database connection.\n")
	if errText == "" {
		t.Fatal("failure not reported")
	}
}

func TestParseExtra(t *testing.T) {
	v, l := parseExtra("WordPress version: 6.8.3\nDatabase revision: 60421\nTinyMCE version: 4.9110\nPackage language:  vi\n")
	if v != "6.8.3" || l != "vi" {
		t.Fatalf("%q %q", v, l)
	}
	if v, l := parseExtra("WordPress version: 6.8; rm -rf\nPackage language: ../x\n"); v != "" || l != "" {
		t.Fatalf("bad values taken: %q %q", v, l)
	}
}

// integrityAnswers is a site with a changed core and plugin.
func integrityAnswers(c call) (string, error) {
	switch w := c.wpLine(); {
	case w == "core version --extra":
		return "WordPress version: 6.8.3\nPackage language: en_US\n", nil
	case strings.HasPrefix(w, "core verify-checksums"):
		return coreChecksumsOut, cliFail("WordPress installation doesn't verify against checksums.")
	case strings.HasPrefix(w, "plugin list"):
		return pluginListJSON, nil
	case strings.HasPrefix(w, "plugin verify-checksums"):
		return pluginChecksumsOut, cliFail("Only verified 1 of 4 plugins (2 failed, 2 skipped).")
	case strings.HasPrefix(w, "core download"):
		return "Downloading WordPress 6.8.3 (en_US)...\nSuccess: WordPress downloaded.\n", nil
	}
	return "", cliFail("unexpected " + c.wpLine())
}

func TestCheckIntegrity(t *testing.T) {
	r := &fakeRunner{answer: integrityAnswers}
	k, _ := newKit(t, r)
	site := newSite(t, k, "example.com", "example_com")
	lg := &testLog{}
	res, err := k.CheckIntegrity(context.Background(), site, lg)
	if err != nil {
		t.Fatal(err)
	}
	if res.Version != "6.8.3" || res.Locale != "en_US" || len(res.Core) != 4 || res.CoreError != "" || res.CoreClean() ||
		len(res.Plugins) != 3 || len(res.Skipped) != 2 || res.PluginTotal != 3 || res.PluginError != "" {
		t.Fatalf("result %+v", res)
	}
	wantLines(t, r.wpLines(), []string{
		"core version --extra",
		"core verify-checksums --version=6.8.3 --locale=en_US",
		"plugin list " + extFields + " --format=json",
		"plugin verify-checksums --all --format=json",
	})
	if !strings.Contains(lg.String(), "File should not exist: wp-includes/evil.php") ||
		!strings.Contains(lg.String(), "Core: 1 modified, 2 added, 1 missing. Plugins: 2 of 3 with changed files, 2 not on wordpress.org.") {
		t.Fatalf("log:\n%s", lg.String())
	}

	// wordpress.org cannot be reached: said so, not "all clean".
	r.answer = func(c call) (string, error) {
		if strings.HasPrefix(c.wpLine(), "core verify-checksums") {
			return "", cliFail("Couldn't get checksums from WordPress.org.")
		}
		return integrityAnswers(c)
	}
	res, err = k.CheckIntegrity(context.Background(), site, &testLog{})
	if err != nil || res.CoreError != "Couldn't get checksums from WordPress.org." || res.CoreClean() {
		t.Fatalf("unreachable: %+v %v", res, err)
	}
}

func TestReinstallCore(t *testing.T) {
	r := &fakeRunner{answer: integrityAnswers}
	k, _ := newKit(t, r)
	site := newSite(t, k, "example.com", "example_com")
	pub := k.public(site)
	writeFile(t, filepath.Join(pub, "wp-includes", "evil.php"), "<?php // malware")
	writeFile(t, filepath.Join(pub, "wp-admin", "css", "x.php"), "<?php // malware")
	writeFile(t, filepath.Join(pub, "wp-config.php"), panelConfig)
	writeFile(t, filepath.Join(pub, "wp-content", "uploads", "photo.jpg"), "jpg")

	var order []string
	backup := func(ctx context.Context, s *store.Site, lg Logger) (string, error) {
		order = append(order, fmt.Sprintf("backup %s, %d wp-cli runs before", s.Domain, len(r.wpLines())))
		return "/var/backups/x.tar.gz", nil
	}
	lg := &testLog{}
	res, err := k.ReinstallCore(context.Background(), site, ReinstallOptions{RemoveAdded: true, Backup: backup}, lg)
	if err != nil {
		t.Fatalf("%v\n%s", err, lg.String())
	}
	if res == nil || res.Version != "6.8.3" {
		t.Fatalf("result %+v", res)
	}
	// The version is read, the backup made, then the download runs.
	if !slices.Equal(order, []string{"backup example.com, 1 wp-cli runs before"}) {
		t.Fatalf("order %v", order)
	}
	lines := r.wpLines()
	if lines[1] != "core download --version=6.8.3 --locale=en_US --skip-content --force" {
		t.Fatalf("download: %q", lines)
	}
	for _, p := range []string{"wp-includes/evil.php", "wp-admin/css/x.php"} {
		if _, err := os.Stat(filepath.Join(pub, p)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s not deleted", p)
		}
	}
	for _, p := range []string{"wp-config.php", "wp-content/uploads/photo.jpg"} {
		if _, err := os.Stat(filepath.Join(pub, p)); err != nil {
			t.Errorf("%s gone", p)
		}
	}

	// A failed backup changes nothing.
	r.calls = nil
	writeFile(t, filepath.Join(pub, "wp-includes", "evil.php"), "<?php // malware")
	failing := func(context.Context, *store.Site, Logger) (string, error) { return "", errors.New("disk full") }
	if _, err := k.ReinstallCore(context.Background(), site, ReinstallOptions{RemoveAdded: true, Backup: failing}, &testLog{}); err == nil ||
		!strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("backup failure: %v", err)
	}
	if slices.ContainsFunc(r.wpLines(), func(l string) bool { return strings.HasPrefix(l, "core download") }) {
		t.Fatal("downloaded after a failed backup")
	}
	if _, err := os.Stat(filepath.Join(pub, "wp-includes", "evil.php")); err != nil {
		t.Fatal("deleted after a failed backup")
	}

	// Without RemoveAdded, added files stay.
	r.calls = nil
	if _, err := k.ReinstallCore(context.Background(), site, ReinstallOptions{Backup: backup}, &testLog{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(pub, "wp-includes", "evil.php")); err != nil {
		t.Fatal("deleted without RemoveAdded")
	}
}

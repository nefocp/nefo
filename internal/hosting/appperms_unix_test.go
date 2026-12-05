//go:build unix

package hosting

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nefocp/nefo/internal/store"
)

// A Moodle site as 0.25.0 left it: config.php without the lines, and the
// compiled container world-writable. RepairAppPermissions adds the lines once and
// takes the other users' rights away in moodledata, never through a link.
func TestRepairMoodle(t *testing.T) {
	m, site, dir, outside := linkSite(t)
	ctx := context.Background()
	site.App, site.SysUser = "moodle", "example_com"
	createWithApp(t, m, site)
	other := &store.Site{Domain: "blog.test", SysUser: "blog_test", App: "wordpress"}
	createWithApp(t, m, other)
	os.MkdirAll(filepath.Join(m.paths.WWW, other.Domain), 0o755)
	os.WriteFile(filepath.Join(m.paths.WWW, other.Domain, "config.php"), []byte(moodleConfig), 0o640)

	write := func(rel string, mode os.FileMode) {
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o770)
		if err := os.WriteFile(p, []byte("<?php\n"), mode); err != nil {
			t.Fatal(err)
		}
		os.Chmod(p, mode)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.php"), []byte(moodleConfig), 0o640); err != nil {
		t.Fatal(err)
	}
	write("moodledata/localcache/di/CompiledContainer.php", 0o666)
	write("moodledata/.htaccess", 0o664)
	write("moodledata/filedir/ab/cd/abcd", 0o660)
	plant(t, filepath.Join(outside, "keep"), filepath.Join(dir, "moodledata", "evil"))
	os.Chmod(filepath.Join(outside, "keep"), 0o600)

	n, err := m.RepairAppPermissions(ctx)
	if err != nil || n != 1 {
		t.Fatalf("repaired %d, %v", n, err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "config.php"))
	if strings.Count(string(b), moodleDIMark) != 1 {
		t.Errorf("config.php:\n%s", b)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "config.php")); fi.Mode().Perm() != 0o640 {
		t.Errorf("config.php mode %v", fi.Mode())
	}
	for rel, want := range map[string]os.FileMode{
		"moodledata/localcache/di/CompiledContainer.php": 0o660,
		"moodledata/.htaccess":                           0o660,
		"moodledata/filedir/ab/cd/abcd":                  0o660,
	} {
		if fi, err := os.Stat(filepath.Join(dir, rel)); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: %v %v", rel, fi.Mode(), err)
		}
	}
	unchanged(t, outside, "RepairAppPermissions")
	// Not a Moodle site: untouched.
	if b, _ := os.ReadFile(filepath.Join(m.paths.WWW, other.Domain, "config.php")); string(b) != moodleConfig {
		t.Errorf("another app's config.php changed:\n%s", b)
	}

	// Once: Moodle's own files later are its business.
	os.Chmod(filepath.Join(dir, "moodledata", ".htaccess"), 0o666)
	if n, err := m.RepairAppPermissions(ctx); err != nil || n != 0 {
		t.Fatalf("second time: repaired %d, %v", n, err)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "moodledata", ".htaccess")); fi.Mode().Perm() != 0o666 {
		t.Errorf("walked again: %v", fi.Mode())
	}
}

// createWithApp saves site in the store with its app (CreateSite leaves
// the app out; the installers set it with UpdateSite).
func createWithApp(t *testing.T, m *Manager, site *store.Site) {
	t.Helper()
	ctx := context.Background()
	if err := m.store.CreateSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	if err := m.store.UpdateSite(ctx, site); err != nil {
		t.Fatal(err)
	}
}

// config.php that is a link to a file outside the site: neither read nor
// written, reported once.
func TestRepairMoodleLinkedConfig(t *testing.T) {
	m, site, dir, outside := linkSite(t)
	ctx := context.Background()
	site.App, site.SysUser = "moodle", "example_com"
	createWithApp(t, m, site)
	os.WriteFile(filepath.Join(outside, "keep"), []byte("keep"), 0o600)
	plant(t, filepath.Join(outside, "keep"), filepath.Join(dir, "config.php"))
	os.MkdirAll(filepath.Join(dir, "moodledata"), 0o770)
	os.WriteFile(filepath.Join(dir, "moodledata", "x"), nil, 0o666)
	os.Chmod(filepath.Join(dir, "moodledata", "x"), 0o666)
	if n, err := m.RepairAppPermissions(ctx); n != 0 || err != nil {
		t.Fatalf("repaired %d, %v", n, err) // not a regular file: skipped
	}
	unchanged(t, outside, "linked config.php")
	if fi, _ := os.Stat(filepath.Join(dir, "moodledata", "x")); fi.Mode().Perm() != 0o666 {
		t.Errorf("moodledata changed without config.php: %v", fi.Mode())
	}

	// A config.php the panel can't add to: one warning, then quiet.
	os.Remove(filepath.Join(dir, "config.php"))
	os.WriteFile(filepath.Join(dir, "config.php"), []byte("<?php\n$CFG = new stdClass();\n"), 0o640)
	if _, err := m.RepairAppPermissions(ctx); err == nil || !strings.Contains(err.Error(), "example.com: config.php does not end") {
		t.Fatalf("first time: %v", err)
	}
	if _, err := m.RepairAppPermissions(ctx); err != nil {
		t.Fatalf("second time: %v", err)
	}
}

// A Drupal site as 0.25.0 left it: settings.php (0440) without the lines,
// its compiled templates' folders 0777.
func TestRepairDrupal(t *testing.T) {
	m, site, dir, outside := linkSite(t)
	ctx := context.Background()
	site.App, site.SysUser = "drupal", "example_com"
	createWithApp(t, m, site)
	def := filepath.Join(dir, "public", "sites", "default")
	os.MkdirAll(filepath.Join(def, "files", "php", "twig", "abc_page.html.twig_x"), 0o777)
	for _, d := range []string{"files/php", "files/php/twig", "files/php/twig/abc_page.html.twig_x"} {
		os.Chmod(filepath.Join(def, d), 0o777)
	}
	os.WriteFile(filepath.Join(def, "files", "php", "twig", "abc_page.html.twig_x", "h.php"), []byte("<?php"), 0o444)
	os.WriteFile(filepath.Join(def, "files", "public.txt"), []byte("x"), 0o666)
	os.Chmod(filepath.Join(def, "files", "public.txt"), 0o666)
	plant(t, filepath.Join(outside, "keep"), filepath.Join(def, "files", "php", "twig", "evil"))
	os.WriteFile(filepath.Join(def, "settings.php"), []byte(drupalSettings), 0o440)
	os.Chmod(filepath.Join(def, "settings.php"), 0o440)

	if n, err := m.RepairAppPermissions(ctx); err != nil || n != 1 {
		t.Fatalf("repaired %d, %v", n, err)
	}
	b, _ := os.ReadFile(filepath.Join(def, "settings.php"))
	if strings.Count(string(b), drupalStorageMark) != 1 {
		t.Errorf("settings.php:\n%s", b)
	}
	if fi, _ := os.Stat(filepath.Join(def, "settings.php")); fi.Mode().Perm() != 0o440 {
		t.Errorf("settings.php mode %v", fi.Mode())
	}
	for rel, want := range map[string]os.FileMode{
		"files/php": 0o770, "files/php/twig": 0o770, "files/php/twig/abc_page.html.twig_x": 0o770,
		"files/php/twig/abc_page.html.twig_x/h.php": 0o440, // clearOtherBits: no rights for others at all
		"files/public.txt":                          0o666, // not the panel's business here (the security check reports it)
	} {
		if fi, err := os.Stat(filepath.Join(def, rel)); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: %v %v", rel, fi.Mode(), err)
		}
	}
	unchanged(t, outside, "RepairAppPermissions (Drupal)")
	if n, err := m.RepairAppPermissions(ctx); err != nil || n != 0 {
		t.Errorf("second time: %d %v", n, err)
	}
}

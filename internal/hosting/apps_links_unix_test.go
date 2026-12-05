//go:build unix

package hosting

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

// FS-2: a site's user can plant links in its own folder before or while
// the panel installs an app: public/, data/, moodledata/, the build folder,
// a plugin folder, or a folder or file the app's archive brings. The
// installer runs as root and must neither create nor chown, chmod, write
// or empty anything through such a link.

// linkSite makes a site folder in a fresh /var/www and a folder outside it
// (mode 0700, with one file) for the links to point at.
func linkSite(t *testing.T) (*Manager, *store.Site, string, string) {
	t.Helper()
	m := newTestManager(t)
	m.paths.WWW = t.TempDir()
	site := &store.Site{Domain: "example.com"}
	dir := filepath.Join(m.paths.WWW, site.Domain)
	if err := os.MkdirAll(filepath.Join(dir, "public"), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	os.Chmod(outside, 0o700)
	os.WriteFile(filepath.Join(outside, "keep"), []byte("keep"), 0o600)
	return m, site, dir, outside
}

// unchanged fails the test if the folder outside the site changed.
func unchanged(t *testing.T, outside, what string) {
	t.Helper()
	fi, err := os.Stat(outside)
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("%s: the folder outside the site changed: %v %v", what, fi.Mode(), err)
	}
	entries, _ := os.ReadDir(outside)
	if len(entries) != 1 || entries[0].Name() != "keep" {
		t.Errorf("%s: files written outside the site: %v", what, entries)
	}
	if b, _ := os.ReadFile(filepath.Join(outside, "keep")); string(b) != "keep" {
		t.Errorf("%s: a file outside the site changed: %q", what, b)
	}
	if fi, err := os.Stat(filepath.Join(outside, "keep")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("%s: a file outside the site changed mode: %v %v", what, fi.Mode(), err)
	}
}

func plant(t *testing.T, target, link string) {
	t.Helper()
	os.RemoveAll(link)
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func TestInstallRefusesLinkedPublic(t *testing.T) {
	m, site, dir, outside := linkSite(t)
	plant(t, outside, filepath.Join(dir, "public"))
	var ue *usererr.Error
	if err := m.publicIsEmpty(site); !errors.As(err, &ue) || ue.Code != "folder_is_link" {
		t.Errorf("publicIsEmpty: %v", err)
	}
	m.emptyPublic(site, -1, -1)
	unchanged(t, outside, "emptyPublic")
	m.emptySite(site, -1, -1)
	unchanged(t, outside, "emptySite")
	if _, err := m.siteDir(site, "public"); err == nil {
		t.Error("siteDir opened a linked public folder")
	}
}

func TestInstallFoldersRefuseLinks(t *testing.T) {
	m, site, dir, outside := linkSite(t)
	sr, err := m.siteDir(site, ".")
	if err != nil {
		t.Fatal(err)
	}
	defer sr.Close()
	// Nextcloud's data, Moodle's moodledata: refused, nothing chmodded.
	for _, name := range []string{"data", "moodledata"} {
		plant(t, outside, filepath.Join(dir, name))
		if err := mkdirOwned(sr, name, 0o750, -1, -1); err == nil {
			t.Errorf("%s: made through a link", name)
		}
		unchanged(t, outside, name)
	}
	// WooCommerce's plugin folder.
	os.MkdirAll(filepath.Join(dir, "public/wp-content/plugins"), 0o755)
	plant(t, outside, filepath.Join(dir, "public/wp-content/plugins/woocommerce"))
	if err := mkdirOwned(sr, "public/wp-content/plugins/woocommerce", 0o755, -1, -1); err == nil {
		t.Error("woocommerce: made through a link")
	}
	unchanged(t, outside, "woocommerce")
	// Composer's build folder: the link is removed, a real folder made.
	plant(t, outside, filepath.Join(dir, buildFolder))
	if _, err := m.buildDir(site, sr, -1, -1); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(filepath.Join(dir, buildFolder)); err != nil || !fi.IsDir() {
		t.Errorf("build folder: %v %v", fi, err)
	}
	unchanged(t, outside, "buildDir")
	// Moving the built project: public/ swapped for a link meanwhile.
	os.MkdirAll(filepath.Join(dir, buildFolder, "public"), 0o755)
	os.WriteFile(filepath.Join(dir, buildFolder, "public", "index.php"), []byte("<?php"), 0o644)
	plant(t, outside, filepath.Join(dir, "public"))
	if err := moveIntoSite(sr, buildFolder); err == nil {
		t.Error("moved the project through a linked public folder")
	}
	unchanged(t, outside, "moveIntoSite")
	// clearOtherBits on a folder that is a link.
	plant(t, outside, filepath.Join(dir, "storage"))
	clearOtherBits(sr, "storage")
	unchanged(t, outside, "clearOtherBits")
}

// The app archives: a folder of the archive planted as a link stops the
// extraction; a file planted as a link is replaced, not written through.
func TestAppArchivesFollowNoLink(t *testing.T) {
	tarOf := func(prefix string, gz bool) []byte {
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		for _, f := range []struct{ name, body string }{{"index.php", "<?php // new"}, {"apps/evil.php", "<?php // evil"}} {
			tw.WriteHeader(&tar.Header{Name: prefix + f.name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(f.body))})
			tw.Write([]byte(f.body))
		}
		tw.Close()
		if !gz {
			return buf.Bytes()
		}
		return tarGz(t, []tar.Header{
			{Name: prefix + "index.php", Typeflag: tar.TypeReg, Mode: 0o644},
			{Name: prefix + "apps/evil.php", Typeflag: tar.TypeReg, Mode: 0o644},
		}, map[string]string{prefix + "index.php": "<?php // new", prefix + "apps/evil.php": "<?php // evil"})
	}
	zipOf := func(prefix string) *zip.Reader {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for _, f := range []struct{ name, body string }{{"index.php", "<?php // new"}, {"apps/evil.php", "<?php // evil"}} {
			w, _ := zw.Create(prefix + f.name)
			w.Write([]byte(f.body))
		}
		zw.Close()
		zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
		if err != nil {
			t.Fatal(err)
		}
		return zr
	}
	extractors := map[string]func(*os.Root) error{
		"tar (Nextcloud, Joomla)": func(r *os.Root) error {
			_, err := extractTar(tar.NewReader(bytes.NewReader(tarOf("nextcloud/", false))), r, "nextcloud/", -1, -1)
			return err
		},
		"zip (app store)": func(r *os.Root) error {
			_, err := extractZip(zipOf("upload/"), r, "upload/", -1, -1)
			return err
		},
		"WordPress": func(r *os.Root) error {
			_, err := extractWordPress(bytes.NewReader(tarOf("wordpress/", true)), r, -1, -1)
			return err
		},
	}
	for name, extract := range extractors {
		t.Run(name, func(t *testing.T) {
			_, _, dir, outside := linkSite(t)
			pub := filepath.Join(dir, "public")
			plant(t, filepath.Join(outside, "keep"), filepath.Join(pub, "index.php"))
			plant(t, outside, filepath.Join(pub, "apps"))
			r, err := os.OpenRoot(pub)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			if err := extract(r); err == nil {
				t.Error("extracted through a folder link")
			}
			unchanged(t, outside, name)
			if fi, err := os.Lstat(filepath.Join(pub, "index.php")); err != nil || !fi.Mode().IsRegular() {
				t.Errorf("index.php: the link was not replaced: %v %v", fi, err)
			}
		})
	}
}

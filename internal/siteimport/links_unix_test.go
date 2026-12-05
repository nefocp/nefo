//go:build unix

package siteimport

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nefocp/nefo/internal/usererr"
)

// A site's user can swap its public folder for a link to another site's
// folder. An import (as root) must then not write into that folder, read
// its index.html, or empty it when the import is undone.
func TestImportRefusesLinkedPublic(t *testing.T) {
	base := t.TempDir()
	site, other := filepath.Join(base, "site"), filepath.Join(base, "other", "public")
	os.MkdirAll(site, 0o755)
	os.MkdirAll(other, 0o755)
	os.WriteFile(filepath.Join(other, "index.html"), []byte("<p>"+"another site"+"</p>"), 0o644)
	os.WriteFile(filepath.Join(other, "wp-config.php"), []byte("<?php // keep"), 0o644)
	if err := os.Symlink(other, filepath.Join(site, "public")); err != nil {
		t.Fatal(err)
	}
	_, err := openPublic(site)
	var ue *usererr.Error
	if !errors.As(err, &ue) || ue.Code != "folder_is_link" {
		t.Fatalf("openPublic: %v", err)
	}
	if b := removePlaceholder(site); b != nil {
		t.Errorf("read the other site's index.html: %q", b)
	}
	emptyFolder(site, []byte("placeholder"), -1, -1)
	for _, n := range []string{"index.html", "wp-config.php"} {
		if _, err := os.Stat(filepath.Join(other, n)); err != nil {
			t.Errorf("the other site's %s: %v", n, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(other, "index.html")); string(b) != "<p>another site</p>" {
		t.Errorf("index.html = %q", b)
	}
}

// emptyFolder still empties a real public folder and puts the placeholder
// back.
func TestEmptyFolderPutsPlaceholderBack(t *testing.T) {
	site := t.TempDir()
	os.MkdirAll(filepath.Join(site, "public"), 0o755)
	os.WriteFile(filepath.Join(site, "public", "x.php"), []byte("x"), 0o644)
	emptyFolder(site, []byte("placeholder"), -1, -1)
	if b, err := os.ReadFile(filepath.Join(site, "public", "index.html")); err != nil || string(b) != "placeholder" {
		t.Fatalf("%q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(site, "public", "x.php")); err == nil {
		t.Error("not emptied")
	}
}

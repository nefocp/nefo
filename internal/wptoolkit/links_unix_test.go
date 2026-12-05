//go:build unix

package wptoolkit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nefocp/nefo/internal/usererr"
)

// A site's user can replace its own public folder with a link to another
// site's folder. The panel, as root, must then neither read the other
// site's wp-config.php (its database would be copied into a staging site
// the user controls) nor copy files into, or remove files from, the other
// site.

func TestPrepareCloneRefusesLinkedPublic(t *testing.T) {
	k, _ := newKit(t, &fakeRunner{})
	victim := newSite(t, k, "victim.example", "victim_example")
	writeFile(t, filepath.Join(k.public(victim), "wp-config.php"), strings.ReplaceAll(panelConfig, "wp_example_com", "wp_victim"))
	site := newSite(t, k, "example.com", "example_com")
	os.RemoveAll(k.public(site))
	if err := os.Symlink(k.public(victim), k.public(site)); err != nil {
		t.Fatal(err)
	}
	src, err := k.PrepareClone(site)
	if err == nil {
		t.Fatalf("read the other site's wp-config.php through the link: database %s", src.DBName)
	}
	if !isCode(err, "folder_is_link") {
		t.Errorf("PrepareClone: %v", err)
	}
	if _, err := k.readConfig(site); err == nil {
		t.Error("readConfig followed the link")
	}
	if k.maintenanceOn(site) {
		t.Error("maintenanceOn read through the link")
	}
}

func TestPushRefusesLinkedLivePublic(t *testing.T) {
	f := newPushFixture(t)
	other := filepath.Join(filepath.Dir(f.k.root("example.com")), "victim.example", "public")
	writeFile(t, filepath.Join(other, "keep.php"), "<?php // another site")
	live := f.k.public(f.live)
	if err := os.Rename(live, live+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, live); err != nil {
		t.Fatal(err)
	}
	lg := &testLog{}
	err := f.k.Push(context.Background(), f.staging, f.live, PushOptions{Files: true}, f.host, lg)
	if err == nil {
		t.Fatalf("pushed into a linked public folder\n%s", lg.String())
	}
	if !isCode(err, "folder_is_link") {
		t.Errorf("Push: %v", err)
	}
	if got := readFile(t, filepath.Join(other, "keep.php")); got != "<?php // another site" {
		t.Errorf("the other site's file changed: %q", got)
	}
	entries, _ := os.ReadDir(other)
	if len(entries) != 1 {
		t.Errorf("files were copied into the other site: %v", entries)
	}
}

func isCode(err error, code string) bool {
	var ue *usererr.Error
	return errors.As(err, &ue) && ue.Code == code
}

func TestWriteMaintenanceReplacesLink(t *testing.T) {
	k, _ := newKit(t, &fakeRunner{})
	site := newSite(t, k, "example.com", "example_com")
	outside := filepath.Join(t.TempDir(), "config.php")
	writeFile(t, outside, "<?php // keep")
	if err := os.Symlink(outside, filepath.Join(k.public(site), ".maintenance")); err != nil {
		t.Fatal(err)
	}
	if err := k.pinMaintenance(site); err == nil {
		t.Error("pinMaintenance wrote through a link")
	}
	if err := k.writeMaintenance(site, -1, -1); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, outside); got != "<?php // keep" {
		t.Fatalf("wrote through the link: %q", got)
	}
	if fi, err := os.Lstat(filepath.Join(k.public(site), ".maintenance")); err != nil || !fi.Mode().IsRegular() {
		t.Fatalf("%v %v", fi, err)
	}
}

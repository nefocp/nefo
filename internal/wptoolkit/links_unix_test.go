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

// The sign-in plugin, uploads and the core reinstall write or delete as
// root inside a site: a link the site's user put on the way must not lead
// them into another site.
func TestLoginPluginRefusesLinks(t *testing.T) {
	k, _ := newKit(t, &fakeRunner{})
	victim := newSite(t, k, "victim.example", "victim_example")
	victimMU := filepath.Join(k.public(victim), "wp-content", "mu-plugins")
	if err := os.MkdirAll(victimMU, 0o755); err != nil {
		t.Fatal(err)
	}
	site := newSite(t, k, "example.com", "example_com")
	if err := os.MkdirAll(filepath.Join(k.public(site), "wp-content"), 0o755); err != nil {
		t.Fatal(err)
	}
	mu := filepath.Join(k.public(site), "wp-content", "mu-plugins")
	if err := os.Symlink(victimMU, mu); err != nil {
		t.Fatal(err)
	}
	if _, err := k.InstallLoginPlugin(site); err == nil {
		t.Fatal("installed through a linked mu-plugins folder")
	}
	if _, err := os.Stat(filepath.Join(victimMU, loginPluginFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("wrote into the other site")
	}
	// The plugin of the other site is neither reported nor removed.
	writeFile(t, filepath.Join(victimMU, loginPluginFile), "<?php // victim's")
	if inst, _ := k.LoginPluginState(site); inst {
		t.Error("state read through the link")
	}
	k.RemoveLoginPlugin(context.Background(), site)
	if _, err := os.Stat(filepath.Join(victimMU, loginPluginFile)); err != nil {
		t.Error("removed the other site's file")
	}
	// wp-content as a link.
	os.Remove(mu)
	wpc := filepath.Join(k.public(site), "wp-content")
	os.RemoveAll(wpc)
	if err := os.Symlink(filepath.Join(k.public(victim), "wp-content"), wpc); err != nil {
		t.Fatal(err)
	}
	if _, err := k.InstallLoginPlugin(site); err == nil {
		t.Fatal("installed through a linked wp-content folder")
	}
}

func TestUploadRefusesLinkedTmp(t *testing.T) {
	k, _ := newKit(t, &fakeRunner{})
	victim := newSite(t, k, "victim.example", "victim_example")
	site := newSite(t, k, "example.com", "example_com")
	os.RemoveAll(k.tmp(site))
	if err := os.Symlink(k.tmp(victim), k.tmp(site)); err != nil {
		t.Fatal(err)
	}
	if _, err := k.SaveUpload(site, strings.NewReader("PK\x03\x04zip")); err == nil {
		t.Fatal("saved an upload through a linked tmp folder")
	}
	if names, _ := os.ReadDir(k.tmp(victim)); len(names) != 0 {
		t.Fatal("wrote into the other site")
	}
}

func TestRemoveAddedRemovesLinksNotTargets(t *testing.T) {
	k, _ := newKit(t, &fakeRunner{})
	victim := newSite(t, k, "victim.example", "victim_example")
	target := filepath.Join(k.public(victim), "wp-includes", "keep.php")
	writeFile(t, target, "<?php // victim")
	site := newSite(t, k, "example.com", "example_com")
	writeFile(t, filepath.Join(k.public(site), "wp-includes", "evil.php"), "<?php // malware")
	if err := os.Symlink(target, filepath.Join(k.public(site), "wp-includes", "link.php")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(k.public(victim), "wp-includes"), filepath.Join(k.public(site), "wp-admin")); err != nil {
		t.Fatal(err)
	}
	lg := &testLog{}
	err := k.removeAdded(site, []FileIssue{
		{"wp-includes/evil.php", "added"}, {"wp-includes/link.php", "added"}, {"wp-admin/keep.php", "added"},
	}, lg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatal("the other site's file was deleted")
	}
	for _, p := range []string{"evil.php", "link.php"} {
		if _, err := os.Lstat(filepath.Join(k.public(site), "wp-includes", p)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s still there", p)
		}
	}
}

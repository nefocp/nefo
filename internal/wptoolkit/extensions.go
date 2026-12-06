package wptoolkit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

// Plugins and themes: list, install from wordpress.org or a zip file,
// activate, deactivate and delete, all with wp-cli as the site's user.

// ExtensionInfo is a plugin or theme as the page shows it.
type ExtensionInfo struct {
	Name          string `json:"name"`
	Title         string `json:"title"`
	Status        string `json:"status"` // active, inactive, active-network, parent (a theme the active one builds on)
	Version       string `json:"version"`
	UpdateVersion string `json:"update_version,omitempty"`
	AutoUpdate    bool   `json:"auto_update"`
}

var (
	// slugRe is a wordpress.org plugin or theme slug.
	slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,99}$`)
	// extNameRe is a plugin or theme as wp-cli names it: its folder (or
	// a single file's name without .php). It never starts with "-", so it
	// cannot become a wp-cli option.
	extNameRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,199}$`)
	uploadRe  = regexp.MustCompile(`^nefo-upload-[0-9a-f]{16}\.zip$`)
)

// MaxUpload is the largest plugin or theme zip file the panel takes.
const MaxUpload = 256 << 20

func checkKind(kind string) error {
	if kind != "plugin" && kind != "theme" {
		return usererr.New("wp_bad_kind", kind)
	}
	return nil
}

// list returns a site's plugins or themes, without must-use plugins and
// drop-ins (WordPress loads them by themselves; they are not managed here).
func (t *Toolkit) list(ctx context.Context, site *store.Site, kind string) ([]ExtensionInfo, error) {
	out, err := t.wp(ctx, site, nil, kind, "list", extFields, "--format=json")
	if err != nil {
		return nil, err
	}
	all, err := parseExtensions(out)
	if err != nil {
		return nil, fmt.Errorf("wp %s list: %w", kind, err)
	}
	list := []ExtensionInfo{}
	for _, e := range all {
		if e.Status == "must-use" || e.Status == "dropin" || !extNameRe.MatchString(e.Name) {
			continue
		}
		info := ExtensionInfo{Name: e.Name, Title: e.Title, Status: e.Status, Version: e.Version, AutoUpdate: e.AutoUpdate == "on"}
		if e.Update == "available" {
			info.UpdateVersion = e.UpdateVersion
		}
		list = append(list, info)
	}
	return list, nil
}

// Extensions lists a site's plugins and themes.
func (t *Toolkit) Extensions(ctx context.Context, site *store.Site) (plugins, themes []ExtensionInfo, err error) {
	if err := checkSite(site); err != nil {
		return nil, nil, err
	}
	if err := t.Ensure(ctx); err != nil {
		return nil, nil, err
	}
	if plugins, err = t.list(ctx, site, "plugin"); err != nil {
		return nil, nil, err
	}
	if themes, err = t.list(ctx, site, "theme"); err != nil {
		return nil, nil, err
	}
	return plugins, themes, nil
}

// find returns the named plugin or theme of the site.
func (t *Toolkit) find(ctx context.Context, site *store.Site, kind, name string) (*ExtensionInfo, error) {
	if !extNameRe.MatchString(name) {
		return nil, usererr.New("wp_extension_missing", name)
	}
	list, err := t.list(ctx, site, kind)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(list, func(e ExtensionInfo) bool { return e.Name == name })
	if i < 0 {
		return nil, usererr.New("wp_extension_missing", name)
	}
	return &list[i], nil
}

// CheckSlug validates a wordpress.org slug typed by the administrator.
func CheckSlug(slug string) error {
	if !slugRe.MatchString(slug) {
		return usererr.New("wp_bad_slug", slug)
	}
	return nil
}

// InstallSource is what to install: a wordpress.org slug, or a zip file
// that SaveUpload put in the site's tmp folder.
type InstallSource struct {
	Slug string
	Zip  string // the file's name in <site>/tmp
}

// InstallExtension installs a plugin or theme (and activates it if asked).
// An installed one of the same name is replaced only from a zip file
// (wp-cli's --force), as WordPress does when you upload a newer version.
func (t *Toolkit) InstallExtension(ctx context.Context, site *store.Site, kind string, src InstallSource, activate bool, lg Logger) error {
	if err := checkSite(site); err != nil {
		return err
	}
	if err := checkKind(kind); err != nil {
		return err
	}
	if err := t.Ensure(ctx); err != nil {
		return err
	}
	args := []string{kind, "install"}
	switch {
	case src.Zip != "":
		if !uploadRe.MatchString(src.Zip) {
			return errors.New("invalid upload")
		}
		defer t.RemoveUpload(site, src.Zip)
		args = append(args, filepath.Join(t.tmp(site), src.Zip), "--force")
		lg.Logf("Installing the %s from the uploaded zip file", kind)
	default:
		if err := CheckSlug(src.Slug); err != nil {
			return err
		}
		args = append(args, src.Slug)
		lg.Logf("Installing the %s %s from wordpress.org", kind, src.Slug)
	}
	if activate {
		args = append(args, "--activate")
	}
	return t.stream(ctx, site, lg, "027", args...)
}

// SaveUpload writes an uploaded zip file into the site's tmp folder (not
// served), as the site's user's file that only it can read, for
// InstallExtension. It returns the file's name there.
func (t *Toolkit) SaveUpload(site *store.Site, r io.Reader) (string, error) {
	if err := checkSite(site); err != nil {
		return "", err
	}
	uid, gid, err := t.lookupIDs(site.SysUser)
	if err != nil {
		return "", err
	}
	root, err := fsutil.OpenRootIn(t.root(site.Domain), "tmp")
	if err != nil {
		return "", err
	}
	defer root.Close()
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	name := "nefo-upload-" + hex.EncodeToString(b) + ".zip"
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	ok := false
	defer func() {
		f.Close()
		if !ok {
			root.Remove(name)
		}
	}()
	head := make([]byte, 4)
	if _, err := io.ReadFull(r, head); err != nil || string(head) != "PK\x03\x04" {
		return "", usererr.New("wp_not_zip")
	}
	if _, err := f.Write(head); err != nil {
		return "", err
	}
	n, err := io.Copy(f, io.LimitReader(r, MaxUpload-4+1))
	if err != nil {
		return "", err
	}
	if n > MaxUpload-4 {
		return "", usererr.New("wp_upload_too_large", fmt.Sprint(MaxUpload>>20))
	}
	if uid >= 0 {
		if err := f.Chown(uid, gid); err != nil {
			return "", err
		}
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	ok = true
	return name, nil
}

// RemoveUpload deletes an uploaded zip file.
func (t *Toolkit) RemoveUpload(site *store.Site, name string) {
	if !uploadRe.MatchString(name) {
		return
	}
	if root, err := fsutil.OpenRootIn(t.root(site.Domain), "tmp"); err == nil {
		root.Remove(name)
		root.Close()
	}
}

// SetPluginActive activates or deactivates a plugin.
func (t *Toolkit) SetPluginActive(ctx context.Context, site *store.Site, name string, on bool) error {
	if err := checkSite(site); err != nil {
		return err
	}
	if err := t.Ensure(ctx); err != nil {
		return err
	}
	if _, err := t.find(ctx, site, "plugin", name); err != nil {
		return err
	}
	verb := "deactivate"
	if on {
		verb = "activate"
	}
	_, err := t.wp(ctx, site, nil, "plugin", verb, name)
	return err
}

// ActivateTheme makes a theme the site's theme.
func (t *Toolkit) ActivateTheme(ctx context.Context, site *store.Site, name string) error {
	if err := checkSite(site); err != nil {
		return err
	}
	if err := t.Ensure(ctx); err != nil {
		return err
	}
	if _, err := t.find(ctx, site, "theme", name); err != nil {
		return err
	}
	_, err := t.wp(ctx, site, nil, "theme", "activate", name)
	return err
}

// CheckDelete tells whether a plugin or theme may be deleted: the active
// theme and the theme it builds on may not.
func (t *Toolkit) CheckDelete(ctx context.Context, site *store.Site, kind, name string) error {
	if err := checkSite(site); err != nil {
		return err
	}
	if err := checkKind(kind); err != nil {
		return err
	}
	if err := t.Ensure(ctx); err != nil {
		return err
	}
	e, err := t.find(ctx, site, kind, name)
	if err != nil {
		return err
	}
	if kind == "theme" && (e.Status == "active" || e.Status == "parent") {
		return usererr.New("wp_theme_in_use", name)
	}
	return nil
}

// DeleteExtension deletes a plugin or a theme. With removeData a plugin's
// uninstall routine (its uninstall.php or uninstall hook) runs before its
// files go, as when it is deleted in WP Admin, so the data it saved in the
// database goes too; without, only the files go and the data stays. Themes
// have no uninstall routine.
func (t *Toolkit) DeleteExtension(ctx context.Context, site *store.Site, kind, name string, removeData bool, lg Logger) error {
	if err := t.CheckDelete(ctx, site, kind, name); err != nil {
		return err
	}
	uninstall := kind == "plugin" && removeData
	if kind == "plugin" {
		e, err := t.find(ctx, site, kind, name)
		if err != nil {
			return err
		}
		// wp plugin uninstall --deactivate deactivates a plugin active on
		// this site, not one active on the whole network.
		if e.Status == "active-network" || (e.Status == "active" && !uninstall) {
			lg.Logf("Deactivating the plugin %s", name)
			args := []string{"plugin", "deactivate", name}
			if e.Status == "active-network" {
				args = append(args, "--network")
			}
			if err := t.stream(ctx, site, lg, "027", args...); err != nil {
				return err
			}
		}
	}
	if uninstall {
		lg.Logf("Running the uninstall routine of the plugin %s, which removes its data, then deleting its files", name)
	} else {
		lg.Logf("Deleting the %s %s", kind, name)
	}
	return t.stream(ctx, site, lg, "027", deleteArgs(kind, name, removeData)...)
}

// deleteArgs is the wp-cli command that deletes a plugin or a theme.
func deleteArgs(kind, name string, removeData bool) []string {
	if kind == "plugin" && removeData {
		return []string{"plugin", "uninstall", "--deactivate", name}
	}
	return []string{kind, "delete", name}
}

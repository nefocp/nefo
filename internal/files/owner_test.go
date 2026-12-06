package files

import (
	"io/fs"
	"testing"
)

// The permissions "fix ownership and permissions" gives, from what an
// entry had and whether it was already the website's.
func TestFixMode(t *testing.T) {
	const dir, file = true, false
	for _, tc := range []struct {
		name  string
		rel   string
		dir   bool
		old   fs.FileMode
		owned bool
		want  fs.FileMode
	}{
		{"site folder", ".", dir, 0o755, true, 0o750},
		{"public", "public", dir, 0o777, true, 0o750},
		{"logs", "logs", dir, 0o700, true, 0o750},
		{"tmp", "tmp", dir, 0o755, true, 0o700},
		{"WordPress folder", "public/wp-includes", dir, 0o755, true, 0o750},
		{"world-writable folder", "public/wp-content/uploads", dir, 0o777, true, 0o750},
		{"root's private folder (umask 077)", "public/assets", dir, 0o700, false, 0o750},
		{"the site's own private folder", ".ssh", dir, 0o700, true, 0o700},
		{"read-only folder (Drupal sites/default)", "public/sites/default", dir, 0o555, true, 0o550},
		{"Moodle's data folder keeps set-group-ID", "moodledata/cache", dir, 0o2770 | fs.ModeSetgid, true, 0o750 | fs.ModeSetgid},
		{"sticky world-writable folder", "public/tmp2", dir, 0o777 | fs.ModeSticky, true, 0o750},
		{"WordPress file", "public/index.php", file, 0o644, true, 0o640},
		{"world-writable file", "public/x.php", file, 0o666, true, 0o640},
		{"program", "app/bin/run", file, 0o755, true, 0o750},
		{"wp-config.php", "public/wp-config.php", file, 0o600, true, 0o600},
		{"wp-config.php made readable", "public/wp-config.php", file, 0o644, true, 0o600},
		{"root's wp-config.php", "public/wp-config.php", file, 0o644, false, 0o600},
		{".env", ".env", file, 0o664, false, 0o600},
		{"the site's private file", "public/secret.key", file, 0o600, true, 0o600},
		{"root's private file (umask 077)", "public/style.css", file, 0o600, false, 0o640},
		{"root's private program", "public/cgi", file, 0o700, false, 0o750},
		{"read-only file (Drupal settings.php)", "public/sites/default/settings.php", file, 0o444, true, 0o440},
		{"no rights at all", "public/odd", file, 0o000, true, 0o400},
		{"set-user-ID program", "public/suid", file, 0o4755 | fs.ModeSetuid, true, 0o750},
		{"group-writable file", "storage/log.txt", file, 0o664, true, 0o640},
	} {
		mode := tc.old
		if tc.dir {
			mode |= fs.ModeDir
		}
		if got := fixMode(tc.rel, tc.dir, mode, tc.owned); got != tc.want {
			t.Errorf("%s: %v → %v, want %v", tc.name, tc.old, got, tc.want)
		}
	}
}

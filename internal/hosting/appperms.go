package hosting

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sync"

	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/store"
)

// Two App store PHP apps make files or folders writable by every user of
// the server while they run, whatever the umask (their code sets the mode
// itself), and the security check reports them:
//
//   - Moodle builds its dependency container with PHP-DI, which writes the
//     compiled container, moodledata/localcache/di/CompiledContainer.php,
//     with mode 0666: a PHP file every page loads. It comes back at the
//     first request after each cache purge.
//   - Drupal makes the folders of its compiled Twig templates
//     (public/sites/default/files/php/...) 0777, one per template, at the
//     first request that uses each, and again when it cleans them up.
//
// (Measured on 0.25.0 in a sandbox, after install, page views, sign-in,
// cron and a cache purge: WordPress, WooCommerce, Joomla, Nextcloud,
// OpenCart and Laravel leave nothing world-writable.)
//
// The site's folder is 0750, so other users can't reach these today; the
// panel still takes the rights away, so a changed folder mode never opens
// them. A few lines in the app's own settings file (config.php,
// settings.php) do it at the end of the requests that wrote them, as the
// site's user: a stat or two per request, no extra process. New installs
// get them from the installer step, existing sites at the panel's next
// start (its hourly maintenance also catches sites restored or imported
// later): once per site, with the folders put right at the same time.

// appPermFix is the fix of one app.
type appPermFix struct {
	app    string // store.Site.App
	config string // the settings file, in the site's folder
	mark   string // in the lines added, so they are added once
	add    func([]byte) ([]byte, error)
	clear  string // the folder put right once, in the site's folder
}

var (
	moodlePermFix = appPermFix{"moodle", "config.php", moodleDIMark, withMoodleDIFix, "moodledata"}
	drupalPermFix = appPermFix{"drupal", "public/sites/default/settings.php", drupalStorageMark, withDrupalStorageFix,
		"public/sites/default/files/php"}
	appPermFixes = []appPermFix{moodlePermFix, drupalPermFix}
)

func appPermFixFor(app string) (appPermFix, bool) {
	for _, f := range appPermFixes {
		if f.app == app {
			return f, true
		}
	}
	return appPermFix{}, false
}

// moodleDIMark identifies Moodle's lines.
const moodleDIMark = "nefo:moodle-di-permissions"

// moodleDIFix go into Moodle's config.php.
const moodleDIFix = `// ` + moodleDIMark + `: PHP-DI, Moodle's dependency container,
// writes its compiled container with mode 0666 whatever Moodle's settings
// say. This takes the other users' rights away again (added by Nefo).
register_shutdown_function(static function () {
    global $CFG;
    if (empty($CFG->localcachedir)) {
        return;
    }
    foreach (glob($CFG->localcachedir . '/di/*') ?: [] as $f) {
        $p = @fileperms($f);
        if ($p !== false && ($p & 0007)) {
            @chmod($f, $p & 07770);
        }
    }
});

`

// moodleSetupRe is the line of config.php that loads Moodle, at its end:
// the lines go just before it, where Moodle's own config-dist.php has the
// administrator's settings.
var moodleSetupRe = regexp.MustCompile(`(?m)^[ \t]*require_once\s*\(?\s*(?:__DIR__|dirname\(__FILE__\))\s*\.\s*['"]/lib/setup\.php['"]\s*\)?\s*;`)

// withMoodleDIFix returns config.php with the lines. A config.php that
// does not load lib/setup.php the usual way is left alone (an error says
// so).
func withMoodleDIFix(b []byte) ([]byte, error) {
	loc := moodleSetupRe.FindIndex(b)
	if loc == nil {
		return nil, errors.New("config.php does not end with the line that loads lib/setup.php")
	}
	out := make([]byte, 0, len(b)+len(moodleDIFix))
	out = append(out, b[:loc[0]]...)
	out = append(out, moodleDIFix...)
	out = append(out, b[loc[0]:]...)
	return out, nil
}

// drupalStorageMark identifies Drupal's lines.
const drupalStorageMark = "nefo:drupal-php-storage-permissions"

// drupalStorageFix go at the end of Drupal's settings.php. They walk
// files/php after a request that added something to it (a new template
// makes a new folder there), and at most every ten minutes else, since
// Drupal's clean-up sets 0777 again on folders it keeps.
const drupalStorageFix = `
// ` + drupalStorageMark + `: Drupal makes the folders of
// its compiled templates (files/php) writable by every user of the server.
// This takes the other users' rights away again (added by Nefo).
register_shutdown_function(static function () {
  $base = __DIR__ . '/files/php';
  $stamp = $base . '/.nefo-permissions';
  if (!is_dir($base) || is_link($base)) {
    return;
  }
  $last = @filemtime($stamp);
  $due = $last === FALSE || time() - $last > 600;
  foreach ($due ? [] : (@scandir($base) ?: []) as $e) {
    if ($e[0] !== '.' && @filemtime($base . '/' . $e) >= $last) {
      $due = TRUE;
      break;
    }
  }
  if (!$due) {
    return;
  }
  $fix = static function ($p) {
    $m = @fileperms($p);
    if ($m !== FALSE && ($m & 0007)) {
      @chmod($p, $m & 07770);
    }
  };
  $fix($base);
  try {
    $files = new \RecursiveIteratorIterator(new \RecursiveDirectoryIterator($base, \FilesystemIterator::SKIP_DOTS), \RecursiveIteratorIterator::SELF_FIRST);
    foreach ($files as $f) {
      if (!$f->isLink()) {
        $fix($f->getPathname());
      }
    }
  }
  catch (\Throwable $e) {
  }
  @touch($stamp);
});
`

// withDrupalStorageFix returns settings.php with the lines at its end.
func withDrupalStorageFix(b []byte) ([]byte, error) {
	t := bytes.TrimSpace(b)
	if !bytes.HasPrefix(t, []byte("<?php")) || bytes.HasSuffix(t, []byte("?>")) {
		return nil, errors.New("settings.php does not end in PHP code")
	}
	out := append([]byte{}, b...)
	if len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	return append(out, drupalStorageFix...), nil
}

// withAppPermFix returns the settings file with the app's lines, and
// whether it added them (false when they are there already).
func withAppPermFix(f appPermFix, b []byte) ([]byte, bool, error) {
	if bytes.Contains(b, []byte(f.mark)) {
		return b, false, nil
	}
	out, err := f.add(b)
	return out, err == nil, err
}

// addAppPermFix adds the lines to the app's settings file in r (the site's
// folder), keeping its mode and owner; it never reads or writes through a
// link.
func addAppPermFix(r *os.Root, f appPermFix) (bool, error) {
	file, fi, err := fsutil.OpenRegular(r, f.config)
	if err != nil {
		return false, err
	}
	b, err := io.ReadAll(io.LimitReader(file, maxAppConfig+1))
	file.Close()
	if err != nil {
		return false, err
	}
	if len(b) > maxAppConfig {
		return false, fmt.Errorf("%s is larger than 1 MB", f.config)
	}
	out, add, err := withAppPermFix(f, b)
	if err != nil || !add {
		return false, err
	}
	uid, gid := fsutil.Owner(fi)
	return true, fsutil.WriteOwned(r, f.config, out, fi.Mode().Perm(), uid, gid)
}

const maxAppConfig = 1 << 20

// appPermWarned keeps the problems RepairAppPermissions reported, so the
// hourly maintenance logs each one once per start.
var appPermWarned sync.Map

// RepairAppPermissions adds the lines to the settings file of each Moodle
// and Drupal website that does not have them yet, and then takes the other
// users' rights away in the folder the app writes (without following
// links). It returns how many sites it changed, and the problems it has
// not reported before; one site's problem does not stop the others.
func (m *Manager) RepairAppPermissions(ctx context.Context) (int, error) {
	sites, err := m.store.ListSites(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	var errs []error
	for _, s := range sites {
		f, ok := appPermFixFor(s.App)
		if !ok || ctx.Err() != nil {
			continue
		}
		changed, err := m.repairAppPermissions(s, f)
		if err != nil {
			err = fmt.Errorf("%s: %w", s.Domain, err)
			if _, seen := appPermWarned.LoadOrStore(err.Error(), true); !seen {
				errs = append(errs, err)
			}
		}
		if changed {
			n++
		}
	}
	return n, errors.Join(errs...)
}

func (m *Manager) repairAppPermissions(site *store.Site, f appPermFix) (bool, error) {
	sr, err := m.siteDir(site, ".")
	if err != nil {
		return false, err
	}
	defer sr.Close()
	if !existsIn(sr, f.config) {
		return false, nil // not installed (yet), or removed
	}
	added, err := addAppPermFix(sr, f)
	if err != nil || !added {
		return false, err
	}
	if fi, err := sr.Lstat(f.clear); err == nil && fi.IsDir() {
		if err := clearOtherBits(sr, f.clear); err != nil {
			return true, err
		}
	}
	return true, nil
}

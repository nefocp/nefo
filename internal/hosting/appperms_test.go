package hosting

import (
	"bytes"
	"strings"
	"testing"
)

// moodleConfig is config.php as Moodle's installer writes it.
const moodleConfig = `<?php  // Moodle configuration file

unset($CFG);
global $CFG;
$CFG = new stdClass();

$CFG->dbtype    = 'mariadb';
$CFG->dataroot  = '/var/www/school.test/moodledata';
$CFG->directorypermissions = 02770;

require_once(__DIR__ . '/lib/setup.php');

// There is no php closing tag in this file,
// it is intentional because it prevents trailing whitespace problems!
`

func TestWithMoodleDIFix(t *testing.T) {
	out, added, err := withAppPermFix(moodlePermFix, []byte(moodleConfig))
	if err != nil || !added {
		t.Fatalf("added %v, %v", added, err)
	}
	s := string(out)
	// Just before the line that loads Moodle, everything else as it was.
	if !strings.Contains(s, "$CFG->directorypermissions = 02770;\n\n// "+moodleDIMark) ||
		!strings.Contains(s, "});\n\nrequire_once(__DIR__ . '/lib/setup.php');\n") {
		t.Errorf("not where expected:\n%s", s)
	}
	if strings.Replace(s, moodleDIFix, "", 1) != moodleConfig {
		t.Errorf("something else changed:\n%s", s)
	}
	for _, w := range []string{"register_shutdown_function(", "$CFG->localcachedir . '/di/*'", "($p & 0007)", "@chmod($f, $p & 07770)"} {
		if !strings.Contains(s, w) {
			t.Errorf("missing %q", w)
		}
	}
	// Twice: once only.
	again, added, err := withAppPermFix(moodlePermFix, out)
	if err != nil || added || !bytes.Equal(again, out) {
		t.Errorf("second time: added %v, %v", added, err)
	}
	// Other spellings of the line.
	for _, line := range []string{
		"require_once(dirname(__FILE__) . '/lib/setup.php');",
		`require_once __DIR__ . "/lib/setup.php";`,
		"  require_once( __DIR__.'/lib/setup.php' ) ;",
	} {
		in := strings.Replace(moodleConfig, "require_once(__DIR__ . '/lib/setup.php');", line, 1)
		out, added, err := withAppPermFix(moodlePermFix, []byte(in))
		if err != nil || !added || !strings.Contains(string(out), "});\n\n"+line) {
			t.Errorf("%s: added %v, %v\n%s", line, added, err, out)
		}
	}
	// A config.php without it (a commented-out line does not count): left
	// alone.
	for _, in := range []string{
		"<?php\n$CFG = new stdClass();\n",
		"<?php\n// require_once(__DIR__ . '/lib/setup.php');\n",
	} {
		if _, added, err := withAppPermFix(moodlePermFix, []byte(in)); err == nil || added {
			t.Errorf("%q: added %v, %v", in, added, err)
		}
	}
}

// drupalSettings is the end of settings.php as the panel's installer and
// Drupal's leave it.
const drupalSettings = `<?php

// @codingStandardsIgnoreFile
$settings['hash_salt'] = 'x';

// Added by Nefo.
$databases['default']['default'] = [
  'database' => 'shop',
];
$settings['config_sync_directory'] = '../config/sync';
`

func TestWithDrupalStorageFix(t *testing.T) {
	out, added, err := withAppPermFix(drupalPermFix, []byte(drupalSettings))
	if err != nil || !added {
		t.Fatalf("added %v, %v", added, err)
	}
	s := string(out)
	if !strings.HasPrefix(s, drupalSettings+"\n// "+drupalStorageMark) || !strings.HasSuffix(s, "});\n") {
		t.Errorf("not at the end:\n%s", s)
	}
	for _, w := range []string{"__DIR__ . '/files/php'", `new \RecursiveDirectoryIterator($base, \FilesystemIterator::SKIP_DOTS)`,
		"if (!$f->isLink())", "@chmod($p, $m & 07770)", "time() - $last > 600"} {
		if !strings.Contains(s, w) {
			t.Errorf("missing %q", w)
		}
	}
	if again, added, err := withAppPermFix(drupalPermFix, out); err != nil || added || !bytes.Equal(again, out) {
		t.Errorf("second time: added %v, %v", added, err)
	}
	// Without a final newline; a file that ends outside PHP is left alone.
	if out, _, err := withAppPermFix(drupalPermFix, []byte("<?php\n$a = 1;")); err != nil || !strings.HasPrefix(string(out), "<?php\n$a = 1;\n\n// "+drupalStorageMark) {
		t.Errorf("no final newline: %v\n%s", err, out)
	}
	for _, in := range []string{"<?php\n$a = 1;\n?>\n", "<html>\n"} {
		if _, added, err := withAppPermFix(drupalPermFix, []byte(in)); err == nil || added {
			t.Errorf("%q: added %v, %v", in, added, err)
		}
	}
	// The installer writes the same lines.
	if !strings.Contains(drupalStorageFix, drupalStorageMark) {
		t.Error("no mark")
	}
}

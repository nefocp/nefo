package hosting

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
	"github.com/nefocp/nefo/internal/validate"
	"github.com/nefocp/nefo/internal/version"
)

// A website's PHP-FPM slow log and hard time limit (its PHP tab).
//
// With the slow log on, PHP-FPM's master process, which runs as root,
// writes the PHP stack trace of each of the website's requests that runs
// longer than request_slowlog_timeout to <Paths.PHPSlow>/<domain>.log (it
// reads the trace from the worker with ptrace). The folder is root's alone
// (0700): the website's user can neither read the file nor put a link
// there to make the master write elsewhere. The Logs tab shows the newest
// entries (SiteLog "slow"); logrotate keeps four weeks of them
// (phpSlowLogrotate).
//
// request_terminate_timeout ends a request that runs longer than that many
// seconds of wall time. PHP's own max_execution_time does not count the
// time a script waits (for a database, a remote API, sleep) on Linux, so a
// hanging script holds its worker until this limit.
//
// Both are off for every website until turned on. A pool without them
// renders as it did before, so an update of the panel changes no pool.

// The limits of the two settings, in seconds (0 is off).
const (
	MinPHPSlowLog   = 1
	MaxPHPSlowLog   = 3600
	MinPHPTerminate = 10
	MaxPHPTerminate = 3600
)

// phpSlowLogrotate rotates the slow logs (a variable for the tests).
var phpSlowLogrotate = "/etc/logrotate.d/panel-php-slow"

func phpSlowLogrotateConf(dir string) string {
	return fmt.Sprintf(`# Managed by %s.
# PHP-FPM's slow logs (the PHP tab of each website). PHP-FPM opens the file
# for each entry, so nothing needs to reopen it after a rotation.
%s/*.log {
    weekly
    rotate 4
    maxsize 10M
    missingok
    notifempty
    compress
    delaycompress
    nocreate
}
`, version.AppName, dir)
}

// slowLogFile is a website's slow log.
func (m *Manager) slowLogFile(domain string) string {
	return filepath.Join(m.paths.PHPSlow, domain+".log")
}

// phpTimes adds a website's slow log and time limit to its pool. The slow
// log's folder is made first: PHP-FPM refuses to start a pool whose slow
// log it can't open, and with it every website of that PHP version.
func (m *Manager) phpTimes(site *store.Site, d *poolData) error {
	if m.store == nil || site.ID == 0 {
		return nil
	}
	p, err := m.store.SitePHP(context.Background(), site.ID)
	if err != nil {
		return err
	}
	d.TerminateSec = p.Terminate
	if p.SlowLog > 0 && m.paths.PHPSlow != "" {
		if err := m.ensureSlowLogDir(); err != nil {
			return fmt.Errorf("the folder of the PHP slow logs: %w", err)
		}
		d.SlowSec, d.SlowLog = p.SlowLog, m.slowLogFile(site.Domain)
	}
	return nil
}

// ensureSlowLogDir makes the slow logs' folder, root's alone, and their
// logrotate configuration.
func (m *Manager) ensureSlowLogDir() error {
	dir := m.paths.PHPSlow
	if !filepath.IsAbs(dir) || !safePath(dir) {
		return fmt.Errorf("invalid folder %q", dir)
	}
	fi, err := os.Lstat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
			return err
		}
		if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	case err != nil:
		return err
	case !fi.IsDir():
		return fmt.Errorf("%s is not a folder", dir)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	conf := []byte(phpSlowLogrotateConf(dir))
	if old, err := os.ReadFile(phpSlowLogrotate); err == nil && bytes.Equal(old, conf) {
		return nil
	}
	if _, err := os.Stat(filepath.Dir(phpSlowLogrotate)); err != nil {
		return nil // no logrotate on this server
	}
	return writeFile(phpSlowLogrotate, conf, 0o644)
}

// PHPTimes returns a website's slow log threshold and time limit.
func (m *Manager) PHPTimes(ctx context.Context, id int64) (*store.SitePHP, error) {
	return m.store.SitePHP(ctx, id)
}

// SetPHPTimes turns a website's slow log on (slow seconds, 1 to 3600) or
// off (0), and sets its hard time limit (terminate seconds, 10 to 3600, 0
// for none). The pool is written and PHP-FPM reloaded; if PHP-FPM refuses
// the result, the old settings are put back.
func (m *Manager) SetPHPTimes(ctx context.Context, id int64, slow, terminate int) error {
	if slow != 0 && (slow < MinPHPSlowLog || slow > MaxPHPSlowLog) {
		return usererr.New("invalid_php_slowlog", fmt.Sprintf("%d-%d", MinPHPSlowLog, MaxPHPSlowLog))
	}
	if terminate != 0 && (terminate < MinPHPTerminate || terminate > MaxPHPTerminate) {
		return usererr.New("invalid_php_terminate", fmt.Sprintf("%d-%d", MinPHPTerminate, MaxPHPTerminate))
	}
	if !m.Supported() {
		return ErrUnsupported
	}
	if err := m.tryLock(); err != nil {
		return err
	}
	defer m.ops.Unlock()

	site, err := m.store.SiteByID(ctx, id)
	if err != nil {
		return err
	}
	if site.PHPVersion == "" {
		return usererr.New("site_no_php")
	}
	if validate.PHPVersion(site.PHPVersion) != nil || !m.phpInstalled(site.PHPVersion) {
		return usererr.New("php_not_installed", site.PHPVersion)
	}
	old, err := m.store.SitePHP(ctx, id)
	if err != nil {
		return err
	}
	want := &store.SitePHP{SiteID: id, SlowLog: slow, Terminate: terminate}
	if *old == *want {
		return nil
	}
	if err := m.store.SetSitePHP(ctx, want); err != nil {
		return err
	}
	bg := context.WithoutCancel(ctx)
	restore := func() {
		if err := m.store.SetSitePHP(bg, old); err != nil {
			m.log.Warn("restore the PHP slow log setting", "domain", site.Domain, "err", err)
			return
		}
		if m.writePool(site) == nil {
			m.reloadPHP(bg, site.PHPVersion)
		}
	}
	if err := m.writePool(site); err != nil {
		restore()
		return err
	}
	if err := m.reloadPHP(ctx, site.PHPVersion); err != nil {
		restore()
		return err
	}
	return nil
}

// slowEntryRe matches the first line of a slow log entry:
// "[06-Dec-2026 10:00:00]  [pool web1] pid 1234".
var slowEntryRe = regexp.MustCompile(`^\[\d{2}-[A-Za-z]{3}-\d{4} \d{2}:\d{2}:\d{2}\]\s+\[pool `)

// slowTail returns the last lines of a slow log from the start of an
// entry: a trace cut at the top is not shown.
func slowTail(text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if slowEntryRe.MatchString(l) {
			return strings.Join(lines[i:], "\n")
		}
	}
	return ""
}

// readSlowLog returns the last lines of a website's slow log, whole
// entries only.
func (m *Manager) readSlowLog(domain string, lines int) (string, error) {
	if m.paths.PHPSlow == "" {
		return "", nil
	}
	root, err := os.OpenRoot(m.paths.PHPSlow)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer root.Close()
	f, _, err := fsutil.OpenRegular(root, domain+".log")
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	text, err := tail(f, lines)
	if err != nil {
		return "", err
	}
	return slowTail(text), nil
}

// siteLogRe matches a website's own log files in a log folder, rotated or
// not: <domain>.access.log, <domain>.error.log.2.gz, and, in the slow
// logs' folder, <domain>.log.1. A glob would also match the logs of
// <domain>.<more>, another website's.
func siteLogRe(domain string, kinds ...string) *regexp.Regexp {
	k := ""
	if len(kinds) > 0 {
		quoted := make([]string, len(kinds))
		for i, s := range kinds {
			quoted[i] = regexp.QuoteMeta(s)
		}
		k = `\.(?:` + strings.Join(quoted, "|") + `)`
	}
	return regexp.MustCompile(`^` + regexp.QuoteMeta(domain) + k + `\.log(?:[.-][0-9A-Za-z_]+)*$`)
}

// removeSiteLogs deletes a website's log files in dir (see siteLogRe).
func removeSiteLogs(dir, domain string, kinds ...string) []error {
	if dir == "" || validate.Domain(domain) != nil {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return []error{err}
	}
	re := siteLogRe(domain, kinds...)
	var errs []error
	for _, e := range entries {
		if e.Type().IsRegular() && re.MatchString(e.Name()) {
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errs
}

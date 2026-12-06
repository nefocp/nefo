package wptoolkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/store"
)

// File integrity: wp-cli compares WordPress's own files and the plugins
// from wordpress.org with the checksums wordpress.org publishes (an
// outgoing request to api.wordpress.org and downloads.wordpress.org per
// check). Reinstalling the core puts the same version's files back.

// maxIssues limits each list of a result: a site with thousands of changed
// files does not need them all on the page (the job log has more).
const maxIssues = 500

// FileIssue is a core file that differs from the release.
type FileIssue struct {
	Path    string `json:"path"`
	Problem string `json:"problem"` // modified, added or missing
}

// PluginIssue is a plugin file that differs from the plugin's release on
// wordpress.org.
type PluginIssue struct {
	Plugin  string `json:"plugin"`
	Path    string `json:"path"`
	Problem string `json:"problem"` // modified, added or missing
}

// Integrity is the result of a check.
type Integrity struct {
	CheckedAt time.Time   `json:"checked_at"`
	Version   string      `json:"version"`
	Locale    string      `json:"locale"`
	Core      []FileIssue `json:"core"`
	// CoreError is why the core could not be checked (wordpress.org has no
	// checksums for this version, say); "" when it was.
	CoreError string        `json:"core_error,omitempty"`
	Plugins   []PluginIssue `json:"plugins"`
	// Skipped are the plugins wordpress.org has no checksums for (paid
	// plugins, plugins of your own, versions it does not know).
	Skipped     []string `json:"skipped"`
	PluginTotal int      `json:"plugin_total"`
	PluginError string   `json:"plugin_error,omitempty"`
	Truncated   bool     `json:"truncated,omitempty"`
}

// CoreClean tells whether the core files match the release.
func (r *Integrity) CoreClean() bool { return r.CoreError == "" && len(r.Core) == 0 }

var (
	coreIssueRe = regexp.MustCompile(`(?m)^Warning: (File doesn't verify against checksum|File should not exist|File doesn't exist): (.+?)\s*$`)
	skippedRe   = regexp.MustCompile(`(?m)^Warning: Could not retrieve the checksums for (?:version \S+ of )?plugin (\S+?),? skipping\.?\s*$`)
	extraRe     = regexp.MustCompile(`(?m)^(WordPress version|Package language):\s*(\S+)\s*$`)
	localeRe    = regexp.MustCompile(`^[a-z]{2,3}(_[A-Z]{2})?(_[a-z0-9]+)?$`)
)

var coreProblems = map[string]string{
	"File doesn't verify against checksum": "modified",
	"File should not exist":                "added",
	"File doesn't exist":                   "missing",
}

// cleanPath keeps a path that wp-cli printed if it is a plain relative
// path (it comes from the site).
func cleanPath(p string) (string, bool) {
	p = strings.TrimSpace(p)
	if p == "" || len(p) > 500 || strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\\x00") ||
		path.Clean(p) != p || p == ".." || strings.HasPrefix(p, "../") {
		return "", false
	}
	return clean(p), true
}

// parseCoreChecksums reads what "wp core verify-checksums" printed (its
// warnings and its last line).
func parseCoreChecksums(out string) (issues []FileIssue, truncated bool, errText string) {
	issues = []FileIssue{}
	for _, m := range coreIssueRe.FindAllStringSubmatch(out, -1) {
		p, ok := cleanPath(m[2])
		if !ok {
			continue
		}
		if len(issues) == maxIssues {
			truncated = true
			break
		}
		issues = append(issues, FileIssue{Path: p, Problem: coreProblems[m[1]]})
	}
	if msg := lastErrorLine(out); msg != "" && !strings.Contains(msg, "doesn't verify against checksums") {
		// Not a verdict on the files: the check itself failed.
		errText = msg
	}
	return issues, truncated, errText
}

// parsePluginChecksums reads "wp plugin verify-checksums --all
// --format=json": a JSON list of {plugin_name, file, message} for the
// files that differ, and warnings for the plugins it could not check.
func parsePluginChecksums(out string) (issues []PluginIssue, skipped []string, truncated bool, errText string) {
	issues, skipped = []PluginIssue{}, []string{}
	out = splitErrorTail(out)
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "[") {
			continue
		}
		var items []struct {
			Plugin  text `json:"plugin_name"`
			File    text `json:"file"`
			Message text `json:"message"`
		}
		// wp-cli ends the list without a line break, so its closing
		// "Error: Only verified …" (on stderr) can follow on the same line:
		// read the first JSON value and ignore the rest.
		if json.NewDecoder(strings.NewReader(line)).Decode(&items) != nil {
			continue
		}
		for _, it := range items {
			p, ok := cleanPath(string(it.File))
			if !ok || it.Plugin == "" {
				continue
			}
			if len(issues) == maxIssues {
				truncated = true
				break
			}
			issues = append(issues, PluginIssue{Plugin: string(it.Plugin), Path: p, Problem: pluginProblem(string(it.Message))})
		}
	}
	for _, m := range skippedRe.FindAllStringSubmatch(out, -1) {
		if len(skipped) < maxIssues {
			skipped = append(skipped, clean(m[1]))
		}
	}
	if msg := lastErrorLine(out); msg != "" && !strings.HasPrefix(msg, "Only verified") {
		errText = msg
	}
	return issues, skipped, truncated, errText
}

// splitErrorTail puts wp-cli's closing "Error: …" on a line of its own
// when it follows the JSON list on the same line.
func splitErrorTail(out string) string {
	return strings.ReplaceAll(out, "]Error: ", "]\nError: ")
}

func pluginProblem(msg string) string {
	switch {
	case strings.Contains(msg, "missing"):
		return "missing"
	case strings.Contains(msg, "added"):
		return "added"
	default:
		return "modified"
	}
}

// parseExtra reads "wp core version --extra".
func parseExtra(out string) (version, locale string) {
	for _, m := range extraRe.FindAllStringSubmatch(out, -1) {
		switch m[1] {
		case "WordPress version":
			if versionRe.MatchString(m[2]) {
				version = m[2]
			}
		case "Package language":
			if localeRe.MatchString(m[2]) {
				locale = m[2]
			}
		}
	}
	return version, locale
}

// capture runs a wp-cli command for a job: its output goes to the job log
// and, up to maxOutput, is returned for parsing.
func (t *Toolkit) capture(ctx context.Context, site *store.Site, lg Logger, args ...string) (string, error) {
	name, argv, err := t.command(site, "027", args...)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, updateTimeout)
	defer cancel()
	var out capped
	err = t.run.Stream(ctx, io.MultiWriter(lg, &lenient{&out}), name, argv...)
	if err != nil {
		return out.String(), cliErr(args, err)
	}
	return out.String(), nil
}

// lenient writes to a capped buffer but never fails, so the job log gets
// everything.
type lenient struct{ c *capped }

func (l *lenient) Write(p []byte) (int, error) {
	l.c.Write(p)
	return len(p), nil
}

// coreVersion returns the site's WordPress version and package language.
func (t *Toolkit) coreVersion(ctx context.Context, site *store.Site) (string, string, error) {
	out, err := t.wp(ctx, site, nil, "core", "version", "--extra")
	if err != nil {
		return "", "", err
	}
	v, l := parseExtra(out)
	if v == "" {
		return "", "", errors.New("wp core version: no WordPress version found")
	}
	if l == "" {
		l = "en_US"
	}
	return v, l, nil
}

// CheckIntegrity compares the core files and the plugins with their
// releases.
func (t *Toolkit) CheckIntegrity(ctx context.Context, site *store.Site, lg Logger) (*Integrity, error) {
	if err := checkSite(site); err != nil {
		return nil, err
	}
	if err := t.Ensure(ctx); err != nil {
		return nil, err
	}
	res := &Integrity{CheckedAt: t.now().UTC()}
	v, l, err := t.coreVersion(ctx, site)
	if err != nil {
		return nil, err
	}
	res.Version, res.Locale = v, l
	lg.Logf("Checking the files of WordPress %s (%s) against wordpress.org's checksums", v, l)
	out, err := t.capture(ctx, site, lg, "core", "verify-checksums", "--version="+v, "--locale="+l)
	var trunc bool
	res.Core, trunc, res.CoreError = parseCoreChecksums(out)
	if err != nil && res.CoreError == "" && len(res.Core) == 0 {
		res.CoreError = ErrorText(err)
	}
	res.Truncated = res.Truncated || trunc

	lg.Logf("Checking the plugins against wordpress.org's checksums")
	plugins, err := t.list(ctx, site, "plugin")
	res.PluginTotal = len(plugins)
	switch {
	case err != nil:
		res.Plugins, res.Skipped, res.PluginError = []PluginIssue{}, []string{}, ErrorText(err)
	case res.PluginTotal > 0:
		out, err = t.capture(ctx, site, lg, "plugin", "verify-checksums", "--all", "--format=json")
		res.Plugins, res.Skipped, trunc, res.PluginError = parsePluginChecksums(out)
		// A failure without wp-cli's own "Error:" line (which the parser
		// already read) is a failure of the check itself.
		if err != nil && res.PluginError == "" && len(res.Plugins) == 0 && lastErrorLine(splitErrorTail(out)) == "" {
			res.PluginError = ErrorText(err)
		}
		res.Truncated = res.Truncated || trunc
	default:
		res.Plugins, res.Skipped = []PluginIssue{}, []string{}
	}
	lg.Logf("Core: %s. Plugins: %d of %d with changed files, %d not on wordpress.org.",
		coreSummary(res), countPlugins(res.Plugins), res.PluginTotal, len(res.Skipped))
	return res, nil
}

func coreSummary(r *Integrity) string {
	switch {
	case r.CoreError != "":
		return "not checked (" + r.CoreError + ")"
	case len(r.Core) == 0:
		return "all files match"
	}
	n := map[string]int{}
	for _, i := range r.Core {
		n[i.Problem]++
	}
	return fmt.Sprintf("%d modified, %d added, %d missing", n["modified"], n["added"], n["missing"])
}

func countPlugins(issues []PluginIssue) int {
	seen := map[string]bool{}
	for _, i := range issues {
		seen[i.Plugin] = true
	}
	return len(seen)
}

// ReinstallOptions are the choices of a core reinstall.
type ReinstallOptions struct {
	// RemoveAdded deletes the files in wp-admin and wp-includes that are
	// not part of the release (where malware likes to hide).
	RemoveAdded bool
	// Backup backs up the site's files and database; nothing changes if
	// it fails.
	Backup func(ctx context.Context, site *store.Site, lg Logger) (string, error)
}

// ReinstallCore downloads the site's WordPress version again from
// wordpress.org and writes its files over the site's (wp-content and
// wp-config.php stay as they are), after a backup. It returns a new check.
func (t *Toolkit) ReinstallCore(ctx context.Context, site *store.Site, o ReinstallOptions, lg Logger) (*Integrity, error) {
	if err := checkSite(site); err != nil {
		return nil, err
	}
	if err := t.Ensure(ctx); err != nil {
		return nil, err
	}
	v, l, err := t.coreVersion(ctx, site)
	if err != nil {
		return nil, err
	}
	if o.Backup != nil {
		lg.Logf("Backing up %s", site.Domain)
		desc, err := o.Backup(ctx, site, lg)
		if err != nil {
			return nil, fmt.Errorf("the backup failed, so nothing was changed: %w", err)
		}
		lg.Logf("Backup: %s", desc)
	}
	lg.Logf("Downloading WordPress %s (%s) from wordpress.org and writing its files over the site's. wp-content and wp-config.php stay as they are.", v, l)
	if err := t.stream(ctx, site, lg, "027", "core", "download", "--version="+v, "--locale="+l, "--skip-content", "--force"); err != nil {
		return nil, err
	}
	if o.RemoveAdded {
		out, _ := t.capture(ctx, site, discardLog{}, "core", "verify-checksums", "--version="+v, "--locale="+l)
		issues, _, _ := parseCoreChecksums(out)
		if err := t.removeAdded(site, issues, lg); err != nil {
			return nil, err
		}
	}
	lg.Logf("Checking the result")
	return t.CheckIntegrity(ctx, site, lg)
}

// removeAdded deletes the files a check found in wp-admin and wp-includes
// that are not part of the release. Files in the site's main folder are
// left alone: robots.txt, verification files and the like belong there.
func (t *Toolkit) removeAdded(site *store.Site, issues []FileIssue, lg Logger) error {
	pub, err := t.openPublic(site)
	if err != nil {
		return err
	}
	defer pub.Close()
	n := 0
	for _, i := range issues {
		if i.Problem != "added" || !(strings.HasPrefix(i.Path, "wp-admin/") || strings.HasPrefix(i.Path, "wp-includes/")) {
			continue
		}
		// os.Root keeps this inside the site's public folder; a link is
		// removed, never followed.
		fi, err := pub.Lstat(i.Path)
		if err != nil || fi.IsDir() {
			continue
		}
		if err := pub.Remove(i.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			lg.Logf("Could not delete %s: %v", i.Path, err)
			continue
		}
		lg.Logf("Deleted %s: it is not part of WordPress", i.Path)
		n++
	}
	lg.Logf("Deleted %s that WordPress does not have.", plural(n, "file"))
	return nil
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}

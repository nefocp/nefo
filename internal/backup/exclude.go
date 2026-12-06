package backup

import (
	"context"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/nefocp/nefo/internal/usererr"
)

// Excluding website files from a backup
//
// A schedule can leave out files of the websites it backs up: caches,
// node_modules, logs. The patterns are glob patterns relative to the
// website's folder, like a short .gitignore:
//
//	wp-content/cache/   a folder wp-content/cache at any depth, such as
//	                    public/wp-content/cache (a trailing / matches folders only)
//	node_modules/       a folder named node_modules anywhere
//	*.log               any file whose name ends in .log, anywhere
//	/error_log          error_log in the website's folder only (a leading / anchors it)
//	/public/storage/    the folder public/storage of the website's folder only
//
// A pattern without a leading / matches at any depth, so it does not
// depend on where the website keeps its files (public/ for most).
//
// "*", "?" and "[…]" match within one name, as path.Match does; there is
// no "**". A left-out folder is left out with everything in it. The
// manifest records the patterns: a restore keeps the website's current
// files that match them instead of deleting them, so a backup without
// wp-content/uploads/ does not empty that folder when it is restored.

// Limits of the patterns of one schedule.
const (
	maxExcludes      = 50
	maxExcludeLength = 200
)

// excludeRule is one parsed pattern.
type excludeRule struct {
	parts    []string // the pattern's names, for a pattern with a /
	anchored bool     // parts match from the website's folder (a leading /), not at any depth
	name     string   // the pattern, for one name at any depth
	dirsOnly bool
}

// Excluder tells which paths of a website's folder a backup leaves out.
type Excluder struct {
	rules []excludeRule
}

// CheckExcludes validates and cleans exclude patterns: they are trimmed,
// empty lines and duplicates are dropped. It returns a usererr naming the
// first wrong pattern.
func CheckExcludes(patterns []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		if _, err := parseExclude(p); err != nil {
			return nil, err
		}
		seen[p] = true
		out = append(out, p)
	}
	if len(out) > maxExcludes {
		return nil, usererr.New("backup_too_many_excludes", "50")
	}
	return out, nil
}

func parseExclude(p string) (excludeRule, error) {
	bad := usererr.New("backup_invalid_exclude", p)
	if len(p) > maxExcludeLength || strings.ContainsAny(p, "\\\x00\r\n") {
		return excludeRule{}, bad
	}
	r := excludeRule{}
	if s, ok := strings.CutSuffix(p, "/"); ok {
		r.dirsOnly, p = true, s
	}
	anchored := false
	if s, ok := strings.CutPrefix(p, "/"); ok {
		anchored, p = true, s
	}
	if p == "" || strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") {
		return excludeRule{}, bad
	}
	parts := strings.Split(p, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || part == "**" {
			return excludeRule{}, bad
		}
		if _, err := path.Match(part, ""); err != nil {
			return excludeRule{}, bad
		}
	}
	// "*" alone would leave out the whole website.
	if len(parts) == 1 && strings.Trim(parts[0], "*") == "" {
		return excludeRule{}, bad
	}
	if anchored || len(parts) > 1 {
		r.parts, r.anchored = parts, anchored
	} else {
		r.name = parts[0]
	}
	return r, nil
}

// NewExcluder parses patterns that CheckExcludes accepted. Patterns it
// cannot parse (from a backup's manifest) are left out, and nil is
// returned when no pattern is left.
func NewExcluder(patterns []string) *Excluder {
	e := &Excluder{}
	for _, p := range patterns {
		if r, err := parseExclude(strings.TrimSpace(p)); err == nil {
			e.rules = append(e.rules, r)
		}
		if len(e.rules) == maxExcludes {
			break
		}
	}
	if len(e.rules) == 0 {
		return nil
	}
	return e
}

// Excluded reports whether rel (a slash-separated path relative to the
// website's folder, without a leading "/") is left out. dir tells whether
// it is a folder. A path inside a left-out folder is not asked for: the
// walk does not go into it.
func (e *Excluder) Excluded(rel string, dir bool) bool {
	if e == nil || rel == "" || rel == "." {
		return false
	}
	parts := strings.Split(rel, "/")
	for _, r := range e.rules {
		if r.dirsOnly && !dir {
			continue
		}
		if r.name != "" {
			if ok, _ := path.Match(r.name, parts[len(parts)-1]); ok {
				return true
			}
			continue
		}
		// An anchored pattern matches the whole path, another one its
		// last names.
		if len(r.parts) > len(parts) || (r.anchored && len(r.parts) != len(parts)) {
			continue
		}
		tail := parts[len(parts)-len(r.parts):]
		match := true
		for i, p := range r.parts {
			if ok, _ := path.Match(p, tail[i]); !ok {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// MayHoldExcluded reports whether a folder rel may hold paths that are
// left out, so a restore must look inside it before it deletes it. Only
// anchored patterns (a leading /) limit this; another pattern can match
// at any depth.
func (e *Excluder) MayHoldExcluded(rel string) bool {
	if e == nil {
		return false
	}
	parts := strings.Split(rel, "/")
	for _, r := range e.rules {
		if r.name != "" || !r.anchored {
			return true
		}
		if len(r.parts) <= len(parts) {
			continue
		}
		match := true
		for i, p := range parts {
			if ok, _ := path.Match(r.parts[i], p); !ok {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// removeExcept deletes what the folder dir of root holds before a website
// is restored: everything but the top-level tmp and logs folders (when top
// is set) and the paths keep matches (nil keeps nothing else). A folder is
// looked into only when keep may match something inside it; it stays when
// something in it was kept. root confines every step to the website's
// folder, and links are deleted, never followed.
func removeExcept(ctx context.Context, root *os.Root, dir string, keep *Excluder, top bool) error {
	entries, err := fs.ReadDir(root.FS(), dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel := e.Name()
		if dir != "." {
			rel = dir + "/" + e.Name()
		}
		if top && (rel == "tmp" || rel == "logs") {
			continue
		}
		isDir := e.IsDir() // the entry's own type: a link to a folder is not one
		if keep.Excluded(rel, isDir) {
			continue
		}
		if isDir && keep.MayHoldExcluded(rel) {
			if err := removeExcept(ctx, root, rel, keep, false); err != nil {
				return err
			}
			if left, err := fs.ReadDir(root.FS(), rel); err == nil && len(left) == 0 {
				if err := root.Remove(rel); err != nil {
					return err
				}
			}
			continue
		}
		if err := root.RemoveAll(rel); err != nil {
			return err
		}
	}
	return nil
}

package backup

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/nefocp/nefo/internal/hosting"
	"github.com/nefocp/nefo/internal/run"
	"github.com/nefocp/nefo/internal/store"
)

func TestCheckExcludes(t *testing.T) {
	good := []string{"wp-content/cache/", "node_modules/", "*.log", "/error_log", "storage/logs/*.log", "cache-[0-9]", ".git/"}
	got, err := CheckExcludes(append([]string{"  *.log ", "", "*.log"}, good...))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"*.log", "wp-content/cache/", "node_modules/", "/error_log", "storage/logs/*.log", "cache-[0-9]", ".git/"}
	if !slices.Equal(got, want) {
		t.Fatalf("cleaned = %q", got)
	}
	for _, bad := range []string{"*", "**", "/", "//", "a//b", "../etc", "a/../b", "./a", "**/cache", "a\\b", "a\nb",
		"[", strings.Repeat("a", 201), "*/"} {
		if _, err := CheckExcludes([]string{bad}); userCode(err) != "backup_invalid_exclude" {
			t.Errorf("%q accepted: %v", bad, err)
		}
	}
	many := make([]string, 51)
	for i := range many {
		many[i] = "f" + string(rune('a'+i%26)) + strings.Repeat("x", i)
	}
	if _, err := CheckExcludes(many); userCode(err) != "backup_too_many_excludes" {
		t.Fatalf("51 patterns: %v", err)
	}
}

func TestExcluded(t *testing.T) {
	e := NewExcluder([]string{"wp-content/cache/", "node_modules/", "*.log", "/error_log", "storage/logs/*.txt", "/public/storage/", "bad/../x"})
	cases := []struct {
		rel  string
		dir  bool
		want bool
	}{
		{"wp-content/cache", true, true},
		{"public/wp-content/cache", true, true}, // at any depth: WordPress is in public/
		{"public/cache", true, false},
		{"wp-content/cache", false, false}, // a file of that name: the pattern is for folders
		{"wp-content/uploads", true, false},
		{"node_modules", true, true},
		{"app/node_modules", true, true},
		{"app/node_modules", false, false},
		{"debug.log", false, true},
		{"a/b/c/debug.log", false, true},
		{"logs.txt", false, false},
		{"error_log", false, true},
		{"public/error_log", false, false}, // anchored to the top
		{"storage/logs/laravel.log", false, true},
		{"storage/logs/x/laravel.log", false, true}, // *.log at any depth
		{"app/storage/logs/a.txt", false, true},
		{"storage/logs/x/a.txt", false, false},
		{"storage/a.txt", false, false},
		{"public/storage", true, true},
		{"app/public/storage", true, false}, // anchored to the top
		{"x", false, false},
		{"", true, false},
	}
	for _, c := range cases {
		if got := e.Excluded(c.rel, c.dir); got != c.want {
			t.Errorf("Excluded(%q, %v) = %v", c.rel, c.dir, got)
		}
	}
	anchored := NewExcluder([]string{"/wp-content/cache/", "/storage/framework/views/"})
	for rel, want := range map[string]bool{"wp-content": true, "storage": true, "storage/framework": true,
		"public": false, "wp-content/cache": false, "storage/other": false} {
		if got := anchored.MayHoldExcluded(rel); got != want {
			t.Errorf("MayHoldExcluded(%q) = %v", rel, got)
		}
	}
	if !NewExcluder([]string{"wp-content/cache/"}).MayHoldExcluded("public") {
		t.Error("a pattern for any depth may match in any folder")
	}
	if NewExcluder(nil) != nil || NewExcluder([]string{"../x"}) != nil {
		t.Fatal("an excluder without patterns must be nil")
	}
	var none *Excluder
	if none.Excluded("a.log", false) || none.MayHoldExcluded("a") {
		t.Fatal("nil excluder")
	}
}

// A restore of a backup that left files out keeps the website's current
// files that match, and deletes everything else.
func TestRemoveExceptKeepsExcluded(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"index.php", "tmp/sess", "logs/access.log", "wp-content/cache/page.html", "wp-content/plugins/a.php",
		"wp-content/uploads/2026/photo.jpg", "debug.log", "sub/debug.log", "sub/keep-not.txt"} {
		p := filepath.Join(dir, filepath.FromSlash(f))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(f), 0o644)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	keep := NewExcluder([]string{"wp-content/cache/", "wp-content/uploads/", "*.log"})
	if err := removeExcept(context.Background(), root, ".", keep, true); err != nil {
		t.Fatal(err)
	}
	var left []string
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			left = append(left, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(left)
	want := []string{"debug.log", "logs/access.log", "sub/debug.log", "tmp/sess", "wp-content/cache/page.html", "wp-content/uploads/2026/photo.jpg"}
	if !slices.Equal(left, want) {
		t.Fatalf("left %q", left)
	}
	// Without patterns, everything but tmp and logs goes, as always.
	if err := removeExcept(context.Background(), root, ".", nil, true); err != nil {
		t.Fatal(err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 2 {
		t.Fatalf("left %v", ents)
	}
}

// A website backup of a schedule with exclude patterns leaves those files
// out and records the patterns in its manifest.
func TestSiteBackupExcludes(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	paths := hosting.DefaultPaths(t.TempDir())
	paths.WWW = t.TempDir()
	h := hosting.New(paths, run.System{}, st, slog.New(slog.DiscardHandler), "")
	m := New(st, nil, h, t.TempDir(), slog.New(slog.DiscardHandler))
	m.now = func() time.Time { return time.Date(2026, 12, 6, 3, 0, 0, 0, time.Local) }
	site := &store.Site{Domain: "ex.example.com", SysUser: "ex_example_com"}
	if err := st.CreateSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(paths.WWW, site.Domain)
	for _, f := range []string{"public/index.php", "public/wp-content/cache/x.html", "node_modules/a/b.js", "app/node_modules/c.js",
		"error.log", "public/keep.txt", "tmp/t"} {
		p := filepath.Join(root, filepath.FromSlash(f))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(f), 0o644)
	}
	b, err := m.BackupWith(ctx, KindSite, site.Domain, Options{Exclude: []string{"public/wp-content/cache/", "node_modules/", "*.log"}}, testLog{t})
	if err != nil {
		t.Fatal(err)
	}
	names := strings.Join(archiveNames(t, b.File), " ")
	for _, gone := range []string{"cache", "node_modules", "error.log", "tmp/"} {
		if strings.Contains(names, gone) {
			t.Errorf("%s in the archive: %s", gone, names)
		}
	}
	for _, kept := range []string{"files/public/index.php", "files/public/keep.txt", "files/public/wp-content/"} {
		if !strings.Contains(names, kept) {
			t.Errorf("%s missing: %s", kept, names)
		}
	}
	if man := readManifest(t, b.File); !slices.Equal(man.Exclude, []string{"public/wp-content/cache/", "node_modules/", "*.log"}) {
		t.Fatalf("manifest exclude %q", man.Exclude)
	}
}

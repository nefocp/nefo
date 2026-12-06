package files

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// alloc returns the space a file takes, as the walker counts it.
func alloc(t *testing.T, p string) int64 {
	t.Helper()
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	return statOf(fi).blocks
}

func writeSize(t *testing.T, p string, n int) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, make([]byte, n), 0o644); err != nil {
		t.Fatal(err)
	}
}

func openRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	r, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func child(n *DUNode, name string) *DUNode {
	for _, k := range n.Children {
		if k.Name == name {
			return k
		}
	}
	return nil
}

// The walker adds up what is there, once per hard-linked file, and never
// follows a link: not to a big file outside, not in a loop.
func TestUsageCountsWithoutFollowing(t *testing.T) {
	dir := t.TempDir()
	top := filepath.Join(dir, "top")
	outside := filepath.Join(dir, "outside")
	writeSize(t, outside+"/huge.bin", 3<<20)
	writeSize(t, top+"/big/a.bin", 2<<20)
	writeSize(t, top+"/big/sub/b.bin", 1<<20)
	writeSize(t, top+"/small/c.txt", 10)
	os.Link(top+"/big/a.bin", top+"/small/a-again.bin")         // counted once
	os.Symlink(outside, top+"/small/to-outside")                // not followed
	os.Symlink(outside+"/huge.bin", top+"/small/huge-link.bin") // not followed
	os.Symlink(".", top+"/small/loop")                          // not followed
	os.Symlink("..", top+"/small/up")                           // not followed
	syscall.Mkfifo(top+"/small/fifo", 0o644)                    // not opened

	res, err := Usage(context.Background(), openRoot(t, top), DUOptions{KeepDepth: 5, TopFiles: 10, TopFileMin: 1})
	if err != nil {
		t.Fatal(err)
	}
	var want int64
	filepath.WalkDir(top, func(p string, d fs.DirEntry, err error) error {
		if p == top+"/small/a-again.bin" {
			return nil
		}
		want += alloc(t, p)
		return nil
	})
	if res.Root.Bytes != want {
		t.Errorf("total %d, want %d", res.Root.Bytes, want)
	}
	if res.Root.Bytes >= 3<<20+3<<20 {
		t.Errorf("the link to the big file outside was followed: %d", res.Root.Bytes)
	}
	// The hard link is counted where the walk meets it first.
	big, small := child(res.Root, "big"), child(res.Root, "small")
	if big == nil || small == nil || big.Bytes+small.Bytes < 3<<20 || big.Bytes+small.Bytes >= res.Root.Bytes+1 {
		t.Fatalf("children: %+v %+v", big, small)
	}
	if res.Root.Files != 4 || res.Root.Dirs != 3 { // a, b, c, a-again / big, sub, small
		t.Errorf("files %d dirs %d", res.Root.Files, res.Root.Dirs)
	}
	if big.Bytes >= 1<<20 && child(big, "sub") == nil {
		t.Error("big/sub not kept")
	}
	if len(res.TopFiles) < 2 || (res.TopFiles[0].Path != "big/a.bin" && res.TopFiles[0].Path != "small/a-again.bin") ||
		res.TopFiles[1].Path != "big/sub/b.bin" {
		t.Errorf("top files: %+v", res.TopFiles)
	}
	for _, f := range res.TopFiles {
		if strings.Contains(f.Path, "huge") {
			t.Errorf("a file outside was listed: %+v", f)
		}
	}
	if res.Truncated {
		t.Error("truncated")
	}
}

// Skip leaves mount points out; Opaque counts a folder as one item; small
// folders go into Other; the limits stop the walk and say so.
func TestUsageOptionsAndLimits(t *testing.T) {
	dir := t.TempDir()
	writeSize(t, dir+"/mnt/other/x.bin", 1<<20)
	writeSize(t, dir+"/var/lib/docker/overlay2/l/y.bin", 1<<20)
	writeSize(t, dir+"/var/tiny/z.txt", 1)
	for i := 0; i < 50; i++ {
		writeSize(t, filepath.Join(dir, "many", "f"+strings.Repeat("x", i%7)+string(rune('a'+i%26))+".txt"), 1)
	}
	r := openRoot(t, dir)
	o := DUOptions{KeepDepth: 10, KeepMin: 64 << 10, Skip: map[string]bool{"mnt/other": true},
		Opaque: map[string]bool{"var/lib/docker": true}, TopFiles: 10, TopFileMin: 1}
	res, err := Usage(context.Background(), r, o)
	if err != nil {
		t.Fatal(err)
	}
	if mnt := child(res.Root, "mnt"); mnt != nil {
		t.Errorf("the skipped mount point was counted: %+v", mnt)
	}
	if len(res.Skipped) != 1 || res.Skipped[0] != "mnt/other" {
		t.Errorf("skipped: %v", res.Skipped)
	}
	docker := child(child(child(res.Root, "var"), "lib"), "docker")
	if docker == nil || docker.Kind != "opaque" || docker.Children != nil || docker.Bytes < 1<<20 {
		t.Fatalf("docker: %+v", docker)
	}
	for _, f := range res.TopFiles {
		if strings.HasPrefix(f.Path, "var/lib/docker/") {
			t.Errorf("a file in the folder counted as one item was listed: %s", f.Path)
		}
	}
	if child(child(res.Root, "var"), "tiny") != nil {
		t.Error("a folder below KeepMin was kept")
	}

	res, err = Usage(context.Background(), r, DUOptions{MaxEntries: 10})
	if err != nil || !res.Truncated || res.Entries != 10 {
		t.Errorf("MaxEntries: %v %+v", err, res)
	}
	res, err = Usage(context.Background(), r, DUOptions{Deadline: time.Now().Add(-time.Second)})
	if err != nil || res.Entries > 1024 {
		t.Errorf("deadline: %v %d", err, res.Entries)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Usage(ctx, r, DUOptions{}); err == nil {
		t.Error("a cancelled walk succeeded")
	}
}

// A folder swapped for a link is not entered: OpenSubRoot refuses links.
func TestUsageSkipsFolderSwappedForLink(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	writeSize(t, outside+"/secret.bin", 1<<20)
	os.Symlink(outside, dir+"/d")
	res, err := Usage(context.Background(), openRoot(t, dir), DUOptions{KeepDepth: 3})
	if err != nil {
		t.Fatal(err)
	}
	if res.Root.Bytes >= 1<<20 || res.Root.Dirs != 0 {
		t.Errorf("the link was entered: %+v", res.Root)
	}
}

func TestFolderSizeInSite(t *testing.T) {
	m, site := newTest(t)
	writeSize(t, site+"/public/wp-content/uploads/a.jpg", 1<<20)
	writeSize(t, site+"/public/index.php", 100)
	writeSize(t, site+"/logs/x.log", 1000)
	os.Symlink("/", site+"/public/root-link")
	res, err := m.Size(context.Background(), site)
	if err != nil {
		t.Fatal(err)
	}
	if res.Children["public"] < 1<<20 || res.Children["logs"] == 0 || res.Bytes < res.Children["public"]+res.Children["logs"] {
		t.Errorf("sizes: %+v", res)
	}
	if res.Bytes > 4<<20 {
		t.Errorf("the link to / was followed: %d", res.Bytes)
	}
	if _, err := m.Size(context.Background(), site+"/public/index.php"); code(err) != "not_a_folder" {
		t.Errorf("a file: %v", err)
	}
	// One at a time.
	m.sizeMu.Lock()
	if _, err := m.Size(context.Background(), site); code(err) != "size_busy" {
		t.Errorf("busy: %v", err)
	}
	m.sizeMu.Unlock()
}

// Folder sizes leave out the mount points below the folder, as the kernel
// lists them (here a list of the test's own): a bind mount on the same disk
// is not counted twice, and is named. Measured from the mount point itself,
// its content is counted.
func TestFolderSizeLeavesOutMountPoints(t *testing.T) {
	m, site := newTest(t)
	writeSize(t, site+"/public/index.php", 100)
	writeSize(t, site+"/public/bound/big.bin", 4<<20)
	writeSize(t, site+"/logs/x.log", 1000)
	real, err := filepath.EvalSymlinks(site)
	if err != nil {
		t.Fatal(err)
	}
	m.mounts = filepath.Join(t.TempDir(), "mountinfo")
	point := strings.ReplaceAll(real+"/public/bound", " ", `\040`)
	if err := os.WriteFile(m.mounts, []byte("22 1 252:1 / / rw - ext4 /dev/vda1 rw\n"+
		"31 22 252:1 /usr "+point+" rw shared:1 - ext4 /dev/vda1 rw\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{site, site + "/public"} {
		res, err := m.Size(context.Background(), dir)
		if err != nil {
			t.Fatal(err)
		}
		if res.Bytes >= 4<<20 {
			t.Errorf("%s: the mount point was counted: %d", dir, res.Bytes)
		}
		if len(res.Skipped) != 1 || res.Skipped[0] != site+"/public/bound" {
			t.Errorf("%s: skipped %q", dir, res.Skipped)
		}
	}
	res, err := m.Size(context.Background(), site+"/public/bound")
	if err != nil {
		t.Fatal(err)
	}
	if res.Bytes < 4<<20 || len(res.Skipped) != 0 {
		t.Errorf("the mount point itself: %+v", res)
	}
	// Without the kernel's list the walk still stays on one disk.
	m.mounts = filepath.Join(t.TempDir(), "none")
	if res, err := m.Size(context.Background(), site); err != nil || res.Bytes < 4<<20 || len(res.Skipped) != 0 {
		t.Errorf("no list: %v %+v", err, res)
	}
}

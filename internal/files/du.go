package files

import (
	"container/heap"
	"context"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"time"

	"github.com/nefocp/nefo/internal/fsutil"
	"github.com/nefocp/nefo/internal/usererr"
)

// The disk usage walker adds up the space that folders take, for the
// System page's disk usage view and the file manager's folder sizes.
//
// It runs as root over folders that website users control, so it works like
// the rest of this package: every folder is an os.Root of its own, opened
// with fsutil.OpenSubRoot (a folder swapped for a symbolic link is not
// entered, and the folder read is the one that was checked), entries are
// looked at with Lstat (a link is counted as a link, never followed), and
// nothing is opened but folders. It reads names and sizes only, never the
// content of a file.
//
// Sizes are the space the files take on the disk (allocated blocks, like
// du), so sparse files count for what they use, and a file with several hard
// links is counted once.

// DUOptions tells Usage what to measure and when to stop.
type DUOptions struct {
	// MaxEntries and Deadline stop the walk; the result is then Truncated.
	MaxEntries int
	Deadline   time.Time
	// OneDevice leaves out what is on another device than the start folder
	// (du -x): other file systems, and in "/" also /proc, /sys and Docker's
	// overlay mounts.
	OneDevice bool
	// Skip are folders, relative to the start, that are neither entered nor
	// counted: mount points of other file systems and bind mounts, which
	// may be on the same device.
	Skip map[string]bool
	// Opaque are folders that are counted as one item: their size is added
	// up, but none of their content is kept (/var/lib/docker).
	Opaque map[string]bool
	// Folders of at least KeepMin bytes, down to KeepDepth levels below the
	// start, are kept in the tree, at most KeepChildren per folder (the
	// largest); the rest of a folder is summed in Other.
	KeepMin      int64
	KeepDepth    int
	KeepChildren int
	// The TopFiles largest files of at least TopFileMin bytes are listed.
	TopFiles   int
	TopFileMin int64
	// Progress, if set, is called every ProgressEvery entries.
	Progress      func(entries int, bytes int64)
	ProgressEvery int
}

// DUNode is a folder and what it holds.
type DUNode struct {
	Name     string    `json:"name"`
	Bytes    int64     `json:"bytes"` // space taken, the folder itself included
	Files    int       `json:"files"`
	Dirs     int       `json:"dirs"`           // folders below it
	Kind     string    `json:"kind,omitempty"` // "opaque": counted as one item
	Children []*DUNode `json:"children,omitempty"`
	// Other is the space of what Children does not list: its files, and
	// folders too small or too deep to be kept.
	Other int64 `json:"other"`
	// Unreadable counts folders below it that could not be read.
	Unreadable int `json:"unreadable,omitempty"`
}

// DUFile is one of the largest files.
type DUFile struct {
	Path     string    `json:"path"` // relative to the start
	Bytes    int64     `json:"bytes"`
	Modified time.Time `json:"modified"`
}

// DUResult is what Usage found.
type DUResult struct {
	Root      *DUNode  `json:"root"`
	TopFiles  []DUFile `json:"top_files"`
	Entries   int      `json:"entries"`
	Truncated bool     `json:"truncated"` // a limit stopped the walk: sizes are too low
	// Skipped are the folders of Skip met on the start's device (bind
	// mounts), otherMounts those on another one (other disks, /proc).
	Skipped     []string `json:"skipped,omitempty"`
	otherMounts []string
}

// errDUStop ends a walk that reached a limit.
var errDUStop = errors.New("limit reached")

// maxDUDepth bounds how deep the walker goes: it keeps one folder open per
// level.
const maxDUDepth = 128

// maxHardLinks bounds the memory used to count files with several hard
// links once; beyond it they are counted every time they are met.
const maxHardLinks = 200_000

type duWalker struct {
	ctx     context.Context
	o       DUOptions
	dev     uint64
	res     *DUResult
	bytes   int64
	links   map[[2]uint64]bool
	top     fileHeap
	opaque  int // > 0 inside a folder counted as one item: its files are not listed
	stopped error
}

// Usage measures the folder root (an os.Root of the start folder).
func Usage(ctx context.Context, root *os.Root, o DUOptions) (*DUResult, error) {
	fi, err := root.Stat(".")
	if err != nil {
		return nil, err
	}
	st := statOf(fi)
	w := &duWalker{ctx: ctx, o: o, dev: st.dev, res: &DUResult{TopFiles: []DUFile{}}, links: map[[2]uint64]bool{}}
	if w.o.ProgressEvery <= 0 {
		w.o.ProgressEvery = 50_000
	}
	w.res.Root = w.dir(root, ".", 0, st.blocks, true)
	w.res.Root.Name = "."
	sort.Slice(w.top, func(i, j int) bool { return w.top[i].Bytes > w.top[j].Bytes })
	w.res.TopFiles = append(w.res.TopFiles, w.top...)
	if errors.Is(w.stopped, errDUStop) {
		w.res.Truncated = true
		return w.res, nil
	}
	return w.res, w.stopped
}

// tick counts an entry and checks the limits.
func (w *duWalker) tick() bool {
	if w.stopped != nil {
		return false
	}
	w.res.Entries++
	n := w.res.Entries
	if w.o.MaxEntries > 0 && n > w.o.MaxEntries {
		w.res.Entries--
		w.stopped = errDUStop
		return false
	}
	if n%1024 == 0 {
		if err := w.ctx.Err(); err != nil {
			w.stopped = err
			return false
		}
		if !w.o.Deadline.IsZero() && time.Now().After(w.o.Deadline) {
			w.stopped = errDUStop
			return false
		}
	}
	if w.o.Progress != nil && n%w.o.ProgressEvery == 0 {
		w.o.Progress(n, w.bytes)
	}
	return true
}

// dir measures the folder r (rel from the start), whose own blocks are own.
func (w *duWalker) dir(r *os.Root, rel string, depth int, own int64, keep bool) *DUNode {
	n := &DUNode{Name: path.Base(rel), Bytes: own}
	w.bytes += own
	if err := w.ctx.Err(); err != nil && w.stopped == nil {
		w.stopped = err
	}
	if w.stopped != nil {
		return n
	}
	f, err := r.OpenFile(".", os.O_RDONLY|fsutil.NonBlock|openDirectory, 0)
	if err != nil {
		n.Unreadable++
		return n
	}
	defer f.Close()
	var kids []*DUNode
	for w.stopped == nil {
		names, err := f.Readdirnames(512)
		for _, name := range names {
			if !w.tick() {
				break
			}
			w.entry(r, rel, name, depth, keep, n, &kids)
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				n.Unreadable++
			}
			break
		}
	}
	if keep && len(kids) > 0 {
		sort.Slice(kids, func(i, j int) bool { return kids[i].Bytes > kids[j].Bytes })
		if lim := w.o.KeepChildren; lim > 0 && len(kids) > lim {
			for _, k := range kids[lim:] {
				n.Other += k.Bytes
			}
			kids = kids[:lim]
		}
		n.Children = kids
	}
	return n
}

// entry adds the item name of folder r to n.
func (w *duWalker) entry(r *os.Root, rel, name string, depth int, keep bool, n *DUNode, kids *[]*DUNode) {
	fi, err := r.Lstat(name)
	if err != nil {
		return // gone meanwhile
	}
	st := statOf(fi)
	p := name
	if rel != "." {
		p = rel + "/" + name
	}
	if w.o.OneDevice && st.ok && st.dev != w.dev {
		if fi.IsDir() && w.o.Skip[p] {
			w.res.otherMounts = append(w.res.otherMounts, p)
		}
		return
	}
	if !fi.IsDir() {
		size := st.blocks
		if fi.Mode().IsRegular() {
			n.Files++
			if st.nlink > 1 && st.ok {
				id := [2]uint64{st.dev, st.ino}
				if w.links[id] {
					return // another link of a file already counted
				}
				if len(w.links) < maxHardLinks {
					w.links[id] = true
				}
			}
			w.topFile(p, size, fi.ModTime())
		}
		n.Bytes += size
		n.Other += size
		w.bytes += size
		return
	}
	if w.o.Skip[p] {
		w.res.Skipped = append(w.res.Skipped, p)
		return
	}
	n.Dirs++
	if depth+1 >= maxDUDepth {
		n.Unreadable++
		return
	}
	sub, err := fsutil.OpenSubRoot(r, name)
	if err != nil {
		if !fsutil.Gone(err) {
			n.Unreadable++
		}
		return
	}
	opaque := w.o.Opaque[p]
	keepKid := keep && !opaque && depth+1 < w.o.KeepDepth
	if opaque {
		w.opaque++
	}
	k := w.dir(sub, p, depth+1, st.blocks, keepKid)
	sub.Close()
	if opaque {
		w.opaque--
	}
	k.Name = name
	if opaque {
		k.Kind = "opaque"
		k.Children = nil
		k.Other = k.Bytes - st.blocks
	}
	n.Bytes += k.Bytes
	n.Files += k.Files
	n.Dirs += k.Dirs
	n.Unreadable += k.Unreadable
	if keep && depth < w.o.KeepDepth && k.Bytes >= w.o.KeepMin {
		*kids = append(*kids, k)
	} else {
		n.Other += k.Bytes
	}
}

// topFile keeps p if it is one of the largest files so far.
func (w *duWalker) topFile(p string, size int64, mod time.Time) {
	if w.o.TopFiles <= 0 || size < w.o.TopFileMin || w.opaque > 0 {
		return
	}
	if len(w.top) < w.o.TopFiles {
		heap.Push(&w.top, DUFile{Path: p, Bytes: size, Modified: mod})
		return
	}
	if size > w.top[0].Bytes {
		w.top[0] = DUFile{Path: p, Bytes: size, Modified: mod}
		heap.Fix(&w.top, 0)
	}
}

// fileHeap is a min-heap of files by size.
type fileHeap []DUFile

func (h fileHeap) Len() int           { return len(h) }
func (h fileHeap) Less(i, j int) bool { return h[i].Bytes < h[j].Bytes }
func (h fileHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *fileHeap) Push(x any)        { *h = append(*h, x.(DUFile)) }
func (h *fileHeap) Pop() any {
	old := *h
	x := old[len(old)-1]
	*h = old[:len(old)-1]
	return x
}

// ---- folder sizes in the file manager ----

const (
	maxSizeEntries = 1_000_000
	sizeBudget     = 30 * time.Second
)

// FolderSize is what "Calculate size" shows.
type FolderSize struct {
	Path      string           `json:"path"`
	Bytes     int64            `json:"bytes"`
	Files     int              `json:"files"`
	Dirs      int              `json:"dirs"`
	Children  map[string]int64 `json:"children"` // the space each sub-folder takes
	Truncated bool             `json:"truncated"`
	// Unreadable counts folders that could not be read.
	Unreadable int `json:"unreadable,omitempty"`
	// Skipped are the mount points that were left out: bind mounts (their
	// content is counted where it is) and other disks.
	Skipped []string `json:"skipped,omitempty"`
}

// sizeSkipRoot are the folders of "/" that hold no files on a disk: Size leaves
// them out without listing them.
var sizeSkipRoot = map[string]bool{"proc": true, "sys": true, "dev": true, "run": true}

// Size adds up the space taken by folder p and by each of its sub-folders.
// It stays on the folder's own disk, leaves out mount points (a bind mount
// on the same disk would count twice), follows no link and stops after a
// million items or 30 seconds (Truncated). One runs at a time.
func (m *Manager) Size(ctx context.Context, p string) (*FolderSize, error) {
	if !m.sizeMu.TryLock() {
		return nil, usererr.New("size_busy")
	}
	defer m.sizeMu.Unlock()
	t, err := m.open(ctx, p)
	if err != nil {
		return nil, err
	}
	defer t.Close()
	fi, err := t.root.Stat(t.rel)
	if err != nil {
		return nil, mapErr(err, t.abs)
	}
	if !fi.IsDir() {
		return nil, usererr.New("not_a_folder", t.abs)
	}
	// Inside a website the folder may be reached through the site's links
	// (they stay in its folder); below it, nothing is followed.
	r, err := openDirFollow(t.root, t.rel)
	if err != nil {
		return nil, mapErr(err, t.abs)
	}
	defer r.Close()
	o := DUOptions{MaxEntries: maxSizeEntries, Deadline: time.Now().Add(sizeBudget), OneDevice: true,
		Skip: m.mountsBelow(t.abs), KeepMin: 0, KeepDepth: 1, KeepChildren: maxEntries}
	if t.abs == "/" {
		for p := range sizeSkipRoot {
			o.Skip[p] = true
		}
	}
	var res *DUResult
	LowPriority(func() { res, err = Usage(ctx, r, o) })
	if err != nil {
		return nil, mapErr(err, t.abs)
	}
	out := &FolderSize{Path: t.abs, Bytes: res.Root.Bytes, Files: res.Root.Files, Dirs: res.Root.Dirs,
		Children: map[string]int64{}, Truncated: res.Truncated, Unreadable: res.Root.Unreadable}
	for _, k := range res.Root.Children {
		out.Children[k.Name] = k.Bytes
	}
	for _, rel := range append(res.Skipped, res.otherMounts...) {
		if t.abs != "/" || !sizeSkipRoot[rel] {
			out.Skipped = append(out.Skipped, path.Join(t.abs, rel))
		}
	}
	sort.Strings(out.Skipped)
	return out, nil
}

// mountsBelow returns the mount points below the folder abs, relative to
// it. The kernel lists them by their real paths: abs may be reached through
// a link (the start of a walk follows a website's links).
func (m *Manager) mountsBelow(abs string) map[string]bool {
	b, err := os.ReadFile(m.mounts)
	if err != nil {
		return map[string]bool{}
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	return MountsBelow(abs, ParseMountinfo(b))
}

// fsStat is what the walker needs from Lstat.
type fsStat struct {
	ok              bool
	dev, ino, nlink uint64
	blocks          int64 // bytes allocated
}

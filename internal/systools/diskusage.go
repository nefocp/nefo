package systools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sort"
	"time"

	"github.com/nefocp/nefo/internal/files"
	"github.com/nefocp/nefo/internal/fsutil"
)

// ---- disk usage: where did the space go? ----
//
// On demand only (a job the administrator starts): the walk reads every
// folder of every local disk, so it runs with the lowest CPU and I/O
// priority, stops at limits, and its result is kept in a file with its
// time. Nothing runs or stays in memory between scans.
//
// Each local file system is measured from its mount point and stays on it
// (du -x): /proc, /sys, /dev and /run, Docker's overlay mounts and bind
// mounts are left out (bind mounts may be on the same disk, so every mount
// point below is skipped by its path), and other disks are measured on
// their own. /var/lib/docker is counted as one item: Docker's own cleanup
// (the Cleanup tab, or the Docker page) frees it, not deleting files there.

const (
	duMaxEntries   = 5_000_000
	duBudget       = 10 * time.Minute
	duKeepDepth    = 12
	duKeepChildren = 40
	duTopFiles     = 30
	duTopFileMin   = 1 << 20
	duMinNode      = 1 << 20
	maxDUFile      = 32 << 20
)

// diskFSTypes are the file systems of local disks that are measured; the
// file system of / always is (overlay in a container). Network file
// systems are left out: walking them can take hours.
var diskFSTypes = map[string]bool{"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "zfs": true,
	"f2fs": true, "jfs": true, "reiserfs": true, "bcachefs": true}

// DiskFS is a file system and its usage now.
type DiskFS struct {
	Mount  string `json:"mount"`
	Device string `json:"device"`
	Type   string `json:"type"`
	Total  int64  `json:"total"`
	Used   int64  `json:"used"`
	Free   int64  `json:"free"` // what can still be written
}

// DiskScanFS is what a scan found on one file system.
type DiskScanFS struct {
	DiskFS
	files.DUResult
	Docker string `json:"docker,omitempty"` // the path of /var/lib/docker on it, counted as one item
	Error  string `json:"error,omitempty"`
}

// DiskUsage is the last scan.
type DiskUsage struct {
	ScannedAt   time.Time    `json:"scanned_at"`
	Seconds     float64      `json:"seconds"`
	Truncated   bool         `json:"truncated"` // a limit stopped the scan
	Filesystems []DiskScanFS `json:"filesystems"`
}

// diskMounts picks the file systems to measure: / and each local disk
// mounted whole (not a bind mount), once per device, by mount point.
func diskMounts(all []files.Mount) []files.Mount {
	var out []files.Mount
	seen := map[string]bool{}
	// / first, so a disk also mounted elsewhere is measured from /.
	sorted := append([]files.Mount(nil), all...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Point == "/" && sorted[j].Point != "/" })
	for _, e := range sorted {
		if !path.IsAbs(e.Point) || seen[e.Device] {
			continue
		}
		if e.Point != "/" && (!diskFSTypes[e.FSType] || e.Root != "/") {
			continue
		}
		seen[e.Device] = true
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Point < out[j].Point })
	return out
}

// mountSkips returns the mount points below mount (relative to it): the
// walk of mount does not enter them.
func mountSkips(mount string, all []files.Mount) map[string]bool {
	skip := files.MountsBelow(mount, all)
	if mount == "/" {
		for _, p := range []string{"proc", "sys", "dev", "run"} {
			skip[p] = true
		}
	}
	return skip
}

// DiskFilesystems returns the local file systems and their usage now. It
// only reads /proc/self/mountinfo and asks each for its size.
func (m *Manager) DiskFilesystems() ([]DiskFS, error) {
	b, err := os.ReadFile(m.p.Mountinfo)
	if err != nil {
		return nil, err
	}
	out := []DiskFS{}
	for _, e := range diskMounts(files.ParseMountinfo(b)) {
		d := DiskFS{Mount: e.Point, Device: e.Source, Type: e.FSType}
		if total, used, free, err := m.fsUsage(e.Point); err == nil {
			d.Total, d.Used, d.Free = total, used, free
		}
		out = append(out, d)
	}
	return out, nil
}

// LastDiskUsage returns the last scan, or nil when there has been none.
func (m *Manager) LastDiskUsage() (*DiskUsage, error) {
	if m.p.DiskUsageFile == "" {
		return nil, nil
	}
	f, err := os.Open(m.p.DiskUsageFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var du DiskUsage
	if err := json.NewDecoder(&limitedReader{f, maxDUFile}).Decode(&du); err != nil {
		return nil, fmt.Errorf("read %s: %w", m.p.DiskUsageFile, err)
	}
	return &du, nil
}

type limitedReader struct {
	f *os.File
	n int64
}

func (l *limitedReader) Read(b []byte) (int, error) {
	if l.n <= 0 {
		return 0, errors.New("the file is too large")
	}
	if int64(len(b)) > l.n {
		b = b[:l.n]
	}
	n, err := l.f.Read(b)
	l.n -= int64(n)
	return n, err
}

// ScanDiskUsage measures every local file system and keeps the result. It
// stops at duMaxEntries items or after duBudget (the result says so), and
// when ctx is cancelled (nothing is kept then).
func (m *Manager) ScanDiskUsage(ctx context.Context, lg Logger) (*DiskUsage, error) {
	b, err := os.ReadFile(m.p.Mountinfo)
	if err != nil {
		return nil, err
	}
	all := files.ParseMountinfo(b)
	start := m.now()
	deadline := time.Now().Add(duBudget)
	du := &DiskUsage{ScannedAt: start.UTC(), Filesystems: []DiskScanFS{}}
	entries := 0
	for _, e := range diskMounts(all) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s := DiskScanFS{DiskFS: DiskFS{Mount: e.Point, Device: e.Source, Type: e.FSType}}
		if total, used, free, err := m.fsUsage(e.Point); err == nil {
			s.Total, s.Used, s.Free = total, used, free
		}
		lg.Logf("Measuring %s (%s, %s used)", e.Point, e.FSType, MB(s.Used))
		o := files.DUOptions{MaxEntries: duMaxEntries - entries, Deadline: deadline, OneDevice: true,
			Skip: mountSkips(e.Point, all), Opaque: map[string]bool{},
			KeepMin: max(duMinNode, s.Used/1000), KeepDepth: duKeepDepth, KeepChildren: duKeepChildren,
			TopFiles: duTopFiles, TopFileMin: duTopFileMin, ProgressEvery: 100_000,
			Progress: func(n int, bytes int64) { lg.Logf("  %d items, %s", entries+n, MB(bytes)) }}
		if rel, ok := files.PathBelow(e.Point, m.p.DockerData); ok {
			o.Opaque[rel] = true
			s.Docker = m.p.DockerData
		}
		if o.MaxEntries <= 0 {
			du.Truncated = true
			break
		}
		res, err := m.measure1(ctx, e.Point, o)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			s.Error = err.Error()
			lg.Logf("Could not measure %s: %v", e.Point, err)
		} else {
			s.DUResult = *res
			entries += res.Entries
			du.Truncated = du.Truncated || res.Truncated
		}
		du.Filesystems = append(du.Filesystems, s)
	}
	du.Seconds = time.Since(start).Round(100 * time.Millisecond).Seconds()
	if du.Truncated {
		lg.Logf("Stopped at a limit (%d items or %s): the sizes are lower than they are", duMaxEntries, duBudget)
	}
	lg.Logf("%d items measured in %.0f s", entries, du.Seconds)
	if m.p.DiskUsageFile != "" {
		data, err := json.Marshal(du)
		if err != nil {
			return nil, err
		}
		if err := fsutil.WriteFileAtomic(m.p.DiskUsageFile, data, 0o600); err != nil {
			return nil, err
		}
	}
	return du, nil
}

// measure1 walks one file system with the lowest priorities.
func (m *Manager) measure1(ctx context.Context, mount string, o files.DUOptions) (*files.DUResult, error) {
	r, err := os.OpenRoot(mount)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var res *files.DUResult
	files.LowPriority(func() { res, err = files.Usage(ctx, r, o) })
	return res, err
}

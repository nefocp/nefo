package systools

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/nefocp/nefo/internal/files"
)

// A server's mountinfo: the root disk, a second disk, a bind mount, Docker's
// overlay, a snap, the pseudo file systems, and a mount point with a space.
const testMountinfo = `22 1 252:1 / / rw,relatime shared:1 - ext4 /dev/vda1 rw
23 22 0:21 / /proc rw,nosuid shared:12 - proc proc rw
24 22 0:22 / /sys rw,nosuid shared:7 - sysfs sysfs rw
25 22 0:5 / /dev rw,nosuid shared:2 - devtmpfs udev rw
26 22 0:25 / /run rw,nosuid shared:5 - tmpfs tmpfs rw
30 22 252:16 / /mnt/data rw,relatime shared:30 - xfs /dev/vdb rw
31 22 252:1 /srv/shared /var/www/example.com/public/shared rw shared:1 - ext4 /dev/vda1 rw
32 22 0:40 / /var/lib/docker/overlay2/abc/merged rw - overlay overlay rw,lowerdir=x
33 22 7:0 / /snap/core/1 ro - squashfs /dev/loop0 ro
34 30 252:16 /backups /mnt/data/again rw - xfs /dev/vdb rw
35 22 252:17 / /mnt/my\040disk rw - ext4 /dev/vdc rw
36 22 0:50 / /mnt/nfs rw - nfs4 server:/export rw
`

func TestMountinfo(t *testing.T) {
	all := files.ParseMountinfo([]byte(testMountinfo))
	if len(all) != 12 {
		t.Fatalf("%d entries", len(all))
	}
	if all[10].Point != "/mnt/my disk" || all[6].Root != "/srv/shared" || all[0].Source != "/dev/vda1" {
		t.Errorf("parsed: %+v %+v %+v", all[10], all[6], all[0])
	}
	var mounts []string
	for _, e := range diskMounts(all) {
		mounts = append(mounts, e.Point+" "+e.FSType)
	}
	want := []string{"/ ext4", "/mnt/data xfs", "/mnt/my disk ext4"}
	if !reflect.DeepEqual(mounts, want) {
		t.Errorf("disks: %q, want %q", mounts, want)
	}
	skip := mountSkips("/", all)
	for _, p := range []string{"proc", "sys", "dev", "run", "mnt/data", "var/www/example.com/public/shared", "var/lib/docker/overlay2/abc/merged", "snap/core/1", "mnt/my disk"} {
		if !skip[p] {
			t.Errorf("/ does not skip %s", p)
		}
	}
	if s := mountSkips("/mnt/data", all); len(s) != 1 || !s["again"] {
		t.Errorf("/mnt/data skips %v", s)
	}
}

// A scan of a fake disk: its folders, Docker as one item, a bind mount and
// another disk left out, the largest files; kept in the file.
func TestScanDiskUsage(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs Linux")
	}
	e := newTest(t)
	disk := filepath.Join(e.dir, "disk")
	big := func(p string, n int) {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, make([]byte, n), 0o644)
	}
	big(disk+"/var/www/example.com/public/video.mp4", 3<<20)
	big(disk+"/var/log/syslog", 2<<20)
	big(disk+e.m.p.DockerData+"/overlay2/l/layer.tar", 2<<20) // DockerData is a path of the test's own folder
	big(disk+"/var/www/example.com/public/shared/bound.bin", 5<<20)
	big(disk+"/mnt/data/other-disk.bin", 5<<20)
	os.Symlink("/", disk+"/var/www/example.com/public/root-link")
	e.m.p.DockerData = disk + e.m.p.DockerData
	mi := strings.Join([]string{
		"22 1 252:1 / " + disk + " rw - ext4 /dev/vda1 rw",
		"31 22 252:1 /srv " + disk + "/var/www/example.com/public/shared rw - ext4 /dev/vda1 rw",
		"30 22 252:16 / " + disk + "/mnt/data rw - btrfs /dev/vdb rw",
	}, "\n")
	e.write(t, e.m.p.Mountinfo, mi)
	lg := &testLog{}
	du, err := e.m.ScanDiskUsage(context.Background(), lg)
	if err != nil {
		t.Fatal(err)
	}
	if len(du.Filesystems) != 2 || du.Filesystems[0].Mount != disk || du.Filesystems[0].Used != 10<<30 {
		t.Fatalf("filesystems: %+v", du.Filesystems)
	}
	fs0 := du.Filesystems[0]
	if fs0.Root.Bytes < 7<<20 || fs0.Root.Bytes > 9<<20 {
		t.Errorf("the disk holds about 7 MB: %d (a mount point or a link was counted)", fs0.Root.Bytes)
	}
	if fs0.Docker == "" {
		t.Error("Docker's folder not marked")
	}
	if len(fs0.TopFiles) == 0 || fs0.TopFiles[0].Path != "var/www/example.com/public/video.mp4" {
		t.Errorf("top files: %+v", fs0.TopFiles)
	}
	for _, f := range fs0.TopFiles {
		if strings.Contains(f.Path, "overlay2") || strings.Contains(f.Path, "bound") || strings.Contains(f.Path, "other-disk") {
			t.Errorf("listed: %s", f.Path)
		}
	}
	last, err := e.m.LastDiskUsage()
	if err != nil || last == nil || len(last.Filesystems) != 2 || last.Filesystems[0].Root.Bytes != fs0.Root.Bytes {
		t.Fatalf("kept: %v %+v", err, last)
	}
	if fi, _ := os.Stat(e.m.p.DiskUsageFile); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := e.m.ScanDiskUsage(ctx, lg); err == nil {
		t.Error("a cancelled scan succeeded")
	}
}

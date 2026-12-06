package system

import (
	"math"
	"strings"
	"testing"
	"time"
)

// A /proc/diskstats of kernel 6.8 (20 fields: discards and flushes at the
// end) mixed with lines of older kernels (14 fields), with the devices a
// VPS or a small server can have, and two broken lines.
const diskstats = `   7       0 loop0 54 0 2116 13 0 0 0 0 0 40 13 0 0 0 0 0 0
   7       1 loop1 1170 0 70402 341 0 0 0 0 0 652 341 0 0 0 0 0 0
 252       0 vda 25103 6891 1683570 7426 197640 120345 6417800 133497 0 177764 145412 0 0 0 0 9721 4488
 252       1 vda1 24823 6891 1672474 7357 197640 120345 6417800 133497 0 177700 140854 0 0 0 0 0 0
 252      15 vda15 133 0 10746 20 1 0 1 0 0 52 20 0 0 0 0 0 0
 253       0 dm-0 900 0 7200 10 400 0 3200 20 0 30 30 0 0 0 0 0 0
   9       0 md0 70 0 560 0 30 0 240 0 0 0 0 0 0 0 0 0 0
 259       0 nvme0n1 1000 10 20000 300 2000 20 40000 500 0 700 800 0 0 0 0 0 0
 259       1 nvme0n1p1 990 10 19900 300 2000 20 40000 500 0 700 800 0 0 0 0 0 0
  11       0 sr0 5 0 40 1 0 0 0 0 0 1 1 0 0 0 0 0 0
   1       0 ram0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0
 251       0 zram0 300 0 2400 1 600 0 4800 1 0 2 2 0 0 0 0 0 0
 179       0 mmcblk0 10 0 80 1 20 0 160 1 0 1 1 0 0 0 0 0 0
 179       1 mmcblk0p1 10 0 80 1 20 0 160 1 0 1 1 0 0 0 0 0 0
 202       0 xvda 7 0 56 0 3 0 24 0 0 0 0
   8       0 sda 100 0 800 5 50 0 400 4 0 9 9
   8      16 sdab 1 0 8 0 2 0 16 0 0 0 0
   8      17 sdab1 1 0 8 0 2 0 16 0 0 0 0
  43       0 nbd0 1 0 8 0 0 0 0 0 0 0 0
   8      32 sdc 1 x 8 0 2 0 16 0 0 0 0
   8      48 sdd 1 0 8
`

func TestParseDiskstatsByName(t *testing.T) {
	got := parseDiskstats(strings.NewReader(diskstats), diskByName)
	want := map[string]DiskCounter{
		"vda":     {Reads: 25103, ReadBytes: 1683570 * 512, Writes: 197640, WriteBytes: 6417800 * 512},
		"nvme0n1": {Reads: 1000, ReadBytes: 20000 * 512, Writes: 2000, WriteBytes: 40000 * 512},
		"mmcblk0": {Reads: 10, ReadBytes: 80 * 512, Writes: 20, WriteBytes: 160 * 512},
		"xvda":    {Reads: 7, ReadBytes: 56 * 512, Writes: 3, WriteBytes: 24 * 512},
		"sda":     {Reads: 100, ReadBytes: 800 * 512, Writes: 50, WriteBytes: 400 * 512},
		"sdab":    {Reads: 1, ReadBytes: 8 * 512, Writes: 2, WriteBytes: 16 * 512},
	}
	if len(got) != len(want) {
		t.Errorf("devices: got %v, want %v", keys(got), keys(want))
	}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s: got %+v, want %+v", name, got[name], w)
		}
	}
}

func keys(m map[string]DiskCounter) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestDiskBySys(t *testing.T) {
	// /sys/block of a server: whole devices only; those with a "device"
	// link are disks.
	sys := map[string]bool{
		"vda": true, "vda/device": true,
		"nvme0n1": true, "nvme0n1/device": true,
		"rbd0": true, "rbd0/device": true, // a Ceph disk: real I/O, an unusual name
		"sr0": true, "sr0/device": true,
		"fd0": true, "fd0/device": true,
		"loop0": true, "dm-0": true, "md0": true, "zram0": true, "nbd0": true, "ram0": true,
	}
	exists := func(p string) bool { return sys[p] }
	for name, want := range map[string]bool{
		"vda": true, "nvme0n1": true, "rbd0": true,
		"vda1": false, "nvme0n1p1": false, // partitions are not in /sys/block
		"sr0": false, "fd0": false, "loop0": false, "dm-0": false, "md0": false, "zram0": false, "nbd0": false, "ram0": false,
		"": false, "../vda": false, "vda/..": false,
	} {
		if got := diskBySys(name, exists); got != want {
			t.Errorf("diskBySys(%q) = %v, want %v", name, got, want)
		}
	}
	got := parseDiskstats(strings.NewReader(diskstats), func(n string) bool { return diskBySys(n, exists) })
	if len(got) != 2 || got["vda"].Reads != 25103 || got["nvme0n1"].Writes != 2000 {
		t.Errorf("with /sys/block: %+v", got)
	}
}

func TestDiskRate(t *testing.T) {
	prev := map[string]DiskCounter{
		"vda": {Reads: 100, Writes: 200, ReadBytes: 1 << 20, WriteBytes: 2 << 20},
		"vdb": {Reads: 50, Writes: 50, ReadBytes: 4096, WriteBytes: 4096},
		"old": {Reads: 9, Writes: 9, ReadBytes: 9, WriteBytes: 9},
	}
	cur := map[string]DiskCounter{
		"vda": {Reads: 160, Writes: 320, ReadBytes: 1<<20 + 60*4096, WriteBytes: 2<<20 + 120*1<<20},
		"vdb": {Reads: 10, Writes: 10, ReadBytes: 0, WriteBytes: 0}, // went down: counts as zero
		"new": {Reads: 1e6, Writes: 1e6, ReadBytes: 1e12, WriteBytes: 1e12},
	}
	rd, wr, rio, wio := DiskRate(prev, cur, time.Minute)
	if rd != 4096 || wr != 2<<20 || rio != 1 || wio != 2 {
		t.Errorf("rate: %v %v %v %v", rd, wr, rio, wio)
	}
	if a, b, c, d := DiskRate(prev, cur, 0); a+b+c+d != 0 {
		t.Error("no time passed: not zero")
	}
}

func TestCPUBusy(t *testing.T) {
	// user nice system idle iowait irq softirq steal guest guest_nice
	a, err := parseCPUTimes("cpu  1000 0 500 8000 500 0 0 0 0 0")
	if err != nil {
		t.Fatal(err)
	}
	if a.Idle != 8000 || a.IOWait != 500 || a.Total != 10000 {
		t.Fatalf("%+v", a)
	}
	b, _ := parseCPUTimes("cpu  1600 0 700 8600 1100 0 0 0 0 0")
	busy, iowait, ok := CPUBusy(a, b)
	if !ok || math.Abs(busy-40) > 1e-9 || math.Abs(iowait-30) > 1e-9 {
		t.Errorf("busy %v iowait %v ok %v", busy, iowait, ok)
	}
	if _, _, ok := CPUBusy(b, a); ok {
		t.Error("counters went back: ok")
	}
	// A kernel without the iowait field (very old) still parses.
	if c, err := parseCPUTimes("cpu 1 2 3 4"); err != nil || c.IOWait != 0 || c.Idle != 4 {
		t.Errorf("4 fields: %+v %v", c, err)
	}
	if _, err := parseCPUTimes("intr 1 2 3"); err == nil {
		t.Error("not a cpu line: accepted")
	}
}

package system

import (
	"bufio"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DiskCounter holds a block device's I/O counters since boot: the read and
// write requests completed, and the bytes they moved.
type DiskCounter struct {
	Reads, Writes         uint64
	ReadBytes, WriteBytes uint64
}

// sectorSize is the unit of the sector counts in /proc/diskstats: always
// 512 bytes, whatever the device's own sector size.
const sectorSize = 512

// parseDiskstats reads /proc/diskstats, one line per device: "major minor
// name" then reads completed, reads merged, sectors read, ms reading,
// writes completed, writes merged, sectors written, … (newer kernels add
// discard and flush fields at the end). Only the devices keep accepts are
// returned.
func parseDiskstats(r io.Reader, keep func(name string) bool) map[string]DiskCounter {
	out := map[string]DiskCounter{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 10 || !keep(f[2]) {
			continue
		}
		var v [7]uint64
		ok := true
		for i := range v {
			n, err := strconv.ParseUint(f[3+i], 10, 64)
			if err != nil {
				ok = false
				break
			}
			v[i] = n
		}
		if !ok {
			continue
		}
		out[f[2]] = DiskCounter{Reads: v[0], ReadBytes: v[2] * sectorSize, Writes: v[4], WriteBytes: v[6] * sectorSize}
	}
	return out
}

// Device names, for when /sys/block can't be read: the whole disks of the
// usual drivers (SCSI/SATA, virtio, Xen, IDE, NVMe, SD/eMMC). Partitions
// (sda1, nvme0n1p1, mmcblk0p1) and the layers on top of disks (dm-0 for LVM
// and LUKS, md0 for software RAID) are left out, so each byte is counted
// once, at the disk; so are loop, ram, zram, nbd, optical and floppy
// devices, which are not disks of their own.
var wholeDiskRe = regexp.MustCompile(`^(?:(?:s|v|xv|h)d[a-z]+|nvme[0-9]+n[0-9]+|mmcblk[0-9]+)$`)

func diskByName(name string) bool { return wholeDiskRe.MatchString(name) }

// diskBySys decides from /sys/block, which lists whole devices only (no
// partitions); exists reports whether a path under /sys/block exists. A
// device with a "device" link is backed by hardware or a hypervisor's
// disk; loop, ram, zram, nbd, dm-* and md* have none. Optical (sr*) and
// floppy (fd*) drives have one but are not disks.
func diskBySys(name string, exists func(path string) bool) bool {
	if name == "" || strings.ContainsAny(name, "/.") || strings.HasPrefix(name, "sr") || strings.HasPrefix(name, "fd") {
		return false
	}
	return exists(name) && exists(name+"/device")
}

// DiskRate turns two readings of DiskCounters into bytes per second read
// and written and requests per second (IOPS) read and written. Only devices
// present in both count, and a counter that went down (a device was
// replaced, or a 32-bit counter wrapped) counts as zero, so a change of
// devices never shows as a spike.
func DiskRate(prev, cur map[string]DiskCounter, elapsed time.Duration) (rd, wr, rio, wio float64) {
	sec := elapsed.Seconds()
	if sec <= 0 {
		return 0, 0, 0, 0
	}
	diff := func(a, b uint64) float64 {
		if b >= a {
			return float64(b - a)
		}
		return 0
	}
	for name, c := range cur {
		p, ok := prev[name]
		if !ok {
			continue
		}
		rd += diff(p.ReadBytes, c.ReadBytes)
		wr += diff(p.WriteBytes, c.WriteBytes)
		rio += diff(p.Reads, c.Reads)
		wio += diff(p.Writes, c.Writes)
	}
	return rd / sec, wr / sec, rio / sec, wio / sec
}

// CPUTimes are the aggregate CPU counters of /proc/stat, in clock ticks.
type CPUTimes struct {
	Idle   uint64 // idle, without I/O wait
	IOWait uint64
	Total  uint64
}

// parseCPUTimes reads the aggregate "cpu" line of /proc/stat.
func parseCPUTimes(line string) (CPUTimes, error) {
	idle, total, err := parseCPULine(line)
	if err != nil {
		return CPUTimes{}, err
	}
	f := strings.Fields(line)
	var iowait uint64
	if len(f) > 5 {
		iowait, _ = strconv.ParseUint(f[5], 10, 64)
	}
	if iowait > idle {
		iowait = idle
	}
	return CPUTimes{Idle: idle - iowait, IOWait: iowait, Total: total}, nil
}

// CPUBusy returns, between two readings, the CPU in use and the time the
// CPUs waited for the disk with nothing else to do, in percent of the
// time; ok is false when no time passed.
func CPUBusy(prev, cur CPUTimes) (busy, iowait float64, ok bool) {
	if cur.Total <= prev.Total {
		return 0, 0, false
	}
	dt := float64(cur.Total - prev.Total)
	var di, dw float64
	if cur.Idle >= prev.Idle {
		di = float64(cur.Idle - prev.Idle)
	}
	if cur.IOWait >= prev.IOWait {
		dw = float64(cur.IOWait - prev.IOWait)
	}
	if di+dw > dt {
		di, dw = min(di, dt), min(dw, dt-min(di, dt))
	}
	return (dt - di - dw) / dt * 100, dw / dt * 100, true
}

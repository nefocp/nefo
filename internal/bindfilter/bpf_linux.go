//go:build linux

package bindfilter

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The bpf(2) commands the filter uses, with their attributes laid out as
// in union bpf_attr (include/uapi/linux/bpf.h). Each passes only the
// fields it needs, which every kernel since 4.17 (the bind hooks) reads.

type progLoadAttr struct {
	progType           uint32
	insnCnt            uint32
	insns              uint64
	license            uint64
	logLevel           uint32
	logSize            uint32
	logBuf             uint64
	kernVersion        uint32
	progFlags          uint32
	progName           [16]byte
	progIfindex        uint32
	expectedAttachType uint32
}

type objAttr struct {
	pathname  uint64
	bpfFd     uint32
	fileFlags uint32
}

type attachAttr struct {
	targetFd    uint32
	attachBpfFd uint32
	attachType  uint32
	attachFlags uint32
}

type queryAttr struct {
	targetFd    uint32
	attachType  uint32
	queryFlags  uint32
	attachFlags uint32
	progIDs     uint64
	progCnt     uint32
	_           uint32
}

type infoAttr struct {
	bpfFd   uint32
	infoLen uint32
	info    uint64
}

type getIDAttr struct {
	id        uint32
	nextID    uint32
	openFlags uint32
}

const (
	bpfFAllowMulti     = 1 << 1 // BPF_F_ALLOW_MULTI
	bpfFQueryEffective = 1 << 0 // BPF_F_QUERY_EFFECTIVE
	bpfObjGetInfoByFd  = 15     // BPF_OBJ_GET_INFO_BY_FD
)

func bpf(cmd int, attr unsafe.Pointer, size uintptr) (int, error) {
	r, _, errno := unix.Syscall(unix.SYS_BPF, uintptr(cmd), uintptr(attr), size)
	if errno != 0 {
		return -1, errno
	}
	return int(r), nil
}

func attachType(family int) uint32 {
	if family == 6 {
		return unix.BPF_CGROUP_INET6_BIND
	}
	return unix.BPF_CGROUP_INET4_BIND
}

// load loads the program for family and ports into the kernel and returns
// its file descriptor.
func load(family int, ports []int) (int, error) {
	code := encode(program(ports))
	license := []byte("GPL\x00")
	logBuf := make([]byte, 4096)
	attr := progLoadAttr{
		progType:           unix.BPF_PROG_TYPE_CGROUP_SOCK_ADDR,
		insnCnt:            uint32(len(code) / 8),
		insns:              uint64(uintptr(unsafe.Pointer(&code[0]))),
		license:            uint64(uintptr(unsafe.Pointer(&license[0]))),
		logLevel:           1,
		logSize:            uint32(len(logBuf)),
		logBuf:             uint64(uintptr(unsafe.Pointer(&logBuf[0]))),
		expectedAttachType: attachType(family),
	}
	copy(attr.progName[:], progName)
	fd, err := bpf(unix.BPF_PROG_LOAD, unsafe.Pointer(&attr), unsafe.Sizeof(attr))
	runtime.KeepAlive(code)
	runtime.KeepAlive(license)
	runtime.KeepAlive(logBuf)
	if err != nil {
		msg := string(logBuf[:max(0, slices.Index(logBuf, 0))])
		if msg != "" {
			return -1, fmt.Errorf("load the bind filter: %w (%s)", err, msg)
		}
		return -1, fmt.Errorf("load the bind filter: %w", err)
	}
	return fd, nil
}

func pathAttr(path string, fd int) (objAttr, []byte) {
	p := append([]byte(path), 0)
	return objAttr{pathname: uint64(uintptr(unsafe.Pointer(&p[0]))), bpfFd: uint32(fd)}, p
}

// pinFile pins a loaded program at path.
func pinFile(fd int, path string) error {
	attr, p := pathAttr(path, fd)
	_, err := bpf(unix.BPF_OBJ_PIN, unsafe.Pointer(&attr), unsafe.Sizeof(attr))
	runtime.KeepAlive(p)
	return err
}

// getPinned opens a pinned program.
func getPinned(path string) (int, error) {
	attr, p := pathAttr(path, 0)
	fd, err := bpf(unix.BPF_OBJ_GET, unsafe.Pointer(&attr), unsafe.Sizeof(attr))
	runtime.KeepAlive(p)
	return fd, err
}

// progInfo returns the kernel's ID of a loaded program and its name.
func progInfo(fd int) (uint32, string, error) {
	// struct bpf_prog_info: type and id (u32 each) first, the name
	// (char[16]) at offset 64 (kernel 4.15 and later).
	var info [96]byte
	attr := infoAttr{bpfFd: uint32(fd), infoLen: uint32(len(info)), info: uint64(uintptr(unsafe.Pointer(&info[0])))}
	_, err := bpf(bpfObjGetInfoByFd, unsafe.Pointer(&attr), unsafe.Sizeof(attr))
	runtime.KeepAlive(&info)
	if err != nil {
		return 0, "", err
	}
	name := info[64:80]
	if i := slices.Index(name, 0); i >= 0 {
		name = name[:i]
	}
	return *(*uint32)(unsafe.Pointer(&info[4])), string(name), nil
}

func progID(fd int) (uint32, error) {
	id, _, err := progInfo(fd)
	return id, err
}

// progByID opens a loaded program by its ID.
func progByID(id uint32) (int, error) {
	attr := getIDAttr{id: id}
	return bpf(unix.BPF_PROG_GET_FD_BY_ID, unsafe.Pointer(&attr), unsafe.Sizeof(attr))
}

// ours reports whether the program with this ID is one of the panel's
// filters (by its name: loading a program takes root).
func ours(id uint32) bool {
	fd, err := progByID(id)
	if err != nil {
		return false
	}
	defer syscall.Close(fd)
	_, name, err := progInfo(fd)
	return err == nil && name == progName
}

// Ensure pins the programs that allow ports (none: refuse all), for IPv4
// and IPv6, unless they are pinned already.
func Ensure(ports []int) error {
	if len(normalize(ports)) > MaxPorts {
		return fmt.Errorf("at most %d ports", MaxPorts)
	}
	if err := ensureDir(); err != nil {
		return err
	}
	for _, family := range []int{4, 6} {
		if err := ensureOne(family, ports); err != nil {
			return err
		}
	}
	return nil
}

func ensureDir() error {
	if err := checkBPFFS(filepath.Dir(PinDir)); err != nil {
		return err
	}
	if err := os.Mkdir(PinDir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}

// checkBPFFS reports ErrNoBPFFS when dir is missing or is not a BPF file
// system; another error is left for pinning to report.
func checkBPFFS(dir string) error {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return fmt.Errorf("%s is missing: %w", dir, ErrNoBPFFS)
		}
		return nil
	}
	if uint32(st.Type) != uint32(unix.BPF_FS_MAGIC) {
		return fmt.Errorf("%s: %w", dir, ErrNoBPFFS)
	}
	return nil
}

func ensureOne(family int, ports []int) error {
	path := PinPath(family, ports)
	if fd, err := getPinned(path); err == nil {
		syscall.Close(fd)
		return nil
	}
	fd, err := load(family, ports)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	if err := pinFile(fd, path); err != nil && !errors.Is(err, syscall.EEXIST) {
		return fmt.Errorf("pin the bind filter at %s: %w", path, err)
	}
	return nil
}

// oldPinRe matches the pins of other versions of the filter.
var oldPinRe = regexp.MustCompile(`^v[0-9]+-bind[46]-`)

// Prune unpins the panel's programs that keep does not list (by file
// name). A unit running with one keeps it until it stops: the attachment
// holds the program, not the pin.
func Prune(keep map[string]bool) {
	entries, _ := os.ReadDir(PinDir)
	for _, e := range entries {
		if !keep[e.Name()] && oldPinRe.MatchString(e.Name()) {
			os.Remove(filepath.Join(PinDir, e.Name()))
		}
	}
}

// cgroupDir is the folder of a unit's control group, from its
// ControlGroup property ("/system.slice/php8.3-fpm.service").
func cgroupDir(controlGroup string) string {
	return filepath.Join("/sys/fs/cgroup", filepath.Clean("/"+controlGroup))
}

// attachedIDs lists the programs attached to a control group for a bind
// hook: directly, or also those inherited from its parents (effective).
func attachedIDs(dir string, family int, effective bool) ([]uint32, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	ids := make([]uint32, 64)
	attr := queryAttr{targetFd: uint32(f.Fd()), attachType: attachType(family),
		progIDs: uint64(uintptr(unsafe.Pointer(&ids[0]))), progCnt: uint32(len(ids))}
	if effective {
		attr.queryFlags = bpfFQueryEffective
	}
	_, err = bpf(unix.BPF_PROG_QUERY, unsafe.Pointer(&attr), unsafe.Sizeof(attr))
	runtime.KeepAlive(ids)
	if err != nil {
		return nil, err
	}
	return ids[:min(int(attr.progCnt), len(ids))], nil
}

// Attached reports whether a filter of the panel applies to a unit's
// control group (attached to it or to a parent), for both IP families.
func Attached(controlGroup string) (bool, error) {
	for _, family := range []int{4, 6} {
		ids, err := attachedIDs(cgroupDir(controlGroup), family, true)
		if err != nil {
			return false, err
		}
		if !slices.ContainsFunc(ids, ours) {
			return false, nil
		}
	}
	return true, nil
}

// AttachNow attaches the filter allowing ports to a running unit's control
// group, next to what systemd attached (BPF_F_ALLOW_MULTI). systemd
// attaches the pinned program itself when the unit starts; this covers
// the processes of a unit that was already running when its unit file got
// the filter, without restarting it. The attachment ends with the control
// group, when the unit stops. A family that has the same program attached
// already is left alone. Then it detaches the panel's other filters from
// the control group: the ports of a unit that systemd restarts by itself
// (Restart=always) may have changed, and its control group stays, with the
// old filter, which would refuse the new port.
func AttachNow(controlGroup string, ports []int) error {
	dir := cgroupDir(controlGroup)
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	for _, family := range []int{4, 6} {
		pfd, err := getPinned(PinPath(family, ports))
		if err != nil {
			return fmt.Errorf("the bind filter is not pinned: %w", err)
		}
		id, err := progID(pfd)
		if err != nil {
			syscall.Close(pfd)
			return err
		}
		ids, err := attachedIDs(dir, family, false)
		if err != nil {
			syscall.Close(pfd)
			return err
		}
		if !slices.Contains(ids, id) {
			attr := attachAttr{targetFd: uint32(f.Fd()), attachBpfFd: uint32(pfd), attachType: attachType(family), attachFlags: bpfFAllowMulti}
			_, err = bpf(unix.BPF_PROG_ATTACH, unsafe.Pointer(&attr), unsafe.Sizeof(attr))
		}
		syscall.Close(pfd)
		if err != nil {
			return fmt.Errorf("attach the bind filter to %s: %w", controlGroup, err)
		}
		for _, other := range ids {
			if other != id && ours(other) {
				if err := detach(f, family, other); err != nil {
					return fmt.Errorf("detach an old bind filter from %s: %w", controlGroup, err)
				}
			}
		}
	}
	return nil
}

// detach takes a program off a control group's bind hook.
func detach(cg *os.File, family int, id uint32) error {
	fd, err := progByID(id)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	attr := attachAttr{targetFd: uint32(cg.Fd()), attachBpfFd: uint32(fd), attachType: attachType(family)}
	_, err = bpf(unix.BPF_PROG_DETACH, unsafe.Pointer(&attr), unsafe.Sizeof(attr))
	return err
}

// cgroup2 reports whether /sys/fs/cgroup is the unified hierarchy, which
// systemd needs to attach BPF programs to units.
func cgroup2() bool {
	var st unix.Statfs_t
	return unix.Statfs("/sys/fs/cgroup", &st) == nil && st.Type == unix.CGROUP2_SUPER_MAGIC
}

// ownCgroup is the calling process's control group in the unified
// hierarchy ("0::/system.slice/php8.3-fpm.service" in /proc/self/cgroup).
func ownCgroup() (string, error) {
	b, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(b), "\n") {
		if cg, ok := strings.CutPrefix(line, "0::"); ok && strings.HasPrefix(cg, "/") {
			// A unit that delegates its control group runs its ExecStartPre
			// in a ".control" group below it.
			return strings.TrimSuffix(cg, "/.control"), nil
		}
	}
	return "", errors.New("not in a cgroup v2 control group")
}

// AttachSelf is "nefo bindfilter attach [ports]", a unit's ExecStartPre:
// it attaches the filter allowing ports to the control group it runs in,
// which is the unit's, before the unit's own program starts.
func AttachSelf(ports []int) error {
	cg, err := ownCgroup()
	if err != nil {
		return err
	}
	if cg == "/" {
		return errors.New("refusing to filter the root control group")
	}
	if err := Ensure(ports); err != nil {
		return err
	}
	return AttachNow(cg, ports)
}

// AttachParent is "nefo bindfilter attach-slice", the ExecStart of a
// oneshot unit that stays active in a slice of its own: it attaches the
// filter that allows no port to that slice's control group, so every unit
// started in the slice afterwards has it from its first instruction,
// without a step of its own (cron jobs every few seconds: a run must not
// start the panel's binary each time). The slice keeps it as long as the
// slice is active, which the unit makes sure of. Only a slice below
// system.slice is accepted.
func AttachParent() error {
	cg, err := ownCgroup()
	if err != nil {
		return err
	}
	parent, err := sliceOf(cg)
	if err != nil {
		return err
	}
	if err := Ensure(nil); err != nil {
		return err
	}
	return AttachNow(parent, nil)
}

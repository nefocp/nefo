package files

import (
	"path"
	"strconv"
	"strings"
)

// Mount points, from /proc/self/mountinfo: the disk usage scan (systools)
// and folder sizes leave out what is mounted inside the folder they
// measure, so a bind mount on the same disk is not counted twice.

// Mountinfo is where the kernel lists this process's mounts.
const Mountinfo = "/proc/self/mountinfo"

// Mount is a line of /proc/self/mountinfo.
type Mount struct {
	Device string // major:minor
	Root   string // the folder of the file system that is mounted ("/" unless a bind mount)
	Point  string // where it is mounted
	FSType string
	Source string
}

// ParseMountinfo reads the lines of /proc/self/mountinfo.
func ParseMountinfo(b []byte) []Mount {
	var out []Mount
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		sep := -1
		for i := 6; i < len(f); i++ {
			if f[i] == "-" {
				sep = i
				break
			}
		}
		if len(f) < 5 || sep < 0 || sep+2 >= len(f) {
			continue
		}
		out = append(out, Mount{Device: f[2], Root: unescapeMount(f[3]), Point: unescapeMount(f[4]),
			FSType: f[sep+1], Source: unescapeMount(f[sep+2])})
	}
	return out
}

// unescapeMount decodes the octal escapes of mountinfo (\040 is a space).
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+4 <= len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// MountsBelow returns the mount points strictly below dir, relative to it.
func MountsBelow(dir string, all []Mount) map[string]bool {
	skip := map[string]bool{}
	for _, e := range all {
		if rel, ok := PathBelow(dir, e.Point); ok {
			skip[rel] = true
		}
	}
	return skip
}

// PathBelow returns p relative to dir when p is strictly below dir.
func PathBelow(dir, p string) (string, bool) {
	dir, p = path.Clean(dir), path.Clean(p)
	if dir == "/" {
		return strings.TrimPrefix(p, "/"), p != "/"
	}
	if rel, ok := strings.CutPrefix(p, dir+"/"); ok {
		return rel, true
	}
	return "", false
}

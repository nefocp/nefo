package update

import (
	"fmt"
	"strconv"
	"strings"
)

// NotNewerError is Apply's refusal of a release that is not newer than the
// running version.
type NotNewerError struct{ Latest, Current string }

func (e *NotNewerError) Error() string {
	return fmt.Sprintf("the release %s is not newer than this version (%s): not installed", e.Latest, e.Current)
}

// checksumOf returns the SHA-256 that checksums.txt (the output of
// sha256sum) lists for name, or "".
func checksumOf(sums, name string) string {
	want := ""
	for _, line := range strings.Split(sums, "\n") {
		if f := strings.Fields(line); len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			want = f[0]
		}
	}
	return want
}

// semver is a version such as 1.2.3 or v1.2.3-rc.1 (build metadata after
// "+" is ignored).
type semver struct {
	num [3]int
	pre []string
}

func parseSemver(v string) (semver, bool) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	v, _, _ = strings.Cut(v, "+")
	core, pre, hasPre := strings.Cut(v, "-")
	parts := strings.Split(core, ".")
	var s semver
	if len(parts) != 3 {
		return s, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || p == "" || (len(p) > 1 && p[0] == '0') {
			return s, false
		}
		s.num[i] = n
	}
	if hasPre {
		if pre == "" {
			return s, false
		}
		s.pre = strings.Split(pre, ".")
	}
	return s, true
}

// compare orders versions as Semantic Versioning does: 1.2.3-rc.1 < 1.2.3.
func (a semver) compare(b semver) int {
	for i := range a.num {
		if a.num[i] != b.num[i] {
			if a.num[i] < b.num[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(a.pre) == 0 && len(b.pre) == 0:
		return 0
	case len(a.pre) == 0:
		return 1
	case len(b.pre) == 0:
		return -1
	}
	for i := 0; i < len(a.pre) && i < len(b.pre); i++ {
		x, y := a.pre[i], b.pre[i]
		xn, xerr := strconv.Atoi(x)
		yn, yerr := strconv.Atoi(y)
		switch {
		case xerr == nil && yerr == nil:
			if xn != yn {
				if xn < yn {
					return -1
				}
				return 1
			}
		case xerr == nil: // numeric identifiers come first
			return -1
		case yerr == nil:
			return 1
		case x != y:
			if x < y {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(a.pre) < len(b.pre):
		return -1
	case len(a.pre) > len(b.pre):
		return 1
	}
	return 0
}

// Newer reports whether release is newer than current. known is false when
// current is not a release version (a development build is "dev" or a
// commit): then any release counts as an update. A release whose version
// is not one is never newer.
func Newer(release, current string) (newer, known bool) {
	c, ok := parseSemver(current)
	if !ok {
		return false, false
	}
	r, ok := parseSemver(release)
	if !ok {
		return false, true
	}
	return r.compare(c) > 0, true
}

package bindfilter

import (
	"context"
	"errors"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/run"
)

// minSystemd is the oldest systemd the filter is tested with (Ubuntu
// 22.04); the distributions Nefo supports all have it or newer.
const minSystemd = 249

// Probe finds out whether the filter works on this server. It pins the
// programs, then runs "<exe> bindfilter probe attach" twice, which
// attaches the filter to its own control group and tries to bind ports:
// in a transient service, as the units do (Working), and in a scope, as
// UserCommand does (Scopes). Nothing is left behind but the pinned
// programs; it takes a fraction of a second.
func Probe(ctx context.Context, r run.Runner, exe string) Status {
	s := Status{CheckedAt: time.Now().UTC()}
	if runtime.GOOS != "linux" || !exists("/run/systemd/system") {
		s.Reason = ReasonSystemd
		return s
	}
	out, err := r.Output(ctx, "systemctl", "--version")
	if v := systemdVersion(out); err != nil || v < minSystemd {
		s.Reason, s.Detail = ReasonSystemd, strings.TrimSpace(firstLine(out))
		return s
	}
	if !cgroup2() {
		s.Reason = ReasonCgroup
		return s
	}
	if err := Ensure(nil); err != nil {
		s.Reason, s.Detail = ReasonBPF, err.Error()
		if errors.Is(err, ErrNoBPFFS) {
			s.Reason = ReasonBPFFS
		}
		return s
	}
	out, err = r.Output(ctx, "systemd-run", "--wait", "--pipe", "--quiet", "--collect",
		"--description=Nefo: test of the bind filter", exe, "bindfilter", "probe", "attach")
	if s.Reason, s.Detail = probeResult(out, err); s.Reason != "" {
		return s
	}
	s.Working = true
	out, err = r.Output(ctx, "systemd-run", append(ScopeArgs(), exe, "bindfilter", "probe", "attach")...)
	reason, detail := probeResult(out, err)
	s.Scopes = reason == ""
	if !s.Scopes {
		s.Detail = "scope: " + reason + ": " + detail
	}
	return s
}

// probeResult reads what "bindfilter probe" printed: "" when the filter
// refused every bind.
func probeResult(out string, err error) (reason, detail string) {
	result := strings.TrimSpace(lastLine(out))
	switch {
	case result == "blocked":
		return "", ""
	case strings.HasPrefix(result, "open"):
		return ReasonIgnored, result
	case strings.HasPrefix(result, "error: "):
		return ReasonBPF, strings.TrimPrefix(result, "error: ")
	}
	detail = strings.TrimSpace(run.Tail(out, 3))
	if detail == "" && err != nil {
		detail = err.Error()
	}
	return ReasonProbe, detail
}

var systemdRe = regexp.MustCompile(`^systemd ([0-9]+)`)

// systemdVersion reads "systemctl --version" ("systemd 255 (255.4-1…)").
func systemdVersion(out string) int {
	m := systemdRe.FindStringSubmatch(strings.TrimSpace(out))
	if m == nil {
		return 0
	}
	v, _ := strconv.Atoi(m[1])
	return v
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(s, "\n")
	return l
}

func lastLine(s string) string {
	s = strings.TrimRight(s, "\n")
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

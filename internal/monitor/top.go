package monitor

// The busiest processes, named in CPU and memory alerts.

import (
	"context"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/procs"
)

// TopSource lists the processes sorted by "cpu" or "mem", busiest first
// (procs.Manager.List: one ps, and the CPU time of each process measured
// over half a second).
type TopSource func(ctx context.Context, sortBy string) ([]procs.Process, int, error)

// SetTopSource gives the monitor the process list for its alerts.
func (m *Monitor) SetTopSource(src TopSource) { m.top = src }

const (
	topCount   = 5
	topTimeout = 10 * time.Second
	topName    = 40 // characters of a process's name
)

// topText lists the busiest processes for the alert key "cpu" or "mem",
// or returns "" for other alerts and when the list can't be read.
func (m *Monitor) topText(ctx context.Context, key string) string {
	if m.top == nil || (key != "cpu" && key != "mem") {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, topTimeout)
	defer cancel()
	list, _, err := m.top(ctx, key)
	if err != nil {
		m.log.Warn("list the busiest processes for an alert", "err", err)
		return ""
	}
	return formatTop(list, key)
}

// formatTop writes the first topCount processes, one per line: the
// program's name (never its arguments, which can hold passwords), the user,
// the PID and the CPU (in percent of one core) or the memory.
func formatTop(list []procs.Process, by string) string {
	if len(list) == 0 {
		return ""
	}
	var b strings.Builder
	if by == "mem" {
		b.WriteString("Top processes by memory:")
	} else {
		b.WriteString("Top processes by CPU:")
	}
	for i, p := range list {
		if i == topCount {
			break
		}
		var v string
		if by == "mem" {
			v = fmt.Sprintf("%.0f MB, %.0f%%", p.RSSMB, p.Mem)
		} else {
			v = fmt.Sprintf("%.0f%% CPU", p.CPU)
		}
		fmt.Fprintf(&b, "\n- %s (%s, PID %d): %s", programName(p), oneLine(p.User, 32), p.PID, v)
	}
	return b.String()
}

// programName is the name of a process's program: the last part of the
// first word of its command line ("php-fpm: pool shop" gives "php-fpm",
// "/usr/sbin/mysqld --user=mysql" gives "mysqld"), or a kernel thread's
// name in brackets. Anyone can name their process anything, so it is one
// line of printable characters, cut to topName characters.
func programName(p procs.Process) string {
	cmd := strings.TrimSpace(p.Command)
	if p.Kernel {
		return oneLine(cmd, topName)
	}
	first, _, _ := strings.Cut(cmd, " ")
	name := strings.TrimSuffix(path.Base(first), ":")
	if name == "" || name == "." || name == "/" {
		name = "?"
	}
	return oneLine(name, topName)
}

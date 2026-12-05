package hosting

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// "systemctl reload nginx" only sends a signal: for a short while after it
// returns, the old worker processes still answer with the old configuration.
// A request made at once, such as the domain check before a certificate
// order, would then miss a site that was just created. So after a reload the
// panel waits until new workers run and no old worker accepts requests.

const (
	workerTitle       = "nginx: worker process"
	workerShutdownTag = "is shutting down"
)

// activeNginxWorkers returns the PIDs of Nginx workers that accept requests.
// Workers that are draining after a reload rename themselves "… is shutting
// down" and are left out.
func activeNginxWorkers() map[int]bool {
	pids := map[int]bool{}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return pids
	}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		cmd, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err != nil {
			continue
		}
		if bytes.HasPrefix(cmd, []byte(workerTitle)) && !bytes.Contains(cmd, []byte(workerShutdownTag)) {
			pids[pid] = true
		}
	}
	return pids
}

// A reload has taken effect once new workers accept connections: the web
// server read the new configuration and opened its listeners. When it
// cannot (a listener whose address is taken: "nginx -t" does not notice, as
// it ignores addresses in use), Nginx and OpenLiteSpeed keep the old
// workers and only log the error, and Apache stops. So no new worker means
// the reload failed, and the websites still run on the old configuration
// (or not at all), whatever "systemctl reload" said. Old workers that are
// slow to stop accepting connections only delay the new configuration.

// reloadTimes are how long a reload may take: settle for the old workers
// to stop accepting connections once new ones do, limit for new workers to
// start (the main process may take seconds to read a large configuration).
var reloadTimes = struct{ settle, limit time.Duration }{5 * time.Second, 30 * time.Second}

// workerDiff compares the workers that accept connections now with those
// that did before a reload.
func workerDiff(before, now map[int]bool) (fresh, stale bool) {
	for pid := range now {
		if before[pid] {
			stale = true
		} else {
			fresh = true
		}
	}
	return fresh, stale
}

// awaitReload polls check until new workers accept connections and no old
// one does, or settle has passed since new ones do, or limit has passed
// without any, or failed (checked a few times a second; nil if the server
// cannot tell) reports that the reload was given up. fresh is false when
// the reload did not take effect.
func awaitReload(check func() (fresh, stale bool), failed func() bool, settle, limit time.Duration) (fresh, stale bool) {
	start := time.Now()
	var freshSince, failCheck time.Time
	for {
		fresh, stale = check()
		now := time.Now()
		switch {
		case fresh && !stale:
			return
		case fresh:
			if freshSince.IsZero() {
				freshSince = now
			}
			if now.Sub(freshSince) >= settle || now.Sub(start) >= settle+limit {
				return
			}
		default:
			freshSince = time.Time{}
			if now.Sub(start) >= limit {
				return
			}
			if failed != nil && now.Sub(failCheck) >= 250*time.Millisecond {
				failCheck = now
				if failed() {
					time.Sleep(50 * time.Millisecond) // a last look
					return check()
				}
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// logMark is the size of a log before a reload, to read what the reload
// added to it (logSince).
func logMark(path string) int64 {
	fi, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return fi.Size()
}

// logSince returns the lines added to a log after mark that contain one of
// the words (at most the last 5), starting over if the log was rotated.
func logSince(path string, mark int64, words ...string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.Size() < mark {
		mark = 0
	}
	if _, err := f.Seek(mark, io.SeekStart); err != nil {
		return nil
	}
	b, _ := io.ReadAll(io.LimitReader(f, 1<<20))
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		for _, w := range words {
			if strings.Contains(line, w) {
				out = append(out, strings.TrimSpace(line))
				break
			}
		}
	}
	if len(out) > 5 {
		out = out[len(out)-5:]
	}
	return out
}

// waitForFile waits until path exists, for at most timeout.
func waitForFile(path string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fileExists(path) {
			return true
		}
		time.Sleep(25 * time.Millisecond)
	}
	return false
}

package api

import (
	"context"
	"net/http"
	"time"

	"github.com/nefocp/nefo/internal/jobs"
)

// The System page's disk usage view: the local file systems now, and the
// last scan of where their space goes (systools/diskusage.go). A scan is a
// job the administrator starts and can stop.

const diskUsageKind = "disk_usage"

// handleDiskUsage answers GET /api/system/disk-usage with the file systems
// and the last scan (null before the first).
func (s *Server) handleDiskUsage(w http.ResponseWriter, r *http.Request, a *authed) {
	fss, err := s.systools.DiskFilesystems()
	if err != nil {
		s.opError(w, r, err)
		return
	}
	last, err := s.systools.LastDiskUsage()
	if err != nil {
		s.log.Warn("disk usage: the last scan", "err", err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"filesystems": fss, "scan": last})
}

// handleDiskUsageScan answers POST /api/system/disk-usage: a new scan, as a
// job aside. It only reads, at the lowest priorities, so it neither waits
// for the other jobs nor holds them up (scheduled backups, deploys); one
// scan runs at a time.
func (s *Server) handleDiskUsageScan(w http.ResponseWriter, r *http.Request, a *authed) {
	if !s.systemSupported(w, r) {
		return
	}
	job, err := s.jobs.StartAside(diskUsageKind, "", 15*time.Minute, func(ctx context.Context, j *jobs.Job) error {
		_, err := s.systools.ScanDiskUsage(ctx, j)
		if ctx.Err() == context.Canceled {
			j.Logf("Stopped.")
		}
		return err
	})
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job.Snapshot())
}

// handleDiskUsageStop answers POST /api/system/disk-usage/stop {"id": job}:
// the scan stops, and the last finished one stays.
func (s *Server) handleDiskUsageStop(w http.ResponseWriter, r *http.Request, a *authed) {
	var req struct {
		ID string `json:"id"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	stopped := false
	if j, ok := s.jobs.Get(req.ID); ok && j.Snapshot().Kind == diskUsageKind {
		stopped = s.jobs.Cancel(req.ID)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"stopped": stopped})
}

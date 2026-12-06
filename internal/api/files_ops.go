package api

import (
	"context"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/appstore"
	"github.com/nefocp/nefo/internal/files"
	"github.com/nefocp/nefo/internal/jobs"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
)

// File manager operations on several items (copy, move, owner), folder
// sizes, fixing a website's ownership and permissions, and the preview of
// images and media.

// handleFolderSize answers GET /api/files/size?path=: the space a folder
// and each of its sub-folders take (files.Manager.Size: limits, one at a
// time, the lowest priorities).
func (s *Server) handleFolderSize(w http.ResponseWriter, r *http.Request, a *authed) {
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Minute))
	res, err := s.files.Size(r.Context(), r.URL.Query().Get("path"))
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handlePaste answers POST /api/files/paste {"paths": [...], "dest": "/folder",
// "move": false, "conflict": "skip|replace|rename"}: a copy or a move, as a job.
func (s *Server) handlePaste(w http.ResponseWriter, r *http.Request, a *authed) {
	var req struct {
		Paths    []string `json:"paths"`
		Dest     string   `json:"dest"`
		Move     bool     `json:"move"`
		Conflict string   `json:"conflict"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Conflict == "" {
		req.Conflict = files.ConflictSkip
	}
	o := files.PasteOptions{Move: req.Move, Conflict: req.Conflict}
	if err := s.files.CheckPaste(r.Context(), req.Paths, req.Dest, o); err != nil {
		s.opError(w, r, err)
		return
	}
	kind, action := "files_copy", "files_copied"
	if req.Move {
		kind, action = "files_move", "files_moved"
	}
	user, ip := a.user.Username, clientIP(r)
	job, err := s.jobs.Start(kind, req.Dest, 2*time.Hour, func(ctx context.Context, j *jobs.Job) error {
		res, err := s.files.Paste(ctx, req.Paths, req.Dest, o, j)
		if res != nil && len(res.Items) > 0 {
			s.audit(context.WithoutCancel(ctx), user, action, ip, truncate(strings.Join(req.Paths, ", ")+" → "+req.Dest, 500))
		}
		return err
	})
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job.Snapshot())
}

// handleChown answers POST /api/files/chown {"paths": [...], "owner":
// "site|root", "recursive": true}, as a job: items of a website's folder
// go to its user, or to root.
func (s *Server) handleChown(w http.ResponseWriter, r *http.Request, a *authed) {
	var req struct {
		Paths     []string `json:"paths"`
		Owner     string   `json:"owner"`
		Recursive bool     `json:"recursive"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.files.CheckChown(r.Context(), req.Paths, req.Owner); err != nil {
		s.opError(w, r, err)
		return
	}
	user, ip := a.user.Username, clientIP(r)
	target := ""
	if len(req.Paths) > 0 {
		target = path.Base(req.Paths[0])
	}
	job, err := s.jobs.Start("files_chown", target, 2*time.Hour, func(ctx context.Context, j *jobs.Job) error {
		res, err := s.files.Chown(ctx, req.Paths, req.Owner, req.Recursive, j)
		if res != nil && res.Changed > 0 {
			s.audit(context.WithoutCancel(ctx), user, "files_chowned", ip, truncate(req.Owner+": "+strings.Join(req.Paths, ", "), 500))
		}
		return err
	})
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job.Snapshot())
}

// siteOf returns the website whose folder holds the absolute path p.
func (s *Server) siteOf(ctx context.Context, p string) (*store.Site, error) {
	abs, err := files.Clean(p)
	if err != nil {
		return nil, err
	}
	sites, err := s.store.ListSites(ctx)
	if err != nil {
		return nil, err
	}
	for _, site := range sites {
		root := s.hosting.Root(site.Domain)
		if abs == root || strings.HasPrefix(abs, root+"/") {
			return site, nil
		}
	}
	return nil, usererr.New("owner_outside_site", abs)
}

// handleFixPermissions answers POST /api/files/fix-permissions {"path":
// any path in a website's folder}: everything in the website's folder goes
// to its user, with the panel's permissions (files.fixMode), as a job. A
// website whose files are locked is unlocked for it and locked again.
func (s *Server) handleFixPermissions(w http.ResponseWriter, r *http.Request, a *authed) {
	var req struct {
		Path string `json:"path"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	site, err := s.siteOf(r.Context(), req.Path)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	root := s.hosting.Root(site.Domain)
	var keep []string
	// An app of the panel's first versions runs in a container that keeps
	// its data in the website's data folder, as the container's own user.
	if app, ok := appstore.Lookup(site.App); ok && app.Kind == appstore.KindDocker && !strings.HasPrefix(site.App, "docker:") {
		keep = append(keep, "data")
	}
	user, ip, id := a.user.Username, clientIP(r), site.ID
	job, err := s.jobs.Start("fix_permissions", site.Domain, 2*time.Hour, func(ctx context.Context, j *jobs.Job) error {
		err := s.hosting.WithUnlocked(ctx, id, j, func() error {
			_, err := s.files.FixPermissions(ctx, root, files.FixOptions{Keep: keep}, j)
			return err
		})
		if err == nil {
			s.audit(context.WithoutCancel(ctx), user, "permissions_fixed", ip, site.Domain)
		}
		return err
	})
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job.Snapshot())
}

// handlePreview answers GET /api/files/preview?path=: an image, a video or
// an audio file, served with a type from a fixed list (never sniffed), so
// the browser can show it. Nothing is ever run in the panel's origin: the
// answer forbids scripts (CSP sandbox), and an SVG is an attachment, which
// the page shows only through an <img> element (see files/preview.go).
func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request, a *authed) {
	f, fi, k, err := s.files.OpenPreview(r.Context(), r.URL.Query().Get("path"))
	if err != nil {
		s.opError(w, r, err)
		return
	}
	defer f.Close()
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Hour))
	h := w.Header()
	h.Set("Content-Type", k.Type)
	h.Set("X-Content-Type-Options", "nosniff")
	disposition := "inline"
	if k.Kind == "svg" {
		disposition = "attachment"
	}
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": fi.Name()}))
	h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'; sandbox")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

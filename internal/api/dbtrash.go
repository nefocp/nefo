package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/database"
	"github.com/nefocp/nefo/internal/dbtrash"
	"github.com/nefocp/nefo/internal/jobs"
	"github.com/nefocp/nefo/internal/store"
)

// Deleted databases and table maintenance, on the Databases page.
//
// Deleting a database keeps a copy first (package dbtrash): DELETE
// /api/databases/{id} and DELETE /api/postgres/databases/{id} with
// {"confirm": "<name>"} check that the copy can be made (the server runs,
// the disk has room: db_trash_space otherwise), then export and drop the
// database in a job (202, with the job). {"skip_copy": true} drops it at
// once as before (200). The copies are listed, restored and deleted under
// /api/db/deleted, and pruned by the maintenance loop (RunMaintenance).

func (s *Server) dbTrashRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/db/deleted", s.requireAuth(s.handleDBTrashList))
	mux.Handle("PUT /api/db/deleted/settings", s.requireAuth(s.handleDBTrashSettings))
	mux.Handle("POST /api/db/deleted/{id}/restore", s.requireAuth(s.handleDBTrashRestore))
	mux.Handle("DELETE /api/db/deleted/{id}", s.requireAuth(s.handleDBTrashRemove))
	mux.Handle("GET /api/databases/{id}/tables", s.requireAuth(s.handleDBTables))
	mux.Handle("POST /api/databases/{id}/tables", s.requireAuth(s.handleDBTablesRun))
	mux.Handle("GET /api/postgres/databases/{id}/tables", s.requireAuth(s.handlePGTables))
	mux.Handle("POST /api/postgres/databases/{id}/vacuum", s.requireAuth(s.handlePGVacuum))
}

// keptUntil is the log line that says until when a deleted database's copy
// is kept.
func (s *Server) keptUntil(ctx context.Context, name string) string {
	days := dbtrash.Days(ctx, s.store)
	return fmt.Sprintf("A copy of %s is kept for %d days (until %s) under Deleted databases on the Databases page: restore it from there.",
		name, days, time.Now().AddDate(0, 0, days).Format("2006-01-02 15:04"))
}

// startDBDeleteKept deletes a MariaDB or MySQL database in a job, after
// keeping a copy of it (CheckKeep has passed).
func (s *Server) startDBDeleteKept(id int64, name, user, ip string) (*jobs.Job, error) {
	return s.jobs.Start("db_delete", name, 6*time.Hour, func(ctx context.Context, j *jobs.Job) error {
		tid, err := s.db.DeleteKept(ctx, id, name, nil, j)
		if err != nil {
			return err
		}
		s.audit(ctx, user, "db_deleted", ip, name)
		s.store.DeleteSchedulesFor(ctx, "database", name)
		if tid != "" {
			j.Logf("%s", s.keptUntil(ctx, name))
		}
		// The last database with remote access is gone: the server stops
		// listening on all interfaces (restartDBIfNeeded, in this job).
		if s.db.RestartPending(ctx) {
			j.Logf("Restarting %s to stop listening for other machines", database.InstalledEngine().Name())
			if err := s.db.Restart(ctx, j); err != nil {
				return err
			}
			s.audit(ctx, user, "db_restarted", ip, "listen setting")
		}
		return nil
	})
}

// startPGDeleteKept is startDBDeleteKept for PostgreSQL.
func (s *Server) startPGDeleteKept(id int64, name, user, ip string) (*jobs.Job, error) {
	return s.jobs.Start("pg_db_delete", name, 6*time.Hour, func(ctx context.Context, j *jobs.Job) error {
		tid, err := s.pg.DeleteKept(ctx, id, name, nil, j)
		if err != nil {
			return err
		}
		s.audit(ctx, user, "pg_db_deleted", ip, name)
		s.store.DeleteSchedulesFor(ctx, "database", name)
		if tid != "" {
			j.Logf("%s", s.keptUntil(ctx, name))
		}
		if s.pg.RestartPending(ctx) {
			j.Logf("Restarting PostgreSQL to stop listening for other machines")
			if err := s.pg.Restart(ctx, j); err != nil {
				return err
			}
			s.audit(ctx, user, "pg_restarted", ip, "listen setting")
		}
		return nil
	})
}

// handleDBTrashList answers GET /api/db/deleted: the deleted databases of
// both engines, newest first, and how long they are kept.
func (s *Server) handleDBTrashList(w http.ResponseWriter, r *http.Request, a *authed) {
	days := dbtrash.Days(r.Context(), s.store)
	items, err := s.dbTrash.List(days)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items, "days": days, "min_days": dbtrash.MinDays, "max_days": dbtrash.MaxDays, "path": s.dbTrash.Dir,
	})
}

// handleDBTrashSettings changes how long deleted databases are kept
// ({"days": 7}). Copies older than that go at the next maintenance pass.
func (s *Server) handleDBTrashSettings(w http.ResponseWriter, r *http.Request, a *authed) {
	var req struct {
		Days int `json:"days"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := dbtrash.SetDays(r.Context(), s.store, req.Days); err != nil {
		s.opError(w, r, err)
		return
	}
	s.audit(r.Context(), a.user.Username, "db_trash_days", clientIP(r), fmt.Sprint(req.Days))
	s.handleDBTrashList(w, r, a)
}

// handleDBTrashRestore creates a deleted database again, in a job (202).
// What can be checked first is (409/400 with the reason): the server runs,
// the names are free again, the disk has room.
func (s *Server) handleDBTrashRestore(w http.ResponseWriter, r *http.Request, a *authed) {
	tid := r.PathValue("id")
	engine, name, ok := dbtrash.ParseID(tid)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	ctx := r.Context()
	pg := engine == store.EnginePostgres
	check, action := s.db.CheckRestore, "db_restored"
	restore := func(ctx context.Context, tid string, j *jobs.Job) (*store.Database, error) {
		return s.db.RestoreDeleted(ctx, tid, j)
	}
	if pg {
		check, action = s.pg.CheckRestore, "pg_db_restored"
		restore = func(ctx context.Context, tid string, j *jobs.Job) (*store.Database, error) {
			return s.pg.RestoreDeleted(ctx, tid, j)
		}
	}
	if err := check(ctx, tid); err != nil {
		s.opError(w, r, err)
		return
	}
	user, ip := a.user.Username, clientIP(r)
	job, err := s.jobs.Start("db_restore", name, 6*time.Hour, func(ctx context.Context, j *jobs.Job) error {
		d, err := restore(ctx, tid, j)
		if err != nil {
			return err
		}
		s.audit(ctx, user, action, ip, d.Name)
		j.Logf("%s is back.", d.Name)
		return nil
	})
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job": job.Snapshot()})
}

// handleDBTrashRemove deletes a deleted database's copy now.
func (s *Server) handleDBTrashRemove(w http.ResponseWriter, r *http.Request, a *authed) {
	tid := r.PathValue("id")
	_, name, ok := dbtrash.ParseID(tid)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if err := s.dbTrash.Remove(tid); err != nil {
		s.opError(w, r, err)
		return
	}
	s.audit(r.Context(), a.user.Username, "db_trash_removed", clientIP(r), name)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// pruneDBTrash deletes the copies of deleted databases older than the
// setting (RunMaintenance, every hour).
func (s *Server) pruneDBTrash(ctx context.Context) {
	gone, err := s.dbTrash.Prune(dbtrash.Days(ctx, s.store), time.Now())
	if err != nil && ctx.Err() == nil {
		s.log.Warn("remove old copies of deleted databases", "err", err)
	}
	if len(gone) > 0 {
		s.log.Info("removed the copies of deleted databases", "databases", strings.Join(gone, ", "))
	}
}

// ---- table maintenance ----

// handleDBTables lists the tables of a database: engine, rows, sizes.
func (s *Server) handleDBTables(w http.ResponseWriter, r *http.Request, a *authed) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	tables, err := s.db.Tables(r.Context(), id)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tables": tables})
}

// handleDBTablesRun checks, repairs, optimizes or analyzes tables, or
// converts MyISAM and Aria tables to InnoDB, in a job (202):
// {"op": "check", "tables": ["wp_posts"]} (every table for no list).
func (s *Server) handleDBTablesRun(w http.ResponseWriter, r *http.Request, a *authed) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	var req struct {
		Op     string   `json:"op"`
		Tables []string `json:"tables"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	if len(req.Tables) > 5000 {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if err := s.db.CheckTables(ctx, id, req.Op, req.Tables); err != nil {
		s.opError(w, r, err)
		return
	}
	d, err := s.store.DatabaseByID(ctx, id)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	user, ip := a.user.Username, clientIP(r)
	job, err := s.jobs.Start("db_tables", d.Name, 12*time.Hour, func(ctx context.Context, j *jobs.Job) error {
		s.audit(ctx, user, "db_tables", ip, d.Name+": "+req.Op)
		if req.Op == database.OpConvert {
			_, err := s.db.ConvertTables(ctx, id, req.Tables, j)
			return err
		}
		_, err := s.db.MaintainTables(ctx, id, req.Op, req.Tables, j)
		return err
	})
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job": job.Snapshot()})
}

// handlePGTables lists the tables of a PostgreSQL database that its role
// owns: size, live and dead rows, last vacuum.
func (s *Server) handlePGTables(w http.ResponseWriter, r *http.Request, a *authed) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	tables, err := s.pg.Tables(r.Context(), id)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tables": tables})
}

// handlePGVacuum runs VACUUM (ANALYZE), or VACUUM (FULL, ANALYZE) with
// {"full": true}, on a database's tables in a job (202).
func (s *Server) handlePGVacuum(w http.ResponseWriter, r *http.Request, a *authed) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	var req struct {
		Full bool `json:"full"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	if err := s.pg.CheckVacuum(ctx, id, req.Full); err != nil {
		s.opError(w, r, err)
		return
	}
	d, err := s.store.PGDatabaseByID(ctx, id)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	user, ip := a.user.Username, clientIP(r)
	what := "vacuum"
	if req.Full {
		what = "vacuum full"
	}
	job, err := s.jobs.Start("pg_vacuum", d.Name, 12*time.Hour, func(ctx context.Context, j *jobs.Job) error {
		s.audit(ctx, user, "pg_vacuum", ip, d.Name+": "+what)
		return s.pg.Vacuum(ctx, id, req.Full, j)
	})
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job": job.Snapshot()})
}

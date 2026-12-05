package api

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/nefocp/nefo/internal/jobs"
	"github.com/nefocp/nefo/internal/seccheck"
)

// Stored programs and views of the panel's databases that run as an
// account outside their database (database/definers.go): the security
// check lists them, the Databases page shows them and fixes them.

// definerFacts is the security check's part of them: nil (the check is
// skipped) when no MariaDB or MySQL server answers.
func (s *Server) definerFacts(ctx context.Context) func(*seccheck.Facts) {
	objs, err := s.db.ForeignDefiners(ctx)
	if err != nil {
		return func(*seccheck.Facts) {}
	}
	defs := make([]seccheck.Definer, 0, len(objs))
	for _, o := range objs {
		defs = append(defs, seccheck.Definer{DB: o.DB, Kind: o.Kind, Name: o.Name, Definer: o.Definer, Manual: o.Manual != ""})
	}
	return func(f *seccheck.Facts) { f.Definers = defs }
}

// handleDBDefiners answers GET /api/db/definers: the objects, with what
// the panel can do for each.
func (s *Server) handleDBDefiners(w http.ResponseWriter, r *http.Request, a *authed) {
	objs, err := s.db.ForeignDefiners(r.Context())
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"objects": objs})
}

// handleFixDBDefiners gives the objects the import account of their
// database as definer, as a job; then the security check runs again, if
// it ran before, so its finding goes away.
func (s *Server) handleFixDBDefiners(w http.ResponseWriter, r *http.Request, a *authed) {
	user, ip := a.user.Username, clientIP(r)
	job, err := s.jobs.Start("fix_db_definers", "", 30*time.Minute, func(ctx context.Context, j *jobs.Job) error {
		fixed, left, err := s.db.FixDefiners(ctx, j)
		if fixed > 0 {
			s.audit(ctx, user, "db_definers_fixed", ip, fmt.Sprintf("%d changed, %d left", fixed, left))
		}
		if rep, _ := s.seccheck().Last(ctx); rep != nil && fixed > 0 {
			j.Logf("Running the security check again")
			cctx, cancel := context.WithTimeout(ctx, secRunLimit)
			s.seccheck().Run(cctx, s.securityFacts, s.secEnv())
			cancel()
		}
		return err
	})
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job.Snapshot())
}

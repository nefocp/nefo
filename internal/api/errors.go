package api

import (
	"errors"
	"net/http"

	"github.com/nefocp/nefo/internal/backup"
	"github.com/nefocp/nefo/internal/database"
	"github.com/nefocp/nefo/internal/files"
	"github.com/nefocp/nefo/internal/hosting"
	"github.com/nefocp/nefo/internal/jobs"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/usererr"
	"golang.org/x/crypto/ssh"
)

// opError answers a failed server operation with a status and a code the UI
// can translate.
func (s *Server) opError(w http.ResponseWriter, r *http.Request, err error) {
	var ue *usererr.Error
	var hk *backup.HostKeyError
	switch {
	case errors.As(err, &ue):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": ue.Code, "detail": ue.Detail})
	case errors.As(err, &hk) && hk.Got != nil:
		// The SFTP storage presented another host key than the trusted one
		// (reading a backup, scanning the storage): the same answer as
		// "Test and save", so the UI can say it in the user's language.
		old := ""
		if hk.Want != nil {
			old = ssh.FingerprintSHA256(hk.Want)
		}
		got := ssh.FingerprintSHA256(hk.Got)
		writeJSON(w, http.StatusConflict, map[string]string{"error": "backup_sftp_host_key_changed", "detail": got,
			"old_fingerprint": old, "new_fingerprint": got})
	case errors.Is(err, hosting.ErrBusy), errors.Is(err, jobs.ErrBusy):
		writeError(w, http.StatusConflict, "busy")
	case errors.Is(err, hosting.ErrUnsupported), errors.Is(err, files.ErrUnsupported):
		writeError(w, http.StatusConflict, "unsupported")
	case errors.Is(err, hosting.ErrNotReady):
		writeError(w, http.StatusConflict, "stack_not_ready")
	case errors.Is(err, database.ErrNotInstalled):
		writeError(w, http.StatusConflict, "db_not_installed")
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found")
	default:
		// The panel's only users are the server's administrators, so the
		// technical detail (such as Nginx's error) is useful to show.
		s.log.Error("operation failed", "method", r.Method, "path", r.URL.Path, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "operation_failed", "detail": err.Error()})
	}
}

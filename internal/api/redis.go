package api

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/nefocp/nefo/internal/jobs"
	"github.com/nefocp/nefo/internal/redisui"
	"github.com/nefocp/nefo/internal/usererr"
)

// redisClient, when set (tests), replaces the client of the key browser.
var redisClient *redisui.Client

// redisUI returns the key browser's client. It holds no connection, only
// where Redis is and who the panel signs in as: the panel's own account
// over the Unix socket when the panel manages Redis's users
// (software/redissecure.go), requirepass otherwise.
func (s *Server) redisUI() *redisui.Client {
	if redisClient != nil {
		return redisClient
	}
	return s.software.RedisClient()
}

// redisDB reads the database number from the "db" query parameter (0 when
// absent).
func redisDB(r *http.Request) (int, error) {
	v := r.URL.Query().Get("db")
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || n >= redisui.Databases {
		return 0, usererr.New("redis_invalid_db", v)
	}
	return n, nil
}

// handleRedisInfo returns Redis's version, memory use and keys per database.
func (s *Server) handleRedisInfo(w http.ResponseWriter, r *http.Request, a *authed) {
	info, err := s.redisUI().Info(r.Context())
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

// handleRedisScan returns one page of keys: ?db=0&pattern=user:*&cursor=0.
func (s *Server) handleRedisScan(w http.ResponseWriter, r *http.Request, a *authed) {
	db, err := redisDB(r)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	q := r.URL.Query()
	res, err := s.redisUI().Scan(r.Context(), db, q.Get("pattern"), q.Get("cursor"))
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handleRedisKey returns one key with its value: ?db=0&key=<id>, where the
// ID is the key in base64 as the scan returned it.
func (s *Server) handleRedisKey(w http.ResponseWriter, r *http.Request, a *authed) {
	db, err := redisDB(r)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	key, err := redisui.DecodeKey(r.URL.Query().Get("key"))
	if err != nil {
		s.opError(w, r, err)
		return
	}
	k, err := s.redisUI().Get(r.Context(), db, key)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, k)
}

// handleRedisDeleteKey deletes one key: {"db": 0, "key": "<id>"}.
func (s *Server) handleRedisDeleteKey(w http.ResponseWriter, r *http.Request, a *authed) {
	var req struct {
		DB  int    `json:"db"`
		Key string `json:"key"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	key, err := redisui.DecodeKey(req.Key)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	if err := s.redisUI().Delete(r.Context(), req.DB, key); err != nil {
		s.opError(w, r, err)
		return
	}
	s.audit(r.Context(), a.user.Username, "redis_key_deleted", clientIP(r),
		fmt.Sprintf("db%d %s", req.DB, truncate(strconv.QuoteToASCII(key), 200)))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleRedisFlush deletes every key of a database: {"db": 3, "confirm": "3"}.
func (s *Server) handleRedisFlush(w http.ResponseWriter, r *http.Request, a *authed) {
	var req struct {
		DB      int    `json:"db"`
		Confirm string `json:"confirm"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.redisUI().Flush(r.Context(), req.DB, req.Confirm); err != nil {
		s.opError(w, r, err)
		return
	}
	s.audit(r.Context(), a.user.Username, "redis_flushed", clientIP(r), fmt.Sprintf("db%d", req.DB))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- who may use Redis (software/redissecure.go) ----

// handleRedisAccess answers GET /api/redis/access: whether Redis asks for a
// password, whether the panel manages its users, and the websites' own
// accounts (without their passwords).
func (s *Server) handleRedisAccess(w http.ResponseWriter, r *http.Request, a *authed) {
	st, err := s.software.RedisStatus(r.Context())
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// handleRedisSecure starts securing Redis (POST /api/redis/secure): its
// users, the shared password and the Unix socket, with a restart.
func (s *Server) handleRedisSecure(w http.ResponseWriter, r *http.Request, a *authed) {
	user, ip := a.user.Username, clientIP(r)
	st, err := s.software.RedisStatus(r.Context())
	if err != nil {
		s.opError(w, r, err)
		return
	}
	if !st.Installed {
		s.opError(w, r, usererr.New("redis_not_installed"))
		return
	}
	if st.Blocked != "" {
		s.opError(w, r, usererr.New(st.Blocked, st.BlockedDetail))
		return
	}
	job, err := s.jobs.Start("redis_secure", "Redis", 5*time.Minute, func(ctx context.Context, j *jobs.Job) error {
		if err := s.software.SecureRedis(ctx, j); err != nil {
			return err
		}
		s.audit(ctx, user, "redis_secured", ip, "")
		return nil
	})
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job.Snapshot())
}

// handleRedisPassword answers GET /api/redis/password: the shared password
// (the default user's), "" when the panel only knows its hash.
func (s *Server) handleRedisPassword(w http.ResponseWriter, r *http.Request, a *authed) {
	pw, err := s.software.RedisSharedPassword(r.Context())
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"password": pw})
}

// handleRedisAccessGet answers GET /api/redis/access/{id}: one website's
// account with its password, for the settings to paste.
func (s *Server) handleRedisAccessGet(w http.ResponseWriter, r *http.Request, a *authed) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	acc, err := s.software.RedisAccessByID(r.Context(), id)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, acc)
}

// handleRedisAccessCreate gives a website its own account: {"site_id": 3}.
// The answer has the password.
func (s *Server) handleRedisAccessCreate(w http.ResponseWriter, r *http.Request, a *authed) {
	var req struct {
		SiteID int64 `json:"site_id"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	acc, err := s.software.CreateRedisAccess(r.Context(), req.SiteID)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	s.audit(r.Context(), a.user.Username, "redis_access_created", clientIP(r), fmt.Sprintf("%s (db%d)", acc.Domain, acc.DB))
	writeJSON(w, http.StatusCreated, acc)
}

// handleRedisAccessDelete removes a website's account and empties its
// database.
func (s *Server) handleRedisAccessDelete(w http.ResponseWriter, r *http.Request, a *authed) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	acc, err := s.software.RemoveRedisAccess(r.Context(), id)
	if err != nil {
		s.opError(w, r, err)
		return
	}
	s.audit(r.Context(), a.user.Username, "redis_access_removed", clientIP(r), fmt.Sprintf("%s (db%d)", acc.Domain, acc.DB))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// syncRedisUsers drops the account of a deleted website from Redis's users
// file, and brings that file up to date at start (a new Redis version).
func (s *Server) syncRedisUsers(ctx context.Context) {
	if err := s.software.SyncRedisUsers(ctx); err != nil {
		s.log.Warn("Redis users", "err", err)
	}
}

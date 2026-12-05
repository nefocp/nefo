package api

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nefocp/nefo/internal/docker"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/terminal"
	"github.com/nefocp/nefo/internal/usererr"
	"github.com/nefocp/nefo/internal/ws"
)

const (
	maxTerminals    = 4
	terminalIdleFor = 30 * time.Minute
)

// An open terminal checks this often that its session still exists, so
// one closes when "nefo reset-password" signs out every session, or when
// the session expires. Signing out in the panel or changing the password
// closes them at once (sessionSignal). A variable for the tests.
var terminalSessionCheck = 30 * time.Second

// shellSession is a running shell: *terminal.Session, or a fake in tests.
type shellSession interface {
	Read(p []byte) (int, error)
	Write(p []byte) (int, error)
	Resize(rows, cols int) error
	Close()
}

// startShell starts a shell on a new pseudo-terminal (replaced in tests).
var startShell = func(rows, cols int, argv ...string) (shellSession, error) {
	sess, err := terminal.Start(rows, cols, argv...)
	if err != nil {
		return nil, err
	}
	return sess, nil
}

// sessionSignal wakes every open terminal when sessions end (a sign-out, a
// password change), so each checks at once whether its own session still
// exists and closes if not. The zero value is ready to use.
type sessionSignal struct {
	mu sync.Mutex
	ch chan struct{}
}

// wait returns a channel that is closed at the next notify.
func (s *sessionSignal) wait() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ch == nil {
		s.ch = make(chan struct{})
	}
	return s.ch
}

func (s *sessionSignal) notify() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ch != nil {
		close(s.ch)
		s.ch = nil
	}
}

// watchSession closes conn with code 4004 (session_ended) once the session
// that opened the terminal no longer exists, until stop is closed.
func (s *Server) watchSession(conn *ws.Conn, tokenHash string, stop <-chan struct{}) {
	t := time.NewTicker(terminalSessionCheck)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		case <-s.sessionsEnded.wait():
		}
		_, err := s.store.ValidSession(context.Background(), tokenHash, s.now())
		if errors.Is(err, store.ErrNotFound) {
			conn.CloseWith(4004, "session_ended")
			return
		}
	}
}

// openTerminals counts root and container terminals together.
var openTerminals atomic.Int32

// wsCloseFrame is the WebSocket close opcode; package ws exports only the
// data opcodes.
const wsCloseFrame = 8

// refuse ends a terminal socket with a code and a reason the browser can
// show. Closing the connection right after the close frame, with the
// browser's first message (its size) still unread, makes the kernel reset
// the connection, and the browser may then never see the reason. So the
// socket stays open until the browser answers the close, for a second at
// most.
func refuse(conn *ws.Conn, code int, reason string) {
	conn.WriteMessage(wsCloseFrame, append(binary.BigEndian.AppendUint16(nil, uint16(code)), reason...))
	conn.SetReadDeadline(time.Now().Add(time.Second))
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			break
		}
	}
	conn.Close()
}

// sameOrigin rejects cross-site WebSocket handshakes. Browsers do not apply
// CORS to WebSockets, so the Origin header must be checked by hand.
func sameOrigin(r *http.Request) bool {
	u, err := url.Parse(r.Header.Get("Origin"))
	return err == nil && u.Host != "" && u.Host == r.Host
}

// handleTerminal opens a root shell over a WebSocket. Messages from the
// browser are JSON: {"t":"i","d":"keys"} or {"t":"r","r":rows,"c":cols};
// the shell's output is sent as binary messages.
func (s *Server) handleTerminal(w http.ResponseWriter, r *http.Request, a *authed) {
	s.serveTerminal(w, r, a, "terminal", func(context.Context) (shellSession, string, error) {
		sess, err := startShell(24, 80)
		return sess, "", err
	})
}

// handleContainerTerminal opens a shell inside a running container, with
// the same protocol and limits as the root terminal.
func (s *Server) handleContainerTerminal(w http.ResponseWriter, r *http.Request, a *authed) {
	id := r.PathValue("id")
	if err := docker.ValidContainer(id); err != nil {
		s.opError(w, r, err)
		return
	}
	s.serveTerminal(w, r, a, "container_terminal", func(ctx context.Context) (shellSession, string, error) {
		if !s.docker.Installed() {
			return nil, "", usererr.New("docker_needed")
		}
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		argv, name, err := s.docker.Shell(ctx, id)
		if err != nil {
			return nil, "", err
		}
		sess, err := startShell(24, 80, argv...)
		return sess, name, err
	})
}

// serveTerminal connects a WebSocket to the session that start opens. The
// audit log records kind+"_opened" and kind+"_closed", with the detail
// that start returns (such as a container's name).
func (s *Server) serveTerminal(w http.ResponseWriter, r *http.Request, a *authed, kind string,
	start func(context.Context) (shellSession, string, error)) {
	if !sameOrigin(r) {
		writeError(w, http.StatusForbidden, "csrf")
		return
	}
	// A browser cannot read the body of a refused handshake, so refusals
	// after this point are sent as a close code and reason it can show.
	conn, err := ws.Upgrade(w, r)
	if err != nil {
		return
	}
	defer conn.Close()
	if openTerminals.Add(1) > maxTerminals {
		openTerminals.Add(-1)
		refuse(conn, 4001, "too_many_terminals")
		return
	}
	defer openTerminals.Add(-1)

	sess, detail, err := start(r.Context())
	if err != nil {
		var ue *usererr.Error
		if errors.As(err, &ue) {
			refuse(conn, 4003, ue.Code)
			return
		}
		s.log.Warn("terminal", "kind", kind, "err", err)
		refuse(conn, 4002, "terminal_failed")
		return
	}
	defer sess.Close()
	s.audit(r.Context(), a.user.Username, kind+"_opened", clientIP(r), detail)
	started := time.Now()
	// The terminal lives no longer than the session that opened it.
	stop := make(chan struct{})
	defer close(stop)
	go s.watchSession(conn, a.tokenHash, stop)

	// Shell output → browser.
	go func() {
		buf := make([]byte, 32<<10)
		for {
			n, err := sess.Read(buf)
			if n > 0 {
				if conn.WriteMessage(ws.Binary, buf[:n]) != nil {
					break
				}
			}
			if err != nil {
				break
			}
		}
		conn.Close()
	}()

	// Browser → shell, until the socket closes or stays idle too long.
	for {
		conn.SetReadDeadline(time.Now().Add(terminalIdleFor))
		_, msg, err := conn.ReadMessage()
		if err != nil {
			break
		}
		var m struct {
			T string `json:"t"`
			D string `json:"d"`
			R int    `json:"r"`
			C int    `json:"c"`
		}
		if json.Unmarshal(msg, &m) != nil {
			continue
		}
		switch m.T {
		case "i":
			sess.Write([]byte(m.D))
		case "r":
			sess.Resize(m.R, m.C)
		}
	}
	took := time.Since(started).Round(time.Second).String()
	if detail != "" {
		took = detail + " " + took
	}
	// The request context is cancelled when the panel shuts down; the
	// record must still be written.
	s.audit(context.WithoutCancel(r.Context()), a.user.Username, kind+"_closed", clientIP(r), took)
}

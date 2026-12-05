package api

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/nefocp/nefo/internal/auth"
)

// productionHash gives the admin a password hash at the panel's real
// bcrypt cost, so a check takes as long as on a server.
func (e *testEnv) productionHash(t *testing.T) {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(testPassword), 12)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := e.store.UserByName(context.Background(), "admin")
	if err := e.store.SetPassword(context.Background(), u.ID, string(h)); err != nil {
		t.Fatal(err)
	}
}

// parallel sends n requests at once and counts the answers by status and
// error code.
func parallel(n int, send func(i int) (int, string)) map[string]int {
	var mu sync.Mutex
	got := map[string]int{}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			code, errCode := send(i)
			mu.Lock()
			got[strconv.Itoa(code)+" "+errCode]++
			mu.Unlock()
		}(i)
	}
	close(start)
	wg.Wait()
	return got
}

func errCode(out map[string]any) string { s, _ := out["error"].(string); return s }

// AUTH-2: sixty wrong passwords sent at once used to get sixty password
// checks (60×401) before the fifth failure locked the address out. The
// attempts are now reserved before the check: at most five are checked.
func TestLoginParallelAttempts(t *testing.T) {
	e := newEnv(t)
	e.productionHash(t)
	got := parallel(60, func(i int) (int, string) {
		res, out := e.do(t, "POST", "/api/auth/login", map[string]string{"username": "admin", "password": "wrong-" + itoa(i)}, nil)
		return res.StatusCode, errCode(out)
	})
	checked := got["401 invalid_credentials"]
	if checked > 5 || checked == 0 || checked+got["429 too_many_attempts"]+got["429 sign_in_busy"] != 60 {
		t.Fatalf("60 parallel wrong passwords: %v (at most 5 may be checked)", got)
	}
	// On a slow machine (one password-check slot, -race) some reserved
	// attempts give up waiting for the slot (sign_in_busy): they were not
	// checked, so they do not count. The rest of the five, one at a time.
	for ; checked < 5; checked++ {
		res, out := e.do(t, "POST", "/api/auth/login", map[string]string{"username": "admin", "password": "wrong-again-" + itoa(checked)}, nil)
		if res.StatusCode != 401 {
			t.Fatalf("wrong password %d after the burst %v: %d %v", checked+1, got, res.StatusCode, out)
		}
	}
	// Locked out now, even with the right password.
	res, out := e.do(t, "POST", "/api/auth/login", map[string]string{"username": "admin", "password": testPassword}, nil)
	if res.StatusCode != 429 || errCode(out) != "too_many_attempts" || res.Header.Get("Retry-After") == "" {
		t.Fatalf("after the burst: %d %v", res.StatusCode, out)
	}
	t.Logf("60 parallel wrong passwords: %v", got)
}

// The same for the two-factor code: an attacker who knows the password
// gets at most five codes checked per lockout, however many they send at
// once.
func TestLoginParallelTOTP(t *testing.T) {
	e := newEnv(t)
	now := time.Unix(1_900_000_000, 0)
	e.srv.now = func() time.Time { return now }
	e.login(t)
	_, out := e.do(t, "POST", "/api/auth/2fa/setup", map[string]string{}, nil)
	secret := out["secret"].(string)
	if res, out := e.do(t, "POST", "/api/auth/2fa/enable", map[string]string{"code": codeAt(t, secret, now)}, nil); res.StatusCode != 200 {
		t.Fatalf("enable 2FA: %d %v", res.StatusCode, out)
	}
	e.do(t, "POST", "/api/auth/logout", map[string]string{}, nil)
	e.productionHash(t)
	valid := map[string]bool{}
	for _, d := range []time.Duration{-30 * time.Second, 0, 30 * time.Second} {
		valid[codeAt(t, secret, now.Add(d))] = true
	}
	got := parallel(60, func(i int) (int, string) {
		code := pad6(100000 + i)
		for valid[code] {
			code = pad6(atoiOrZero(code) + 61)
		}
		res, out := e.do(t, "POST", "/api/auth/login", map[string]string{"username": "admin", "password": testPassword, "code": code}, nil)
		return res.StatusCode, errCode(out)
	})
	checked := got["401 invalid_totp"]
	if checked > 5 || checked == 0 || got["200 "] != 0 {
		t.Fatalf("60 parallel 2FA codes: %v (at most 5 may be checked)", got)
	}
	t.Logf("60 parallel wrong 2FA codes: %v", got)
}

// Changing the password, turning 2FA on and off and making an API key
// check a password or a code: each is one reserved attempt too.
func TestSensitiveFormsParallelAttempts(t *testing.T) {
	for _, c := range []struct {
		name string
		path string
		body func(i int) map[string]any
		code string
	}{
		{"password change", "/api/auth/password", func(i int) map[string]any {
			return map[string]any{"current_password": "wrong-" + itoa(i), "new_password": "a new long password"}
		}, "invalid_password"},
		{"new API key", "/api/settings/api-keys", func(i int) map[string]any {
			return map[string]any{"name": "k" + itoa(i), "access": "full", "password": "wrong-" + itoa(i)}
		}, "invalid_password"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.productionHash(t) // before signing in: it signs out every session
			e.login(t)
			got := parallel(40, func(i int) (int, string) {
				res, out := e.do(t, "POST", c.path, c.body(i), nil)
				return res.StatusCode, errCode(out)
			})
			if n := got["403 "+c.code]; n > 5 || n == 0 {
				t.Fatalf("40 parallel tries: %v (at most 5 may be checked)", got)
			}
		})
	}
}

// AUTH-5: a stolen session alone cannot make an API key: it needs the
// password, and a current code when 2FA is on.
func TestAPIKeyCreateNeedsPassword(t *testing.T) {
	e := newEnv(t)
	now := time.Unix(1_900_000_000, 0)
	e.srv.now = func() time.Time { return now }
	e.login(t)
	create := func(body map[string]any) (int, string) {
		res, out := e.do(t, "POST", "/api/settings/api-keys", body, nil)
		return res.StatusCode, errCode(out)
	}
	if code, ec := create(map[string]any{"name": "nopw", "access": "full"}); code != 403 || ec != "invalid_password" {
		t.Errorf("without the password: %d %s", code, ec)
	}
	if code, ec := create(map[string]any{"name": "badpw", "access": "full", "password": "wrong"}); code != 403 || ec != "invalid_password" {
		t.Errorf("with a wrong password: %d %s", code, ec)
	}
	if code, ec := create(map[string]any{"name": "ok", "access": "full", "password": testPassword}); code != 201 {
		t.Errorf("with the password: %d %s", code, ec)
	}
	// The wrong tries count against the sign-in limit.
	e.srv.limiter.Reset(limiterKey("127.0.0.1"))

	_, out := e.do(t, "POST", "/api/auth/2fa/setup", map[string]string{}, nil)
	secret := out["secret"].(string)
	if res, out := e.do(t, "POST", "/api/auth/2fa/enable", map[string]string{"code": codeAt(t, secret, now.Add(-30*time.Second))}, nil); res.StatusCode != 200 {
		t.Fatalf("enable 2FA: %d %v", res.StatusCode, out)
	}
	if code, ec := create(map[string]any{"name": "nocode", "access": "read", "password": testPassword}); code != 403 || ec != "invalid_totp" {
		t.Errorf("2FA on, no code: %d %s", code, ec)
	}
	cur := codeAt(t, secret, now)
	wrong := pad6(atoiOrZero(cur) + 1)
	if code, ec := create(map[string]any{"name": "badcode", "access": "read", "password": testPassword, "code": wrong}); code != 403 || ec != "invalid_totp" {
		t.Errorf("2FA on, wrong code: %d %s", code, ec)
	}
	if code, ec := create(map[string]any{"name": "withcode", "access": "read", "password": testPassword, "code": cur}); code != 201 {
		t.Errorf("2FA on, right code: %d %s", code, ec)
	}
	keys, _ := e.store.APIKeys(context.Background())
	if len(keys) != 2 {
		t.Errorf("%d keys, want 2", len(keys))
	}
}

// AUTH-5: changing the password revokes the account's API keys unless the
// form says to keep them.
func TestChangePasswordRevokesKeys(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	k1, _ := e.createKey(t, map[string]any{"name": "one", "access": "full"})
	k2, _ := e.createKey(t, map[string]any{"name": "two", "access": "read"})
	for _, k := range []string{k1, k2} {
		if res, _ := e.keyDo(t, "GET", "/api/sites", k, nil, nil); res.StatusCode != 200 {
			t.Fatalf("key before: %d", res.StatusCode)
		}
	}
	res, out := e.do(t, "POST", "/api/auth/password", map[string]string{"current_password": testPassword, "new_password": "a new long password"}, nil)
	if res.StatusCode != 200 || out["keys_revoked"] != float64(2) {
		t.Fatalf("change: %d %v", res.StatusCode, out)
	}
	for _, k := range []string{k1, k2} {
		e.srv.limiter.Reset(limiterKey("127.0.0.1"))
		if res, out := e.keyDo(t, "GET", "/api/sites", k, nil, nil); res.StatusCode != 401 {
			t.Errorf("old key after the password change: %d %v", res.StatusCode, out)
		}
	}
	entries, _ := e.store.RecentAudit(context.Background(), 20)
	found := false
	for _, a := range entries {
		found = found || a.Action == "password_changed" && a.Detail == "2 API keys revoked"
	}
	if !found {
		t.Errorf("audit: %+v", entries)
	}

	// Kept when asked.
	e2 := newEnv(t)
	e2.login(t)
	k3, _ := e2.createKey(t, map[string]any{"name": "kept", "access": "read"})
	res, out = e2.do(t, "POST", "/api/auth/password", map[string]any{"current_password": testPassword, "new_password": "a new long password", "revoke_api_keys": false}, nil)
	if res.StatusCode != 200 || out["keys_revoked"] != float64(0) {
		t.Fatalf("change keeping keys: %d %v", res.StatusCode, out)
	}
	if res, _ := e2.keyDo(t, "GET", "/api/sites", k3, nil, nil); res.StatusCode != 200 {
		t.Errorf("kept key: %d", res.StatusCode)
	}
}

// ---- terminals close with their session ----

// fakeShell stands in for a shell on a pseudo-terminal.
type fakeShell struct {
	done chan struct{}
	once sync.Once
}

func (f *fakeShell) Read(p []byte) (int, error)  { <-f.done; return 0, io.EOF }
func (f *fakeShell) Write(p []byte) (int, error) { return len(p), nil }
func (f *fakeShell) Resize(int, int) error       { return nil }
func (f *fakeShell) Close()                      { f.once.Do(func() { close(f.done) }) }

func useFakeShell(t *testing.T) {
	old := startShell
	startShell = func(int, int, ...string) (shellSession, error) { return &fakeShell{done: make(chan struct{})}, nil }
	t.Cleanup(func() { startShell = old })
}

// openTerminal opens the terminal WebSocket with the session's cookie and
// returns the connection once the handshake succeeded.
func (e *testEnv) openTerminal(t *testing.T) (net.Conn, *bufio.Reader) {
	t.Helper()
	u, _ := url.Parse(e.base + "/api/terminal")
	var cookies []string
	for _, c := range e.client.Jar.Cookies(u) {
		cookies = append(cookies, c.Name+"="+c.Value)
	}
	conn, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"+
		"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\nOrigin: http://%s\r\nCookie: %s\r\n\r\n",
		u.Path, u.Host, u.Host, strings.Join(cookies, "; "))
	br := bufio.NewReader(conn)
	res, err := http.ReadResponse(br, nil)
	if err != nil || res.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("terminal handshake: %v %v", res, err)
	}
	return conn, br
}

// closeFrame reads server frames until a close frame and returns its code
// and reason, or fails after wait.
func closeFrame(t *testing.T, conn net.Conn, br *bufio.Reader, wait time.Duration) (int, string) {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(wait))
	for {
		var h [2]byte
		if _, err := io.ReadFull(br, h[:]); err != nil {
			t.Fatalf("no close frame: %v", err)
		}
		n := int(h[1] & 0x7f)
		switch n {
		case 126:
			var b [2]byte
			io.ReadFull(br, b[:])
			n = int(binary.BigEndian.Uint16(b[:]))
		case 127:
			var b [8]byte
			io.ReadFull(br, b[:])
			n = int(binary.BigEndian.Uint64(b[:]))
		}
		p := make([]byte, n)
		if _, err := io.ReadFull(br, p); err != nil {
			t.Fatalf("frame: %v", err)
		}
		if h[0]&0x0f == 8 {
			if len(p) < 2 {
				return 0, ""
			}
			return int(binary.BigEndian.Uint16(p)), string(p[2:])
		}
	}
}

// AUTH-5: signing out, or changing the password (which signs out every
// session), closes the terminals those sessions opened, at once; a session
// that ends some other way ("nefo reset-password", expiry) closes them at
// the next check.
func TestTerminalClosesWithSession(t *testing.T) {
	useFakeShell(t)

	t.Run("sign-out", func(t *testing.T) {
		e := newEnv(t)
		e.login(t)
		conn, br := e.openTerminal(t)
		time.Sleep(50 * time.Millisecond)
		if res, _ := e.do(t, "POST", "/api/auth/logout", map[string]string{}, nil); res.StatusCode != 200 {
			t.Fatalf("logout: %d", res.StatusCode)
		}
		if code, reason := closeFrame(t, conn, br, 5*time.Second); code != 4004 || reason != "session_ended" {
			t.Errorf("close %d %q", code, reason)
		}
	})

	t.Run("password change", func(t *testing.T) {
		e := newEnv(t)
		e.login(t)
		conn, br := e.openTerminal(t)
		time.Sleep(50 * time.Millisecond)
		res, out := e.do(t, "POST", "/api/auth/password", map[string]string{"current_password": testPassword, "new_password": "a new long password"}, nil)
		if res.StatusCode != 200 {
			t.Fatalf("change: %d %v", res.StatusCode, out)
		}
		if code, reason := closeFrame(t, conn, br, 5*time.Second); code != 4004 || reason != "session_ended" {
			t.Errorf("close %d %q", code, reason)
		}
	})

	t.Run("other sessions stay", func(t *testing.T) {
		e := newEnv(t)
		e.login(t)
		conn, br := e.openTerminal(t)
		other := newEnvSameServer(t, e)
		other.login(t)
		other.do(t, "POST", "/api/auth/logout", map[string]string{}, nil)
		conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		if _, err := br.ReadByte(); err == nil || !isTimeout(err) {
			t.Errorf("the terminal of another session closed: %v", err)
		}
	})

	t.Run("reset from the command line", func(t *testing.T) {
		old := terminalSessionCheck
		terminalSessionCheck = 100 * time.Millisecond
		t.Cleanup(func() { terminalSessionCheck = old })
		e := newEnv(t)
		e.login(t)
		conn, br := e.openTerminal(t)
		u, _ := e.store.UserByName(context.Background(), "admin")
		h, _ := auth.HashPassword("another long password")
		// What "nefo reset-password" does, from another process.
		if _, err := e.store.SetPasswordAndRevokeKeys(context.Background(), u.ID, h); err != nil {
			t.Fatal(err)
		}
		if code, reason := closeFrame(t, conn, br, 5*time.Second); code != 4004 || reason != "session_ended" {
			t.Errorf("close %d %q", code, reason)
		}
	})
}

// newEnvSameServer is a second browser (its own cookies) on e's server.
func newEnvSameServer(t *testing.T, e *testEnv) *testEnv {
	t.Helper()
	other := *e
	jar, _ := cookiejar.New(nil)
	other.client = &http.Client{Jar: jar, CheckRedirect: e.client.CheckRedirect}
	return &other
}

func isTimeout(err error) bool {
	var ne net.Error
	return err != nil && errors.As(err, &ne) && ne.Timeout()
}

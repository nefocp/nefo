package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nefocp/nefo/internal/hosting"
)

// The tests' stand-ins for the tools' internal servers (httptest) listen
// on high ports as the user running the tests, which hosting.DialDBTool
// refuses (TestDBToolTransport): the other proxy tests reach them directly.
func init() {
	dialDBTool = func(ctx context.Context, addr string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", addr)
	}
}

// AUTH-4: the proxy reaches a tool's internal server only through
// dialDBTool, whose real one (hosting.DialDBTool) refuses a port any user
// may open: such a port could be someone else's, who would get the token
// and the database passwords.
func TestDBToolTransport(t *testing.T) {
	e := newEnv(t)
	b := newDBToolBackend(t)
	addr := strings.TrimPrefix(b.srv.URL, "http://")
	if c, err := hosting.DialDBTool(context.Background(), addr); err == nil {
		c.Close()
		t.Fatalf("hosting.DialDBTool connected to %s", addr)
	}

	saved := dialDBTool
	t.Cleanup(func() { dialDBTool = saved })
	var dialed []string
	dialDBTool = func(ctx context.Context, a string) (net.Conn, error) {
		dialed = append(dialed, a)
		return nil, errors.New("refusing to send the database tool's requests: a process of user 1000 listens there")
	}
	rec := b.proxy(t, e, toolAdminer, httptest.NewRequest("GET", "/adminer/?username=root", nil))
	if rec.Code != http.StatusBadGateway || b.hits != 0 || len(dialed) == 0 || dialed[0] != addr {
		t.Fatalf("code %d, backend hits %d, dialed %q", rec.Code, b.hits, dialed)
	}

	// A unix socket: the URL's host is localhost, the dial gets the socket.
	host, rt := dbToolTransport("unix:/run/nefo-dbtools/adminer.sock")
	if host != "localhost" {
		t.Errorf("host %q", host)
	}
	dialed = nil
	req, _ := http.NewRequest("GET", "http://localhost/x", nil)
	if _, err := rt.RoundTrip(req); err == nil || len(dialed) != 1 || dialed[0] != "unix:/run/nefo-dbtools/adminer.sock" {
		t.Fatalf("err %v, dialed %q", err, dialed)
	}
	// One transport per address.
	if _, rt2 := dbToolTransport("unix:/run/nefo-dbtools/adminer.sock"); rt2 != rt {
		t.Error("a new transport for the same address")
	}
	if _, rt3 := dbToolTransport("unix:/run/nefo-dbtools/phpmyadmin.sock"); rt3 == rt {
		t.Error("two addresses share a transport")
	}
}

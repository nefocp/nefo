//go:build unix

package gitdeploy

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// socketClient sends requests to the listener's socket, as the web
// servers do.
func socketClient(path string) *http.Client {
	return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", path)
		},
	}}
}

func TestListenSocketServesWebhooks(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nefo-git")
	path := filepath.Join(dir, "webhook.sock")
	// A folder left with too many rights, and a stale socket of a killed
	// panel in it.
	if err := os.Mkdir(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	os.Chmod(dir, 0o777)
	stale, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	stale.(*net.UnixListener).SetUnlinkOnClose(false)
	stale.Close()

	ln, err := ListenSocket(path, os.Getgid())
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o755 {
		t.Fatalf("folder: %v %v", fi.Mode(), err)
	}
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&os.ModeSocket == 0 || fi.Mode().Perm() != 0o660 {
		t.Fatalf("socket: %v %v", fi.Mode(), err)
	}
	if st := fi.Sys().(*syscall.Stat_t); int(st.Gid) != os.Getgid() {
		t.Fatalf("socket group %d, want %d", st.Gid, os.Getgid())
	}

	h, d := newTestHook()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, ln, h) }()

	req, _ := http.NewRequest(http.MethodPost, "http://localhost/git/7", strings.NewReader(pushMain))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Real-IP", "140.82.115.1")
	for k, v := range github(pushMain) {
		req.Header.Set(k, v)
	}
	resp, err := socketClient(path).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted || d.count() != 1 {
		t.Fatalf("status %d, %d deploys", resp.StatusCode, d.count())
	}
	d.mu.Lock()
	ip := d.calls[0].IP
	d.mu.Unlock()
	if ip != "140.82.115.1" {
		t.Errorf("sender %q: the web server's X-Real-IP counts on the socket", ip)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Serve did not stop")
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("the socket is still there after the listener stopped: %v", err)
	}
	// Without the panel a webhook fails at once; nothing waits.
	if _, err := socketClient(path).Post("http://localhost/git/7", "application/json", strings.NewReader(pushMain)); err == nil {
		t.Error("a webhook reached a stopped listener")
	}
}

func TestListenSocketWithoutGroup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nefo-git", "webhook.sock")
	ln, err := ListenSocket(path, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if fi, err := os.Lstat(path); err != nil || fi.Mode().Perm() != 0o666 {
		t.Fatalf("socket: %v %v", fi.Mode(), err)
	}
}

// The folder is the protection: whatever is at its path is replaced by a
// real folder, and nothing is created through a link.
func TestListenSocketReplacesLinkedFolder(t *testing.T) {
	base := t.TempDir()
	elsewhere := filepath.Join(base, "elsewhere")
	if err := os.Mkdir(elsewhere, 0o777); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "nefo-git")
	if err := os.Symlink(elsewhere, dir); err != nil {
		t.Fatal(err)
	}
	ln, err := ListenSocket(filepath.Join(dir, "webhook.sock"), -1)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("folder: %v %v", fi.Mode(), err)
	}
	if names, _ := os.ReadDir(elsewhere); len(names) != 0 {
		t.Fatalf("created through the link: %v", names)
	}
}

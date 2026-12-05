package api

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nefocp/nefo/internal/backup"
	"golang.org/x/crypto/ssh"
)

// A changed SFTP host key met while reading a backup or scanning the storage
// is answered like "Test and save": 409 with both fingerprints, not a 500
// with English text.
func TestOpErrorSFTPHostKeyChanged(t *testing.T) {
	key := func() ssh.PublicKey {
		pub, _, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		k, err := ssh.NewPublicKey(pub)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	got, want := key(), key()
	s := &Server{}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/backups/1/preview", nil)
	s.opError(w, r, fmt.Errorf("reading the backup: %w", &backup.HostKeyError{Got: got, Want: want}))
	if w.Code != http.StatusConflict {
		t.Fatalf("status %d, want 409: %s", w.Code, w.Body)
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["error"] != "backup_sftp_host_key_changed" || body["detail"] != ssh.FingerprintSHA256(got) ||
		body["new_fingerprint"] != ssh.FingerprintSHA256(got) || body["old_fingerprint"] != ssh.FingerprintSHA256(want) {
		t.Fatalf("answer %v", body)
	}
}

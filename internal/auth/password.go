// Package auth contains password hashing, TOTP two-factor codes, session
// tokens and login rate limiting.
package auth

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/nefocp/nefo/internal/secure"
)

var bcryptCost = 12

// UseFastHashesForTests lowers the bcrypt cost for the tests of other
// packages (internal/api signs in hundreds of times; at cost 12 under the
// race detector that alone takes minutes). Never called by the panel.
func UseFastHashesForTests() { bcryptCost = bcrypt.MinCost }

// HashPassword returns a bcrypt hash of pw.
func HashPassword(pw string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(pw), bcryptCost)
	return string(b), err
}

// CheckPassword reports whether pw matches hash.
func CheckPassword(hash, pw string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}

var dummyHash = sync.OnceValue(func() []byte {
	h, _ := bcrypt.GenerateFromPassword([]byte("timing-equaliser"), bcryptCost)
	return h
})

// BurnPasswordCheck spends the same time as CheckPassword. Call it when the
// username does not exist, so response times do not reveal valid usernames.
func BurnPasswordCheck(pw string) {
	_ = bcrypt.CompareHashAndPassword(dummyHash(), []byte(pw))
}

// ErrBusy is returned by VerifyPassword when other password checks keep
// every slot busy for longer than a request waits.
var ErrBusy = errors.New("too many password checks at once")

// CheckSlots bounds how many bcrypt comparisons run at once. Each takes a
// quarter of a second of one CPU core at cost 12, so without a bound a
// flood of sign-in attempts from many addresses (each within its own
// limit) would take all of the server's CPU. A check waits up to wait for
// a free slot.
type CheckSlots struct {
	slots chan struct{}
	wait  time.Duration
}

// NewCheckSlots allows n checks at once; others wait up to wait.
func NewCheckSlots(n int, wait time.Duration) *CheckSlots {
	return &CheckSlots{slots: make(chan struct{}, max(n, 1)), wait: wait}
}

// passwordChecks are the panel's slots: at most half of the CPU cores, one
// or two, and a request waits up to two seconds for its turn.
var passwordChecks = NewCheckSlots(min(max(runtime.NumCPU()/2, 1), 2), 2*time.Second)

// Acquire waits for a free slot and returns the function that frees it,
// or ErrBusy (or the context's error) when none frees up in time.
func (c *CheckSlots) Acquire(ctx context.Context) (func(), error) {
	select {
	case c.slots <- struct{}{}:
	default:
		t := time.NewTimer(c.wait)
		defer t.Stop()
		select {
		case c.slots <- struct{}{}:
		case <-t.C:
			return nil, ErrBusy
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	var once sync.Once
	return func() { once.Do(func() { <-c.slots }) }, nil
}

// Verify reports whether pw matches hash, as CheckPassword does, once a
// slot is free. An empty hash (an unknown account) spends the same time
// and reports false.
func (c *CheckSlots) Verify(ctx context.Context, hash, pw string) (bool, error) {
	release, err := c.Acquire(ctx)
	if err != nil {
		return false, err
	}
	defer release()
	if hash == "" {
		BurnPasswordCheck(pw)
		return false, nil
	}
	return CheckPassword(hash, pw), nil
}

// VerifyPassword is CheckSlots.Verify with the panel's slots: every
// password check of a request (sign-in, password change, turning 2FA off,
// a new API key) goes through it.
func VerifyPassword(ctx context.Context, hash, pw string) (bool, error) {
	return passwordChecks.Verify(ctx, hash, pw)
}

// NewPassword returns a random password for new or reset accounts.
func NewPassword() string {
	return secure.String(20, secure.PasswordChars)
}

package auth

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// RFC 6238 appendix B test vectors (SHA-1), truncated to 6 digits.
func TestTOTPVectors(t *testing.T) {
	secret := b32.EncodeToString([]byte("12345678901234567890"))
	cases := []struct {
		unix int64
		want string
	}{
		{59, "287082"},
		{1111111109, "081804"},
		{1111111111, "050471"},
		{1234567890, "005924"},
		{2000000000, "279037"},
	}
	for _, c := range cases {
		counter, ok := VerifyTOTP(secret, c.want, time.Unix(c.unix, 0))
		if !ok {
			t.Errorf("t=%d: code %s rejected", c.unix, c.want)
		}
		if want := uint64(c.unix / 30); counter != want {
			t.Errorf("t=%d: counter %d, want %d", c.unix, counter, want)
		}
	}
}

func TestTOTPRejects(t *testing.T) {
	secret := NewTOTPSecret()
	now := time.Unix(1_800_000_000, 0)
	key, _ := b32.DecodeString(secret)
	good := totpCode(key, uint64(now.Unix()/30))

	if _, ok := VerifyTOTP(secret, good, now); !ok {
		t.Fatal("current code rejected")
	}
	if _, ok := VerifyTOTP(secret, good[:3]+" "+good[3:], now); !ok {
		t.Error("code with a space in the middle rejected")
	}
	if _, ok := VerifyTOTP(secret, good, now.Add(3*time.Minute)); ok {
		t.Error("code accepted three minutes later")
	}
	for _, bad := range []string{"", "12345", "1234567", "abcdef"} {
		if _, ok := VerifyTOTP(secret, bad, now); ok {
			t.Errorf("accepted %q", bad)
		}
	}
	if _, ok := VerifyTOTP("not base32!", good, now); ok {
		t.Error("accepted invalid secret")
	}
}

func TestTOTPURI(t *testing.T) {
	uri := TOTPURI("Nefo", "admin", "ABC")
	if !strings.HasPrefix(uri, "otpauth://totp/Nefo:admin?") || !strings.Contains(uri, "secret=ABC") {
		t.Errorf("unexpected URI %s", uri)
	}
}

func TestLimiter(t *testing.T) {
	l := NewLimiter(3, time.Minute, 10*time.Minute)
	now := time.Unix(1000, 0)
	for i := 0; i < 2; i++ {
		l.Fail("ip", now)
	}
	if ok, _ := l.Check("ip", now); !ok {
		t.Fatal("locked after 2 failures, max is 3")
	}
	l.Fail("ip", now)
	ok, wait := l.Check("ip", now)
	if ok || wait != 10*time.Minute {
		t.Fatalf("after 3 failures: ok=%v wait=%v", ok, wait)
	}
	if ok, _ := l.Check("other", now); !ok {
		t.Error("another key was locked")
	}
	if ok, _ := l.Check("ip", now.Add(11*time.Minute)); !ok {
		t.Error("still locked after the lockout")
	}
	// Failures spread over more than the window do not add up.
	l2 := NewLimiter(2, time.Minute, time.Hour)
	l2.Fail("ip", now)
	l2.Fail("ip", now.Add(2*time.Minute))
	if ok, _ := l2.Check("ip", now.Add(2*time.Minute)); !ok {
		t.Error("failures outside the window were counted together")
	}
}

func TestPassword(t *testing.T) {
	h, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !CheckPassword(h, "correct horse battery staple") || CheckPassword(h, "wrong") {
		t.Error("CheckPassword gave the wrong answer")
	}
	if p := NewPassword(); len(p) != 20 {
		t.Errorf("NewPassword length %d", len(p))
	}
}

// Begin reserves attempts: failures and attempts still running together
// never pass the limit, however many start at once.
func TestLimiterBegin(t *testing.T) {
	l := NewLimiter(5, time.Minute, 10*time.Minute)
	now := time.Unix(1000, 0)
	var running int
	for i := 0; i < 60; i++ {
		ok, locked, wait := l.Begin("ip", now)
		if ok {
			running++
			continue
		}
		if locked || wait != BusyWait {
			t.Fatalf("attempt %d: locked %v wait %v, want busy", i, locked, wait)
		}
	}
	if running != 5 {
		t.Fatalf("%d attempts reserved at once, want 5", running)
	}
	if ok, _, _ := l.Begin("other", now); !ok {
		t.Error("another key was refused")
	}
	l.Done("other", false, now)
	// One ends without failing: one more may start.
	l.Done("ip", false, now)
	if ok, _, _ := l.Begin("ip", now); !ok {
		t.Fatal("refused after an attempt ended")
	}
	// All five fail: the key is locked, and the fifth failure ends the
	// last reservation in the same step.
	for i := 0; i < 5; i++ {
		l.Done("ip", true, now)
	}
	ok, locked, wait := l.Begin("ip", now)
	if ok || !locked || wait != 10*time.Minute {
		t.Fatalf("after 5 failures: ok %v locked %v wait %v", ok, locked, wait)
	}
	if ok, _ := l.Check("ip", now); ok {
		t.Error("Check does not see the lockout")
	}
	if ok, _, _ := l.Begin("ip", now.Add(11*time.Minute)); !ok {
		t.Error("still locked after the lockout")
	}
}

// Failures recorded before count with the attempts running, a success
// keeps other running attempts reserved, and an entry with nothing left
// is dropped.
func TestLimiterBeginWithFailures(t *testing.T) {
	l := NewLimiter(5, time.Minute, 10*time.Minute)
	now := time.Unix(1000, 0)
	for i := 0; i < 3; i++ {
		l.Fail("ip", now)
	}
	n := 0
	for i := 0; i < 10; i++ {
		if ok, _, _ := l.Begin("ip", now); ok {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("with 3 failures, %d attempts reserved, want 2", n)
	}
	l.Reset("ip") // one succeeded
	if ok, _, _ := l.Begin("ip", now); !ok {
		t.Fatal("refused after a success")
	}
	// Failures older than the window do not count.
	l2 := NewLimiter(2, time.Minute, time.Hour)
	l2.Fail("ip", now)
	if ok, _, _ := l2.Begin("ip", now.Add(2*time.Minute)); !ok {
		t.Fatal("an old failure counted")
	}
	l2.Done("ip", false, now.Add(2*time.Minute))
	if len(l2.entries) != 0 {
		t.Errorf("entries kept: %v", l2.entries)
	}
}

// CheckSlots never runs more checks at once than it has slots, and a
// check that waits too long gets ErrBusy.
func TestCheckSlots(t *testing.T) {
	c := NewCheckSlots(2, 50*time.Millisecond)
	ctx := context.Background()
	r1, err1 := c.Acquire(ctx)
	r2, err2 := c.Acquire(ctx)
	if err1 != nil || err2 != nil {
		t.Fatal(err1, err2)
	}
	start := time.Now()
	if _, err := c.Acquire(ctx); !errors.Is(err, ErrBusy) {
		t.Fatalf("third check: %v, want ErrBusy", err)
	}
	if d := time.Since(start); d < 40*time.Millisecond {
		t.Errorf("gave up after %v without waiting", d)
	}
	if _, err := c.Verify(ctx, "", "x"); !errors.Is(err, ErrBusy) {
		t.Fatalf("Verify while busy: %v", err)
	}
	r1()
	r1() // twice is harmless
	r3, err := c.Acquire(ctx)
	if err != nil {
		t.Fatalf("after a release: %v", err)
	}
	r2()
	r3()

	// Many at once: at most two run.
	c = NewCheckSlots(2, 5*time.Second)
	var mu sync.Mutex
	cur, most := 0, 0
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			release, err := c.Acquire(ctx)
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			cur++
			most = max(most, cur)
			mu.Unlock()
			time.Sleep(5 * time.Millisecond)
			mu.Lock()
			cur--
			mu.Unlock()
			release()
		}()
	}
	wg.Wait()
	if most != 2 {
		t.Errorf("%d checks ran at once, want 2", most)
	}

	// Verify checks the password.
	UseFastHashesForTests()
	h, _ := HashPassword("correct horse battery staple")
	if ok, err := c.Verify(ctx, h, "correct horse battery staple"); !ok || err != nil {
		t.Errorf("right password: %v %v", ok, err)
	}
	if ok, err := c.Verify(ctx, h, "wrong"); ok || err != nil {
		t.Errorf("wrong password: %v %v", ok, err)
	}
	if ok, err := c.Verify(ctx, "", "anything"); ok || err != nil {
		t.Errorf("unknown account: %v %v", ok, err)
	}
	// A cancelled request stops waiting.
	c = NewCheckSlots(1, time.Minute)
	hold, _ := c.Acquire(ctx)
	defer hold()
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := c.Acquire(cctx); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

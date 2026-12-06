package jobs

import (
	"context"
	"errors"
	"testing"
	"time"
)

// A job aside (the disk usage scan) neither waits for the other jobs nor
// holds them up; one of its kind runs at a time, and it can be stopped.
func TestAsideRunsBesideTheOtherJobs(t *testing.T) {
	m := newManager()
	scan, err := m.StartAside("disk_usage", "", time.Minute, func(ctx context.Context, j *Job) error {
		j.Logf("Measuring /")
		<-ctx.Done()
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Busy() {
		t.Fatal("a job aside makes the others wait")
	}
	if !scan.Snapshot().Aside {
		t.Error("the snapshot does not say the scan runs aside")
	}
	if _, err := m.StartAside("disk_usage", "", time.Minute, func(context.Context, *Job) error { return nil }); !errors.Is(err, ErrBusy) {
		t.Fatalf("a second scan: %v, want ErrBusy", err)
	}

	// A backup starts meanwhile, and holds up the next ordinary job.
	release := make(chan struct{})
	backup, err := m.Start("backup", "example.com", time.Minute, func(ctx context.Context, j *Job) error {
		<-release
		return nil
	})
	if err != nil {
		t.Fatalf("a job while a scan runs: %v", err)
	}
	if !m.Busy() {
		t.Fatal("Busy does not count the backup")
	}
	if _, err := m.Start("other", "", time.Minute, func(context.Context, *Job) error { return nil }); !errors.Is(err, ErrBusy) {
		t.Fatalf("two ordinary jobs at once: %v", err)
	}
	close(release)
	if s := waitDone(t, backup); s.Status != StatusSucceeded || s.Aside {
		t.Fatalf("backup: %+v", s)
	}

	// Many jobs later the scan is still remembered, with its log.
	for i := 0; i < keepJobs+5; i++ {
		var j *Job
		deadline := time.Now().Add(5 * time.Second)
		for {
			j, err = m.Start("quick", "", time.Minute, func(context.Context, *Job) error { return nil })
			if err == nil || !errors.Is(err, ErrBusy) || time.Now().After(deadline) {
				break
			}
			time.Sleep(time.Millisecond)
		}
		if err != nil {
			t.Fatal(err)
		}
		waitDone(t, j)
	}
	if got, ok := m.Get(scan.ID()); !ok || got.Snapshot().Log[0] != "Measuring /" {
		t.Fatal("the running scan was forgotten")
	}
	if n := len(m.Recent()); n > keepJobs+1 {
		t.Fatalf("%d jobs remembered", n)
	}

	if !m.Cancel(scan.ID()) {
		t.Fatal("Cancel did not find the scan")
	}
	if s := waitDone(t, scan); s.Status != StatusFailed || s.Error != context.Canceled.Error() {
		t.Fatalf("scan: %+v", s)
	}
	// Its place is free again.
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, err := m.StartAside("disk_usage", "", time.Minute, func(context.Context, *Job) error { return nil })
		if err == nil {
			break
		}
		if !errors.Is(err, ErrBusy) || time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Stopping the panel waits for the jobs, but stops a job aside at once.
func TestWaitStopsJobsAside(t *testing.T) {
	m := newManager()
	scan, err := m.StartAside("disk_usage", "", time.Hour, func(ctx context.Context, j *Job) error {
		<-ctx.Done()
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m.Wait(ctx)
	if ctx.Err() != nil {
		t.Fatal("Wait waited for the scan")
	}
	if s := scan.Snapshot(); s.Status != StatusFailed || s.Error != context.Canceled.Error() {
		t.Fatalf("scan: %+v", s)
	}
}

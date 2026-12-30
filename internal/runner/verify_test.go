package runner

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/huanfeng/starfilesync/internal/backup"
)

func TestVerify_RecordsAndPublishes(t *testing.T) {
	st := openStore(t)
	r, ctx := newTestRunner(t, st, time.Now, success)
	var mu sync.Mutex
	var evs []Event
	r.Subscribe(func(e Event) { mu.Lock(); evs = append(evs, e); mu.Unlock() })
	res := backup.VerifyResult{Snapshots: 1, Files: 3, Errors: []string{"missing blob"}}
	r.verify = func(context.Context, string) (backup.VerifyResult, error) { return res, nil }
	r.Start(ctx)

	if !r.verifyDue(ctx, "r9") {
		t.Fatal("a repo that was never verified must be due")
	}
	run := func(n int) {
		t.Helper()
		if err := r.VerifyRepo("r9"); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "verify event", func() bool { mu.Lock(); defer mu.Unlock(); return len(evs) == n && !r.Verifying("r9") })
	}
	run(1)
	if rec := r.LastVerify(ctx, "r9"); rec == nil || rec.OK {
		t.Fatalf("record = %+v", rec)
	}
	if !r.verifyDue(ctx, "r9") {
		t.Fatal("a failed verify must be retried")
	}
	res.Errors = nil
	run(2)
	if rec := r.LastVerify(ctx, "r9"); rec == nil || !rec.OK {
		t.Fatalf("record = %+v", rec)
	}
	if r.verifyDue(ctx, "r9") {
		t.Fatal("a fresh successful verify must not be due")
	}
	mu.Lock()
	defer mu.Unlock()
	if !evs[0].Verify || evs[0].Run.Status != backup.StatusFailed {
		t.Errorf("first event = %+v", evs[0])
	}
	if evs[1].Run.Status != backup.StatusSuccess || evs[1].PrevStatus != backup.StatusFailed {
		t.Errorf("second event = %+v", evs[1])
	}
}

func TestVerify_WaitsForBackupAndRejectsSecond(t *testing.T) {
	st := openStore(t)
	r, ctx := newTestRunner(t, st, time.Now, success)
	called := make(chan struct{})
	r.verify = func(context.Context, string) (backup.VerifyResult, error) {
		close(called)
		return backup.VerifyResult{}, nil
	}
	r.Start(ctx)
	lock := r.repoLock("r9")
	if err := lock.lock(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.VerifyRepo("r9"); err != nil {
		t.Fatal(err)
	}
	if err := r.VerifyRepo("r9"); !errors.Is(err, ErrVerifyRunning) {
		t.Fatalf("second verify: %v", err)
	}
	select {
	case <-called:
		t.Fatal("verify ran while the repo was locked by a backup")
	case <-time.After(50 * time.Millisecond):
	}
	lock.unlock()
	<-called
	waitFor(t, "verify end", func() bool { return !r.Verifying("r9") })
	if r.LastVerify(ctx, "r9") != nil {
		t.Error("an empty repo must not be recorded")
	}
}

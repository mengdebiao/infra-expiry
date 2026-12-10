package identity

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPasswordVerifierRejectsUnboundedHashParameters(t *testing.T) {
	v := newPasswordVerifier()
	for _, hash := range []string{"", "$argon2id$v=19$m=4294967295,t=3,p=2$c2FsdHNhbHRzYWx0c2FsdA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "$argon2id$v=19$m=65536,t=999,p=2$c2FsdHNhbHRzYWx0c2FsdA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", strings.Repeat("x", 4096)} {
		ok, e := v.verify(context.Background(), hash, "test-password")
		if e != nil || ok {
			t.Fatalf("unsafe hash accepted: %v %v", ok, e)
		}
	}
}
func TestPasswordWorkRejectsExcessWaiters(t *testing.T) {
	v := newPasswordVerifier()
	v.slots <- struct{}{}
	stop := queuePasswordWaiter(t, v)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, e := v.hash(ctx, "test-password")
	stop()
	<-v.slots
	if !errors.Is(e, errPasswordWorkBusy) {
		t.Fatalf("excess password waiter was not rejected as busy: %v", e)
	}
	if _, e := v.hash(context.Background(), "test-password"); e != nil {
		t.Fatalf("canceled waiter leaked admission: %v", e)
	}
}
func TestPasswordWorkHasItsOwnWaitDeadline(t *testing.T) {
	v := newPasswordVerifier()
	v.slots <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, e := v.hash(ctx, "test-password")
	<-v.slots
	if !errors.Is(e, errPasswordWorkBusy) {
		t.Fatalf("password admission did not expire as busy before the caller's deadline: %v", e)
	}
	if _, e := v.hash(context.Background(), "test-password"); e != nil {
		t.Fatalf("expired waiter leaked admission: %v", e)
	}
}

type passwordWaitContext struct {
	context.Context
	ready chan struct{}
	once  sync.Once
}

func (ctx *passwordWaitContext) Done() <-chan struct{} {
	ctx.once.Do(func() { close(ctx.ready) })
	return ctx.Context.Done()
}

// The occupied worker forces acquire to evaluate Done only after admission.
func queuePasswordWaiter(t *testing.T, v *passwordVerifier) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	wait := &passwordWaitContext{Context: ctx, ready: make(chan struct{})}
	finished := make(chan error, 1)
	go func() {
		_, e := v.hash(wait, "queued-test-password")
		finished <- e
	}()
	select {
	case <-wait.ready:
	case <-time.After(time.Second):
		cancel()
		t.Fatal("password request did not enter admission")
	}
	return func() {
		cancel()
		if e := <-finished; !errors.Is(e, context.Canceled) {
			t.Errorf("queued password cancellation was lost: %v", e)
		}
	}
}
func TestPasswordWorkWaitIsBoundedAndCancelable(t *testing.T) {
	v := newPasswordVerifier()
	v.slots <- struct{}{}
	defer func() { <-v.slots }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, e := v.hash(ctx, "test-password"); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatalf("unbounded password work: %v", e)
	}
}
func TestPasswordRoundTripRejectsWrongPassword(t *testing.T) {
	v := newPasswordVerifier()
	hash, e := v.hash(context.Background(), "correct-test-password")
	if e != nil {
		t.Fatal(e)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Fatal("password hash strength changed")
	}
	if ok, e := v.verify(context.Background(), hash, "correct-test-password"); e != nil || !ok {
		t.Fatalf("valid password rejected: %v", e)
	}
	if ok, e := v.verify(context.Background(), hash, "wrong-test-password"); e != nil || ok {
		t.Fatal("wrong password accepted")
	}
}

func TestPasswordWorkReclaimsMemoryBeforeNextOperation(t *testing.T) {
	if os.Getenv("IDENTITY_PASSWORD_RECLAIM_CASE") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestPasswordWorkReclaimsMemoryBeforeNextOperation$")
		cmd.Env = append(os.Environ(), "IDENTITY_PASSWORD_RECLAIM_CASE=1", "GOGC=off", "GOMEMLIMIT=off")
		if output, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("password reclamation check failed: %v\n%s", e, output)
		}
		return
	}
	// Disabling automatic collection makes retained Argon2 work buffers
	// observable. Serialized work must release its large allocation before
	// allowing the next request to allocate another one.
	runtime.GC()
	var baseline runtime.MemStats
	runtime.ReadMemStats(&baseline)
	v := newPasswordVerifier()
	hash, e := v.hash(context.Background(), "correct-test-password")
	if e != nil {
		t.Fatal(e)
	}
	check := func() {
		t.Helper()
		var current runtime.MemStats
		runtime.ReadMemStats(&current)
		if current.HeapAlloc > baseline.HeapAlloc+8*1024*1024 {
			t.Fatalf("finished password work retains %d bytes beyond baseline", current.HeapAlloc-baseline.HeapAlloc)
		}
	}
	check()
	for i := 0; i < 3; i++ {
		if ok, e := v.verify(context.Background(), hash, "correct-test-password"); e != nil || !ok {
			t.Fatalf("valid password rejected: %v %v", ok, e)
		}
		check()
	}
}

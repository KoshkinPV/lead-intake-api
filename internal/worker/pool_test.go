package worker

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KoshkinPV/lead-intake-api/internal/model"
	"github.com/KoshkinPV/lead-intake-api/internal/store"
)

type flakyNotifier struct {
	failBefore atomic.Int32
	calls      atomic.Int32
}

func (f *flakyNotifier) SendLead(_ context.Context, _ model.Lead) error {
	n := f.calls.Add(1)
	if n <= f.failBefore.Load() {
		return errors.New("temporary telegram error")
	}
	return nil
}

func TestPoolRetryAndGracefulDrain(t *testing.T) {
	st, err := store.NewFileStore(filepath.Join(t.TempDir(), "leads.json"))
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	lead, err := st.Create(model.Lead{Name: "Ivan", Phone: "+79990001122"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	notifier := &flakyNotifier{}
	notifier.failBefore.Store(1) // fail once, succeed on retry #2

	pool := NewPool(Config{
		Workers:      2,
		QueueSize:    10,
		MaxAttempts:  3,
		RetryBackoff: 10 * time.Millisecond,
	}, notifier, st)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pool.Start(ctx)

	if err := pool.Enqueue(lead); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}

	shutCtx, shutCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer shutCancel()
	if err := pool.Shutdown(shutCtx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	got, err := st.GetByID(lead.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.NotifyStatus != model.NotifyStatusSent {
		t.Fatalf("expected status sent, got %q (err=%q)", got.NotifyStatus, got.NotifyError)
	}
	if got.Attempts != 2 {
		t.Fatalf("expected 2 attempts, got %d", got.Attempts)
	}
}

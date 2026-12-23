package worker

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/KoshkinPV/lead-intake-api/internal/model"
	"github.com/KoshkinPV/lead-intake-api/internal/notify"
	"github.com/KoshkinPV/lead-intake-api/internal/store"
)

// ErrQueueFull is returned when the background notification queue is saturated.
var ErrQueueFull = errors.New("notification queue is full")

// Config controls worker pool concurrency and retry behavior.
type Config struct {
	Workers      int
	QueueSize    int
	MaxAttempts  int
	RetryBackoff time.Duration
}

// Pool processes lead notification jobs asynchronously using a bounded worker pool.
type Pool struct {
	notifier     notify.Notifier
	store        store.LeadStore
	jobs         chan model.Lead
	workers      int
	maxAttempts  int
	retryBackoff time.Duration
	wg           sync.WaitGroup
	mu           sync.RWMutex
	closed       bool
}

func NewPool(cfg Config, notifier notify.Notifier, st store.LeadStore) *Pool {
	if cfg.Workers <= 0 {
		cfg.Workers = 4
	}
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = 128
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = 3
	}
	if cfg.RetryBackoff <= 0 {
		cfg.RetryBackoff = 500 * time.Millisecond
	}
	return &Pool{
		notifier:     notifier,
		store:        st,
		jobs:         make(chan model.Lead, cfg.QueueSize),
		workers:      cfg.Workers,
		maxAttempts:  cfg.MaxAttempts,
		retryBackoff: cfg.RetryBackoff,
	}
}

// Start launches the worker goroutines.
func (p *Pool) Start(ctx context.Context) {
	for i := range p.workers {
		p.wg.Add(1)
		go p.runWorker(ctx, i+1)
	}
}

// Enqueue adds a lead to the notification queue without blocking.
func (p *Pool) Enqueue(lead model.Lead) error {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.closed {
		return ErrQueueFull
	}
	select {
	case p.jobs <- lead:
		return nil
	default:
		return ErrQueueFull
	}
}

// QueueDepth returns the number of jobs currently waiting in the queue.
func (p *Pool) QueueDepth() int {
	return len(p.jobs)
}

// Shutdown closes the queue and waits for workers to drain pending jobs or ctx to expire.
func (p *Pool) Shutdown(ctx context.Context) error {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		close(p.jobs)
	}
	p.mu.Unlock()

	done := make(chan struct{})
	go func() {
		p.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *Pool) runWorker(ctx context.Context, id int) {
	defer p.wg.Done()
	for lead := range p.jobs {
		p.process(ctx, id, lead)
	}
}

func (p *Pool) process(ctx context.Context, workerID int, lead model.Lead) {
	var lastErr error
	for attempt := 1; attempt <= p.maxAttempts; attempt++ {
		if ctx.Err() != nil {
			lastErr = ctx.Err()
			break
		}
		err := p.notifier.SendLead(ctx, lead)
		if err == nil {
			if updateErr := p.store.UpdateNotifyStatus(lead.ID, model.NotifyStatusSent, "", attempt); updateErr != nil {
				log.Printf("worker %d: update status for %s failed: %v", workerID, lead.ID, updateErr)
			}
			return
		}
		lastErr = err
		if attempt < p.maxAttempts {
			delay := p.retryBackoff * time.Duration(1<<(attempt-1))
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				lastErr = ctx.Err()
			case <-timer.C:
			}
		}
	}

	errMsg := ""
	if lastErr != nil {
		errMsg = lastErr.Error()
	}
	log.Printf("worker %d: lead %s notification failed after %d attempt(s): %s", workerID, lead.ID, p.maxAttempts, errMsg)
	if updateErr := p.store.UpdateNotifyStatus(lead.ID, model.NotifyStatusFailed, errMsg, p.maxAttempts); updateErr != nil {
		log.Printf("worker %d: update failed status for %s: %v", workerID, lead.ID, updateErr)
	}
}

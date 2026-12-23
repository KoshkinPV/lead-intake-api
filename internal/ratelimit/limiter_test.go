package ratelimit

import (
	"testing"
	"time"
)

func TestLimiterBurstAndRefill(t *testing.T) {
	lim := New(2, time.Minute, 2)
	current := time.Date(2026, 12, 23, 6, 0, 0, 0, time.UTC)
	lim.now = func() time.Time { return current }

	// First two requests consume burst tokens.
	if ok, _ := lim.Allow("1.2.3.4"); !ok {
		t.Fatal("first request should be allowed")
	}
	if ok, _ := lim.Allow("1.2.3.4"); !ok {
		t.Fatal("second request should be allowed")
	}
	// Third request from same IP should be denied.
	if ok, retry := lim.Allow("1.2.3.4"); ok || retry <= 0 {
		t.Fatalf("third request should be denied with retry > 0, got ok=%t retry=%v", ok, retry)
	}
	// Different IP is independent.
	if ok, _ := lim.Allow("5.6.7.8"); !ok {
		t.Fatal("request from another IP should be allowed")
	}

	// Advance 30s -> 1 token refilled (2/min).
	current = current.Add(30 * time.Second)
	if ok, _ := lim.Allow("1.2.3.4"); !ok {
		t.Fatal("request after refill should be allowed")
	}
}

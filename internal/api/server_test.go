package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/KoshkinPV/lead-intake-api/internal/model"
	"github.com/KoshkinPV/lead-intake-api/internal/ratelimit"
	"github.com/KoshkinPV/lead-intake-api/internal/store"
)

type spyEnqueuer struct {
	leads []model.Lead
}

func (s *spyEnqueuer) Enqueue(lead model.Lead) error {
	s.leads = append(s.leads, lead)
	return nil
}

func (s *spyEnqueuer) QueueDepth() int {
	return len(s.leads)
}

func TestCreateLeadValidationRateLimitAndAdmin(t *testing.T) {
	st, err := store.NewFileStore(filepath.Join(t.TempDir(), "leads.json"))
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	eq := &spyEnqueuer{}
	lim := ratelimit.New(2, time.Minute, 2)
	srv := NewServer(st, eq, lim, "secret-token")
	h := srv.Handler()

	// 1. Health check
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("health expected 200, got %d", rec.Code)
	}

	// 2. Invalid payload (missing contact) -> 422
	badBody := []byte(`{"name":"Anna"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/leads", bytes.NewReader(badBody))
	req.RemoteAddr = "10.0.0.1:1234"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. Valid webhook lead -> 202 Accepted
	goodBody := []byte(`{"name":"Anna","phone":"+79991234567","source":"landing"}`)
	req = httptest.NewRequest(http.MethodPost, "/webhook/leads", bytes.NewReader(goodBody))
	req.RemoteAddr = "10.0.0.1:1234"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d: %s", rec.Code, rec.Body.String())
	}
	var created model.Lead
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created lead: %v", err)
	}
	if created.ID == "" || created.NotifyStatus != model.NotifyStatusPending {
		t.Fatalf("unexpected created lead: %+v", created)
	}
	if len(eq.leads) != 1 {
		t.Fatalf("expected 1 enqueued lead, got %d", len(eq.leads))
	}

	// 4. Third request from same IP exceeds burst=2 -> 429
	req = httptest.NewRequest(http.MethodPost, "/api/v1/leads", bytes.NewReader(goodBody))
	req.RemoteAddr = "10.0.0.1:1234"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d", rec.Code)
	}

	// 5. Admin list requires token
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/leads", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/leads", nil)
	req.Header.Set("X-API-Key", "secret-token")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with token, got %d", rec.Code)
	}
}

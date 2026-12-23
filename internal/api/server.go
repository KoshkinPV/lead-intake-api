package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/KoshkinPV/lead-intake-api/internal/model"
	"github.com/KoshkinPV/lead-intake-api/internal/ratelimit"
	"github.com/KoshkinPV/lead-intake-api/internal/store"
)

const maxRequestBodyBytes = 64 << 10 // 64 KiB

// Enqueuer abstracts the background notification worker pool.
type Enqueuer interface {
	Enqueue(lead model.Lead) error
	QueueDepth() int
}

// Server handles HTTP endpoints for lead intake and administration.
type Server struct {
	store      store.LeadStore
	enqueuer   Enqueuer
	limiter    *ratelimit.Limiter
	adminToken string
	mux        *http.ServeMux
}

func NewServer(st store.LeadStore, eq Enqueuer, limiter *ratelimit.Limiter, adminToken string) *Server {
	s := &Server{
		store:      st,
		enqueuer:   eq,
		limiter:    limiter,
		adminToken: adminToken,
		mux:        http.NewServeMux(),
	}
	s.routes()
	return s
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /health", s.handleHealth)

	intakeHandler := http.Handler(http.HandlerFunc(s.handleCreateLead))
	if s.limiter != nil {
		intakeHandler = s.limiter.Middleware(intakeHandler)
	}
	s.mux.Handle("POST /api/v1/leads", intakeHandler)
	s.mux.Handle("POST /webhook/leads", intakeHandler)

	s.mux.HandleFunc("GET /api/v1/leads", s.requireAdmin(s.handleListLeads))
	s.mux.HandleFunc("GET /api/v1/leads/{id}", s.requireAdmin(s.handleGetLead))
}

// Handler returns the root HTTP handler wrapped with logging and security headers.
func (s *Server) Handler() http.Handler {
	return loggingMiddleware(securityHeadersMiddleware(s.mux))
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	depth := 0
	if s.enqueuer != nil {
		depth = s.enqueuer.QueueDepth()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":      "ok",
		"queue_depth": depth,
	})
}

func (s *Server) handleCreateLead(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)

	var req model.CreateLeadRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid JSON payload: "+err.Error())
		return
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "request body must contain a single JSON object")
		return
	}

	req.Normalize()
	if err := req.Validate(); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}

	lead, err := s.store.Create(model.Lead{
		Name:         req.Name,
		Phone:        req.Phone,
		Email:        req.Email,
		Source:       req.Source,
		Message:      req.Message,
		Metadata:     req.Metadata,
		NotifyStatus: model.NotifyStatusPending,
		ClientIP:     ratelimit.ClientIP(r),
	})
	if err != nil {
		log.Printf("create lead error: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to persist lead")
		return
	}

	if s.enqueuer != nil {
		if err := s.enqueuer.Enqueue(lead); err != nil {
			log.Printf("enqueue lead %s failed: %v", lead.ID, err)
			_ = s.store.UpdateNotifyStatus(lead.ID, model.NotifyStatusFailed, err.Error(), 0)
			lead.NotifyStatus = model.NotifyStatusFailed
			lead.NotifyError = err.Error()
		}
	}

	writeJSON(w, http.StatusAccepted, lead)
}

func (s *Server) handleListLeads(w http.ResponseWriter, r *http.Request) {
	statusFilter := strings.TrimSpace(r.URL.Query().Get("status"))
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 || parsed > 500 {
			writeError(w, http.StatusBadRequest, "limit must be an integer between 1 and 500")
			return
		}
		limit = parsed
	}

	leads, err := s.store.List(statusFilter, limit)
	if err != nil {
		log.Printf("list leads error: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to load leads")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": leads,
		"count": len(leads),
	})
}

func (s *Server) handleGetLead(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	lead, err := s.store.GetByID(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "lead not found")
			return
		}
		log.Printf("get lead %s error: %v", id, err)
		writeError(w, http.StatusInternalServerError, "failed to load lead")
		return
	}
	writeJSON(w, http.StatusOK, lead)
}

func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.adminToken == "" {
			writeError(w, http.StatusForbidden, "admin endpoints disabled: ADMIN_TOKEN is not set")
			return
		}
		provided := strings.TrimSpace(r.Header.Get("X-API-Key"))
		if provided == "" {
			if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
				provided = strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
			}
		}
		if subtle.ConstantTimeCompare([]byte(provided), []byte(s.adminToken)) != 1 {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		log.Printf("%s %s -> %d (%s)", r.Method, r.URL.Path, rec.status, time.Since(start).Round(time.Millisecond))
	})
}

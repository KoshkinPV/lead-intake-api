package model

import (
	"errors"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	NotifyStatusPending = "pending"
	NotifyStatusSent    = "sent"
	NotifyStatusFailed  = "failed"
)

// Lead represents a persisted incoming webhook lead.
type Lead struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Phone        string            `json:"phone,omitempty"`
	Email        string            `json:"email,omitempty"`
	Source       string            `json:"source,omitempty"`
	Message      string            `json:"message,omitempty"`
	Metadata     map[string]string `json:"metadata,omitempty"`
	NotifyStatus string            `json:"notify_status"`
	NotifyError  string            `json:"notify_error,omitempty"`
	Attempts     int               `json:"attempts"`
	ClientIP     string            `json:"client_ip,omitempty"`
	CreatedAt    time.Time         `json:"created_at"`
	UpdatedAt    time.Time         `json:"updated_at"`
}

// CreateLeadRequest is the accepted webhook payload.
type CreateLeadRequest struct {
	Name     string            `json:"name"`
	Phone    string            `json:"phone,omitempty"`
	Email    string            `json:"email,omitempty"`
	Source   string            `json:"source,omitempty"`
	Message  string            `json:"message,omitempty"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

// Normalize trims whitespace from user-supplied fields.
func (r *CreateLeadRequest) Normalize() {
	r.Name = strings.TrimSpace(r.Name)
	r.Phone = strings.TrimSpace(r.Phone)
	r.Email = strings.TrimSpace(strings.ToLower(r.Email))
	r.Source = strings.TrimSpace(r.Source)
	r.Message = strings.TrimSpace(r.Message)
}

// Validate checks business rules for an incoming lead request.
func (r CreateLeadRequest) Validate() error {
	if r.Name == "" {
		return errors.New("field 'name' is required")
	}
	if utf8.RuneCountInString(r.Name) > 120 {
		return errors.New("field 'name' must be at most 120 characters")
	}
	if r.Phone == "" && r.Email == "" {
		return errors.New("at least one of 'phone' or 'email' is required")
	}
	if r.Phone != "" && utf8.RuneCountInString(r.Phone) > 32 {
		return errors.New("field 'phone' must be at most 32 characters")
	}
	if r.Email != "" {
		if utf8.RuneCountInString(r.Email) > 254 {
			return errors.New("field 'email' must be at most 254 characters")
		}
		if _, err := mail.ParseAddress(r.Email); err != nil {
			return errors.New("field 'email' has invalid format")
		}
	}
	if utf8.RuneCountInString(r.Source) > 80 {
		return errors.New("field 'source' must be at most 80 characters")
	}
	if utf8.RuneCountInString(r.Message) > 2000 {
		return errors.New("field 'message' must be at most 2000 characters")
	}
	if len(r.Metadata) > 20 {
		return errors.New("field 'metadata' must contain at most 20 entries")
	}
	return nil
}

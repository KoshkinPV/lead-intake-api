package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/KoshkinPV/lead-intake-api/internal/model"
)

// Notifier delivers lead notifications.
type Notifier interface {
	SendLead(ctx context.Context, lead model.Lead) error
}

// TelegramClient sends lead alerts via Telegram Bot API.
// If token or chatID is empty, it logs messages in dry-run mode.
type TelegramClient struct {
	token  string
	chatID string
	client *http.Client
	apiURL string
}

func NewTelegramClient(token, chatID string) *TelegramClient {
	return &TelegramClient{
		token:  token,
		chatID: chatID,
		client: &http.Client{Timeout: 10 * time.Second},
		apiURL: "https://api.telegram.org",
	}
}

func (t *TelegramClient) SendLead(ctx context.Context, lead model.Lead) error {
	text := FormatLeadMessage(lead)
	if t.token == "" || t.chatID == "" {
		log.Printf("[DRY-RUN TELEGRAM]\n%s", text)
		return nil
	}

	payload, err := json.Marshal(map[string]any{
		"chat_id":                  t.chatID,
		"text":                     text,
		"disable_web_page_preview": true,
	})
	if err != nil {
		return err
	}

	endpoint := fmt.Sprintf("%s/bot%s/sendMessage", t.apiURL, t.token)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := t.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		return fmt.Errorf("telegram API returned status %d", resp.StatusCode)
	}
	return nil
}

// FormatLeadMessage builds a readable Telegram notification text.
func FormatLeadMessage(lead model.Lead) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Новая заявка: %s\n", lead.Name)
	fmt.Fprintf(&b, "ID: %s\n", lead.ID)
	if lead.Phone != "" {
		fmt.Fprintf(&b, "Телефон: %s\n", lead.Phone)
	}
	if lead.Email != "" {
		fmt.Fprintf(&b, "Email: %s\n", lead.Email)
	}
	if lead.Source != "" {
		fmt.Fprintf(&b, "Источник: %s\n", lead.Source)
	}
	if lead.Message != "" {
		fmt.Fprintf(&b, "Сообщение: %s\n", lead.Message)
	}
	return strings.TrimSpace(b.String())
}

package client

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Quantum103/Tele_arch/notifications_bot/internal/models"
)

// ConversationServiceClient talks to the service that owns conversation-delivery persistence.
// This is deliberately separate from UserServiceClient: Notifications Bot never reads those tables.
type ConversationServiceClient struct {
	baseURL    string
	token      string
	workerID   string
	httpClient *http.Client
}

func NewConversationServiceClient(baseURL, token, workerID string, timeout time.Duration) (*ConversationServiceClient, error) {
	httpClient, normalizedURL, err := newInternalHTTPClient(baseURL, token, timeout)
	if err != nil {
		return nil, err
	}
	workerID = strings.TrimSpace(workerID)
	if workerID == "" {
		return nil, fmt.Errorf("conversation service client requires a worker ID")
	}
	return &ConversationServiceClient{baseURL: normalizedURL, token: strings.TrimSpace(token), workerID: workerID, httpClient: httpClient}, nil
}

func (c *ConversationServiceClient) doJSON(ctx context.Context, method, path string, input, output any) (int, error) {
	if c == nil || c.httpClient == nil || c.token == "" {
		return 0, models.ErrServiceUnavailable
	}
	return doInternalJSON(ctx, c.httpClient, c.baseURL, c.token, method, path, input, output)
}

func (c *ConversationServiceClient) ClaimDueConversationDelivery(ctx context.Context, lease time.Duration) (models.ConversationDelivery, error) {
	if lease <= 0 {
		lease = 2 * time.Minute
	}
	var result struct {
		Delivery   models.ConversationDelivery `json:"delivery"`
		LeaseToken string                      `json:"lease_token"`
	}
	status, err := c.doJSON(ctx, http.MethodPost, "/internal/v1/users/conversations/delivery-outbox/claim", struct {
		WorkerID     string   `json:"worker_id"`
		LeaseSeconds int64    `json:"lease_seconds"`
		Channels     []string `json:"channels"`
	}{
		WorkerID: c.workerID, LeaseSeconds: int64(lease.Seconds()),
		Channels: []string{"curator_telegram", "curator_transfer", "curator_reminder_4h", "curator_reminder_24h", "curator_unread_reminder", "admin_escalation"},
	}, &result)
	if err != nil {
		return models.ConversationDelivery{}, err
	}
	if status == http.StatusNoContent || result.Delivery.ID <= 0 || result.LeaseToken == "" {
		return models.ConversationDelivery{}, models.ErrNotFound
	}
	result.Delivery.LeaseToken = result.LeaseToken
	return result.Delivery, nil
}

func (c *ConversationServiceClient) AuthorizeConversationDelivery(ctx context.Context, id int64, leaseToken string) (models.DeliveryAuthorization, error) {
	if id <= 0 || leaseToken == "" {
		return models.DeliveryAuthorization{}, models.ErrInvalidInput
	}
	var result models.DeliveryAuthorization
	_, err := c.doJSON(ctx, http.MethodPost, "/internal/v1/users/conversations/delivery-outbox/"+strconv.FormatInt(id, 10)+"/authorize",
		struct {
			LeaseToken string `json:"lease_token"`
		}{LeaseToken: leaseToken}, &result)
	return result, err
}

func (c *ConversationServiceClient) CompleteConversationDelivery(ctx context.Context, id int64, leaseToken, outcome string, next time.Time) error {
	if id <= 0 || leaseToken == "" {
		return models.ErrInvalidInput
	}
	if outcome != "sent" && outcome != "cancelled" && outcome != "deferred" {
		return models.ErrInvalidInput
	}
	_, err := c.doJSON(ctx, http.MethodPost, "/internal/v1/users/conversations/delivery-outbox/"+strconv.FormatInt(id, 10)+"/complete",
		newOutboxCompletion(leaseToken, outcome, next), nil)
	return err
}

func (c *ConversationServiceClient) FailConversationDelivery(ctx context.Context, id int64, leaseToken, code string, delay time.Duration, permanent bool) error {
	if id <= 0 || leaseToken == "" || code == "" {
		return models.ErrInvalidInput
	}
	_, err := c.doJSON(ctx, http.MethodPost, "/internal/v1/users/conversations/delivery-outbox/"+strconv.FormatInt(id, 10)+"/fail",
		outboxFailure{LeaseToken: leaseToken, ErrorCode: code, Permanent: permanent, RetryAfterSeconds: int64(delay.Seconds())}, nil)
	return err
}


// CheckReady verifies that the conversation persistence owner has wired its required dependencies.
func (c *ConversationServiceClient) CheckReady(ctx context.Context) error {
	_, err := c.doJSON(ctx, http.MethodGet, "/health/ready", nil, nil)
	return err
}

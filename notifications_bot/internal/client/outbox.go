package client

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/Quantum103/Tele_arch/notifications_bot/internal/models"
)

type outboxCompletion struct {
	LeaseToken    string     `json:"lease_token"`
	Outcome       string     `json:"outcome"`
	NextAttemptAt *time.Time `json:"next_attempt_at,omitempty"`
}

type outboxFailure struct {
	LeaseToken        string `json:"lease_token"`
	ErrorCode         string `json:"error_code"`
	Permanent         bool   `json:"permanent"`
	RetryAfterSeconds int64  `json:"retry_after_seconds"`
}

func newOutboxCompletion(leaseToken, outcome string, next time.Time) outboxCompletion {
	result := outboxCompletion{LeaseToken: leaseToken, Outcome: outcome}
	if !next.IsZero() {
		result.NextAttemptAt = &next
	}
	return result
}

func (c *UserServiceClient) ClaimDueStaffEventNotification(ctx context.Context, lease time.Duration) (models.StaffEventNotification, error) {
	if lease <= 0 {
		lease = 2 * time.Minute
	}
	var result struct {
		Delivery   models.StaffEventNotification `json:"delivery"`
		LeaseToken string                        `json:"lease_token"`
	}
	status, err := c.doJSON(ctx, http.MethodPost, "/internal/v1/users/staff/event-notifications/claim", struct {
		WorkerID     string `json:"worker_id"`
		LeaseSeconds int64  `json:"lease_seconds"`
	}{WorkerID: c.workerID, LeaseSeconds: int64(lease.Seconds())}, &result)
	if err != nil {
		return models.StaffEventNotification{}, err
	}
	if status == http.StatusNoContent || result.Delivery.ID <= 0 || result.LeaseToken == "" {
		return models.StaffEventNotification{}, models.ErrNotFound
	}
	result.Delivery.LeaseToken = result.LeaseToken
	return result.Delivery, nil
}

func (c *UserServiceClient) AuthorizeStaffEventNotification(ctx context.Context, id int64, leaseToken string) (models.StaffNotificationAuthorization, error) {
	if id <= 0 || leaseToken == "" {
		return models.StaffNotificationAuthorization{}, models.ErrInvalidInput
	}
	var result models.StaffNotificationAuthorization
	_, err := c.doJSON(ctx, http.MethodPost, "/internal/v1/users/staff/event-notifications/"+strconv.FormatInt(id, 10)+"/authorize",
		struct {
			LeaseToken string `json:"lease_token"`
		}{LeaseToken: leaseToken}, &result)
	return result, err
}

func (c *UserServiceClient) CompleteStaffEventNotification(ctx context.Context, id int64, leaseToken, outcome string, next time.Time) error {
	if id <= 0 || leaseToken == "" {
		return models.ErrInvalidInput
	}
	if outcome != "sent" && outcome != "cancelled" && outcome != "deferred" {
		return models.ErrInvalidInput
	}
	_, err := c.doJSON(ctx, http.MethodPost, "/internal/v1/users/staff/event-notifications/"+strconv.FormatInt(id, 10)+"/complete",
		newOutboxCompletion(leaseToken, outcome, next), nil)
	return err
}

func (c *UserServiceClient) FailStaffEventNotification(ctx context.Context, id int64, leaseToken, code string, delay time.Duration, permanent bool) error {
	if id <= 0 || leaseToken == "" || code == "" {
		return models.ErrInvalidInput
	}
	_, err := c.doJSON(ctx, http.MethodPost, "/internal/v1/users/staff/event-notifications/"+strconv.FormatInt(id, 10)+"/fail",
		outboxFailure{LeaseToken: leaseToken, ErrorCode: code, Permanent: permanent, RetryAfterSeconds: int64(delay.Seconds())}, nil)
	return err
}

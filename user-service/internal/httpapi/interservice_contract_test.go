package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	models "github.com/Quantum103/Tele_arch/user-service/internal/models"
)

type contractNotificationEvents struct{}

func (contractNotificationEvents) EnqueueStudentLessonCompleted(context.Context, int64, int64) error {
	return nil
}
func (contractNotificationEvents) ClaimDueStaffEventNotification(context.Context, time.Duration) (models.StaffEventNotification, error) {
	return models.StaffEventNotification{ID: 11, AttemptCount: 1}, nil
}
func (contractNotificationEvents) AuthorizeStaffEventNotification(context.Context, int64, int) (models.StaffNotificationAuthorization, error) {
	return models.StaffNotificationAuthorization{Current: true}, nil
}
func (contractNotificationEvents) MarkStaffEventNotificationSent(context.Context, int64, ...int) error {
	return nil
}
func (contractNotificationEvents) DeferStaffEventNotification(context.Context, int64, time.Time, ...int) error {
	return nil
}
func (contractNotificationEvents) ScheduleStaffEventNotificationRetry(context.Context, int64, string, time.Duration, ...int) error {
	return nil
}
func (contractNotificationEvents) MarkStaffEventNotificationFailed(context.Context, int64, string, ...int) error {
	return nil
}
func (contractNotificationEvents) MarkStaffEventNotificationCancelled(context.Context, int64, ...int) error {
	return nil
}

type contractConversationDeliveries struct{}

func (contractConversationDeliveries) ClaimDueDelivery(context.Context, time.Duration, ...string) (models.ConversationDelivery, error) {
	return models.ConversationDelivery{ID: 22, AttemptCount: 1}, nil
}
func (contractConversationDeliveries) AuthorizeDelivery(context.Context, int64, int) (models.DeliveryAuthorization, error) {
	return models.DeliveryAuthorization{Current: true}, nil
}
func (contractConversationDeliveries) AuthorizeStudentDelivery(context.Context, int64, int) (models.DeliveryAuthorization, error) {
	return models.DeliveryAuthorization{Current: true}, nil
}
func (contractConversationDeliveries) MarkDeliverySent(context.Context, int64, ...int) error {
	return nil
}
func (contractConversationDeliveries) DeferDelivery(context.Context, int64, time.Time, ...int) error {
	return nil
}
func (contractConversationDeliveries) ScheduleDeliveryRetry(context.Context, int64, string, time.Duration, ...int) error {
	return nil
}
func (contractConversationDeliveries) MarkDeliveryFailed(context.Context, int64, string, ...int) error {
	return nil
}
func (contractConversationDeliveries) MarkDeliveryCancelled(context.Context, int64, ...int) error {
	return nil
}

func postInternalContract(t *testing.T, handler http.Handler, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Service-Token", "contract-secret")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	return response
}

func TestNotificationsBotOutboxClaimContractsAcceptWorkerIdentity(t *testing.T) {
	handler := New(Dependencies{
		InternalServiceTokens: map[string]string{
			"notifications_bot": "contract-secret",
		},
		NotificationEvents: contractNotificationEvents{},
		ConversationDeliveries: contractConversationDeliveries{},
	})

	t.Run("staff event outbox", func(t *testing.T) {
		response := postInternalContract(t, handler,
			"/internal/v1/users/staff/event-notifications/claim",
			`{"worker_id":"notifications-worker-1","lease_seconds":120}`)
		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s; want 200", response.Code, response.Body.String())
		}
		var payload struct {
			Delivery struct { ID int64 `json:"id"` } `json:"delivery"`
			LeaseToken string `json:"lease_token"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode claim response: %v", err)
		}
		if payload.Delivery.ID != 11 || payload.LeaseToken != "1" {
			t.Fatalf("unexpected staff event claim response: %+v", payload)
		}
	})

	t.Run("conversation delivery outbox", func(t *testing.T) {
		response := postInternalContract(t, handler,
			"/internal/v1/users/conversations/delivery-outbox/claim",
			`{"worker_id":"notifications-worker-1","lease_seconds":120,"channels":["curator_telegram"]}`)
		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s; want 200", response.Code, response.Body.String())
		}
		var payload struct {
			Delivery struct { ID int64 `json:"id"` } `json:"delivery"`
			LeaseToken string `json:"lease_token"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode claim response: %v", err)
		}
		if payload.Delivery.ID != 22 || payload.LeaseToken != "1" {
			t.Fatalf("unexpected conversation delivery claim response: %+v", payload)
		}
	})
}

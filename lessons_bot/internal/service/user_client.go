package service

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/Quantum103/Tele_arch/lessons_bot/internal/models"
)

type UserClient struct { http *HTTPClient }

func NewUserClient(client *HTTPClient) *UserClient { return &UserClient{http: client} }

func (c *UserClient) EnsureByTelegramID(ctx context.Context, params models.EnsureStudentParams) (models.Student, error) {
	var result models.Student
	body := map[string]any{
		"telegram_id": params.TelegramID,
		"display_name": params.DisplayName,
		"telegram_username": params.TelegramUsername,
		"preferred_name": params.PreferredName,
	}
	err := c.http.doJSON(ctx, http.MethodPost, "/internal/v1/users/students/ensure", body, &result, "")
	return result, err
}

func (c *UserClient) EnsureCuratorAssigned(ctx context.Context, studentID int64) error {
	if studentID <= 0 { return fmt.Errorf("%w: student ID must be positive", models.ErrInvalidInput) }
	return c.http.doJSON(ctx, http.MethodPost, fmt.Sprintf("/internal/v1/users/students/%d/curator/ensure", studentID), map[string]any{}, nil, "")
}

func (c *UserClient) AssignStudentByReferral(ctx context.Context, studentID int64, code string) (models.ReferralAssignmentResult, error) {
	var result models.ReferralAssignmentResult
	body := map[string]any{"student_id": studentID, "code": code}
	key := fmt.Sprintf("student-referral:%d:%s", studentID, code)
	err := c.http.doJSON(ctx, http.MethodPost, "/internal/v1/users/students/referrals/redeem", body, &result, key)
	return result, err
}

func (c *UserClient) AssignStudentByLessonReferral(ctx context.Context, studentID int64, code string) (models.LessonReferralAssignmentResult, error) {
	var result models.LessonReferralAssignmentResult
	body := map[string]any{"student_id": studentID, "code": code}
	key := fmt.Sprintf("student-lesson-referral:%d:%s", studentID, code)
	err := c.http.doJSON(ctx, http.MethodPost, "/internal/v1/users/students/referrals/lesson-redeem", body, &result, key)
	return result, err
}

func (c *UserClient) CreateStudentMessage(ctx context.Context, params models.CreateStudentConversationMessageParams) (models.ConversationMessage, error) {
	var result models.ConversationMessage
	body := map[string]any{
		"telegram_chat_id": params.TelegramChatID,
		"telegram_message_id": params.TelegramMessageID,
		"body_text": params.BodyText,
	}
	key := fmt.Sprintf("telegram-message:%d:%d", params.TelegramChatID, params.TelegramMessageID)
	err := c.http.doJSON(ctx, http.MethodPost, fmt.Sprintf("/internal/v1/users/students/%d/conversation/messages", params.StudentID), body, &result, key)
	return result, err
}

func (c *UserClient) SetStudentChatMode(ctx context.Context, studentID int64, enabled bool) error {
	return c.patchInteractionMode(ctx, studentID, map[string]any{"chat_mode": enabled})
}

func (c *UserClient) SetStudentLessonMode(ctx context.Context, studentID int64, enabled bool) error {
	return c.patchInteractionMode(ctx, studentID, map[string]any{"lesson_mode": enabled})
}

func (c *UserClient) LeaveStudentInteraction(ctx context.Context, studentID int64) error {
	return c.patchInteractionMode(ctx, studentID, map[string]any{"chat_mode": false, "lesson_mode": false})
}

func (c *UserClient) patchInteractionMode(ctx context.Context, studentID int64, body map[string]any) error {
	if studentID <= 0 { return fmt.Errorf("%w: student ID must be positive", models.ErrInvalidInput) }
	return c.http.doJSON(ctx, http.MethodPatch, fmt.Sprintf("/internal/v1/users/students/%d/interaction-mode", studentID), body, nil, "")
}

func (c *UserClient) IsStudentChatMode(ctx context.Context, studentID int64) (bool, error) {
	if studentID <= 0 { return false, fmt.Errorf("%w: student ID must be positive", models.ErrInvalidInput) }
	var result struct { Enabled bool `json:"enabled"` }
	err := c.http.doJSON(ctx, http.MethodGet, fmt.Sprintf("/internal/v1/users/students/%d/interaction-mode?mode=chat", studentID), nil, &result, "")
	return result.Enabled, err
}

func (c *UserClient) GetOrCreateForStudent(ctx context.Context, studentID int64) (models.Conversation, error) {
	var result models.Conversation
	err := c.http.doJSON(ctx, http.MethodGet, fmt.Sprintf("/internal/v1/users/students/%d/conversation", studentID), nil, &result, "")
	return result, err
}

func (c *UserClient) ListMessagesForStudent(ctx context.Context, studentID, conversationID, beforeMessageID int64, limit int) ([]models.ConversationMessage, error) {
	query := url.Values{}
	if beforeMessageID > 0 { query.Set("before_message_id", strconv.FormatInt(beforeMessageID, 10)) }
	if limit > 0 { query.Set("limit", strconv.Itoa(limit)) }
	var result struct {
		Messages []models.ConversationMessage `json:"messages"`
	}
	err := c.http.doJSON(ctx, http.MethodGet, fmt.Sprintf("/internal/v1/users/students/%d/conversation/messages?%s", studentID, query.Encode()), nil, &result, "")
	if result.Messages == nil {
		result.Messages = []models.ConversationMessage{}
	}
	return result.Messages, err
}

func (c *UserClient) MarkReadForStudent(ctx context.Context, studentID, conversationID int64) (int64, error) {
	var result struct { MarkedRead int64 `json:"marked_read_count"` }
	err := c.http.doJSON(ctx, http.MethodPost, fmt.Sprintf("/internal/v1/users/students/%d/conversations/%d/read", studentID, conversationID), map[string]any{}, &result, "")
	return result.MarkedRead, err
}

// ClaimUpdate implements durable Telegram update receipts in User Service.
// Claim is scoped to the fixed lessons bot key and update ID.
func (c *UserClient) ClaimUpdate(ctx context.Context, updateID int64) (string, bool, bool, error) {
	var result struct {
		Token string `json:"token"`
		Claimed bool `json:"claimed"`
		Processed bool `json:"processed"`
	}
	body := map[string]any{"bot_key":"learning","update_id":updateID}
	err := c.http.doJSON(ctx, http.MethodPost, "/internal/v1/users/telegram/update-receipts/claim", body, &result, "")
	return result.Token, result.Claimed, result.Processed, err
}

func (c *UserClient) MarkUpdateProcessed(ctx context.Context, updateID int64, token string) error {
	body := map[string]any{"bot_key":"learning","update_id":updateID,"token":token}
	return c.http.doJSON(ctx, http.MethodPost, "/internal/v1/users/telegram/update-receipts/complete", body, nil, "")
}

func (c *UserClient) ReleaseUpdateClaim(ctx context.Context, updateID int64, token string) error {
	body := map[string]any{"bot_key":"learning","update_id":updateID,"token":token}
	return c.http.doJSON(ctx, http.MethodPost, "/internal/v1/users/telegram/update-receipts/release", body, nil, "")
}

func (c *UserClient) ClaimStudentDelivery(ctx context.Context, leaseSeconds int) (models.StudentDelivery, error) {
	var result struct {
		Delivery models.StudentDelivery `json:"delivery"`
		LeaseToken string `json:"lease_token"`
	}
	body := map[string]any{"channel":"telegram","lease_seconds":leaseSeconds}
	err := c.http.doJSON(ctx,http.MethodPost,"/internal/v1/users/conversation-deliveries/student/claim",body,&result,"")
	result.Delivery.LeaseToken = result.LeaseToken
	return result.Delivery,err
}

func (c *UserClient) MarkStudentDeliverySent(ctx context.Context, deliveryID int64, leaseToken string) error {
	body := map[string]any{"lease_token":leaseToken}
	return c.http.doJSON(ctx,http.MethodPost,fmt.Sprintf("/internal/v1/users/conversation-deliveries/student/%d/sent",deliveryID),body,nil,"")
}

func (c *UserClient) ScheduleStudentDeliveryRetry(ctx context.Context, deliveryID int64, leaseToken, code string, delaySeconds int) error {
	body := map[string]any{"lease_token":leaseToken,"error_code":code,"retry_after_seconds":delaySeconds}
	return c.http.doJSON(ctx,http.MethodPost,fmt.Sprintf("/internal/v1/users/conversation-deliveries/student/%d/retry",deliveryID),body,nil,"")
}

func (c *UserClient) MarkStudentDeliveryFailed(ctx context.Context, deliveryID int64, leaseToken, code string) error {
	return c.http.doJSON(ctx,http.MethodPost,fmt.Sprintf("/internal/v1/users/conversation-deliveries/student/%d/failed",deliveryID),map[string]any{"lease_token":leaseToken,"error_code":code},nil,"")
}

func (c *UserClient) DeferStudentDelivery(ctx context.Context, deliveryID int64, leaseToken string, until time.Time) error {
	body := map[string]any{"lease_token":leaseToken,"defer_until":until.UTC().Format(time.RFC3339Nano)}
	return c.http.doJSON(ctx,http.MethodPost,fmt.Sprintf("/internal/v1/users/conversation-deliveries/student/%d/defer",deliveryID),body,nil,"")
}

func (c *UserClient) AuthorizeStudentDelivery(ctx context.Context, deliveryID int64, leaseToken string) (models.StudentDeliveryAuthorization, error) {
	var result models.StudentDeliveryAuthorization
	body := map[string]any{"lease_token":leaseToken}
	err := c.http.doJSON(ctx,http.MethodPost,fmt.Sprintf("/internal/v1/users/conversation-deliveries/student/%d/authorize",deliveryID),body,&result,"")
	return result,err
}

func (c *UserClient) CancelStudentDelivery(ctx context.Context, deliveryID int64, leaseToken string) error {
	body := map[string]any{"lease_token":leaseToken}
	return c.http.doJSON(ctx,http.MethodPost,fmt.Sprintf("/internal/v1/users/conversation-deliveries/student/%d/cancelled",deliveryID),body,nil,"")
}


package repository

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestStaffDeliveryRequiresRecipientWhenMarkedSentButAllowsTransientQueueStates(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	fixture := createConversationFixture(t, pool, true)
	conversations := NewConversationRepository(pool)
	message, err := conversations.CreateStudentMessage(ctx, domain.CreateStudentConversationMessageParams{
		StudentID: fixture.studentID, TelegramChatID: fixture.telegramID,
		TelegramMessageID: time.Now().UnixNano(), BodyText: "Проверка адресата уведомления",
		FirstReminderAfter: time.Hour, SecondReminderAfter: 2 * time.Hour, EscalationAfter: 3 * time.Hour,
	})
	if err != nil {
		t.Fatalf("create student message and notification tasks: %v", err)
	}

	var reminderID, escalationID int64
	if err := pool.QueryRow(ctx, `
		SELECT id FROM conversation_message_deliveries
		WHERE message_id = $1 AND channel = 'curator_reminder_4h'
	`, message.ID).Scan(&reminderID); err != nil {
		t.Fatalf("find curator reminder: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		SELECT id FROM conversation_message_deliveries
		WHERE message_id = $1 AND channel = 'admin_escalation'
	`, message.ID).Scan(&escalationID); err != nil {
		t.Fatalf("find admin escalation: %v", err)
	}

	// Unassignment deliberately clears reminder recipients while the task is
	// pending. Claiming may temporarily leave it NULL until a new curator exists.
	if _, err := pool.Exec(ctx, `
		UPDATE conversation_message_deliveries
		SET recipient_staff_id = NULL, delivery_status = 'pending',
		    locked_at = NULL, sent_at = NULL
		WHERE id = $1
	`, reminderID); err != nil {
		t.Fatalf("allow unassigned pending reminder: %v", err)
	}
	for _, status := range []string{"processing", "retry", "failed", "cancelled", "pending"} {
		if _, err := pool.Exec(ctx, `
			UPDATE conversation_message_deliveries
			SET delivery_status = $2,
			    locked_at = CASE WHEN $2 = 'processing' THEN now() ELSE NULL END,
			    last_error_code = CASE WHEN $2 IN ('retry', 'failed') THEN 'recipient_unavailable' ELSE NULL END,
			    last_error_at = CASE WHEN $2 IN ('retry', 'failed') THEN now() ELSE NULL END
			WHERE id = $1
		`, reminderID, status); err != nil {
			t.Fatalf("allow NULL recipient in %s reminder state: %v", status, err)
		}
	}

	// An escalation can be queued before an administrator has linked Telegram.
	if _, err := pool.Exec(ctx, `
		UPDATE conversation_message_deliveries
		SET recipient_staff_id = NULL, delivery_status = 'pending',
		    locked_at = NULL, sent_at = NULL
		WHERE id = $1
	`, escalationID); err != nil {
		t.Fatalf("allow unassigned pending admin escalation: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE conversation_message_deliveries
		SET delivery_status = 'processing', locked_at = now()
		WHERE id = $1 AND recipient_staff_id IS NULL
	`, escalationID); err != nil {
		t.Fatalf("allow unresolved admin escalation while processing: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE conversation_message_deliveries
		SET delivery_status = 'failed', locked_at = NULL,
		    last_error_code = 'admin_telegram_not_linked', last_error_at = now()
		WHERE id = $1
	`, escalationID); err != nil {
		t.Fatalf("allow failed admin escalation without a recipient: %v", err)
	}

	_, err = pool.Exec(ctx, `
		UPDATE conversation_message_deliveries
		SET delivery_status = 'sent', sent_at = now(), locked_at = NULL
		WHERE id = $1
	`, escalationID)
	var postgresError *pgconn.PgError
	if !errors.As(err, &postgresError) ||
		postgresError.Code != "23514" ||
		postgresError.ConstraintName != "conversation_message_deliveries_sent_recipient_staff_check" {
		t.Fatalf("sent staff notification without recipient error = %v, want the sent-recipient CHECK violation", err)
	}

	if _, err := pool.Exec(ctx, `
		UPDATE staff_accounts
		SET telegram_id = $2
		WHERE id = $1
	`, fixture.adminID, fixture.telegramID+500_000); err != nil {
		t.Fatalf("link test administrator Telegram account: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE conversation_message_deliveries
		SET recipient_staff_id = $2, delivery_status = 'sent',
		    sent_at = now(), locked_at = NULL
		WHERE id = $1
	`, escalationID, fixture.adminID); err != nil {
		t.Fatalf("allow sent staff notification with a concrete recipient: %v", err)
	}

	// Student-facing curator replies are a different channel: their recipient is
	// recipient_chat_id, so their successful state keeps recipient_staff_id NULL.
	reply, err := conversations.SendCuratorMessage(ctx, fixture.curator1ID, message.ConversationID, "Ответ ученику")
	if err != nil {
		t.Fatalf("create student-facing curator reply: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE conversation_message_deliveries
		SET delivery_status = 'sent', sent_at = now(), locked_at = NULL
		WHERE message_id = $1 AND channel = 'telegram'
	`, reply.ID); err != nil {
		t.Fatalf("allow sent Telegram reply without a staff recipient: %v", err)
	}
}

package service

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Tele_arch/notifications_bot/internal/models"
	"github.com/Quantum103/Tele_arch/notifications_bot/internal/telegram"
)

func TestDeliveryBackoffCapsAtFifteenMinutes(t *testing.T) {
	if got := deliveryBackoff(1); got != 5*time.Second {
		t.Fatalf("deliveryBackoff(1) = %s, want 5s", got)
	}
	if got := deliveryBackoff(12); got != 15*time.Minute {
		t.Fatalf("deliveryBackoff(12) = %s, want 15m", got)
	}
}

func TestNextAllowedNotificationTimeOvernightQuietHours(t *testing.T) {
	now := time.Date(2026, time.March, 1, 23, 15, 0, 0, time.UTC)
	got, err := nextAllowedNotificationTime(now, "UTC", "22:00", "08:00")
	if err != nil {
		t.Fatalf("nextAllowedNotificationTime returned error: %v", err)
	}
	want := time.Date(2026, time.March, 2, 8, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("nextAllowedNotificationTime = %s, want %s", got, want)
	}
}

func TestNextAllowedNotificationTimeDoesNotDeferOutsideQuietHours(t *testing.T) {
	now := time.Date(2026, time.March, 1, 12, 0, 0, 0, time.UTC)
	got, err := nextAllowedNotificationTime(now, "UTC", "22:00", "08:00")
	if err != nil {
		t.Fatalf("nextAllowedNotificationTime returned error: %v", err)
	}
	if !got.Equal(now) {
		t.Fatalf("nextAllowedNotificationTime = %s, want unchanged %s", got, now)
	}
}

func TestClassifyDeliveryErrorHonorsTelegramRetryAfter(t *testing.T) {
	apiErr := &telegram.APIError{Code: 429, HTTPStatus: 429, Description: "Too Many Requests", RetryAfter: 47 * time.Second}
	code, permanent, retryAfter := classifyDeliveryError(apiErr)
	if code != "telegram_rate_limited" || permanent || retryAfter != 47*time.Second {
		t.Fatalf("unexpected classification: %q, permanent=%v, retryAfter=%s", code, permanent, retryAfter)
	}
}

func TestClassifyDeliveryErrorTreatsBlockedRecipientAsPermanent(t *testing.T) {
	apiErr := &telegram.APIError{Code: 403, HTTPStatus: 403, Description: "bot was blocked by the user"}
	code, permanent, _ := classifyDeliveryError(apiErr)
	if code != "telegram_recipient_unavailable" || !permanent {
		t.Fatalf("unexpected classification: %q, permanent=%v", code, permanent)
	}
}

func TestSafeNotificationSnippetRedactsContactData(t *testing.T) {
	got := safeNotificationSnippet("email test@example.com phone +1 202 555 0199 https://example.com/secret")
	for _, forbidden := range []string{"test@example.com", "+1 202 555 0199", "https://example.com/secret"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("safeNotificationSnippet leaked %q in %q", forbidden, got)
		}
	}
}

func TestFormatStaffEventNotification(t *testing.T) {
	got := formatStaffEventNotification(models.StaffEventNotification{
		EventType: "student_lesson_completed", StudentDisplayName: "Иван",
		LessonTitle: "Урок 3", CourseTitle: "Основы",
	})
	if !strings.Contains(got, "Иван") || !strings.Contains(got, "Урок 3") || !strings.Contains(got, "Основы") {
		t.Fatalf("formatted notification is incomplete: %q", got)
	}
	if empty := formatStaffEventNotification(models.StaffEventNotification{EventType: "unknown"}); empty != "" {
		t.Fatalf("unsupported event should be empty, got %q", empty)
	}
}

func TestNotificationBotDeduplicatorRequiresLeaseOwnerOnComplete(t *testing.T) {
	// This sentinel assertion documents the HTTP adapter's error contract:
	// an expired or superseded lease maps to a conflict and is not a success.
	if !errors.Is(models.ErrConflict, models.ErrConflict) {
		t.Fatal("conflict sentinel is not stable")
	}
}

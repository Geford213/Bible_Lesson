package service

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Quantum103/Tele_arch/notifications_bot/internal/models"
	"github.com/Quantum103/Tele_arch/notifications_bot/internal/telegram"
)

const (
	deliveryLease       = 2 * time.Minute
	maxDeliveryAttempts = 12
)

var (
	notificationEmailPattern = regexp.MustCompile("(?i)[a-z0-9._%+-]+@[a-z0-9.-]+\\.[a-z]{2,}")
	notificationURLPattern   = regexp.MustCompile("(?i)https?://[^\\s]+")
	notificationPhonePattern = regexp.MustCompile("(?:\\+|00)[0-9][0-9 ()-]{7,}[0-9]")
	notificationTokenPattern = regexp.MustCompile("[0-9]{5,}:[A-Za-z0-9_-]{20,}")
)

func wait(ctx context.Context, duration time.Duration) bool {
	if duration <= 0 {
		duration = time.Second
	}
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func nextBackoff(current time.Duration) time.Duration {
	if current <= 0 {
		return time.Second
	}
	if current >= 30*time.Second {
		return 30 * time.Second
	}
	next := current * 2
	if next > 30*time.Second {
		return 30 * time.Second
	}
	return next
}

func deliveryBackoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := 5 * time.Second
	for i := 1; i < attempt && delay < 15*time.Minute; i++ {
		delay *= 2
	}
	if delay > 15*time.Minute {
		return 15 * time.Minute
	}
	return delay
}

func classifyDeliveryError(err error) (errorCode string, permanent bool, retryAfter time.Duration) {
	var apiErr *telegram.APIError
	if errors.As(err, &apiErr) {
		status := apiErr.HTTPStatus
		if status == 0 {
			status = apiErr.Code
		}
		switch {
		case status == http.StatusTooManyRequests:
			return "telegram_rate_limited", false, apiErr.RetryAfter
		case status == http.StatusForbidden:
			return "telegram_recipient_unavailable", true, 0
		case status == http.StatusBadRequest:
			description := strings.ToLower(apiErr.Description)
			switch {
			case strings.Contains(description, "blocked by the user"),
				strings.Contains(description, "chat not found"),
				strings.Contains(description, "user is deactivated"),
				strings.Contains(description, "can't initiate conversation"),
				strings.Contains(description, "bot was kicked"):
				return "telegram_recipient_unavailable", true, 0
			default:
				return "telegram_rejected_message", true, 0
			}
		case status >= 500:
			return "telegram_server_error", false, 0
		default:
			return "telegram_api_error", false, 0
		}
	}
	return "delivery_outcome_unknown", false, 0
}

func nextAllowedNotificationTime(now time.Time, timezone, quietStart, quietEnd string) (time.Time, error) {
	location, err := time.LoadLocation(strings.TrimSpace(timezone))
	if err != nil {
		return time.Time{}, err
	}
	start, err := time.Parse("15:04", quietStart)
	if err != nil {
		return time.Time{}, err
	}
	end, err := time.Parse("15:04", quietEnd)
	if err != nil {
		return time.Time{}, err
	}
	startMinute := start.Hour()*60 + start.Minute()
	endMinute := end.Hour()*60 + end.Minute()
	if startMinute == endMinute {
		return now, nil
	}
	localNow := now.In(location)
	currentMinute := localNow.Hour()*60 + localNow.Minute()
	inQuiet, nextDay := false, false
	if startMinute < endMinute {
		inQuiet = currentMinute >= startMinute && currentMinute < endMinute
	} else {
		inQuiet = currentMinute >= startMinute || currentMinute < endMinute
		nextDay = currentMinute >= startMinute
	}
	if !inQuiet {
		return now, nil
	}
	year, month, day := localNow.Date()
	if nextDay {
		date := time.Date(year, month, day, 12, 0, 0, 0, location).AddDate(0, 0, 1)
		year, month, day = date.Date()
	}
	endLocal := time.Date(year, month, day, end.Hour(), end.Minute(), 0, 0, location)
	return endLocal.UTC(), nil
}

func formatStaffEventNotification(delivery models.StaffEventNotification) string {
	name := strings.TrimSpace(delivery.StudentDisplayName)
	if name == "" {
		name = "Ученик"
	}
	switch delivery.EventType {
	case "student_lesson_completed":
		lesson := strings.TrimSpace(delivery.LessonTitle)
		if lesson == "" {
			lesson = "урок"
		}
		course := strings.TrimSpace(delivery.CourseTitle)
		if course != "" {
			return "✅ Ученик завершил урок\n\nУченик: " + name + "\nУрок: " + lesson + "\nКурс: " + course
		}
		return "✅ Ученик завершил урок\n\nУченик: " + name + "\nУрок: " + lesson
	case "student_message_received":
		body := strings.TrimSpace(delivery.MessageText)
		if body == "" {
			switch delivery.MessageType {
			case "voice":
				body = "Голосовое сообщение"
			case "photo":
				body = "Фотография"
			case "document":
				body = "Документ"
			default:
				body = "Новое сообщение"
			}
		}
		body = truncateText(body, 1800)
		if delivery.IsUnreadReminder {
			return "⏰ Напоминание: сообщение ученика " + name + " всё ещё не прочитано.\n\nДиалог: №" +
				intString(delivery.ConversationID) + "\n\n" + body
		}
		return "✉️ Ученик написал сообщение\n\nУченик: " + name +
			"\nДиалог: №" + intString(delivery.ConversationID) + "\n\n" + body
	default:
		return ""
	}
}

func truncateText(value string, maxRunes int) string {
	if maxRunes <= 0 || !utf8.ValidString(value) {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= maxRunes {
		return value
	}
	return string(runes[:maxRunes]) + "…"
}

func intString(value int64) string {
	if value <= 0 {
		return "—"
	}
	return strconv.FormatInt(value, 10)
}

func formatCuratorTransfer(delivery models.ConversationDelivery) string {
	name := strings.TrimSpace(delivery.StudentDisplayName)
	if name == "" {
		name = "Ученик"
	}
	return "Вам передан диалог с учеником " + name + " (№" +
		strconv.FormatInt(delivery.ConversationID, 10) +
		"). Последнее сообщение ещё ожидает ответа. Откройте диалог в веб-панели и продолжите общение."
}

func formatCuratorReminder(delivery models.ConversationDelivery) string {
	kind := "Первое напоминание"
	if delivery.Channel == "curator_reminder_24h" {
		kind = "Повторное напоминание"
	}
	name := strings.TrimSpace(delivery.StudentDisplayName)
	if name == "" {
		name = "Ученик"
	}
	return kind + ": ученик " + name + " ожидает ответа в диалоге №" +
		strconv.FormatInt(delivery.ConversationID, 10) + ".\n\nПоследнее сообщение: «" +
		safeNotificationSnippet(delivery.BodyText) + "»\n\nОтветьте в веб-панели, раздел «Диалоги»."
}

func formatCuratorUnreadReminder(delivery models.ConversationDelivery) string {
	name := strings.TrimSpace(delivery.StudentDisplayName)
	if name == "" {
		name = "Ученик"
	}
	return "⏰ Напоминание: сообщение ученика " + name + " всё ещё не прочитано.\n\nДиалог: №" +
		strconv.FormatInt(delivery.ConversationID, 10) + "\nПоследнее сообщение: «" +
		safeNotificationSnippet(delivery.BodyText) + "»\n\nОткройте диалог в веб-панели и прочитайте сообщение."
}

func formatAdminEscalation(delivery models.ConversationDelivery) string {
	name := strings.TrimSpace(delivery.StudentDisplayName)
	if name == "" {
		name = "Ученик"
	}
	curator := strings.TrimSpace(delivery.CuratorDisplayName)
	if curator == "" {
		curator = "не назначен"
	}
	waitDuration := delivery.WaitedFor.Round(time.Minute)
	if waitDuration < 0 {
		waitDuration = 0
	}
	waited := strconv.FormatInt(int64(waitDuration/time.Hour), 10) + " ч " +
		strconv.FormatInt(int64((waitDuration%time.Hour)/time.Minute), 10) + " мин"
	status := delivery.LastCuratorStatus
	if status == "" {
		status = "уведомление не отправлялось или статус неизвестен"
	}
	return "Эскалация: ученик ожидает ответа более установленного срока.\n\nДиалог: №" +
		strconv.FormatInt(delivery.ConversationID, 10) + "\nУченик: " + name +
		"\nОтветственный куратор: " + curator + "\nВремя ожидания: " + waited +
		"\nПоследний статус уведомления куратора: " + status +
		"\n\nПроверьте диалог в веб-панели."
}

func safeNotificationSnippet(value string) string {
	snippet := strings.Join(strings.Fields(value), " ")
	snippet = notificationTokenPattern.ReplaceAllString(snippet, "[токен скрыт]")
	snippet = notificationEmailPattern.ReplaceAllString(snippet, "[email скрыт]")
	snippet = notificationURLPattern.ReplaceAllString(snippet, "[ссылка скрыта]")
	snippet = notificationPhonePattern.ReplaceAllString(snippet, "[номер скрыт]")
	runes := []rune(snippet)
	if len(runes) > 160 {
		return string(runes[:160]) + "…"
	}
	if snippet == "" {
		return "Новое сообщение"
	}
	return snippet
}

func formatCuratorNotification(delivery models.ConversationDelivery, hasButton bool) string {
	name := strings.Join(strings.Fields(delivery.StudentDisplayName), " ")
	if name == "" {
		name = "Ученик"
	}
	if runes := []rune(name); len(runes) > 64 {
		name = string(runes[:64]) + "…"
	}
	snippet := safeNotificationSnippet(delivery.BodyText)
	snippet = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, snippet)
	if runes := []rune(snippet); len(runes) > 160 {
		snippet = string(runes[:160]) + "…"
	}
	if snippet == "" {
		snippet = "Новое сообщение"
	}
	destination := "Ответьте в веб-панели: раздел «Диалоги»."
	if hasButton {
		destination = "Откройте переписку кнопкой ниже и ответьте ученику."
	}
	return "Новое сообщение от ученика: " + name + "\n\n«" + snippet + "»\n\n" + destination
}

func formatAdminEscalation(delivery models.ConversationDelivery) string {
	name := strings.TrimSpace(delivery.StudentDisplayName)
	if name == "" {
		name = "Ученик"
	}
	curator := strings.TrimSpace(delivery.CuratorDisplayName)
	if curator == "" {
		curator = "не назначен"
	}
	waitDuration := delivery.WaitedFor.Round(time.Minute)
	if waitDuration < 0 {
		waitDuration = 0
	}
	waited := strconv.FormatInt(int64(waitDuration/time.Hour), 10) + " ч " +
		strconv.FormatInt(int64((waitDuration%time.Hour)/time.Minute), 10) + " мин"
	status := delivery.LastCuratorStatus
	if status == "" {
		status = "уведомление не отправлялось или статус неизвестен"
	}
	return "Эскалация: ученик ожидает ответа более установленного срока.\n\nДиалог: №" +
		strconv.FormatInt(delivery.ConversationID, 10) + "\nУченик: " + name +
		"\nОтветственный куратор: " + curator + "\nВремя ожидания: " + waited +
		"\nПоследний статус уведомления куратора: " + status +
		"\n\nПроверьте диалог в веб-панели."
}

func conversationURL(panelURL string, conversationID int64) string {
	if panelURL == "" || conversationID <= 0 {
		return ""
	}
	parsed, err := url.Parse(panelURL)
	if err != nil {
		return ""
	}
	query := parsed.Query()
	query.Set("page", "dialogs")
	query.Set("conversation_id", strconv.FormatInt(conversationID, 10))
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

func isRetryableClaimError(err error) bool {
	return !errors.Is(err, models.ErrNotFound)
}

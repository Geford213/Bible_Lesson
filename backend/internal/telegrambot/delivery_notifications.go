package telegrambot

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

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
	inQuiet := false
	nextDay := false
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

func formatCuratorTransfer(delivery domain.ConversationDelivery) string {
	name := strings.TrimSpace(delivery.StudentDisplayName)
	if name == "" {
		name = "Ученик"
	}
	return "Вам передан диалог с учеником " + name + " (№" +
		strconv.FormatInt(delivery.ConversationID, 10) +
		"). Последнее сообщение ещё ожидает ответа. Откройте диалог в веб-панели и продолжите общение."
}

func formatCuratorReminder(delivery domain.ConversationDelivery) string {
	kind := "Первое напоминание"
	if delivery.Channel == "curator_reminder_24h" {
		kind = "Повторное напоминание"
	}
	name := strings.TrimSpace(delivery.StudentDisplayName)
	if name == "" {
		name = "Ученик"
	}
	snippet := safeNotificationSnippet(delivery.BodyText)
	return kind + ": ученик " + name + " ожидает ответа в диалоге №" +
		strconv.FormatInt(delivery.ConversationID, 10) + ".\n\nПоследнее сообщение: «" + snippet +
		"»\n\nОтветьте в веб-панели, раздел «Диалоги»."
}

func formatCuratorUnreadReminder(delivery domain.ConversationDelivery) string {
	name := strings.TrimSpace(delivery.StudentDisplayName)
	if name == "" {
		name = "Ученик"
	}
	snippet := safeNotificationSnippet(delivery.BodyText)
	return "⏰ Напоминание: сообщение ученика " + name + " всё ещё не прочитано.\n\nДиалог: №" +
		strconv.FormatInt(delivery.ConversationID, 10) + "\nПоследнее сообщение: «" + snippet +
		"»\n\nОткройте диалог в веб-панели и прочитайте сообщение."
}

func formatAdminEscalation(delivery domain.ConversationDelivery) string {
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

func (w *DeliveryWorker) conversationURL(conversationID int64) string {
	if w.panelURL == "" || conversationID <= 0 {
		return ""
	}
	parsed, err := url.Parse(w.panelURL)
	if err != nil {
		return ""
	}
	query := parsed.Query()
	query.Set("page", "dialogs")
	query.Set("conversation_id", strconv.FormatInt(conversationID, 10))
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

var (
	notificationEmailPattern = regexp.MustCompile(`(?i)[a-z0-9._%+-]+@[a-z0-9.-]+\.[a-z]{2,}`)
	notificationURLPattern   = regexp.MustCompile(`(?i)https?://[^\s]+`)
	notificationPhonePattern = regexp.MustCompile(`(?:\+|00)[0-9][0-9 ()-]{7,}[0-9]`)
	notificationTokenPattern = regexp.MustCompile(`[0-9]{5,}:[A-Za-z0-9_-]{20,}`)
)

func formatCuratorNotification(delivery domain.ConversationDelivery, hasButton bool) string {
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

func formatCuratorReply(delivery domain.ConversationDelivery) string {
	name := strings.Join(strings.Fields(delivery.MessageSenderDisplayName), " ")
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, name)
	if runes := []rune(name); len(runes) > 64 {
		name = string(runes[:64]) + "…"
	}
	author := "Сообщение от куратора"
	if name != "" {
		author += " — " + name
	}
	return author + ":\n\n" + strings.TrimSpace(delivery.BodyText)
}

func classifyDeliveryError(err error) (errorCode string, permanent bool, retryAfter time.Duration) {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		switch {
		case apiErr.Code == http.StatusTooManyRequests:
			return "telegram_rate_limited", false, apiErr.RetryAfter
		case apiErr.Code == http.StatusForbidden:
			return "telegram_recipient_unavailable", true, 0
		case apiErr.Code == http.StatusBadRequest:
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
		case apiErr.Code >= 500:
			return "telegram_server_error", false, 0
		default:
			return "telegram_api_error", false, 0
		}
	}
	// При сетевом таймауте исход отправки неизвестен; повтор снижает риск потери,
	// но Bot API не предоставляет idempotency key для sendMessage.
	return "delivery_outcome_unknown", false, 0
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

package telegrambot

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"
)

const notificationBotHelpText = "Этот бот используется только для уведомлений сотрудников.\n\n/start — проверить привязку\n/link КОД — привязать Telegram из личного кабинета\n/settings — настроить повторы непрочитанных сообщений\n/help — помощь"

type NotificationBotStaffAPI interface {
	StaffTelegramBotAPI
	GetUnreadMessageReminderInterval(context.Context, int64) (int, error)
	SetUnreadMessageReminderInterval(context.Context, int64, int) error
}

type NotificationBot struct {
	api                TelegramAPI
	staffTelegram      NotificationBotStaffAPI
	logger             *slog.Logger
	updateDeduplicator UpdateDeduplicator
}

func NewNotificationBot(api TelegramAPI, staffTelegram NotificationBotStaffAPI, logger *slog.Logger) *NotificationBot {
	if logger == nil {
		logger = slog.Default()
	}
	return &NotificationBot{api: api, staffTelegram: staffTelegram, logger: logger}
}

// SetUpdateDeduplicator enables a durable, bot-scoped update receipt store.
func (b *NotificationBot) SetUpdateDeduplicator(deduplicator UpdateDeduplicator) {
	b.updateDeduplicator = deduplicator
}

func (b *NotificationBot) Run(ctx context.Context) error {
	if b == nil || b.api == nil || b.staffTelegram == nil {
		return errors.New("notification Telegram bot is not fully configured")
	}
	me, err := b.waitForAPI(ctx)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return nil
	}
	b.logger.Info("Telegram-бот уведомлений авторизован", "telegram_bot_id", me.ID, "username", me.Username)

	var offset int64
	backoff := time.Second
	for {
		updates, err := b.api.GetUpdates(ctx, offset, longPollTimeout)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if isFatalAPIError(err) {
				return err
			}
			b.logger.Warn("ошибка получения обновлений бота уведомлений", "error_kind", classifyTelegramAPIError(err), "error", err)
			if !wait(ctx, apiRetryDelay(err, backoff)) {
				return nil
			}
			backoff = nextBackoff(backoff)
			continue
		}
		backoff = time.Second
		for _, update := range updates {
			if !b.processUpdate(ctx, update) {
				if !wait(ctx, time.Second) {
					return nil
				}
				break
			}
			if update.UpdateID >= offset {
				offset = update.UpdateID + 1
			}
		}
	}
}

func (b *NotificationBot) waitForAPI(ctx context.Context) (User, error) {
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return User{}, nil
		}
		me, err := b.api.GetMe(ctx)
		if err == nil {
			err = b.api.DeleteWebhook(ctx)
			if err == nil {
				return me, nil
			}
		}
		if ctx.Err() != nil {
			return User{}, nil
		}
		if isFatalAPIError(err) {
			return User{}, err
		}
		b.logger.Warn("не удалось подготовить API бота уведомлений", "error_kind", classifyTelegramAPIError(err), "error", err)
		if !wait(ctx, apiRetryDelay(err, backoff)) {
			return User{}, nil
		}
		backoff = nextBackoff(backoff)
	}
}

func (b *NotificationBot) processUpdate(ctx context.Context, update Update) bool {
	if b.updateDeduplicator == nil || update.UpdateID <= 0 {
		return b.processBusinessUpdate(ctx, update)
	}
	token, claimed, processed, err := b.updateDeduplicator.ClaimUpdate(ctx, update.UpdateID)
	if err != nil {
		b.logger.Warn("не удалось получить claim для update бота уведомлений", "update_id", update.UpdateID, "error", err)
		return false
	}
	if processed {
		return true
	}
	if !claimed {
		return false
	}
	if !b.processBusinessUpdate(ctx, update) {
		b.releaseUpdateClaim(update.UpdateID, token)
		return false
	}
	writeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	err = b.updateDeduplicator.MarkUpdateProcessed(writeCtx, update.UpdateID, token)
	cancel()
	if err != nil {
		b.logger.Error("обработчик бота уведомлений завершился, но receipt не сохранён", "update_id", update.UpdateID, "error", err)
		b.releaseUpdateClaim(update.UpdateID, token)
		return false
	}
	return true
}

func (b *NotificationBot) releaseUpdateClaim(updateID int64, token string) {
	writeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := b.updateDeduplicator.ReleaseUpdateClaim(writeCtx, updateID, token); err != nil {
		b.logger.Warn("не удалось освободить claim бота уведомлений", "update_id", updateID, "error", err)
	}
}

func (b *NotificationBot) processBusinessUpdate(ctx context.Context, update Update) bool {
	if update.CallbackQuery != nil {
		return b.processCallbackQuery(ctx, update.CallbackQuery)
	}
	message := update.Message
	if message == nil || message.From == nil || message.From.ID <= 0 || message.Chat.ID <= 0 {
		return true
	}
	if message.Chat.ID != message.From.ID || (message.Chat.Type != "" && message.Chat.Type != "private") {
		return true
	}
	fields := strings.Fields(strings.TrimSpace(message.Text))
	if len(fields) == 0 || !strings.HasPrefix(fields[0], "/") {
		return b.send(ctx, message.Chat.ID, "Бот предназначен только для уведомлений сотрудников.\n"+notificationBotHelpText)
	}
	command := strings.ToLower(strings.SplitN(fields[0], "@", 2)[0])
	switch command {
	case "/start":
		return b.handleStart(ctx, message.Chat.ID, *message.From)
	case "/link":
		return b.handleLink(ctx, message.Chat.ID, *message.From, fields)
	case "/settings":
		return b.handleSettings(ctx, message.Chat.ID, *message.From)
	case "/help":
		return b.send(ctx, message.Chat.ID, notificationBotHelpText)
	default:
		return b.send(ctx, message.Chat.ID, notificationBotHelpText)
	}
}

func (b *NotificationBot) send(ctx context.Context, chatID int64, message string) bool {
	if err := b.api.SendMessage(ctx, chatID, message); err != nil {
		b.logger.Warn("не удалось отправить ответ бота уведомлений", "telegram_chat_id", chatID, "error_kind", classifyTelegramAPIError(err), "error", err)
		return isFatalAPIError(err)
	}
	return true
}

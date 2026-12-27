package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/Quantum103/Tele_arch/notifications_bot/internal/models"
	"github.com/Quantum103/Tele_arch/notifications_bot/internal/telegram"
)

const notificationBotHelpText = "Этот бот используется только для уведомлений сотрудников.\n\n/start — проверить привязку\n/link КОД — привязать Telegram из личного кабинета\n/settings — настроить повторы непрочитанных сообщений\n/help — помощь"

type StaffTelegramAPI interface {
	BindTelegramAccount(context.Context, int64, string, string) (models.StaffTelegramAccount, error)
	FindByTelegramID(context.Context, int64) (models.StaffTelegramAccount, error)
	RestoreNotifications(context.Context, int64) error
}

type NotificationSettingsAPI interface {
	GetUnreadMessageReminderInterval(context.Context, int64) (int, error)
	SetUnreadMessageReminderInterval(context.Context, int64, int) error
}

type UpdateDeduplicator interface {
	ClaimUpdate(context.Context, int64) (token string, claimed bool, processed bool, err error)
	MarkUpdateProcessed(context.Context, int64, string) error
	ReleaseUpdateClaim(context.Context, int64, string) error
}

type NotificationBot struct {
	api                telegram.API
	staffTelegram      StaffTelegramAPI
	settings           NotificationSettingsAPI
	deduplicator       UpdateDeduplicator
	logger             *slog.Logger
	messageRateLimiter *messageRateLimiter
}

func NewNotificationBot(api telegram.API, staff StaffTelegramAPI, settings NotificationSettingsAPI, deduplicator UpdateDeduplicator, logger *slog.Logger) *NotificationBot {
	if logger == nil {
		logger = slog.Default()
	}
	return &NotificationBot{
		api: api, staffTelegram: staff, settings: settings, deduplicator: deduplicator,
		logger: logger, messageRateLimiter: newMessageRateLimiter(),
	}
}

func (b *NotificationBot) Run(ctx context.Context) error {
	if b == nil || b.api == nil || b.staffTelegram == nil || b.settings == nil {
		return errors.New("notification Telegram bot is not fully configured")
	}
	me, err := b.waitForAPI(ctx)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return nil
	}
	b.logger.Info("notification Telegram bot authorized", "telegram_bot_id", me.ID, "username", me.Username)

	var offset int64
	backoff := time.Second
	for {
		updates, err := b.api.GetUpdates(ctx, offset, 30)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if telegram.IsFatalError(err) {
				return fmt.Errorf("Telegram long polling stopped: %w", err)
			}
			b.logger.Warn("failed to poll notification bot updates",
				"error_kind", telegram.ClassifyError(err), "error", err)
			if !wait(ctx, telegram.RetryDelay(err, backoff)) {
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

func (b *NotificationBot) waitForAPI(ctx context.Context) (telegram.User, error) {
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return telegram.User{}, nil
		}
		me, err := b.api.GetMe(ctx)
		if err == nil {
			err = b.api.DeleteWebhook(ctx)
			if err == nil {
				return me, nil
			}
		}
		if ctx.Err() != nil {
			return telegram.User{}, nil
		}
		if telegram.IsFatalError(err) {
			return telegram.User{}, err
		}
		b.logger.Warn("failed to initialize notification bot Telegram API",
			"error_kind", telegram.ClassifyError(err), "error", err)
		if !wait(ctx, telegram.RetryDelay(err, backoff)) {
			return telegram.User{}, nil
		}
		backoff = nextBackoff(backoff)
	}
}

func (b *NotificationBot) processUpdate(ctx context.Context, update telegram.Update) bool {
	if b.deduplicator == nil || update.UpdateID <= 0 {
		return b.processBusinessUpdate(ctx, update)
	}
	token, claimed, processed, err := b.deduplicator.ClaimUpdate(ctx, update.UpdateID)
	if err != nil {
		b.logger.Warn("could not claim notification bot update", "update_id", update.UpdateID, "error", err)
		return false
	}
	if processed {
		return true
	}
	if !claimed || token == "" {
		return false
	}
	if !b.processBusinessUpdate(ctx, update) {
		b.releaseUpdateClaim(update.UpdateID, token)
		return false
	}
	writeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	err = b.deduplicator.MarkUpdateProcessed(writeCtx, update.UpdateID, token)
	cancel()
	if err != nil {
		b.logger.Error("notification update completed but receipt was not stored",
			"update_id", update.UpdateID, "error", err)
		b.releaseUpdateClaim(update.UpdateID, token)
		return false
	}
	return true
}

func (b *NotificationBot) releaseUpdateClaim(updateID int64, token string) {
	writeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := b.deduplicator.ReleaseUpdateClaim(writeCtx, updateID, token); err != nil {
		b.logger.Warn("could not release notification update claim", "update_id", updateID, "error", err)
	}
}

func (b *NotificationBot) processBusinessUpdate(ctx context.Context, update telegram.Update) bool {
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
	allowed, notify := b.messageRateLimiter.allow(message.From.ID)
	if !allowed {
		if notify {
			return b.send(ctx, message.Chat.ID, messageRateLimitNotice)
		}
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

func (b *NotificationBot) send(ctx context.Context, chatID int64, text string) bool {
	if err := b.api.SendMessage(ctx, chatID, text); err != nil {
		b.logger.Warn("could not send notification bot reply",
			"telegram_chat_id", chatID, "error_kind", telegram.ClassifyError(err), "error", err)
		return telegram.IsFatalError(err)
	}
	return true
}

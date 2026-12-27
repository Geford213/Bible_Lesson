package telegrambot

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	models "github.com/Quantum103/Tele_arch/lessons_bot/internal/models"
)

func (b *Bot) Run(ctx context.Context) error {
	me, err := b.waitForAPI(ctx)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return nil
	}
	b.logger.Info("Telegram-бот авторизован", "telegram_bot_id", me.ID, "username", me.Username)

	workerCount := b.updateWorkerCount
	if workerCount < 1 {
		workerCount = defaultUpdateWorkerCount
	}
	queueCapacity := b.updateQueueCapacity
	if queueCapacity < 1 {
		queueCapacity = defaultUpdateQueueCapacity
	}
	pool, err := NewUpdateWorkerPool(
		ctx,
		workerCount,
		queueCapacity,
		b.processUpdate,
	)
	if err != nil {
		return fmt.Errorf("не удалось запустить пул обработки Telegram updates: %w", err)
	}
	b.logger.Info("пул обработки Telegram updates запущен",
		"workers", workerCount,
		"queue_capacity_per_worker", queueCapacity,
		"queue_capacity_total", workerCount*queueCapacity,
	)
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), updateWorkerShutdownTimeout)
		defer cancel()
		if err := pool.Shutdown(shutdownCtx); err != nil {
			b.logger.Warn("пул обработки Telegram updates завершил работу с ошибкой", "error", err)
		}
	}()

	var offset int64
	backoff := time.Second
	for {
		updates, err := b.api.GetUpdates(ctx, offset, longPollTimeout)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if isFatalAPIError(err) {
				return fmt.Errorf("long polling Telegram остановлен: %w", err)
			}
			b.logger.Warn("ошибка получения обновлений Telegram; будет повторная попытка", "error_kind", classifyTelegramAPIError(err), "error", err)
			if !wait(ctx, apiRetryDelay(err, backoff)) {
				return nil
			}
			backoff = nextBackoff(backoff)
			continue
		}

		backoff = time.Second
		var retry bool
		offset, retry = b.dispatchUpdateBatch(ctx, pool, updates, offset)
		if ctx.Err() != nil {
			return nil
		}
		if retry && !wait(ctx, time.Second) {
			return nil
		}
	}
}

func isRetryableUpdateError(err error) bool {
	if err == nil {
		return false
	}
	for _, terminal := range []error{
		models.ErrNotFound,
		models.ErrConflict,
		models.ErrInvalidInput,
		models.ErrInvalidState,
		models.ErrNoPreviousQuestion,
		models.ErrNoNextQuestion,
		models.ErrActiveCourse,
		models.ErrNoCurator,
		models.ErrLegacyProgress,
	} {
		if errors.Is(err, terminal) {
			return false
		}
	}
	return true
}

func (b *Bot) waitForAPI(ctx context.Context) (User, error) {
	backoff := time.Second
	var me User
	for {
		if ctx.Err() != nil {
			return User{}, nil
		}
		user, err := b.api.GetMe(ctx)
		if err == nil {
			me = user
			break
		}
		if isFatalAPIError(err) {
			return User{}, fmt.Errorf("проверка токена Telegram не пройдена: %w", err)
		}
		b.logger.Warn("Telegram API временно недоступен при запуске; будет повторная попытка", "error_kind", classifyTelegramAPIError(err), "error", err)
		if !wait(ctx, apiRetryDelay(err, backoff)) {
			return User{}, nil
		}
		backoff = nextBackoff(backoff)
	}

	backoff = time.Second
	for {
		err := b.api.DeleteWebhook(ctx)
		if err == nil {
			return me, nil
		}
		if ctx.Err() != nil {
			return User{}, nil
		}
		if isFatalAPIError(err) {
			return User{}, fmt.Errorf("не удалось подготовить long polling Telegram: %w", err)
		}
		b.logger.Warn("не удалось подготовить long polling Telegram; будет повторная попытка", "error_kind", classifyTelegramAPIError(err), "error", err)
		if !wait(ctx, apiRetryDelay(err, backoff)) {
			return User{}, nil
		}
		backoff = nextBackoff(backoff)
	}
}

// handleUpdate acknowledges callback UI immediately, then delegates business
// work to processUpdate. The worker pool can call acknowledgeUpdate before queueing
// and processUpdate from a worker without sending the callback acknowledgement twice.
func (b *Bot) handleUpdate(ctx context.Context, update Update) bool {
	b.acknowledgeUpdate(ctx, update)
	return b.processUpdate(ctx, update)
}

func (b *Bot) acknowledgeUpdate(ctx context.Context, update Update) {
	if update.CallbackQuery != nil {
		b.acknowledgeCallback(ctx, *update.CallbackQuery)
	}
}

func (b *Bot) acknowledgeCallback(ctx context.Context, callback CallbackQuery) {
	if callback.ID == "" || !b.claimCallbackAcknowledgement(callback.ID) {
		return
	}
	ackCtx, cancel := context.WithTimeout(ctx, telegramCallbackTimeout)
	defer cancel()
	if err := b.api.AnswerCallbackQuery(ackCtx, callback.ID, ""); err != nil && ctx.Err() == nil {
		b.logger.Warn("не удалось подтвердить callback Telegram", "error_kind", classifyTelegramAPIError(err), "error", err)
	}
}

func (b *Bot) claimCallbackAcknowledgement(callbackID string) bool {
	b.callbackAckMu.Lock()
	defer b.callbackAckMu.Unlock()

	if b.callbackAckSeen == nil {
		b.callbackAckSeen = make(map[string]struct{})
	}
	if _, exists := b.callbackAckSeen[callbackID]; exists {
		return false
	}
	if len(b.callbackAckOrder) < callbackAckCacheCapacity {
		b.callbackAckOrder = append(b.callbackAckOrder, callbackID)
	} else {
		previous := b.callbackAckOrder[b.callbackAckNext]
		delete(b.callbackAckSeen, previous)
		b.callbackAckOrder[b.callbackAckNext] = callbackID
		b.callbackAckNext = (b.callbackAckNext + 1) % callbackAckCacheCapacity
	}
	b.callbackAckSeen[callbackID] = struct{}{}
	return true
}

func (b *Bot) processUpdateBusiness(ctx context.Context, update Update) bool {
	if update.CallbackQuery != nil {
		return b.handleCallbackWithUpdateID(ctx, update.UpdateID, *update.CallbackQuery)
	}
	message := update.Message
	if message == nil || message.From == nil || message.From.ID <= 0 || message.Chat.ID <= 0 {
		return true
	}
	if message.Chat.ID != message.From.ID ||
		(message.Chat.Type != "" && message.Chat.Type != "private") {
		return true
	}
	if strings.TrimSpace(message.Text) != "" && !b.allowIncomingTextMessage(ctx, *message) {
		// Rate-limited updates are intentionally acknowledged so Telegram does not
		// redeliver the same spam message forever at an unchanged polling offset.
		return true
	}

	trimmedText := strings.TrimSpace(message.Text)
	if trimmedText == "" {
		return true
	}
	fields := strings.Fields(trimmedText)
	if len(fields) == 0 {
		return true
	}
	if !strings.HasPrefix(fields[0], "/") {
		if b.conversations != nil {
			student, err := b.ensureStudent(ctx, *message.From)
			if err != nil {
				b.logger.Warn("не удалось определить ученика для сообщения куратору", "telegram_user_id", message.From.ID, "error", err)
				return false
			}
			chatMode, err := b.conversations.IsStudentChatMode(ctx, student.ID)
			if err != nil {
				b.logger.Warn("не удалось проверить режим общения ученика", "student_id", student.ID, "error", err)
				return false
			}
			if chatMode {
				return b.handleStudentConversationText(ctx, student, *message, trimmedText)
			}
		}
		return b.handleTextAnswer(ctx, update.UpdateID, *message.From, *message, trimmedText)
	}

	command := strings.ToLower(strings.SplitN(fields[0], "@", 2)[0])
	switch command {
	case "/start":
		referralPayload := ""
		if len(fields) > 1 {
			referralPayload = strings.Join(fields[1:], " ")
		}
		return b.handleStart(ctx, message.Chat.ID, *message.From, referralPayload)
	case "/chat":
		return b.handleChatCommand(ctx, message.Chat.ID, *message.From)
	case "/link":
		return b.handleStaffLinkCommand(ctx, message.Chat.ID)
	case "/help":
		b.send(ctx, message.Chat.ID, "Этот бот предназначен для изучения Библии через уроки и общения с координатором.\n\n/start — открыть главное меню\n/chat — связаться с координатором\n/link — привязать Telegram сотрудника через отдельный бот уведомлений\n/help — показать эту справку\n/cancel — отменить текущее действие.\n\nВ текстовом вопросе отправьте ответ следующим сообщением. Для общения с координатором сначала включите режим через /chat или меню.")
		return true
	case "/cancel":
		return b.handleCancelCommand(ctx, message.Chat.ID, *message.From)
	default:
		b.send(ctx, message.Chat.ID, "Пока доступны команды /start, /chat, /link, /help и /cancel.")
		return true
	}
}

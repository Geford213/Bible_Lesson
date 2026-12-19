package telegrambot

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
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

func (b *NotificationBot) handleStart(ctx context.Context, chatID int64, user User) bool {
	account, err := b.staffTelegram.FindByTelegramID(ctx, user.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return b.send(ctx, chatID, "Telegram ещё не привязан. Откройте настройки Telegram в личном кабинете, создайте одноразовый код и отправьте боту команду /link КОД.\n\n"+notificationBotHelpText)
	}
	if err != nil {
		b.logger.Error("не удалось найти сотрудника по Telegram ID в боте уведомлений", "telegram_user_id", user.ID, "error", err)
		return b.send(ctx, chatID, "Не удалось проверить привязку. Повторите /start позже.")
	}
	if account.AccountStatus != "active" || (!account.IsCurator && !account.IsAdministrator) {
		return b.send(ctx, chatID, "Эта учётная запись неактивна или больше не имеет роли куратора/администратора. Обратитесь к администратору.")
	}
	if err := b.staffTelegram.RestoreNotifications(ctx, account.StaffID); err != nil {
		b.logger.Error("не удалось восстановить уведомления сотрудника из бота уведомлений", "staff_id", account.StaffID, "error", err)
		return b.send(ctx, chatID, "Привязка активна, но не удалось восстановить уведомления. Повторите /start позже.")
	}
	if account.IsAdministrator {
		return b.sendSettingsShortcut(ctx, chatID, "Telegram привязан к учётной записи администратора. Бот уведомлений готов к работе.")
	}
	return b.sendSettingsShortcut(ctx, chatID, "Telegram привязан к учётной записи куратора. Бот уведомлений готов к работе.")
}

func (b *NotificationBot) handleLink(ctx context.Context, chatID int64, user User, fields []string) bool {
	if chatID != user.ID || len(fields) != 2 {
		return b.send(ctx, chatID, "Откройте личный чат с ботом уведомлений и отправьте команду /link КОД из настроек Telegram в личном кабинете.")
	}
	account, err := b.staffTelegram.BindTelegramAccount(ctx, user.ID, user.Username, fields[1])
	if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrInvalidInput) {
		linked, lookupErr := b.staffTelegram.FindByTelegramID(ctx, user.ID)
		if lookupErr == nil && linked.AccountStatus == "active" && (linked.IsCurator || linked.IsAdministrator) {
			return b.sendSettingsShortcut(ctx, chatID, "Telegram уже привязан к учётной записи «"+linked.DisplayName+"». Повторная команда не изменила привязку.")
		}
		if lookupErr != nil && !errors.Is(lookupErr, domain.ErrNotFound) {
			b.logger.Error("не удалось проверить повторную привязку Telegram", "telegram_user_id", user.ID, "error", lookupErr)
			return false
		}
		return b.send(ctx, chatID, "Код привязки недействителен или истёк. Создайте новый код в личном кабинете.")
	}
	if errors.Is(err, domain.ErrInvalidState) {
		return b.send(ctx, chatID, "Привязка недоступна: учётная запись отключена или у неё больше нет активной роли куратора/администратора.")
	}
	if errors.Is(err, domain.ErrConflict) {
		return b.send(ctx, chatID, "Этот Telegram-аккаунт уже привязан к другой учётной записи.")
	}
	if err != nil {
		b.logger.Error("не удалось привязать Telegram к учётной записи из бота уведомлений", "telegram_user_id", user.ID, "error", err)
		return false
	}
	if err := b.staffTelegram.RestoreNotifications(ctx, account.StaffID); err != nil {
		b.logger.Warn("Telegram привязан, но отложенные уведомления не удалось восстановить", "staff_id", account.StaffID, "error", err)
	}
	if account.IsAdministrator {
		return b.sendSettingsShortcut(ctx, chatID, "Telegram успешно привязан к учётной записи администратора «"+account.DisplayName+"».")
	}
	return b.sendSettingsShortcut(ctx, chatID, "Telegram успешно привязан к учётной записи куратора «"+account.DisplayName+"».")
}

func (b *NotificationBot) handleSettings(ctx context.Context, chatID int64, user User) bool {
	account, err := b.staffTelegram.FindByTelegramID(ctx, user.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return b.send(ctx, chatID, "Сначала привяжите Telegram в личном кабинете и отправьте команду /link КОД этому боту.")
	}
	if err != nil {
		b.logger.Error("не удалось проверить сотрудника перед открытием настроек уведомлений", "telegram_user_id", user.ID, "error", err)
		return b.send(ctx, chatID, "Не удалось загрузить настройки. Повторите /settings позже.")
	}
	if account.AccountStatus != "active" || (!account.IsCurator && !account.IsAdministrator) {
		return b.send(ctx, chatID, "Настройки доступны только активным кураторам и администраторам.")
	}
	return b.sendReminderSettings(ctx, chatID, 0, account.StaffID)
}

func (b *NotificationBot) processCallbackQuery(ctx context.Context, callback *CallbackQuery) bool {
	if callback == nil || callback.ID == "" || callback.From == nil || callback.From.ID <= 0 ||
		callback.Message == nil || callback.Message.Chat.ID <= 0 {
		if callback != nil && callback.ID != "" {
			return b.answerCallback(ctx, callback.ID, "Откройте настройки в личном чате с ботом.")
		}
		return true
	}
	chatID := callback.Message.Chat.ID
	if chatID != callback.From.ID || (callback.Message.Chat.Type != "" && callback.Message.Chat.Type != "private") {
		return b.answerCallback(ctx, callback.ID, "Настройки доступны только в личном чате.")
	}

	account, err := b.staffTelegram.FindByTelegramID(ctx, callback.From.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return b.answerCallback(ctx, callback.ID, "Сначала привяжите Telegram в личном кабинете.")
	}
	if err != nil {
		b.logger.Error("не удалось проверить сотрудника при изменении настроек уведомлений", "telegram_user_id", callback.From.ID, "error", err)
		return false
	}
	if account.AccountStatus != "active" || (!account.IsCurator && !account.IsAdministrator) {
		return b.answerCallback(ctx, callback.ID, "Учётная запись неактивна или роль сотрудника отозвана.")
	}

	if callback.Data == "unread:settings" {
		interval, err := b.staffTelegram.GetUnreadMessageReminderInterval(ctx, account.StaffID)
		if err != nil {
			b.logger.Error("не удалось получить интервал повторных уведомлений", "staff_id", account.StaffID, "error", err)
			return false
		}
		if !b.editReminderSettings(ctx, chatID, callback.Message.MessageID, account.StaffID, interval) {
			return false
		}
		return b.answerCallback(ctx, callback.ID, "Настройки уведомлений")
	}

	interval, ok := unreadReminderIntervalForCallback(callback.Data)
	if !ok {
		return b.answerCallback(ctx, callback.ID, "Неизвестный вариант настройки. Откройте /settings.")
	}
	if err := b.staffTelegram.SetUnreadMessageReminderInterval(ctx, account.StaffID, interval); err != nil {
		if errors.Is(err, domain.ErrInvalidInput) || errors.Is(err, domain.ErrInvalidState) {
			return b.answerCallback(ctx, callback.ID, "Изменение настройки недоступно.")
		}
		b.logger.Error("не удалось сохранить интервал повторных уведомлений", "staff_id", account.StaffID, "interval_minutes", interval, "error", err)
		return false
	}
	if !b.editReminderSettings(ctx, chatID, callback.Message.MessageID, account.StaffID, interval) {
		return false
	}
	return b.answerCallback(ctx, callback.ID, "Настройки сохранены")
}

func unreadReminderIntervalForCallback(data string) (int, bool) {
	switch data {
	case "unread:60":
		return 60, true
	case "unread:120":
		return 120, true
	case "unread:360":
		return 360, true
	case "unread:1440":
		return 1440, true
	case "unread:0":
		return 0, true
	default:
		return 0, false
	}
}

func unreadReminderIntervalLabel(minutes int) string {
	switch minutes {
	case 60:
		return "раз в час"
	case 120:
		return "раз в 2 часа"
	case 360:
		return "раз в 6 часов"
	case 1440:
		return "раз в сутки"
	case 0:
		return "повторы отключены"
	default:
		return "неизвестно"
	}
}

func unreadReminderSettingsKeyboard(selected int) *InlineKeyboardMarkup {
	options := []struct {
		interval int
		label    string
		data     string
	}{
		{60, "Раз в час", "unread:60"},
		{120, "Раз в 2 часа", "unread:120"},
		{360, "Раз в 6 часов", "unread:360"},
		{1440, "Раз в сутки", "unread:1440"},
		{0, "Отключить повторы", "unread:0"},
	}
	rows := make([][]InlineKeyboardButton, 0, len(options))
	for _, option := range options {
		label := option.label
		if option.interval == selected {
			label = "✓ " + label
		}
		rows = append(rows, []InlineKeyboardButton{{Text: label, CallbackData: option.data}})
	}
	return &InlineKeyboardMarkup{InlineKeyboard: rows}
}

func (b *NotificationBot) sendReminderSettings(ctx context.Context, chatID, messageID, staffID int64) bool {
	interval, err := b.staffTelegram.GetUnreadMessageReminderInterval(ctx, staffID)
	if err != nil {
		b.logger.Error("не удалось получить настройки повторных уведомлений", "staff_id", staffID, "error", err)
		return b.send(ctx, chatID, "Не удалось загрузить настройки. Повторите /settings позже.")
	}
	return b.editReminderSettings(ctx, chatID, messageID, staffID, interval)
}

func (b *NotificationBot) editReminderSettings(ctx context.Context, chatID, messageID, staffID int64, interval int) bool {
	message := "Повторные уведомления о непрочитанных сообщениях\n\n" +
		"Первое уведомление о новом сообщении приходит сразу. Затем бот напоминает, пока вы не откроете диалог и не прочитаете сообщение в веб-кабинете.\n\n" +
		"Текущий режим: " + unreadReminderIntervalLabel(interval) + ".\n\n" +
		"Настройка влияет только на повторы, а не на первые уведомления."
	markup := unreadReminderSettingsKeyboard(interval)
	var err error
	if messageID > 0 {
		err = b.api.EditMessageText(ctx, chatID, messageID, message, markup)
		if classifyTelegramAPIError(err) == TelegramErrorMessageUnchanged {
			return true
		}
	} else {
		_, err = b.api.SendMessageWithKeyboard(ctx, chatID, message, markup)
	}
	if err != nil {
		b.logger.Warn("не удалось показать настройки повторных уведомлений", "staff_id", staffID, "error_kind", classifyTelegramAPIError(err), "error", err)
		return isFatalAPIError(err)
	}
	return true
}

func (b *NotificationBot) sendSettingsShortcut(ctx context.Context, chatID int64, message string) bool {
	markup := &InlineKeyboardMarkup{InlineKeyboard: [][]InlineKeyboardButton{{
		{Text: "Настроить повторы уведомлений", CallbackData: "unread:settings"},
	}}}
	if _, err := b.api.SendMessageWithKeyboard(ctx, chatID, message+"\n\nИзменить частоту повторов можно здесь или командой /settings.", markup); err != nil {
		b.logger.Warn("не удалось показать кнопку настроек уведомлений", "telegram_chat_id", chatID, "error_kind", classifyTelegramAPIError(err), "error", err)
		return isFatalAPIError(err)
	}
	return true
}

func (b *NotificationBot) answerCallback(ctx context.Context, callbackID, message string) bool {
	if err := b.api.AnswerCallbackQuery(ctx, callbackID, message); err != nil {
		b.logger.Warn("не удалось подтвердить нажатие настройки уведомлений", "error_kind", classifyTelegramAPIError(err), "error", err)
		return isFatalAPIError(err)
	}
	return true
}

func (b *NotificationBot) send(ctx context.Context, chatID int64, message string) bool {
	if err := b.api.SendMessage(ctx, chatID, message); err != nil {
		b.logger.Warn("не удалось отправить ответ бота уведомлений", "telegram_chat_id", chatID, "error_kind", classifyTelegramAPIError(err), "error", err)
		return isFatalAPIError(err)
	}
	return true
}

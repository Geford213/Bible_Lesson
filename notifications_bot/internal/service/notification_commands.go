package service

import (
	"context"
	"errors"

	"github.com/Quantum103/Tele_arch/notifications_bot/internal/models"
	"github.com/Quantum103/Tele_arch/notifications_bot/internal/telegram"
)

func (b *NotificationBot) handleStart(ctx context.Context, chatID int64, user telegram.User) bool {
	account, err := b.staffTelegram.FindByTelegramID(ctx, user.ID)
	if errors.Is(err, models.ErrNotFound) {
		return b.send(ctx, chatID, "Telegram ещё не привязан. Откройте настройки Telegram в личном кабинете, создайте одноразовый код и отправьте боту команду /link КОД.\n\n"+notificationBotHelpText)
	}
	if err != nil {
		b.logger.Error("failed to find staff account for notification bot", "telegram_user_id", user.ID, "error", err)
		return b.send(ctx, chatID, "Не удалось проверить привязку. Повторите /start позже.")
	}
	if account.AccountStatus != "active" || !account.HasStaffRole() {
		return b.send(ctx, chatID, "Эта учётная запись неактивна или больше не имеет роли куратора/администратора. Обратитесь к администратору.")
	}
	if err := b.staffTelegram.RestoreNotifications(ctx, account.StaffID); err != nil {
		b.logger.Error("failed to restore staff notifications", "staff_id", account.StaffID, "error", err)
		return b.send(ctx, chatID, "Привязка активна, но не удалось восстановить уведомления. Повторите /start позже.")
	}
	if account.IsAdministrator {
		return b.sendSettingsShortcut(ctx, chatID, "Telegram привязан к учётной записи администратора. Бот уведомлений готов к работе.")
	}
	return b.sendSettingsShortcut(ctx, chatID, "Telegram привязан к учётной записи куратора. Бот уведомлений готов к работе.")
}

func (b *NotificationBot) handleLink(ctx context.Context, chatID int64, user telegram.User, fields []string) bool {
	if chatID != user.ID || len(fields) != 2 {
		return b.send(ctx, chatID, "Откройте личный чат с ботом уведомлений и отправьте команду /link КОД из настроек Telegram в личном кабинете.")
	}
	account, err := b.staffTelegram.BindTelegramAccount(ctx, user.ID, user.Username, fields[1])
	if errors.Is(err, models.ErrNotFound) || errors.Is(err, models.ErrInvalidInput) {
		linked, lookupErr := b.staffTelegram.FindByTelegramID(ctx, user.ID)
		if lookupErr == nil && linked.AccountStatus == "active" && linked.HasStaffRole() {
			return b.sendSettingsShortcut(ctx, chatID, "Telegram уже привязан к учётной записи «"+linked.DisplayName+"». Повторная команда не изменила привязку.")
		}
		if lookupErr != nil && !errors.Is(lookupErr, models.ErrNotFound) {
			b.logger.Error("could not check existing Telegram staff binding", "telegram_user_id", user.ID, "error", lookupErr)
			return false
		}
		return b.send(ctx, chatID, "Код привязки недействителен или истёк. Создайте новый код в личном кабинете.")
	}
	if errors.Is(err, models.ErrInvalidState) {
		return b.send(ctx, chatID, "Привязка недоступна: учётная запись отключена или у неё больше нет активной роли куратора/администратора.")
	}
	if errors.Is(err, models.ErrConflict) {
		return b.send(ctx, chatID, "Этот Telegram-аккаунт уже привязан к другой учётной записи.")
	}
	if err != nil {
		b.logger.Error("failed to bind Telegram to staff account", "telegram_user_id", user.ID, "error", err)
		return false
	}
	if err := b.staffTelegram.RestoreNotifications(ctx, account.StaffID); err != nil {
		b.logger.Warn("Telegram was linked but pending notifications could not be restored",
			"staff_id", account.StaffID, "error", err)
	}
	if account.IsAdministrator {
		return b.sendSettingsShortcut(ctx, chatID, "Telegram успешно привязан к учётной записи администратора «"+account.DisplayName+"».")
	}
	return b.sendSettingsShortcut(ctx, chatID, "Telegram успешно привязан к учётной записи куратора «"+account.DisplayName+"».")
}

func (b *NotificationBot) handleSettings(ctx context.Context, chatID int64, user telegram.User) bool {
	account, err := b.staffTelegram.FindByTelegramID(ctx, user.ID)
	if errors.Is(err, models.ErrNotFound) {
		return b.send(ctx, chatID, "Сначала привяжите Telegram в личном кабинете и отправьте команду /link КОД этому боту.")
	}
	if err != nil {
		b.logger.Error("failed to verify staff account before opening notification settings",
			"telegram_user_id", user.ID, "error", err)
		return b.send(ctx, chatID, "Не удалось загрузить настройки. Повторите /settings позже.")
	}
	if account.AccountStatus != "active" || !account.HasStaffRole() {
		return b.send(ctx, chatID, "Настройки доступны только активным кураторам и администраторам.")
	}
	return b.sendReminderSettings(ctx, chatID, 0, account.StaffID)
}

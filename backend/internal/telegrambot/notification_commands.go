package telegrambot

import (
	"context"
	"errors"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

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

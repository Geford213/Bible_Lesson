package telegrambot

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

type notificationStaffStub struct {
	account            domain.StaffTelegramAccount
	bindErr            error
	findErr            error
	bindCalls          int
	boundID            int64
	boundUser          string
	boundToken         string
	restoreCalls       int
	restoreErr         error
	unreadInterval     int
	intervalConfigured bool
	intervalSetCalls   int
}

func (s *notificationStaffStub) BindTelegramAccount(_ context.Context, telegramID int64, username, token string) (domain.StaffTelegramAccount, error) {
	s.bindCalls++
	s.boundID, s.boundUser, s.boundToken = telegramID, username, token
	if s.bindErr != nil {
		return domain.StaffTelegramAccount{}, s.bindErr
	}
	return s.account, nil
}

func (s *notificationStaffStub) FindByTelegramID(_ context.Context, telegramID int64) (domain.StaffTelegramAccount, error) {
	if s.findErr != nil {
		return domain.StaffTelegramAccount{}, s.findErr
	}
	if s.account.StaffID == 0 || s.account.AccountStatus == "" {
		return domain.StaffTelegramAccount{}, domain.ErrNotFound
	}
	return s.account, nil
}

func (s *notificationStaffStub) RestoreNotifications(context.Context, int64) error {
	s.restoreCalls++
	return s.restoreErr
}

func (s *notificationStaffStub) GetUnreadMessageReminderInterval(context.Context, int64) (int, error) {
	if !s.intervalConfigured {
		return 60, nil
	}
	return s.unreadInterval, nil
}

func (s *notificationStaffStub) SetUnreadMessageReminderInterval(_ context.Context, _ int64, minutes int) error {
	s.unreadInterval = minutes
	s.intervalConfigured = true
	s.intervalSetCalls++
	return nil
}

func newTestNotificationBot(api TelegramAPI, staff *notificationStaffStub) *NotificationBot {
	return NewNotificationBot(api, staff, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestNotificationBotLinksCuratorWithExistingStaffTelegramService(t *testing.T) {
	api := &fakeAPI{}
	user := testUser()
	staff := &notificationStaffStub{
		account: domain.StaffTelegramAccount{StaffID: 42, DisplayName: "Елена Смирнова", AccountStatus: "active", IsCurator: true},
	}
	bot := newTestNotificationBot(api, staff)
	if !bot.processBusinessUpdate(context.Background(), testUpdate(1, "/link one-time-code", user)) {
		t.Fatal("valid /link update should be acknowledged")
	}
	if staff.bindCalls != 1 || staff.boundID != user.ID || staff.boundUser != user.Username || staff.boundToken != "one-time-code" {
		t.Fatalf("unexpected binding call: %+v", staff)
	}
	if len(api.messages) != 1 || !strings.Contains(api.messages[0].text, "Telegram успешно привязан к учётной записи куратора «Елена Смирнова».") || api.messages[0].markup == nil {
		t.Fatalf("unexpected bot response or missing settings shortcut: %+v", api.messages)
	}
}

func TestNotificationBotLinksAdministratorAndHandlesExpiredCode(t *testing.T) {
	t.Run("administrator", func(t *testing.T) {
		api := &fakeAPI{}
		staff := &notificationStaffStub{
			account: domain.StaffTelegramAccount{StaffID: 7, DisplayName: "Администратор", AccountStatus: "active", IsAdministrator: true},
		}
		bot := newTestNotificationBot(api, staff)
		if !bot.processBusinessUpdate(context.Background(), testUpdate(2, "/link admin-code", testUser())) {
			t.Fatal("valid administrator binding should be acknowledged")
		}
		if len(api.messages) != 1 || staff.boundToken != "admin-code" {
			t.Fatalf("administrator binding response missing: %+v", api.messages)
		}
	})
	t.Run("expired code", func(t *testing.T) {
		api := &fakeAPI{}
		staff := &notificationStaffStub{bindErr: domain.ErrNotFound, findErr: domain.ErrNotFound}
		bot := newTestNotificationBot(api, staff)
		if !bot.processBusinessUpdate(context.Background(), testUpdate(3, "/link expired-code", testUser())) {
			t.Fatal("expired token is a terminal update")
		}
		if len(api.messages) != 1 || staff.bindCalls != 1 {
			t.Fatalf("expired token response missing: %+v", api.messages)
		}
	})
}

func TestNotificationBotRejectsNonPrivateLinkCommand(t *testing.T) {
	api := &fakeAPI{}
	staff := &notificationStaffStub{}
	bot := newTestNotificationBot(api, staff)
	user := testUser()
	update := testUpdate(4, "/link token", user)
	update.Message.Chat.ID++
	if !bot.processBusinessUpdate(context.Background(), update) {
		t.Fatal("group command should be ignored")
	}
	if staff.bindCalls != 0 {
		t.Fatalf("group command attempted binding: %d", staff.bindCalls)
	}
}

func TestNotificationBotStartRestoresOnlyLinkedStaff(t *testing.T) {
	t.Run("linked curator", func(t *testing.T) {
		api := &fakeAPI{}
		staff := &notificationStaffStub{
			account: domain.StaffTelegramAccount{StaffID: 42, DisplayName: "Куратор", AccountStatus: "active", IsCurator: true},
		}
		bot := newTestNotificationBot(api, staff)
		if !bot.processBusinessUpdate(context.Background(), testUpdate(5, "/start", testUser())) {
			t.Fatal("linked /start should succeed")
		}
		if staff.restoreCalls != 1 || len(api.messages) != 1 {
			t.Fatalf("linked staff was not restored: restore=%d messages=%+v", staff.restoreCalls, api.messages)
		}
	})
	t.Run("unlinked user", func(t *testing.T) {
		api := &fakeAPI{}
		staff := &notificationStaffStub{}
		bot := newTestNotificationBot(api, staff)
		if !bot.processBusinessUpdate(context.Background(), testUpdate(6, "/start", testUser())) {
			t.Fatal("unlinked /start should be acknowledged")
		}
		if staff.restoreCalls != 0 || len(api.messages) != 1 {
			t.Fatalf("unlinked user unexpectedly restored: restore=%d messages=%+v", staff.restoreCalls, api.messages)
		}
	})
}

func TestNotificationBotRetriesTemporaryBindingStoreFailure(t *testing.T) {
	api := &fakeAPI{}
	staff := &notificationStaffStub{bindErr: errors.New("temporary database failure")}
	bot := newTestNotificationBot(api, staff)
	if bot.processBusinessUpdate(context.Background(), testUpdate(7, "/link token", testUser())) {
		t.Fatal("temporary database failure must remain retryable")
	}
}
func TestNotificationBotShowsAndChangesUnreadReminderInterval(t *testing.T) {
	api := &fakeAPI{}
	user := testUser()
	staff := &notificationStaffStub{
		account: domain.StaffTelegramAccount{
			StaffID: 42, DisplayName: "Елена Смирнова", AccountStatus: "active", IsCurator: true,
		},
	}
	bot := newTestNotificationBot(api, staff)

	if !bot.processBusinessUpdate(context.Background(), testUpdate(20, "/settings", user)) {
		t.Fatal("settings command should be acknowledged")
	}
	if len(api.messages) != 1 || api.messages[0].markup == nil {
		t.Fatalf("settings menu was not sent with an inline keyboard: %+v", api.messages)
	}
	if !strings.Contains(api.messages[0].text, "раз в час") {
		t.Fatalf("default interval should be hourly: %q", api.messages[0].text)
	}
	if len(api.messages[0].markup.InlineKeyboard) != 5 {
		t.Fatalf("expected five interval choices, got %d", len(api.messages[0].markup.InlineKeyboard))
	}

	callback := &CallbackQuery{
		ID:      "settings-callback-1",
		From:    &user,
		Message: &Message{MessageID: 777, Chat: Chat{ID: user.ID, Type: "private"}},
		Data:    "unread:120",
	}
	if !bot.processBusinessUpdate(context.Background(), Update{UpdateID: 21, CallbackQuery: callback}) {
		t.Fatal("valid interval callback should be acknowledged")
	}
	if staff.intervalSetCalls != 1 || staff.unreadInterval != 120 {
		t.Fatalf("interval was not saved: %+v", staff)
	}
	if len(api.edits) != 1 || !strings.Contains(api.edits[0].text, "раз в 2 часа") {
		t.Fatalf("updated settings were not rendered: %+v", api.edits)
	}
	if len(api.answered) != 1 || api.answered[0] != callback.ID {
		t.Fatalf("callback was not acknowledged: %+v", api.answered)
	}
}

func TestNotificationBotCanDisableUnreadReminderRepeats(t *testing.T) {
	api := &fakeAPI{}
	user := testUser()
	staff := &notificationStaffStub{
		account: domain.StaffTelegramAccount{
			StaffID: 42, DisplayName: "Администратор", AccountStatus: "active", IsAdministrator: true,
		},
	}
	bot := newTestNotificationBot(api, staff)
	callback := &CallbackQuery{
		ID:      "settings-callback-off",
		From:    &user,
		Message: &Message{MessageID: 778, Chat: Chat{ID: user.ID, Type: "private"}},
		Data:    "unread:0",
	}
	if !bot.processBusinessUpdate(context.Background(), Update{UpdateID: 22, CallbackQuery: callback}) {
		t.Fatal("disable callback should be acknowledged")
	}
	if staff.intervalSetCalls != 1 || !staff.intervalConfigured || staff.unreadInterval != 0 {
		t.Fatalf("disable choice was not persisted: %+v", staff)
	}
	if len(api.edits) != 1 || !strings.Contains(api.edits[0].text, "повторы отключены") {
		t.Fatalf("disabled choice was not rendered: %+v", api.edits)
	}
}

func TestNotificationBotRejectsUnsupportedUnreadReminderInterval(t *testing.T) {
	api := &fakeAPI{}
	user := testUser()
	staff := &notificationStaffStub{
		account: domain.StaffTelegramAccount{StaffID: 42, AccountStatus: "active", IsCurator: true},
	}
	bot := newTestNotificationBot(api, staff)
	callback := &CallbackQuery{
		ID:      "settings-callback-invalid",
		From:    &user,
		Message: &Message{MessageID: 779, Chat: Chat{ID: user.ID, Type: "private"}},
		Data:    "unread:90",
	}
	if !bot.processBusinessUpdate(context.Background(), Update{UpdateID: 23, CallbackQuery: callback}) {
		t.Fatal("invalid option should be acknowledged as a terminal callback")
	}
	if staff.intervalSetCalls != 0 || len(api.edits) != 0 || len(api.answered) != 1 {
		t.Fatalf("invalid interval changed settings: staff=%+v edits=%+v callbacks=%+v", staff, api.edits, api.answered)
	}
}

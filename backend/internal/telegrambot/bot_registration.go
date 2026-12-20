package telegrambot

import (
	"context"
	"errors"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

func (b *Bot) applyStudentReferral(ctx context.Context, studentID int64, code string) (string, bool) {
	if b.studentReferrals == nil {
		b.logger.Error("реферальный сервис Telegram-бота не подключён", "student_id", studentID)
		return "Не удалось применить приглашение координатора. Главное меню открыто.", true
	}

	result, err := b.studentReferrals.AssignStudentByReferral(ctx, studentID, code)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrInvalidInput), errors.Is(err, domain.ErrNotFound):
			return "Ссылка приглашения недействительна или координатор больше неактивен. Главное меню открыто.", true
		case errors.Is(err, domain.ErrConflict):
			return "За вами уже закреплён другой координатор. Текущее назначение не изменено.", true
		case errors.Is(err, domain.ErrInvalidState):
			return "Не удалось применить приглашение: аккаунт ученика неактивен.", true
		default:
			b.logger.Error("не удалось применить реферальное назначение куратора", "student_id", studentID, "error", err)
			return "Не удалось применить приглашение из-за временной ошибки. Повторите /start с этой ссылкой.", !isRetryableUpdateError(err)
		}
	}

	if result.Assigned || result.AlreadyAssigned {
		if result.CourseModePolicy == "curator_only" {
			// The curator-only welcome message already explains the assignment.
			return "", true
		}
		return "Координатор закреплён за вами. Для каждого курса вы сможете выбрать: самостоятельное прохождение с ИИ или обучение с этим координатором.", true
	}

	b.logger.Warn("реферальный сервис вернул пустой результат назначения", "student_id", studentID)
	return "Не удалось подтвердить назначение координатора. Главное меню открыто.", true
}

func (b *Bot) applyStudentLessonReferral(
	ctx context.Context,
	studentID int64,
	code string,
) (domain.LessonReferralAssignmentResult, string, bool) {
	assigner, ok := b.studentReferrals.(StudentLessonReferralAssigner)
	if !ok {
		b.logger.Error("сервис приглашений на урок не подключён", "student_id", studentID)
		return domain.LessonReferralAssignmentResult{}, "Не удалось применить приглашение на урок. Главное меню открыто.", true
	}

	result, err := assigner.AssignStudentByLessonReferral(ctx, studentID, code)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrInvalidInput), errors.Is(err, domain.ErrNotFound):
			return domain.LessonReferralAssignmentResult{},
				"Ссылка на урок недействительна или урок больше недоступен. Откройте каталог, чтобы выбрать другой урок.", true
		case errors.Is(err, domain.ErrConflict):
			return domain.LessonReferralAssignmentResult{},
				"За вами уже закреплён другой куратор. Текущее назначение не изменено.", true
		case errors.Is(err, domain.ErrInvalidState):
			return domain.LessonReferralAssignmentResult{},
				"Не удалось применить приглашение: ваш аккаунт или приглашение больше неактивны.", true
		default:
			b.logger.Error("не удалось применить приглашение на урок", "student_id", studentID, "error", err)
			return domain.LessonReferralAssignmentResult{},
				"Не удалось открыть приглашение из-за временной ошибки. Повторите /start по этой ссылке.", !isRetryableUpdateError(err)
		}
	}
	if !result.Assigned && !result.AlreadyAssigned {
		b.logger.Warn("приглашение на урок вернуло пустой результат назначения", "student_id", studentID)
		return domain.LessonReferralAssignmentResult{},
			"Не удалось подтвердить назначение куратора. Главное меню открыто.", true
	}
	return result, "", true
}

func (b *Bot) ensureStudent(ctx context.Context, user User) (domain.Student, error) {
	student, err := b.registerStudent(ctx, user)
	if err != nil {
		return domain.Student{}, err
	}
	b.ensureAutomaticCuratorAssignment(ctx, student.ID)
	return student, nil
}

func (b *Bot) registerStudent(ctx context.Context, user User) (domain.Student, error) {
	return b.students.EnsureByTelegramID(ctx, domain.EnsureStudentParams{
		TelegramID: user.ID, DisplayName: displayName(user),
		TelegramUsername: optionalString(user.Username), PreferredName: optionalString(user.FirstName),
	})
}

func (b *Bot) ensureAutomaticCuratorAssignment(ctx context.Context, studentID int64) {
	assigner, ok := b.students.(interface {
		EnsureCuratorAssigned(context.Context, int64) error
	})
	if !ok {
		return
	}
	if err := assigner.EnsureCuratorAssigned(ctx, studentID); err != nil {
		b.logger.Warn("не удалось автоматически назначить куратора ученику",
			"student_id", studentID, "error", err)
	}
}

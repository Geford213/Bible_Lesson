package main

import (
	"context"
	"errors"
	"time"

	legacyDomain "github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	conversationsapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/conversations/api"
	conversationsdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/conversations/domain"
	mentorshipapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/mentorship/api"
	mentorshipdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/mentorship/domain"
	notificationsapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/notifications/api"
	notificationsdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/notifications/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/repository"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/service"
)

type legacyConversationAdapter struct {
	module conversationsapi.Conversations
}

func newLegacyConversationAdapter(module conversationsapi.Conversations) *legacyConversationAdapter {
	if module == nil {
		return nil
	}
	return &legacyConversationAdapter{module: module}
}
func (a *legacyConversationAdapter) GetForStudent(ctx context.Context, id int64) (legacyDomain.Conversation, error) {
	if a == nil || a.module == nil {
		return legacyDomain.Conversation{}, legacyDomain.ErrInvalidState
	}
	v, e := a.module.GetForStudent(ctx, id)
	return mapConversationToLegacy(v), mapConversationError(e)
}
func (a *legacyConversationAdapter) GetOrCreateForStudent(ctx context.Context, id int64) (legacyDomain.Conversation, error) {
	if a == nil || a.module == nil {
		return legacyDomain.Conversation{}, legacyDomain.ErrInvalidState
	}
	v, e := a.module.GetOrCreateForStudent(ctx, id)
	return mapConversationToLegacy(v), mapConversationError(e)
}
func (a *legacyConversationAdapter) EnsureForCurator(ctx context.Context, staffID, studentID int64) (legacyDomain.Conversation, error) {
	if a == nil || a.module == nil {
		return legacyDomain.Conversation{}, legacyDomain.ErrInvalidState
	}
	v, e := a.module.EnsureForCurator(ctx, staffID, studentID)
	return mapConversationToLegacy(v), mapConversationError(e)
}
func (a *legacyConversationAdapter) ListForCurator(ctx context.Context, id int64) ([]legacyDomain.ConversationSummary, error) {
	if a == nil || a.module == nil {
		return nil, legacyDomain.ErrInvalidState
	}
	values, e := a.module.ListForCurator(ctx, id)
	if e != nil {
		return nil, mapConversationError(e)
	}
	out := make([]legacyDomain.ConversationSummary, 0, len(values))
	for _, v := range values {
		item := legacyDomain.ConversationSummary{ID: v.ID, StudentID: v.StudentID, StudentDisplayName: v.StudentDisplayName, Status: v.Status, UnreadCount: v.UnreadCount, LastActivityAt: v.LastActivityAt}
		if v.LastMessage != nil {
			m := mapConversationMessageToLegacy(*v.LastMessage)
			item.LastMessage = &m
		}
		out = append(out, item)
	}
	return out, nil
}
func (a *legacyConversationAdapter) ListMessagesForCurator(ctx context.Context, staffID, conversationID, before int64, limit int) ([]legacyDomain.ConversationMessage, error) {
	if a == nil || a.module == nil {
		return nil, legacyDomain.ErrInvalidState
	}
	values, e := a.module.ListMessagesForCurator(ctx, staffID, conversationID, before, limit)
	if e != nil {
		return nil, mapConversationError(e)
	}
	return mapConversationMessagesToLegacy(values), nil
}
func (a *legacyConversationAdapter) ListMessagesForStudent(ctx context.Context, studentID, conversationID, before int64, limit int) ([]legacyDomain.ConversationMessage, error) {
	if a == nil || a.module == nil {
		return nil, legacyDomain.ErrInvalidState
	}
	values, e := a.module.ListMessagesForStudent(ctx, studentID, conversationID, before, limit)
	if e != nil {
		return nil, mapConversationError(e)
	}
	return mapConversationMessagesToLegacy(values), nil
}
func (a *legacyConversationAdapter) CreateStudentMessage(ctx context.Context, p legacyDomain.CreateStudentConversationMessageParams) (legacyDomain.ConversationMessage, error) {
	if a == nil || a.module == nil {
		return legacyDomain.ConversationMessage{}, legacyDomain.ErrInvalidState
	}
	v, e := a.module.CreateStudentMessage(ctx, conversationsdomain.CreateStudentMessageParams{StudentID: p.StudentID, TelegramChatID: p.TelegramChatID, TelegramMessageID: p.TelegramMessageID, BodyText: p.BodyText, FirstReminderAfter: p.FirstReminderAfter, SecondReminderAfter: p.SecondReminderAfter, EscalationAfter: p.EscalationAfter})
	return mapConversationMessageToLegacy(v), mapConversationError(e)
}
func (a *legacyConversationAdapter) CreateStudentMiniAppMessage(ctx context.Context, p legacyDomain.CreateStudentMiniAppConversationMessageParams) (legacyDomain.ConversationMessage, error) {
	if a == nil || a.module == nil {
		return legacyDomain.ConversationMessage{}, legacyDomain.ErrInvalidState
	}
	v, e := a.module.CreateStudentMiniAppMessage(ctx, conversationsdomain.CreateMiniAppMessageParams{StudentID: p.StudentID, ConversationID: p.ConversationID, ClientMessageID: p.ClientMessageID, BodyText: p.BodyText, FirstReminderAfter: p.FirstReminderAfter, SecondReminderAfter: p.SecondReminderAfter, EscalationAfter: p.EscalationAfter})
	return mapConversationMessageToLegacy(v), mapConversationError(e)
}
func (a *legacyConversationAdapter) SendCuratorMessage(ctx context.Context, staffID, conversationID int64, body string) (legacyDomain.ConversationMessage, error) {
	if a == nil || a.module == nil {
		return legacyDomain.ConversationMessage{}, legacyDomain.ErrInvalidState
	}
	v, e := a.module.SendCuratorMessage(ctx, staffID, conversationID, body)
	return mapConversationMessageToLegacy(v), mapConversationError(e)
}
func (a *legacyConversationAdapter) MarkReadForCurator(ctx context.Context, staffID, conversationID int64) (int64, error) {
	if a == nil || a.module == nil {
		return 0, legacyDomain.ErrInvalidState
	}
	n, e := a.module.MarkReadForCurator(ctx, staffID, conversationID)
	return n, mapConversationError(e)
}
func (a *legacyConversationAdapter) MarkReadForStudent(ctx context.Context, studentID, conversationID int64) (int64, error) {
	if a == nil || a.module == nil {
		return 0, legacyDomain.ErrInvalidState
	}
	n, e := a.module.MarkReadForStudent(ctx, studentID, conversationID)
	return n, mapConversationError(e)
}
func (a *legacyConversationAdapter) UnreadCountForCurator(ctx context.Context, id int64) (int64, error) {
	if a == nil || a.module == nil {
		return 0, legacyDomain.ErrInvalidState
	}
	n, e := a.module.UnreadCountForCurator(ctx, id)
	return n, mapConversationError(e)
}
func (a *legacyConversationAdapter) UnreadCountForStudent(ctx context.Context, id int64) (int64, error) {
	if a == nil || a.module == nil {
		return 0, legacyDomain.ErrInvalidState
	}
	n, e := a.module.UnreadCountForStudent(ctx, id)
	return n, mapConversationError(e)
}
func (a *legacyConversationAdapter) SetStudentChatMode(ctx context.Context, id int64, enabled bool) error {
	if a == nil || a.module == nil {
		return legacyDomain.ErrInvalidState
	}
	return mapConversationError(a.module.SetStudentChatMode(ctx, id, enabled))
}
func (a *legacyConversationAdapter) SetStudentLessonMode(ctx context.Context, id int64, enabled bool) error {
	if a == nil || a.module == nil {
		return legacyDomain.ErrInvalidState
	}
	return mapConversationError(a.module.SetStudentLessonMode(ctx, id, enabled))
}
func (a *legacyConversationAdapter) LeaveStudentInteraction(ctx context.Context, id int64) error {
	if a == nil || a.module == nil {
		return legacyDomain.ErrInvalidState
	}
	return mapConversationError(a.module.LeaveStudentInteraction(ctx, id))
}
func (a *legacyConversationAdapter) IsStudentChatMode(ctx context.Context, id int64) (bool, error) {
	if a == nil || a.module == nil {
		return false, legacyDomain.ErrInvalidState
	}
	v, e := a.module.IsStudentChatMode(ctx, id)
	return v, mapConversationError(e)
}
func (a *legacyConversationAdapter) PublishConversationChanged() {
	if a != nil && a.module != nil {
		a.module.PublishConversationChanged()
	}
}
func (a *legacyConversationAdapter) SubscribeConversationEvents() (<-chan struct{}, func()) {
	if a == nil || a.module == nil {
		ch := make(chan struct{})
		close(ch)
		return ch, func() {}
	}
	return a.module.SubscribeEvents()
}

// ConversationDeliveryQueue compatibility is used only by the existing Telegram worker.
func (a *legacyConversationAdapter) ClaimDueDelivery(ctx context.Context, lease time.Duration) (legacyDomain.ConversationDelivery, error) {
	if a == nil || a.module == nil {
		return legacyDomain.ConversationDelivery{}, legacyDomain.ErrInvalidState
	}
	v, e := a.module.ClaimDueDelivery(ctx, lease)
	return mapConversationDeliveryToLegacy(v), mapConversationError(e)
}
func (a *legacyConversationAdapter) MarkDeliverySent(ctx context.Context, id int64) error {
	if a == nil || a.module == nil {
		return legacyDomain.ErrInvalidState
	}
	return mapConversationError(a.module.MarkDeliverySent(ctx, id))
}
func (a *legacyConversationAdapter) ScheduleDeliveryRetry(ctx context.Context, id int64, code string, delay time.Duration) error {
	if a == nil || a.module == nil {
		return legacyDomain.ErrInvalidState
	}
	return mapConversationError(a.module.ScheduleDeliveryRetry(ctx, id, code, delay))
}
func (a *legacyConversationAdapter) MarkDeliveryFailed(ctx context.Context, id int64, code string) error {
	if a == nil || a.module == nil {
		return legacyDomain.ErrInvalidState
	}
	return mapConversationError(a.module.MarkDeliveryFailed(ctx, id, code))
}
func (a *legacyConversationAdapter) CheckCuratorDelivery(ctx context.Context, id, staffID, telegramID int64) (legacyDomain.DeliveryAuthorization, error) {
	if a == nil || a.module == nil {
		return legacyDomain.DeliveryAuthorization{}, legacyDomain.ErrInvalidState
	}
	v, e := a.module.CheckCuratorDelivery(ctx, id, staffID, telegramID)
	return legacyDomain.DeliveryAuthorization{Current: v.Current, NotificationsEnabled: v.NotificationsEnabled, RemindersEnabled: v.RemindersEnabled, QuietHoursEnabled: v.QuietHoursEnabled, UnreadMessage: v.UnreadMessage, UnreadReminderIntervalMinutes: v.UnreadReminderIntervalMinutes, Timezone: v.Timezone, QuietStart: v.QuietStart, QuietEnd: v.QuietEnd}, mapConversationError(e)
}
func (a *legacyConversationAdapter) IsCurrentAdminEscalation(ctx context.Context, id, staffID, telegramID int64) (bool, error) {
	if a == nil || a.module == nil {
		return false, legacyDomain.ErrInvalidState
	}
	v, e := a.module.IsCurrentAdminEscalation(ctx, id, staffID, telegramID)
	return v, mapConversationError(e)
}
func (a *legacyConversationAdapter) DeferDelivery(ctx context.Context, id int64, until time.Time) error {
	if a == nil || a.module == nil {
		return legacyDomain.ErrInvalidState
	}
	return mapConversationError(a.module.DeferDelivery(ctx, id, until))
}
func (a *legacyConversationAdapter) MarkDeliveryCancelled(ctx context.Context, id int64) error {
	if a == nil || a.module == nil {
		return legacyDomain.ErrInvalidState
	}
	return mapConversationError(a.module.MarkDeliveryCancelled(ctx, id))
}

type legacyStaffManagementAdapter struct {
	legacy     *service.StaffManagementService
	mentorship mentorshipapi.Mentorship
}

func newLegacyStaffManagementAdapter(legacy *service.StaffManagementService, mentorship mentorshipapi.Mentorship) *legacyStaffManagementAdapter {
	return &legacyStaffManagementAdapter{legacy: legacy, mentorship: mentorship}
}
func (a *legacyStaffManagementAdapter) ListStudents(ctx context.Context, actorID int64) ([]legacyDomain.AdminStudent, error) {
	if a == nil || a.legacy == nil {
		return nil, legacyDomain.ErrInvalidState
	}
	return a.legacy.ListStudents(ctx, actorID)
}
func (a *legacyStaffManagementAdapter) SetStudentLabel(ctx context.Context, actorID, studentID int64, label string) error {
	if a == nil || a.legacy == nil {
		return legacyDomain.ErrInvalidState
	}
	return a.legacy.SetStudentLabel(ctx, actorID, studentID, label)
}
func (a *legacyStaffManagementAdapter) AssignCurator(ctx context.Context, actorID, studentID, curatorID int64) error {
	if a == nil || a.mentorship == nil {
		return legacyDomain.ErrInvalidState
	}
	return mapMentorshipError(a.mentorship.AssignCurator(ctx, actorID, studentID, curatorID))
}
func (a *legacyStaffManagementAdapter) EndCuratorAssignment(ctx context.Context, actorID, studentID int64) error {
	if a == nil || a.mentorship == nil {
		return legacyDomain.ErrInvalidState
	}
	return mapMentorshipError(a.mentorship.EndCuratorAssignment(ctx, actorID, studentID))
}

type legacyCuratorLearningAdapter struct{ module mentorshipapi.Mentorship }

func newLegacyCuratorLearningAdapter(module mentorshipapi.Mentorship) *legacyCuratorLearningAdapter {
	return &legacyCuratorLearningAdapter{module: module}
}
func (a *legacyCuratorLearningAdapter) ListReviewQueue(ctx context.Context, id int64) ([]legacyDomain.CuratorReviewQueueItem, error) {
	if a == nil || a.module == nil {
		return nil, legacyDomain.ErrInvalidState
	}
	values, e := a.module.ListReviewQueue(ctx, id)
	if e != nil {
		return nil, mapMentorshipError(e)
	}
	out := make([]legacyDomain.CuratorReviewQueueItem, 0, len(values))
	for _, v := range values {
		out = append(out, legacyDomain.CuratorReviewQueueItem{StudentID: v.StudentID, StudentName: v.StudentName, CourseID: v.CourseID, CourseTitle: v.CourseTitle, CourseEnrollmentID: v.CourseEnrollmentID, LessonID: v.LessonID, LessonTitle: v.LessonTitle, FirstSubmittedAt: v.FirstSubmittedAt, PendingAnswers: v.PendingAnswers, ReviewedAnswers: v.ReviewedAnswers, TotalQuestions: v.TotalQuestions, LessonStatus: v.LessonStatus})
	}
	return out, nil
}
func (a *legacyCuratorLearningAdapter) ListCourseLessons(ctx context.Context, staffID, studentID, runID int64) (legacyDomain.CuratorCourseAccess, error) {
	if a == nil || a.module == nil {
		return legacyDomain.CuratorCourseAccess{}, legacyDomain.ErrInvalidState
	}
	v, e := a.module.ListCourseLessons(ctx, staffID, studentID, runID)
	if e != nil {
		return legacyDomain.CuratorCourseAccess{}, mapMentorshipError(e)
	}
	out := legacyDomain.CuratorCourseAccess{Enrollment: mapMentorshipCourseEnrollment(v.Enrollment), Lessons: make([]legacyDomain.CourseEnrollmentLesson, 0, len(v.Lessons))}
	for _, l := range v.Lessons {
		out.Lessons = append(out.Lessons, legacyDomain.CourseEnrollmentLesson{LessonID: l.LessonID, LessonVersionID: l.LessonVersionID, Position: l.Position, Title: l.Title, EnrollmentID: cloneModuleLegacyInt64(l.EnrollmentID), Status: l.Status, TotalQuestions: l.TotalQuestions, AnsweredQuestions: l.AnsweredQuestions, PendingReviews: l.PendingReviews, NeedsRevision: l.NeedsRevision, NeedsRevisionAnswers: l.NeedsRevisionAnswers})
	}
	return out, nil
}
func (a *legacyCuratorLearningAdapter) ListLessonAnswers(ctx context.Context, staffID, studentID, runID, lessonID int64) ([]legacyDomain.CuratorAnswer, error) {
	if a == nil || a.module == nil {
		return nil, legacyDomain.ErrInvalidState
	}
	values, e := a.module.ListLessonAnswers(ctx, staffID, studentID, runID, lessonID)
	if e != nil {
		return nil, mapMentorshipError(e)
	}
	out := make([]legacyDomain.CuratorAnswer, 0, len(values))
	for _, v := range values {
		item := legacyDomain.CuratorAnswer{QuestionID: v.QuestionID, QuestionNumber: v.QuestionNumber, Prompt: v.Prompt, AnswerType: v.AnswerType, ExpectedAnswer: v.ExpectedAnswer, CorrectOptions: append([]string(nil), v.CorrectOptions...), AttemptID: cloneModuleLegacyInt64(v.AttemptID), SubmittedAnswer: v.SubmittedAnswer, SelectedOptionIDs: append([]int64(nil), v.SelectedOptionIDs...), ProcessingStatus: v.ProcessingStatus, ReviewDecision: cloneModuleLegacyString(v.ReviewDecision), ReviewFeedback: cloneModuleLegacyString(v.ReviewFeedback), ReviewStatus: v.ReviewStatus, ReviewedAt: cloneModuleLegacyTime(v.ReviewedAt), ReviewerStaffID: cloneModuleLegacyInt64(v.ReviewerStaffID), ReviewerDisplayName: cloneModuleLegacyString(v.ReviewerDisplayName), SubmittedAt: cloneModuleLegacyTime(v.SubmittedAt), Attempts: make([]legacyDomain.AnswerAttempt, 0, len(v.Attempts))}
		for _, x := range v.Attempts {
			item.Attempts = append(item.Attempts, legacyDomain.AnswerAttempt{ID: x.ID, AnswerID: x.AnswerID, SubmittedAnswer: x.SubmittedAnswer, ProcessingStatus: x.ProcessingStatus, EvaluationResult: cloneModuleLegacyString(x.EvaluationResult), Explanation: cloneModuleLegacyString(x.Explanation), MissingPoints: append([]string(nil), x.MissingPoints...), SelectedOptionIDs: append([]int64(nil), x.SelectedOptionIDs...), CreatedAt: x.CreatedAt, CompletedAt: cloneModuleLegacyTime(x.CompletedAt)})
		}
		out = append(out, item)
	}
	return out, nil
}
func (a *legacyCuratorLearningAdapter) ApproveLesson(ctx context.Context, staffID, studentID, runID, lessonID int64) (int, error) {
	if a == nil || a.module == nil {
		return 0, legacyDomain.ErrInvalidState
	}
	n, e := a.module.ApproveLesson(ctx, staffID, studentID, runID, lessonID)
	return n, mapMentorshipError(e)
}
func (a *legacyCuratorLearningAdapter) ReviewAttempt(ctx context.Context, staffID, attemptID int64, decision, feedback string) (legacyDomain.AnswerAttemptReview, error) {
	if a == nil || a.module == nil {
		return legacyDomain.AnswerAttemptReview{}, legacyDomain.ErrInvalidState
	}
	v, e := a.module.ReviewAttempt(ctx, staffID, attemptID, decision, feedback)
	return legacyDomain.AnswerAttemptReview{ID: v.ID, AnswerAttemptID: v.AnswerAttemptID, CuratorStaffID: v.CuratorStaffID, Decision: v.Decision, Feedback: v.Feedback, ReviewedAt: v.ReviewedAt, Replayed: v.Replayed}, mapMentorshipError(e)
}

type legacyNotificationsAdapter struct {
	module notificationsapi.Notifications
}

func newLegacyNotificationsAdapter(module notificationsapi.Notifications) *legacyNotificationsAdapter {
	return &legacyNotificationsAdapter{module: module}
}
func (a *legacyNotificationsAdapter) GetBindingStatus(ctx context.Context, id int64) (legacyDomain.StaffTelegramBindingStatus, error) {
	if a == nil || a.module == nil {
		return legacyDomain.StaffTelegramBindingStatus{}, legacyDomain.ErrInvalidState
	}
	v, e := a.module.GetBindingStatus(ctx, id)
	return legacyDomain.StaffTelegramBindingStatus{Linked: v.Linked, TelegramUsername: cloneModuleLegacyString(v.TelegramUsername)}, mapNotificationsError(e)
}
func (a *legacyNotificationsAdapter) IssueLinkToken(ctx context.Context, id int64) (legacyDomain.StaffTelegramLinkToken, error) {
	if a == nil || a.module == nil {
		return legacyDomain.StaffTelegramLinkToken{}, legacyDomain.ErrInvalidState
	}
	v, e := a.module.IssueLinkToken(ctx, id)
	return legacyDomain.StaffTelegramLinkToken{Token: v.Token, ExpiresAt: v.ExpiresAt}, mapNotificationsError(e)
}
func (a *legacyNotificationsAdapter) BindTelegramAccount(ctx context.Context, id int64, username, token string) (legacyDomain.StaffTelegramAccount, error) {
	if a == nil || a.module == nil {
		return legacyDomain.StaffTelegramAccount{}, legacyDomain.ErrInvalidState
	}
	v, e := a.module.BindTelegramAccount(ctx, id, username, token)
	return mapNotificationsTelegramAccount(v), mapNotificationsError(e)
}
func (a *legacyNotificationsAdapter) FindByTelegramID(ctx context.Context, id int64) (legacyDomain.StaffTelegramAccount, error) {
	if a == nil || a.module == nil {
		return legacyDomain.StaffTelegramAccount{}, legacyDomain.ErrInvalidState
	}
	v, e := a.module.FindByTelegramID(ctx, id)
	return mapNotificationsTelegramAccount(v), mapNotificationsError(e)
}
func (a *legacyNotificationsAdapter) RestoreNotifications(ctx context.Context, id int64) error {
	if a == nil || a.module == nil {
		return legacyDomain.ErrInvalidState
	}
	return mapNotificationsError(a.module.RestoreNotifications(ctx, id))
}
func (a *legacyNotificationsAdapter) GetUnreadMessageReminderInterval(ctx context.Context, id int64) (int, error) {
	if a == nil || a.module == nil {
		return 0, legacyDomain.ErrInvalidState
	}
	v, e := a.module.GetUnreadMessageReminderInterval(ctx, id)
	return v, mapNotificationsError(e)
}
func (a *legacyNotificationsAdapter) SetUnreadMessageReminderInterval(ctx context.Context, id int64, minutes int) error {
	if a == nil || a.module == nil {
		return legacyDomain.ErrInvalidState
	}
	return mapNotificationsError(a.module.SetUnreadMessageReminderInterval(ctx, id, minutes))
}
func (a *legacyNotificationsAdapter) GetNotificationPreferences(ctx context.Context, id int64) (legacyDomain.StaffNotificationPreferences, error) {
	if a == nil || a.module == nil {
		return legacyDomain.StaffNotificationPreferences{}, legacyDomain.ErrInvalidState
	}
	v, e := a.module.GetNotificationPreferences(ctx, id)
	return legacyDomain.StaffNotificationPreferences{RemindersEnabled: v.RemindersEnabled, NotificationsEnabled: v.NotificationsEnabled, Timezone: v.Timezone, QuietHoursEnabled: v.QuietHoursEnabled, QuietStart: v.QuietStart, QuietEnd: v.QuietEnd}, mapNotificationsError(e)
}
func (a *legacyNotificationsAdapter) UpdateNotificationPreferences(ctx context.Context, id int64, p legacyDomain.StaffNotificationPreferences) error {
	if a == nil || a.module == nil {
		return legacyDomain.ErrInvalidState
	}
	return mapNotificationsError(a.module.UpdateNotificationPreferences(ctx, id, notificationsdomain.Preferences{RemindersEnabled: p.RemindersEnabled, NotificationsEnabled: p.NotificationsEnabled, Timezone: p.Timezone, QuietHoursEnabled: p.QuietHoursEnabled, QuietStart: p.QuietStart, QuietEnd: p.QuietEnd}))
}
func (a *legacyNotificationsAdapter) ListNotifications(ctx context.Context, id int64) ([]legacyDomain.CuratorNotification, error) {
	if a == nil || a.module == nil {
		return nil, legacyDomain.ErrInvalidState
	}
	values, e := a.module.ListNotifications(ctx, id)
	if e != nil {
		return nil, mapNotificationsError(e)
	}
	out := make([]legacyDomain.CuratorNotification, 0, len(values))
	for _, v := range values {
		out = append(out, legacyDomain.CuratorNotification{ID: v.ID, MessageID: v.MessageID, ConversationID: v.ConversationID, StudentDisplayName: v.StudentDisplayName, Channel: v.Channel, DeliveryStatus: v.DeliveryStatus, AttemptCount: v.AttemptCount, LastErrorCode: cloneModuleLegacyString(v.LastErrorCode), LastErrorAt: cloneModuleLegacyTime(v.LastErrorAt), SentAt: cloneModuleLegacyTime(v.SentAt), CreatedAt: v.CreatedAt})
	}
	return out, nil
}

// StaffEventNotificationQueue compatibility is limited to the dedicated notification worker.
func (a *legacyNotificationsAdapter) ClaimDueStaffEventNotification(ctx context.Context, lease time.Duration) (legacyDomain.StaffEventNotification, error) {
	if a == nil || a.module == nil {
		return legacyDomain.StaffEventNotification{}, legacyDomain.ErrInvalidState
	}
	v, e := a.module.ClaimDueStaffEventNotification(ctx, lease)
	return legacyDomain.StaffEventNotification{ID: v.ID, AttemptCount: v.AttemptCount, EventType: v.EventType, RecipientStaffID: v.RecipientStaffID, RecipientChatID: v.RecipientChatID, StudentDisplayName: v.StudentDisplayName, LessonTitle: v.LessonTitle, CourseTitle: v.CourseTitle, ConversationID: v.ConversationID, MessageType: v.MessageType, MessageText: v.MessageText, Current: v.Current, UnreadMessage: v.UnreadMessage, UnreadReminderIntervalMinutes: v.UnreadReminderIntervalMinutes, IsUnreadReminder: v.IsUnreadReminder, NotificationsEnabled: v.NotificationsEnabled, QuietHoursEnabled: v.QuietHoursEnabled, Timezone: v.Timezone, QuietStart: v.QuietStart, QuietEnd: v.QuietEnd}, mapNotificationsError(e)
}
func (a *legacyNotificationsAdapter) MarkStaffEventNotificationSent(ctx context.Context, id int64) error {
	if a == nil || a.module == nil {
		return legacyDomain.ErrInvalidState
	}
	return mapNotificationsError(a.module.MarkStaffEventNotificationSent(ctx, id))
}
func (a *legacyNotificationsAdapter) DeferStaffEventNotification(ctx context.Context, id int64, t time.Time) error {
	if a == nil || a.module == nil {
		return legacyDomain.ErrInvalidState
	}
	return mapNotificationsError(a.module.DeferStaffEventNotification(ctx, id, t))
}
func (a *legacyNotificationsAdapter) ScheduleStaffEventNotificationRetry(ctx context.Context, id int64, code string, d time.Duration) error {
	if a == nil || a.module == nil {
		return legacyDomain.ErrInvalidState
	}
	return mapNotificationsError(a.module.ScheduleStaffEventNotificationRetry(ctx, id, code, d))
}
func (a *legacyNotificationsAdapter) MarkStaffEventNotificationFailed(ctx context.Context, id int64, code string) error {
	if a == nil || a.module == nil {
		return legacyDomain.ErrInvalidState
	}
	return mapNotificationsError(a.module.MarkStaffEventNotificationFailed(ctx, id, code))
}
func (a *legacyNotificationsAdapter) MarkStaffEventNotificationCancelled(ctx context.Context, id int64) error {
	if a == nil || a.module == nil {
		return legacyDomain.ErrInvalidState
	}
	return mapNotificationsError(a.module.MarkStaffEventNotificationCancelled(ctx, id))
}

type legacyStaffReferralStoreAdapter struct {
	repository *repository.StaffManagementRepository
	mentorship mentorshipapi.Mentorship
}

func newLegacyStaffReferralStoreAdapter(repository *repository.StaffManagementRepository, mentorship mentorshipapi.Mentorship) *legacyStaffReferralStoreAdapter {
	return &legacyStaffReferralStoreAdapter{repository: repository, mentorship: mentorship}
}

func (a *legacyStaffReferralStoreAdapter) GetReferralCode(ctx context.Context, staffID int64) (legacyDomain.StaffReferralCode, error) {
	if a == nil || a.repository == nil {
		return legacyDomain.StaffReferralCode{}, legacyDomain.ErrInvalidState
	}
	return a.repository.GetReferralCode(ctx, staffID)
}
func (a *legacyStaffReferralStoreAdapter) GetOrCreateReferralCode(ctx context.Context, staffID int64, code, curatorOnlyCode string) (legacyDomain.StaffReferralCode, error) {
	if a == nil || a.repository == nil {
		return legacyDomain.StaffReferralCode{}, legacyDomain.ErrInvalidState
	}
	return a.repository.GetOrCreateReferralCode(ctx, staffID, code, curatorOnlyCode)
}
func (a *legacyStaffReferralStoreAdapter) AssignStudentByReferral(ctx context.Context, studentID int64, code string) (legacyDomain.ReferralAssignmentResult, error) {
	if a == nil || a.mentorship == nil {
		return legacyDomain.ReferralAssignmentResult{}, legacyDomain.ErrInvalidState
	}
	v, err := a.mentorship.AssignStudentByReferral(ctx, studentID, code)
	return legacyDomain.ReferralAssignmentResult{CuratorStaffID: v.CuratorStaffID, Assigned: v.Assigned, AlreadyAssigned: v.AlreadyAssigned, CourseModePolicy: v.CourseModePolicy}, mapMentorshipError(err)
}
func (a *legacyStaffReferralStoreAdapter) CreateLessonReferralCode(ctx context.Context, staffID, courseID, lessonID int64, code string) (legacyDomain.StaffLessonReferralLink, error) {
	if a == nil || a.repository == nil {
		return legacyDomain.StaffLessonReferralLink{}, legacyDomain.ErrInvalidState
	}
	return a.repository.CreateLessonReferralCode(ctx, staffID, courseID, lessonID, code)
}
func (a *legacyStaffReferralStoreAdapter) AssignStudentByLessonReferral(ctx context.Context, studentID int64, code string) (legacyDomain.LessonReferralAssignmentResult, error) {
	if a == nil || a.mentorship == nil {
		return legacyDomain.LessonReferralAssignmentResult{}, legacyDomain.ErrInvalidState
	}
	v, err := a.mentorship.AssignStudentByLessonReferral(ctx, studentID, code)
	return legacyDomain.LessonReferralAssignmentResult{
		CuratorStaffID: v.CuratorStaffID, CourseID: v.CourseID, CourseTitle: v.CourseTitle,
		LessonID: v.LessonID, LessonTitle: v.LessonTitle, Assigned: v.Assigned, AlreadyAssigned: v.AlreadyAssigned,
	}, mapMentorshipError(err)
}

var _ service.StaffReferralStore = (*legacyStaffReferralStoreAdapter)(nil)

func mapConversationToLegacy(v conversationsdomain.Conversation) legacyDomain.Conversation {
	return legacyDomain.Conversation{ID: v.ID, StudentID: v.StudentID, AssignedCuratorStaffID: v.AssignedCuratorStaffID, Status: v.Status, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt}
}
func mapConversationMessageToLegacy(v conversationsdomain.Message) legacyDomain.ConversationMessage {
	return legacyDomain.ConversationMessage{ID: v.ID, ConversationID: v.ConversationID, SenderParticipantID: v.SenderParticipantID, SenderType: v.SenderType, MessageType: v.MessageType, BodyText: cloneModuleLegacyString(v.BodyText), CreatedAt: v.CreatedAt, Replayed: v.Replayed, DeliveryStatus: v.DeliveryStatus, DeliveryErrorCode: cloneModuleLegacyString(v.DeliveryErrorCode)}
}
func mapConversationMessagesToLegacy(values []conversationsdomain.Message) []legacyDomain.ConversationMessage {
	out := make([]legacyDomain.ConversationMessage, 0, len(values))
	for _, v := range values {
		out = append(out, mapConversationMessageToLegacy(v))
	}
	return out
}
func mapConversationDeliveryToLegacy(v conversationsdomain.Delivery) legacyDomain.ConversationDelivery {
	return legacyDomain.ConversationDelivery{ID: v.ID, MessageID: v.MessageID, Channel: v.Channel, RecipientChatID: v.RecipientChatID, RecipientStaffID: v.RecipientStaffID, ConversationID: v.ConversationID, StudentDisplayName: v.StudentDisplayName, MessageSenderDisplayName: v.MessageSenderDisplayName, StudentInLessonMode: v.StudentInLessonMode, BodyText: v.BodyText, AttemptCount: v.AttemptCount, PreparationErrorCode: v.PreparationErrorCode, CuratorDisplayName: v.CuratorDisplayName, WaitedFor: v.WaitedFor, LastCuratorStatus: v.LastCuratorStatus, ReminderEnabled: v.ReminderEnabled, NotificationsEnabled: v.NotificationsEnabled, QuietHoursEnabled: v.QuietHoursEnabled, Timezone: v.Timezone, QuietStart: v.QuietStart, QuietEnd: v.QuietEnd, DeliveryKind: v.DeliveryKind, ResponseWaitID: v.ResponseWaitID, ResponseWaitGeneration: v.ResponseWaitGeneration}
}
func mapNotificationsTelegramAccount(v notificationsdomain.TelegramAccount) legacyDomain.StaffTelegramAccount {
	return legacyDomain.StaffTelegramAccount{StaffID: v.StaffID, DisplayName: v.DisplayName, AccountStatus: v.AccountStatus, IsCurator: v.IsCurator, IsAdministrator: v.IsAdministrator}
}
func mapMentorshipCourseEnrollment(v mentorshipdomain.CourseEnrollment) legacyDomain.CourseEnrollment {
	return legacyDomain.CourseEnrollment{ID: v.ID, StudentID: v.StudentID, CourseID: v.CourseID, CourseTitle: v.CourseTitle, RunNumber: v.RunNumber, Mode: v.Mode, CuratorStaffID: cloneModuleLegacyInt64(v.CuratorStaffID), Status: v.Status, StartedAt: cloneModuleLegacyTime(v.StartedAt), CompletedAt: cloneModuleLegacyTime(v.CompletedAt), CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt}
}
func mapConversationError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, conversationsdomain.ErrInvalidInput):
		return legacyDomain.ErrInvalidInput
	case errors.Is(err, conversationsdomain.ErrNotFound):
		return legacyDomain.ErrNotFound
	case errors.Is(err, conversationsdomain.ErrInvalidState):
		return legacyDomain.ErrInvalidState
	case errors.Is(err, conversationsdomain.ErrConflict):
		return legacyDomain.ErrConflict
	default:
		return err
	}
}
func mapMentorshipError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, mentorshipdomain.ErrInvalidInput):
		return legacyDomain.ErrInvalidInput
	case errors.Is(err, mentorshipdomain.ErrNotFound):
		return legacyDomain.ErrNotFound
	case errors.Is(err, mentorshipdomain.ErrInvalidState):
		return legacyDomain.ErrInvalidState
	case errors.Is(err, mentorshipdomain.ErrConflict):
		return legacyDomain.ErrConflict
	case errors.Is(err, mentorshipdomain.ErrNoCurator):
		return legacyDomain.ErrNoCurator
	default:
		return err
	}
}
func mapNotificationsError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, notificationsdomain.ErrInvalidInput):
		return legacyDomain.ErrInvalidInput
	case errors.Is(err, notificationsdomain.ErrNotFound):
		return legacyDomain.ErrNotFound
	case errors.Is(err, notificationsdomain.ErrInvalidState):
		return legacyDomain.ErrInvalidState
	case errors.Is(err, notificationsdomain.ErrConflict):
		return legacyDomain.ErrConflict
	default:
		return err
	}
}
func cloneModuleLegacyString(v *string) *string {
	if v == nil {
		return nil
	}
	x := *v
	return &x
}
func cloneModuleLegacyInt64(v *int64) *int64 {
	if v == nil {
		return nil
	}
	x := *v
	return &x
}
func cloneModuleLegacyTime(v *time.Time) *time.Time {
	if v == nil {
		return nil
	}
	x := *v
	return &x
}
func mapMentorshipReviewQueue(v mentorshipdomain.ReviewQueueItem) legacyDomain.CuratorReviewQueueItem {
	return legacyDomain.CuratorReviewQueueItem{StudentID: v.StudentID, StudentName: v.StudentName, CourseID: v.CourseID, CourseTitle: v.CourseTitle, CourseEnrollmentID: v.CourseEnrollmentID, LessonID: v.LessonID, LessonTitle: v.LessonTitle, FirstSubmittedAt: v.FirstSubmittedAt, PendingAnswers: v.PendingAnswers, ReviewedAnswers: v.ReviewedAnswers, TotalQuestions: v.TotalQuestions, LessonStatus: v.LessonStatus}
}

package httpapi

import (
 "errors"
 "net/http"
 "strconv"
 "strings"
 "time"

 models "github.com/Quantum103/Tele_arch/user-service/internal/models"
)

func(s *Server)internalStudentByTelegram(w http.ResponseWriter,r *http.Request){if s.deps.Students==nil{writeError(w,503,"student_service_unavailable");return};id,e:=idParam(r,"telegramID");if e!=nil{writeError(w,400,"invalid_telegram_id");return};v,e:=s.deps.Students.GetByTelegramID(r.Context(),id);if e!=nil{mapError(w,e);return};writeJSON(w,200,v)}
func(s *Server)internalStudentByID(w http.ResponseWriter,r *http.Request){if s.deps.Students==nil{writeError(w,503,"student_service_unavailable");return};id,e:=idParam(r,"studentID");if e!=nil{writeError(w,400,"invalid_student_id");return};v,e:=s.deps.Students.GetByID(r.Context(),id);if e!=nil{mapError(w,e);return};writeJSON(w,200,v)}
func(s *Server)internalStudentEnsure(w http.ResponseWriter,r *http.Request){if s.deps.Students==nil{writeError(w,503,"student_service_unavailable");return};var body struct{TelegramID int64 `json:"telegram_id"`;DisplayName string `json:"display_name"`;TelegramUsername *string `json:"telegram_username"`;PreferredName *string `json:"preferred_name"`};if e:=decodeJSON(w,r,&body,8<<10);e!=nil{writeError(w,400,"invalid_request");return};v,e:=s.deps.Students.EnsureByTelegramID(r.Context(),models.EnsureStudentParams{TelegramID:body.TelegramID,DisplayName:body.DisplayName,TelegramUsername:body.TelegramUsername,PreferredName:body.PreferredName});if e!=nil{mapError(w,e);return};if e=s.deps.Students.EnsureCuratorAssigned(r.Context(),v.ID);e!=nil&&!errors.Is(e,models.ErrNoCurator){mapError(w,e);return};writeJSON(w,http.StatusOK,v)}
func(s *Server)internalReferralRedeem(w http.ResponseWriter,r *http.Request){var body struct{StudentID int64 `json:"student_id"`;Code string `json:"code"`};if e:=decodeJSON(w,r,&body,4<<10);e!=nil{writeError(w,400,"invalid_request");return};v,e:=s.deps.Referrals.AssignStudentByReferral(r.Context(),body.StudentID,body.Code);if e!=nil{mapError(w,e);return};writeJSON(w,200,v)}
func(s *Server)internalStaffByTelegram(w http.ResponseWriter,r *http.Request){id,e:=idParam(r,"telegramID");if e!=nil{writeError(w,400,"invalid_telegram_id");return};v,e:=s.deps.StaffTelegram.FindByTelegramID(r.Context(),id);if e!=nil{mapError(w,e);return};writeJSON(w,200,v)}
func(s *Server)internalStaffTelegramBind(w http.ResponseWriter,r *http.Request){var body struct{TelegramID int64 `json:"telegram_id"`;Username string `json:"username"`;Token string `json:"token"`};if e:=decodeJSON(w,r,&body,4<<10);e!=nil{writeError(w,400,"invalid_request");return};v,e:=s.deps.StaffTelegram.BindTelegramAccount(r.Context(),body.TelegramID,body.Username,body.Token);if e!=nil{mapError(w,e);return};writeJSON(w,200,v)}
func(s *Server)internalStaffPreferences(w http.ResponseWriter,r *http.Request){id,e:=idParam(r,"staffID");if e!=nil{writeError(w,400,"invalid_staff_id");return};if r.Method==http.MethodGet{v,e:=s.deps.StaffTelegram.GetNotificationPreferences(r.Context(),id);if e!=nil{mapError(w,e);return};writeJSON(w,200,v);return};var v models.StaffNotificationPreferences;if e=decodeJSON(w,r,&v,4<<10);e!=nil{writeError(w,400,"invalid_request");return};if e=s.deps.StaffTelegram.UpdateNotificationPreferences(r.Context(),id,v);e!=nil{mapError(w,e);return};writeJSON(w,200,v)}
func(s *Server)internalStaffNotifications(w http.ResponseWriter,r *http.Request){id,e:=idParam(r,"staffID");if e!=nil{writeError(w,400,"invalid_staff_id");return};items,e:=s.deps.StaffTelegram.ListNotifications(r.Context(),id);if e!=nil{mapError(w,e);return};if items==nil{items=[]models.CuratorNotification{}};writeJSON(w,200,map[string]any{"notifications":items})}
func(s *Server)internalStaffNotificationsRestore(w http.ResponseWriter,r *http.Request){id,e:=idParam(r,"staffID");if e!=nil{writeError(w,400,"invalid_staff_id");return};if e=s.deps.StaffTelegram.RestoreNotifications(r.Context(),id);e!=nil{mapError(w,e);return};w.WriteHeader(http.StatusNoContent)}

func(s *Server)internalEventClaim(w http.ResponseWriter,r *http.Request){if s.deps.NotificationEvents==nil{writeError(w,503,"notification_event_storage_unavailable");return};var body struct{LeaseSeconds int64 `json:"lease_seconds"`};if r.ContentLength>0{if e:=decodeJSON(w,r,&body,2<<10);e!=nil{writeError(w,400,"invalid_request");return}};if body.LeaseSeconds<1||body.LeaseSeconds>900{body.LeaseSeconds=120};v,e:=s.deps.NotificationEvents.ClaimDueStaffEventNotification(r.Context(),time.Duration(body.LeaseSeconds)*time.Second);if e!=nil{mapError(w,e);return};writeJSON(w,200,v)}
func(s *Server)internalEventSent(w http.ResponseWriter,r *http.Request){id,e:=idParam(r,"eventID");if e!=nil{writeError(w,400,"invalid_id");return};if e=s.deps.NotificationEvents.MarkStaffEventNotificationSent(r.Context(),id);e!=nil{mapError(w,e);return};w.WriteHeader(http.StatusNoContent)}
func(s *Server)internalEventRetry(w http.ResponseWriter,r *http.Request){id,e:=idParam(r,"eventID");if e!=nil{writeError(w,400,"invalid_id");return};var body struct{Code string `json:"code"`;DelaySeconds int64 `json:"delay_seconds"`};if e=decodeJSON(w,r,&body,4<<10);e!=nil{writeError(w,400,"invalid_request");return};if body.DelaySeconds<1||body.DelaySeconds>86400{writeError(w,400,"invalid_delay");return};if e=s.deps.NotificationEvents.ScheduleStaffEventNotificationRetry(r.Context(),id,strings.TrimSpace(body.Code),time.Duration(body.DelaySeconds)*time.Second);e!=nil{mapError(w,e);return};w.WriteHeader(http.StatusNoContent)}
func(s *Server)internalEventFailed(w http.ResponseWriter,r *http.Request){id,e:=idParam(r,"eventID");if e!=nil{writeError(w,400,"invalid_id");return};var body struct{Code string `json:"code"`};if e=decodeJSON(w,r,&body,4<<10);e!=nil{writeError(w,400,"invalid_request");return};if e=s.deps.NotificationEvents.MarkStaffEventNotificationFailed(r.Context(),id,strings.TrimSpace(body.Code));e!=nil{mapError(w,e);return};w.WriteHeader(http.StatusNoContent)}
func(s *Server)internalEventCancelled(w http.ResponseWriter,r *http.Request){id,e:=idParam(r,"eventID");if e!=nil{writeError(w,400,"invalid_id");return};if e=s.deps.NotificationEvents.MarkStaffEventNotificationCancelled(r.Context(),id);e!=nil{mapError(w,e);return};w.WriteHeader(http.StatusNoContent)}

func(s *Server)internalConversationGet(w http.ResponseWriter,r *http.Request){studentID,e:=idParam(r,"studentID");if e!=nil{writeError(w,400,"invalid_student_id");return};v,e:=s.deps.Conversations.GetOrCreateForStudent(r.Context(),studentID);if e!=nil{mapError(w,e);return};writeJSON(w,200,v)}
func(s *Server)internalConversationMessages(w http.ResponseWriter,r *http.Request){studentID,e:=idParam(r,"studentID");if e!=nil{writeError(w,400,"invalid_student_id");return};conv,e:=s.deps.Conversations.GetForStudent(r.Context(),studentID);if e!=nil{mapError(w,e);return};before,e:=queryID(r,"before_message_id");if e!=nil{writeError(w,400,"invalid_before_message_id");return};limit:=50;if raw:=r.URL.Query().Get("limit");raw!=""{n,x:=strconv.Atoi(raw);if x!=nil||n<1||n>100{writeError(w,400,"invalid_limit");return};limit=n};items,e:=s.deps.Conversations.ListMessagesForStudent(r.Context(),studentID,conv.ID,before,limit);if e!=nil{mapError(w,e);return};unread,e:=s.deps.Conversations.UnreadCountForStudent(r.Context(),studentID);if e!=nil{mapError(w,e);return};writeJSON(w,200,map[string]any{"conversation":conv,"messages":items,"unread_count":unread})}
func(s *Server)internalConversationStudentSend(w http.ResponseWriter,r *http.Request){studentID,e:=idParam(r,"studentID");if e!=nil{writeError(w,400,"invalid_student_id");return};var body struct{TelegramChatID int64 `json:"telegram_chat_id"`;TelegramMessageID int64 `json:"telegram_message_id"`;BodyText string `json:"body_text"`};if e=decodeJSON(w,r,&body,16<<10);e!=nil{writeError(w,400,"invalid_request");return};msg,e:=s.deps.Conversations.CreateStudentMessage(r.Context(),models.CreateStudentConversationMessageParams{StudentID:studentID,TelegramChatID:body.TelegramChatID,TelegramMessageID:body.TelegramMessageID,BodyText:body.BodyText});if e!=nil{mapError(w,e);return};writeJSON(w,http.StatusCreated,msg)}
func(s *Server)internalConversationStaffSend(w http.ResponseWriter,r *http.Request){cid,e:=idParam(r,"conversationID");if e!=nil{writeError(w,400,"invalid_conversation_id");return};var body struct{StaffID int64 `json:"staff_id"`;BodyText string `json:"body_text"`};if e=decodeJSON(w,r,&body,16<<10);e!=nil||body.StaffID<=0{writeError(w,400,"invalid_request");return};msg,e:=s.deps.Conversations.SendCuratorMessage(r.Context(),body.StaffID,cid,strings.TrimSpace(body.BodyText));if e!=nil{mapError(w,e);return};writeJSON(w,http.StatusCreated,msg)}
func(s *Server)internalConversationMarkRead(w http.ResponseWriter,r *http.Request){cid,e:=idParam(r,"conversationID");if e!=nil{writeError(w,400,"invalid_conversation_id");return};var body struct{StaffID int64 `json:"staff_id"`};if e=decodeJSON(w,r,&body,2<<10);e!=nil||body.StaffID<=0{writeError(w,400,"invalid_request");return};n,e:=s.deps.Conversations.MarkReadForCurator(r.Context(),body.StaffID,cid);if e!=nil{mapError(w,e);return};writeJSON(w,200,map[string]int64{"marked_read":n})}

func(s *Server)internalStudentCabinet(w http.ResponseWriter,r *http.Request){
 if s.deps.Students==nil||s.deps.Lessons==nil{writeError(w,http.StatusServiceUnavailable,"student_cabinet_unavailable");return}
 id,e:=idParam(r,"studentID");if e!=nil{writeError(w,http.StatusBadRequest,"invalid_student_id");return}
 student,e:=s.deps.Students.GetByID(r.Context(),id);if e!=nil{mapError(w,e);return}
 cabinet,e:=s.deps.Lessons.StudentCabinet(r.Context(),id);if e!=nil{writeError(w,http.StatusServiceUnavailable,"student_cabinet_unavailable");return}
 cabinet.RegisteredAt=student.RegisteredAt
 if s.deps.Conversations!=nil{unread,e:=s.deps.Conversations.UnreadCountForStudent(r.Context(),id);if e!=nil{mapError(w,e);return};cabinet.UnreadConversationMessages=int(unread)}
 if cabinet.Courses==nil{cabinet.Courses=[]models.StudentCabinetCourse{}}
 writeJSON(w,http.StatusOK,cabinet)
}


func (s *Server) internalStudentEnsureCurator(w http.ResponseWriter, r *http.Request) {
	studentID, err := idParam(r, "studentID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_student_id")
		return
	}
	if err := s.deps.Students.EnsureCuratorAssigned(r.Context(), studentID); err != nil && !errors.Is(err, models.ErrNoCurator) {
		mapError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) internalStudentProfile(w http.ResponseWriter, r *http.Request) {
	studentID, err := idParam(r, "studentID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_student_id")
		return
	}
	student, err := s.deps.Students.GetByID(r.Context(), studentID)
	if err != nil {
		mapError(w, err)
		return
	}
	var unread int64
	if s.deps.Conversations != nil {
		unread, err = s.deps.Conversations.UnreadCountForStudent(r.Context(), studentID)
		if err != nil {
			mapError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, struct {
		RegisteredAt time.Time `json:"registered_at"`
		UnreadConversationMessages int64 `json:"unread_conversation_messages"`
	}{RegisteredAt: student.RegisteredAt, UnreadConversationMessages: unread})
}

func (s *Server) internalStudentInteractionMode(w http.ResponseWriter, r *http.Request) {
	studentID, err := idParam(r, "studentID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_student_id")
		return
	}
	if r.Method == http.MethodGet {
		mode := strings.TrimSpace(r.URL.Query().Get("mode"))
		if mode != "" && mode != "chat" {
			writeError(w, http.StatusBadRequest, "invalid_mode")
			return
		}
		enabled, err := s.deps.Conversations.IsStudentChatMode(r.Context(), studentID)
		if err != nil {
			mapError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"enabled": enabled})
		return
	}
	var input struct {
		ChatMode *bool `json:"chat_mode"`
		LessonMode *bool `json:"lesson_mode"`
	}
	if err := decodeJSON(w, r, &input, 4<<10); err != nil || (input.ChatMode == nil && input.LessonMode == nil) {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if input.ChatMode != nil && input.LessonMode != nil && *input.ChatMode && *input.LessonMode {
		writeError(w, http.StatusConflict, "interaction_modes_conflict")
		return
	}
	if input.ChatMode != nil && input.LessonMode != nil && !*input.ChatMode && !*input.LessonMode {
		err = s.deps.Conversations.LeaveStudentInteraction(r.Context(), studentID)
	} else if input.ChatMode != nil {
		err = s.deps.Conversations.SetStudentChatMode(r.Context(), studentID, *input.ChatMode)
	} else {
		err = s.deps.Conversations.SetStudentLessonMode(r.Context(), studentID, *input.LessonMode)
	}
	if err != nil {
		mapError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) internalStudentCourseModePolicy(w http.ResponseWriter, r *http.Request) {
	studentID, err := idParam(r, "studentID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_student_id")
		return
	}
	policy, err := s.deps.Students.CourseModePolicy(r.Context(), studentID)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"policy": policy})
}

func (s *Server) internalStudentCuratorAssignment(w http.ResponseWriter, r *http.Request) {
	studentID, err := idParam(r, "studentID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_student_id")
		return
	}
	hasCurator, err := s.deps.Students.HasActiveCurator(r.Context(), studentID)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"has_active_curator": hasCurator})
}

func (s *Server) internalStudentConversationRead(w http.ResponseWriter, r *http.Request) {
	studentID, err := idParam(r, "studentID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_student_id")
		return
	}
	conversationID, err := idParam(r, "conversationID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_conversation_id")
		return
	}
	count, err := s.deps.Conversations.MarkReadForStudent(r.Context(), studentID, conversationID)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"marked_read_count": count})
}


func (s *Server) internalStaffUnreadReminderInterval(w http.ResponseWriter, r *http.Request) {
	if s.deps.StaffTelegram == nil {
		writeError(w, http.StatusServiceUnavailable, "staff_telegram_unavailable")
		return
	}
	staffID, err := idParam(r, "staffID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_staff_id")
		return
	}
	if r.Method == http.MethodGet {
		minutes, err := s.deps.StaffTelegram.GetUnreadMessageReminderInterval(r.Context(), staffID)
		if err != nil {
			mapError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]int{"interval_minutes": minutes})
		return
	}
	var input struct {
		IntervalMinutes int `json:"interval_minutes"`
	}
	if err := decodeJSON(w, r, &input, 2<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if err := s.deps.StaffTelegram.SetUnreadMessageReminderInterval(r.Context(), staffID, input.IntervalMinutes); err != nil {
		mapError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}


func (s *Server) internalLessonReferralRedeem(w http.ResponseWriter, r *http.Request) {
	if s.deps.Referrals == nil {
		writeError(w, http.StatusServiceUnavailable, "referral_service_unavailable")
		return
	}
	var input struct {
		StudentID int64 `json:"student_id"`
		Code string `json:"code"`
	}
	if !decodeJSONRequest(w, r, &input, 4<<10) {
		return
	}
	result, err := s.deps.Referrals.AssignStudentByLessonReferral(r.Context(), input.StudentID, input.Code)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}


func (s *Server) internalStudentLearningContext(w http.ResponseWriter, r *http.Request) {
	studentID, err := idParam(r, "studentID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_student_id")
		return
	}
	result, err := s.deps.Students.LearningContext(r.Context(), studentID)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) internalStudentEnsureCuratorAssignment(w http.ResponseWriter, r *http.Request) {
	studentID, err := idParam(r, "studentID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_student_id")
		return
	}
	var input struct{}
	if err := decodeJSON(w, r, &input, 2<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	curatorID, err := s.deps.Students.EnsureCuratorAssignment(r.Context(), studentID)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"curator_staff_id": curatorID})
}

func (s *Server) internalCuratorStudents(w http.ResponseWriter, r *http.Request) {
	staffID, err := idParam(r, "staffID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_staff_id")
		return
	}
	items, err := s.deps.Management.ListStudents(r.Context(), staffID)
	if err != nil {
		mapError(w, err)
		return
	}
	type assignedStudent struct {
		ID int64 `json:"id"`
		DisplayName string `json:"display_name"`
	}
	result := struct {
		Students []assignedStudent `json:"students"`
	}{Students: make([]assignedStudent, 0, len(items))}
	for _, item := range items {
		result.Students = append(result.Students, assignedStudent{ID:item.ID,DisplayName:item.DisplayName})
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) internalCuratorAccessValidate(w http.ResponseWriter, r *http.Request) {
	staffID, err := idParam(r, "staffID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_staff_id")
		return
	}
	studentID, err := idParam(r, "studentID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_student_id")
		return
	}
	var input struct {
		CourseEnrollmentID int64 `json:"course_enrollment_id,omitempty"`
		AttemptID int64 `json:"attempt_id,omitempty"`
	}
	if err := decodeJSON(w, r, &input, 4<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	switch r.URL.Path {
	case "/internal/v1/users/curators/"+strconv.FormatInt(staffID,10)+"/students/"+strconv.FormatInt(studentID,10)+"/learning-access/validate":
		if input.CourseEnrollmentID <= 0 {
			writeError(w, http.StatusBadRequest, "invalid_course_enrollment_id")
			return
		}
	case "/internal/v1/users/curators/"+strconv.FormatInt(staffID,10)+"/students/"+strconv.FormatInt(studentID,10)+"/review-access/validate":
		if input.AttemptID <= 0 {
			writeError(w, http.StatusBadRequest, "invalid_attempt_id")
			return
		}
	default:
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if err := s.deps.Management.CanAccessStudent(r.Context(), staffID, studentID); err != nil {
		mapError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}


func (s *Server) internalDashboardIdentityStatistics(w http.ResponseWriter, r *http.Request) {
	staffID, err := idParam(r, "staffID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_staff_id")
		return
	}
	timezone := strings.TrimSpace(r.URL.Query().Get("timezone"))
	periodDays := 30
	if raw := strings.TrimSpace(r.URL.Query().Get("curator_period_days")); raw != "" {
		value, parseErr := strconv.Atoi(raw)
		if parseErr != nil || (value != 7 && value != 30 && value != 90) {
			writeError(w, http.StatusBadRequest, "invalid_curator_period_days")
			return
		}
		periodDays = value
	}
	snapshot, err := s.deps.Management.DashboardIdentityStatistics(r.Context(), staffID, timezone, periodDays)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snapshot)
}


func (s *Server) internalCuratorReviewFeedback(w http.ResponseWriter, r *http.Request) {
	studentID, err := idParam(r, "studentID")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_student_id")
		return
	}
	var input struct {
		CuratorStaffID int64 `json:"curator_staff_id"`
		AnswerAttemptID int64 `json:"answer_attempt_id"`
		Feedback string `json:"feedback"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if !decodeJSONRequest(w, r, &input, 16<<10) {
		return
	}
	if input.CuratorStaffID <= 0 || input.AnswerAttemptID <= 0 ||
		strings.TrimSpace(input.Feedback) == "" || strings.TrimSpace(input.IdempotencyKey) == "" {
		writeError(w, http.StatusBadRequest, "invalid_review_feedback")
		return
	}
	expectedKey := "review-attempt-" + strconv.FormatInt(input.AnswerAttemptID, 10)
	if input.IdempotencyKey != expectedKey {
		writeError(w, http.StatusBadRequest, "invalid_idempotency_key")
		return
	}
	if err := s.deps.Conversations.CreateCuratorReviewFeedback(
		r.Context(), studentID, input.CuratorStaffID,
		strings.TrimSpace(input.Feedback), input.IdempotencyKey,
	); err != nil {
		mapError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

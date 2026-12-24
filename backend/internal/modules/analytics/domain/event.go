package domain

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
)

type EventType string

const (
	IdentityStudentRegistered        EventType = "identity.student_registered"
	IdentityStudentStatusChanged     EventType = "identity.student_status_changed"
	MentorshipCuratorAssigned        EventType = "mentorship.curator_assigned"
	MentorshipCuratorAssignmentEnded EventType = "mentorship.curator_assignment_ended"
	LearningCourseRunStarted         EventType = "learning.course_run_started"
	LearningCourseRunCompleted       EventType = "learning.course_run_completed"
	LearningLessonCompleted          EventType = "learning.lesson_completed"
	LearningAnswerAttemptSubmitted   EventType = "learning.answer_attempt_submitted"
	LearningAnswerAttemptEvaluated   EventType = "learning.answer_attempt_evaluated"
	MentorshipAnswerAttemptReviewed  EventType = "mentorship.answer_attempt_reviewed"
	ConversationMessageSent          EventType = "conversations.message_sent"
)

var (
	ErrInvalidEvent = errors.New("analytics: invalid event")
	ErrInvalidLimit = errors.New("analytics: invalid processing limit")
)

const MaxPayloadBytes = 16 << 10

type Event struct {
	SourceID      int64
	Type          EventType
	AggregateType string
	AggregateID   int64
	Payload       json.RawMessage
	OccurredAt    time.Time
}

func (e Event) Validate() error {
	switch e.Type {
	case IdentityStudentRegistered, IdentityStudentStatusChanged,
		MentorshipCuratorAssigned, MentorshipCuratorAssignmentEnded,
		LearningCourseRunStarted, LearningCourseRunCompleted,
		LearningLessonCompleted, LearningAnswerAttemptSubmitted,
		LearningAnswerAttemptEvaluated, MentorshipAnswerAttemptReviewed,
		ConversationMessageSent:
	default:
		return ErrInvalidEvent
	}
	if e.SourceID <= 0 || e.AggregateID <= 0 ||
		strings.TrimSpace(e.AggregateType) == "" ||
		len(e.Payload) == 0 || len(e.Payload) > MaxPayloadBytes ||
		!json.Valid(e.Payload) || e.OccurredAt.IsZero() {
		return ErrInvalidEvent
	}
	return nil
}

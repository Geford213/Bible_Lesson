package models

// NavigationState is the persisted question snapshot returned by Lessons Service.
type NavigationState struct {
	Question      LessonQuestion `json:"question"`
	SavedAnswer   *SavedAnswer `json:"saved_answer,omitempty"`
	LatestAttempt *AnswerAttempt `json:"latest_attempt,omitempty"`
	Progress      Progress `json:"progress"`
	StaleCallback bool `json:"stale_callback,omitempty"`
}

// SubmissionResult includes the saved answer and authoritative progress after submission.
type SubmissionResult struct {
	Answer   SavedAnswer `json:"answer"`
	Progress Progress `json:"progress"`
}

// LessonQuestionsState is retained for forward-compatible lesson review snapshots.
type LessonQuestionsState struct {
	Progress          Progress `json:"progress"`
	LessonDescription *string `json:"lesson_description,omitempty"`
	Questions         []NavigationState `json:"questions"`
}

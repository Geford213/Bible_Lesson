package httpserver

import (
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

type staffLoginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type staffMFAVerifyRequest struct {
	ChallengeToken string `json:"challenge_token"`
	Code           string `json:"code"`
}

type staffMFAChallengeResponse struct {
	MFARequired    bool   `json:"mfa_required"`
	MFAEnrollment  bool   `json:"mfa_enrollment"`
	ChallengeToken string `json:"challenge_token"`
	TOTPSecret     string `json:"totp_secret,omitempty"`
	TOTPUri        string `json:"totp_uri,omitempty"`
}

type staffMFAVerifyResponse struct {
	Staff         staffIdentityResponse `json:"staff"`
	RecoveryCodes []string              `json:"recovery_codes,omitempty"`
}

type staffCoursesResponse struct {
	Courses []domain.Course `json:"courses"`
}

type staffCourseCategoriesResponse struct {
	Categories []domain.CourseCategory `json:"categories"`
}

type staffCreateCourseCategoryRequest struct {
	Title string `json:"title"`
}

type staffLessonsResponse struct {
	Lessons []domain.StaffLesson `json:"lessons"`
}

type staffQuestionsResponse struct {
	Questions []staffQuestionResponse `json:"questions"`
}

type staffQuestionResponse struct {
	ID                  int64                         `json:"id"`
	LessonVersionID     int64                         `json:"lesson_version_id"`
	QuestionNumber      int                           `json:"question_number"`
	Prompt              string                        `json:"prompt"`
	ExpectedAnswer      string                        `json:"expected_answer"`
	AnswerType          string                        `json:"answer_type"`
	ExpectedExplanation *string                       `json:"expected_explanation,omitempty"`
	Note                *string                       `json:"note,omitempty"`
	Criteria            []domain.QuestionCriterion    `json:"criteria"`
	Options             []staffQuestionOptionResponse `json:"options"`
	CommonMistakes      []domain.CommonMistake        `json:"common_mistakes"`
	BiblePassages       []domain.BiblePassage         `json:"bible_passages"`
	CreatedAt           time.Time                     `json:"created_at"`
	UpdatedAt           time.Time                     `json:"updated_at"`
}

type staffQuestionOptionResponse struct {
	ID        int64  `json:"id"`
	Key       string `json:"key"`
	Text      string `json:"text"`
	IsCorrect bool   `json:"is_correct"`
}

type staffCreateDraftCourseRequest struct {
	CategoryID  int64   `json:"category_id"`
	Slug        string  `json:"slug"`
	Title       string  `json:"title"`
	Description *string `json:"description"`
}

type staffCreateDraftLessonRequest struct {
	Title       string  `json:"title"`
	Description *string `json:"description"`
}

type staffUpdateDraftLessonVersionRequest struct {
	Title       string  `json:"title"`
	Description *string `json:"description"`
}

type staffCreateDraftRevisionRequest struct{}

type staffPublishLessonVersionRequest struct{}

type staffPublishCourseRequest struct{}

type staffDraftRevisionResponse struct {
	ID              int64   `json:"id"`
	CourseID        int64   `json:"course_id"`
	CourseTitle     string  `json:"course_title"`
	Position        int     `json:"position"`
	LessonVersionID int64   `json:"lesson_version_id"`
	VersionNumber   int     `json:"version_number"`
	VersionStatus   string  `json:"version_status"`
	Title           string  `json:"title"`
	Description     *string `json:"description,omitempty"`
	QuestionCount   int     `json:"question_count"`
}

type staffCreateQuestionRequest struct {
	QuestionNumber      int                             `json:"question_number"`
	Prompt              string                          `json:"prompt"`
	ExpectedAnswer      string                          `json:"expected_answer"`
	AnswerType          string                          `json:"answer_type"`
	ExpectedExplanation *string                         `json:"expected_explanation"`
	Note                *string                         `json:"note"`
	Criteria            []domain.QuestionCriterionInput `json:"criteria"`
	Options             []domain.QuestionOptionInput    `json:"options"`
	CommonMistakes      []domain.CommonMistake          `json:"common_mistakes"`
	BiblePassages       []domain.BiblePassageInput      `json:"bible_passages"`
}

type staffCreatedQuestionResponse struct {
	ID              int64     `json:"id"`
	LessonVersionID int64     `json:"lesson_version_id"`
	QuestionNumber  int       `json:"question_number"`
	AnswerType      string    `json:"answer_type"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type staffUpdatedQuestionResponse struct {
	ID              int64     `json:"id"`
	LessonVersionID int64     `json:"lesson_version_id"`
	QuestionNumber  int       `json:"question_number"`
	AnswerType      string    `json:"answer_type"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type staffIdentityResponse struct {
	ID                 int64    `json:"id"`
	DisplayName        string   `json:"display_name"`
	Email              string   `json:"email"`
	Roles              []string `json:"roles"`
	MustChangePassword bool     `json:"must_change_password"`
}

type staffLoginResponse struct {
	Staff staffIdentityResponse `json:"staff"`
}

type staffMeResponse struct {
	Staff     staffIdentityResponse `json:"staff"`
	ExpiresAt time.Time             `json:"expires_at"`
}

type staffSessionsResponse struct {
	Sessions []domain.StaffSessionInfo `json:"sessions"`
}

type staffRevokeOthersResponse struct {
	RevokedCount int64 `json:"revoked_count"`
}

type staffSessionContextKey struct{}

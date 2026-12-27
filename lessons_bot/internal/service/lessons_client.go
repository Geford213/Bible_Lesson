package service

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/Quantum103/Tele_arch/lessons_bot/internal/models"
)

// LessonsClient is the bot's only boundary to the catalog and learning domain.
// All calls are scoped to a verified student ID supplied by User Service.
type LessonsClient struct { http *HTTPClient; users *UserClient }

func NewLessonsClient(client *HTTPClient, users ...*UserClient) *LessonsClient {
	var userClient *UserClient
	if len(users) > 0 {
		userClient = users[0]
	}
	return &LessonsClient{http: client, users: userClient}
}

func (c *LessonsClient) ListCourses(ctx context.Context) ([]models.Course, error) {
	var result []models.Course
	err := c.http.doJSON(ctx, http.MethodGet, "/internal/v1/catalog/courses", nil, &result, "")
	return result, err
}

func (c *LessonsClient) GetCourse(ctx context.Context, courseID int64) (models.Course, error) {
	var result models.Course
	err := c.http.doJSON(ctx, http.MethodGet, fmt.Sprintf("/internal/v1/catalog/courses/%d", courseID), nil, &result, "")
	return result, err
}

func (c *LessonsClient) ListCourseCategories(ctx context.Context) ([]models.CourseCategory, error) {
	var result []models.CourseCategory
	err := c.http.doJSON(ctx, http.MethodGet, "/internal/v1/catalog/course-categories", nil, &result, "")
	return result, err
}

func (c *LessonsClient) ListCourseLessons(ctx context.Context, courseID int64) ([]models.Lesson, error) {
	var result []models.Lesson
	err := c.http.doJSON(ctx, http.MethodGet, fmt.Sprintf("/internal/v1/catalog/courses/%d/lessons", courseID), nil, &result, "")
	return result, err
}

func (c *LessonsClient) GetLesson(ctx context.Context, lessonID int64) (models.Lesson, error) {
	var result models.Lesson
	err := c.http.doJSON(ctx, http.MethodGet, fmt.Sprintf("/internal/v1/catalog/lessons/%d", lessonID), nil, &result, "")
	return result, err
}

func (c *LessonsClient) GetLessonInCourse(ctx context.Context, courseID, lessonID int64) (models.Lesson, error) {
	var result models.Lesson
	err := c.http.doJSON(ctx, http.MethodGet, fmt.Sprintf("/internal/v1/catalog/courses/%d/lessons/%d", courseID, lessonID), nil, &result, "")
	return result, err
}

func (c *LessonsClient) GetLessonDetail(ctx context.Context, lessonID int64) (models.LessonDetail, error) {
	var result models.LessonDetail
	err := c.http.doJSON(ctx, http.MethodGet, fmt.Sprintf("/internal/v1/catalog/lessons/%d/detail", lessonID), nil, &result, "")
	return result, err
}

func (c *LessonsClient) GetLessonDetailInCourse(ctx context.Context, courseID, lessonID int64) (models.LessonDetail, error) {
	var result models.LessonDetail
	err := c.http.doJSON(ctx, http.MethodGet, fmt.Sprintf("/internal/v1/catalog/courses/%d/lessons/%d/detail", courseID, lessonID), nil, &result, "")
	return result, err
}

func (c *LessonsClient) StartLesson(ctx context.Context, studentID, lessonID int64, mode string) (models.Progress, error) {
	var result models.Progress
	body := map[string]any{"lesson_id":lessonID,"mode":mode}
	err := c.http.doJSON(ctx, http.MethodPost, fmt.Sprintf("/internal/v1/students/%d/learning/enrollments", studentID), body, &result, "")
	return result, err
}

func (c *LessonsClient) GetProgress(ctx context.Context, studentID, enrollmentID int64) (models.Progress, error) {
	var result models.Progress
	err := c.http.doJSON(ctx, http.MethodGet, fmt.Sprintf("/internal/v1/students/%d/learning/enrollments/%d/progress", studentID, enrollmentID), nil, &result, "")
	return result, err
}

func (c *LessonsClient) OpenQuestion(ctx context.Context, studentID, enrollmentID, questionID int64) (models.NavigationState, error) {
	var result models.NavigationState
	err := c.http.doJSON(ctx, http.MethodPost, fmt.Sprintf("/internal/v1/students/%d/learning/enrollments/%d/questions/%d/open", studentID, enrollmentID, questionID), map[string]any{}, &result, "")
	return result, err
}

func (c *LessonsClient) PreviousQuestion(ctx context.Context, studentID, enrollmentID int64) (models.NavigationState, error) {
	return c.navigate(ctx, studentID, enrollmentID, 0, -1)
}

func (c *LessonsClient) NextQuestion(ctx context.Context, studentID, enrollmentID int64) (models.NavigationState, error) {
	return c.navigate(ctx, studentID, enrollmentID, 0, 1)
}

func (c *LessonsClient) NavigateQuestion(ctx context.Context, studentID, enrollmentID, expectedQuestionID int64, step int) (models.NavigationState, error) {
	return c.navigate(ctx, studentID, enrollmentID, expectedQuestionID, step)
}

func (c *LessonsClient) navigate(ctx context.Context, studentID, enrollmentID, expectedQuestionID int64, step int) (models.NavigationState, error) {
	body := map[string]any{"step": step}
	if expectedQuestionID > 0 {
		body["expected_question_id"] = expectedQuestionID
	}
	var result models.NavigationState
	path := fmt.Sprintf("/internal/v1/students/%d/learning/enrollments/%d/navigate", studentID, enrollmentID)
	err := c.http.doJSON(ctx, http.MethodPost, path, body, &result, "")
	return result, err
}

func (c *LessonsClient) OpenCurrentQuestion(ctx context.Context, studentID, enrollmentID, expectedQuestionID int64) (models.NavigationState, error) {
	query := url.Values{}
	if expectedQuestionID > 0 { query.Set("expected_question_id", strconv.FormatInt(expectedQuestionID, 10)) }
	var result models.NavigationState
	err := c.http.doJSON(ctx, http.MethodGet, fmt.Sprintf("/internal/v1/students/%d/learning/enrollments/%d/current-question?%s", studentID, enrollmentID, query.Encode()), nil, &result, "")
	return result, err
}

func (c *LessonsClient) CurrentQuestion(ctx context.Context, studentID int64) (models.NavigationState, error) {
	var result models.NavigationState
	err := c.http.doJSON(ctx, http.MethodGet, fmt.Sprintf("/internal/v1/students/%d/learning/current-question", studentID), nil, &result, "")
	return result, err
}

func (c *LessonsClient) SubmitAnswer(ctx context.Context, params models.AnswerSubmission) (models.SubmissionResult, error) {
	var result models.SubmissionResult
	body := map[string]any{
		"question_id":params.QuestionID,
		"answer_text":params.AnswerText,
		"selected_option_ids":params.SelectedOptionIDs,
		"idempotency_key":params.IdempotencyKey,
	}
	path := fmt.Sprintf("/internal/v1/students/%d/learning/enrollments/%d/answers", params.StudentID, params.EnrollmentID)
	err := c.http.doJSON(ctx, http.MethodPost, path, body, &result, params.IdempotencyKey)
	return result, err
}

func (c *LessonsClient) CompleteLesson(ctx context.Context, studentID, enrollmentID int64) (models.Enrollment, error) {
	var result models.Enrollment
	err := c.http.doJSON(ctx, http.MethodPost, fmt.Sprintf("/internal/v1/students/%d/learning/enrollments/%d/complete", studentID, enrollmentID), map[string]any{}, &result, "")
	return result, err
}

func (c *LessonsClient) StartCourse(ctx context.Context, studentID, courseID int64, mode string) (models.CourseEnrollmentProgress, error) {
	var result models.CourseEnrollmentProgress
	body := map[string]any{"course_id":courseID,"mode":mode}
	err := c.http.doJSON(ctx, http.MethodPost, fmt.Sprintf("/internal/v1/students/%d/course-enrollments", studentID), body, &result, "")
	return result, err
}

func (c *LessonsClient) ActiveCourse(ctx context.Context, studentID int64) (models.CourseEnrollmentProgress, error) {
	var result models.CourseEnrollmentProgress
	err := c.http.doJSON(ctx, http.MethodGet, fmt.Sprintf("/internal/v1/students/%d/course-enrollments/active", studentID), nil, &result, "")
	return result, err
}

func (c *LessonsClient) CourseLessons(ctx context.Context, studentID, courseEnrollmentID int64) ([]models.CourseEnrollmentLesson, error) {
	var result []models.CourseEnrollmentLesson
	path := fmt.Sprintf("/internal/v1/students/%d/course-enrollments/%d/lessons", studentID, courseEnrollmentID)
	err := c.http.doJSON(ctx, http.MethodGet, path, nil, &result, "")
	return result, err
}

func (c *LessonsClient) StartLessonForCourse(ctx context.Context, studentID, courseEnrollmentID, courseID, lessonID int64) (models.Progress, error) {
	var result models.Progress
	path := fmt.Sprintf("/internal/v1/students/%d/course-enrollments/%d/lessons/%d/start", studentID, courseEnrollmentID, lessonID)
	err := c.http.doJSON(ctx, http.MethodPost, path, map[string]any{"course_id":courseID}, &result, "")
	return result, err
}


func (c *LessonsClient) GetStudentCabinet(ctx context.Context, studentID int64) (models.StudentCabinet, error) {
	if c.users == nil {
		return models.StudentCabinet{}, fmt.Errorf("User Service client is required for student cabinet aggregation")
	}
	profile, err := c.users.GetStudentProfile(ctx, studentID)
	if err != nil {
		return models.StudentCabinet{}, err
	}
	var learning models.LearningCabinet
	err = c.http.doJSON(ctx, http.MethodGet, fmt.Sprintf("/internal/v1/students/%d/learning/cabinet", studentID), nil, &learning, "")
	if err != nil {
		return models.StudentCabinet{}, err
	}
	return models.StudentCabinet{
		RegisteredAt: profile.RegisteredAt,
		UnreadConversationMessages: profile.UnreadConversationMessages,
		CompletedCourses: learning.CompletedCourses,
		CompletedLessons: learning.CompletedLessons,
		Courses: learning.Courses,
	}, nil
}

package lessonsclient

import (
	"context"
	"fmt"
	"net/http"

	models "github.com/Quantum103/Tele_arch/user-service/internal/models"
)

// GetPublishedLessonReferralTarget reads published lesson metadata from the
// Lessons bounded context. User Service never queries Lessons-owned tables.
func (c *Client) GetPublishedLessonReferralTarget(ctx context.Context, courseID, lessonID int64) (models.StaffLessonReferralLink, error) {
	if courseID <= 0 || lessonID <= 0 {
		return models.StaffLessonReferralLink{}, models.ErrInvalidInput
	}
	var lesson struct {
		ID int64 `json:"id"`
		CourseID int64 `json:"course_id"`
		CourseTitle string `json:"course_title"`
		Title string `json:"title"`
	}
	path := fmt.Sprintf("/internal/v1/catalog/courses/%d/lessons/%d", courseID, lessonID)
	if err := c.request(ctx, http.MethodGet, path, nil, &lesson); err != nil {
		return models.StaffLessonReferralLink{}, err
	}
	if lesson.ID != lessonID || lesson.CourseID != courseID || lesson.CourseTitle == "" || lesson.Title == "" {
		return models.StaffLessonReferralLink{}, fmt.Errorf("Lessons Service returned an invalid published lesson referral target")
	}
	return models.StaffLessonReferralLink{
		CourseID: lesson.CourseID,
		CourseTitle: lesson.CourseTitle,
		LessonID: lesson.ID,
		LessonTitle: lesson.Title,
	}, nil
}

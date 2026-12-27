package service

import (
	"context"
	"fmt"
	"net/http"

	"github.com/Quantum103/Tele_arch/lessons_bot/internal/models"
)

// GetStudentProfile returns identity/profile and conversation counters owned by User Service.
func (c *UserClient) GetStudentProfile(ctx context.Context, studentID int64) (models.StudentProfile, error) {
	var result models.StudentProfile
	err := c.http.doJSON(ctx, http.MethodGet, fmt.Sprintf("/internal/v1/users/students/%d/profile", studentID), nil, &result, "")
	return result, err
}

 
// CourseModePolicy is referral/curator assignment policy owned by User Service.
func (c *UserClient) CourseModePolicy(ctx context.Context, studentID int64) (string, error) {
	var result struct { Policy string `json:"policy"` }
	err := c.http.doJSON(ctx, http.MethodGet, fmt.Sprintf("/internal/v1/users/students/%d/course-mode-policy", studentID), nil, &result, "")
	return result.Policy, err
}

// HasActiveCurator is used by Lessons Service when validating curator-mode course starts.
func (c *UserClient) HasActiveCurator(ctx context.Context, studentID int64) (bool, error) {
	var result struct { HasActiveCurator bool `json:"has_active_curator"` }
	err := c.http.doJSON(ctx, http.MethodGet, fmt.Sprintf("/internal/v1/users/students/%d/curator-assignment", studentID), nil, &result, "")
	return result.HasActiveCurator, err
}

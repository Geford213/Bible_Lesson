package service

import (
	"context"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

// listQuestionsForVersion resolves the exact immutable version captured by the
// enrollment. It never follows a lesson to its latest published version.
func (s *LearningService) listQuestionsForVersion(
	ctx context.Context,
	lessonID, versionID int64,
) ([]domain.LessonQuestion, error) {
	if s.contentCatalog == nil {
		return s.questions.ListQuestionsForVersion(ctx, versionID)
	}
	if lessonID <= 0 || versionID <= 0 {
		return nil, domain.ErrInvalidInput
	}

	version, err := s.contentCatalog.GetLessonVersionByID(ctx, lessonID, versionID)
	if err != nil {
		return nil, err
	}
	if version.ID != versionID || version.LessonID != lessonID ||
		(version.Status != "published" && version.Status != "archived") {
		return nil, domain.ErrInvalidState
	}

	questions, err := s.contentCatalog.ListQuestionsForVersion(ctx, versionID)
	if err != nil {
		return nil, err
	}
	for _, question := range questions {
		if question.LessonVersionID != versionID {
			return nil, domain.ErrInvalidState
		}
	}
	return questions, nil
}

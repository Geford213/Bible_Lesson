package domain

import contentdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"

// Compatibility aliases. New Content & Catalog code should import its own
// module domain instead of the shared legacy domain package.
type CreateCourseParams = contentdomain.CreateCourseParams
type CreateLessonParams = contentdomain.CreateLessonParams
type CreateQuestionParams = contentdomain.CreateQuestionParams
type QuestionCriterionInput = contentdomain.QuestionCriterionInput
type QuestionOptionInput = contentdomain.QuestionOptionInput
type BiblePassageInput = contentdomain.BiblePassageInput
type ImportDraftLessonParams = contentdomain.ImportDraftLessonParams
type ImportDraftQuestionParams = contentdomain.ImportDraftQuestionParams
type ImportDraftOptionInput = contentdomain.ImportDraftOptionInput
type ImportedLessonContent = contentdomain.ImportedLessonContent
type StaffLesson = contentdomain.StaffLesson

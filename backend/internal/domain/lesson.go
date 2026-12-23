package domain

import contentdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"

// Compatibility aliases. New Content & Catalog code should import its own
// module domain instead of the shared legacy domain package.
type Lesson = contentdomain.Lesson
type LessonVersion = contentdomain.LessonVersion
type QuestionCriterion = contentdomain.QuestionCriterion
type QuestionOption = contentdomain.QuestionOption
type CommonMistake = contentdomain.CommonMistake
type BiblePassage = contentdomain.BiblePassage
type LessonQuestion = contentdomain.LessonQuestion
type LessonDetail = contentdomain.LessonDetail

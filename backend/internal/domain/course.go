package domain

import contentdomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"

// Compatibility aliases. New Content & Catalog code should import its own
// module domain instead of the shared legacy domain package.
type Course = contentdomain.Course
type CourseCategory = contentdomain.CourseCategory
type CourseLesson = contentdomain.CourseLesson

package domain

import "time"

const (
	DefaultDashboardCuratorPerformancePeriodDays = 30
	MinDashboardCuratorPerformancePeriodDays     = 7
	MaxDashboardCuratorPerformancePeriodDays     = 90
)

func IsValidDashboardCuratorPerformancePeriodDays(days int) bool {
	return days == MinDashboardCuratorPerformancePeriodDays ||
		days == DefaultDashboardCuratorPerformancePeriodDays ||
		days == MaxDashboardCuratorPerformancePeriodDays
}

// DashboardParticipantCounts содержит количество учеников в доступной области видимости.
type DashboardParticipantCounts struct {
	Total    int64 `json:"total"`
	Active   int64 `json:"active"`
	Inactive int64 `json:"inactive"`
	Blocked  int64 `json:"blocked"`
}

// DashboardCuratorCounts показывается только администраторам.
type DashboardCuratorCounts struct {
	Total    int64 `json:"total"`
	Active   int64 `json:"active"`
	Inactive int64 `json:"inactive"`
}

// DashboardRegistrationCounts содержит регистрации за календарные периоды
// в указанном часовом поясе.
type DashboardRegistrationCounts struct {
	Today int64 `json:"today"`
	Week  int64 `json:"week"`
	Month int64 `json:"month"`
	Year  int64 `json:"year"`
}

// DashboardRegistrationBucket — одна временная корзина графика регистраций.
type DashboardRegistrationBucket struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Title string `json:"title"`
	Count int64  `json:"count"`
}

// DashboardRegistrationSeries содержит готовые корзины для каждого периода,
// используемого переключателем графика в админке.
type DashboardRegistrationSeries struct {
	Day   []DashboardRegistrationBucket `json:"day"`
	Week  []DashboardRegistrationBucket `json:"week"`
	Month []DashboardRegistrationBucket `json:"month"`
	Year  []DashboardRegistrationBucket `json:"year"`
}

// DashboardDistributionItem — элемент круговой диаграммы с готовой долей.
type DashboardDistributionItem struct {
	Key        string  `json:"key"`
	Label      string  `json:"label"`
	Count      int64   `json:"count"`
	Percentage float64 `json:"percentage"`
}

// DashboardDistributions содержит распределения для круговых диаграмм.
// CuratorAssignments намеренно отсутствует в ответе куратора.
type DashboardDistributions struct {
	ParticipantStatus  []DashboardDistributionItem `json:"participant_status"`
	LearningActivity   []DashboardDistributionItem `json:"learning_activity"`
	CuratorAssignments []DashboardDistributionItem `json:"curator_assignments,omitempty"`
	CourseModes        []DashboardDistributionItem `json:"course_modes"`
}

// DashboardLearningSummary — количество участников с текущей учебной активностью.
type DashboardLearningSummary struct {
	ActiveParticipants          int64 `json:"active_participants"`
	NotLearningParticipants     int64 `json:"not_learning_participants"`
	CompletedLessonParticipants int64 `json:"completed_lesson_participants"`
	CompletedCourseParticipants int64 `json:"completed_course_participants"`
}

// DashboardCourseProgressItem содержит агрегированный прогресс курса
// по выбранным текущим запускам участников.
type DashboardCourseProgressItem struct {
	CourseID         int64  `json:"course_id"`
	CourseTitle      string `json:"course_title"`
	Participants     int64  `json:"participants"`
	TotalLessons     int64  `json:"total_lessons"`
	CompletedLessons int64  `json:"completed_lessons"`
	Percentage       int    `json:"percentage"`
}

// DashboardCourseProgress — общая сводка прогресса и разбивка по курсам.
type DashboardCourseProgress struct {
	Participants     int64                         `json:"participants"`
	Courses          int64                         `json:"courses"`
	TotalLessons     int64                         `json:"total_lessons"`
	CompletedLessons int64                         `json:"completed_lessons"`
	Percentage       int                           `json:"percentage"`
	ByCourse         []DashboardCourseProgressItem `json:"by_course"`
}

// DashboardLessonCompletionBucket — количество завершённых уроков за календарный день.
type DashboardLessonCompletionBucket struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Title string `json:"title"`
	Count int64  `json:"count"`
}

// DashboardCuratorPerformanceItem содержит операционные показатели проверок
// за выбранный период. Медиана не является оценкой качества проверки.
type DashboardCuratorPerformanceItem struct {
	CuratorStaffID    int64    `json:"curator_staff_id"`
	DisplayName       string   `json:"display_name"`
	ActiveStudents    int64    `json:"active_students"`
	ReviewsCount      int64    `json:"reviews_count"`
	ApprovedReviews   int64    `json:"approved_reviews"`
	RevisionRequests  int64    `json:"revision_requests"`
	MedianReviewHours *float64 `json:"median_review_hours,omitempty"`
}

// DashboardRecentRegistration — минимальные сведения о последней регистрации в доступной области.
type DashboardRecentRegistration struct {
	ID               int64     `json:"id"`
	DisplayName      string    `json:"display_name"`
	StaffLabel       *string   `json:"staff_label,omitempty"`
	PreferredName    *string   `json:"preferred_name,omitempty"`
	TelegramUsername *string   `json:"telegram_username,omitempty"`
	RegisteredAt     time.Time `json:"registered_at"`
}

// DashboardStatistics — агрегированная проекция главной страницы staff-кабинета.
// Scope равен "global" для администратора и "assigned_students" для куратора.
// Новые поля аналитики добавляются без изменения существующих ключей ответа.
type DashboardStatistics struct {
	GeneratedAt                  time.Time                         `json:"generated_at"`
	Timezone                     string                            `json:"timezone"`
	Scope                        string                            `json:"scope"`
	Participants                 DashboardParticipantCounts        `json:"participants"`
	Curators                     *DashboardCuratorCounts           `json:"curators,omitempty"`
	Registrations                DashboardRegistrationCounts       `json:"registrations"`
	RegistrationSeries           DashboardRegistrationSeries       `json:"registration_series"`
	Learning                     DashboardLearningSummary          `json:"learning"`
	Distributions                DashboardDistributions            `json:"distributions"`
	CourseProgress               DashboardCourseProgress           `json:"course_progress"`
	LessonCompletionSeries       []DashboardLessonCompletionBucket `json:"lesson_completion_series"`
	CuratorPerformancePeriodDays int                               `json:"curator_performance_period_days"`
	CuratorPerformance           []DashboardCuratorPerformanceItem `json:"curator_performance,omitempty"`
	RecentRegistrations          []DashboardRecentRegistration     `json:"recent_registrations"`
}

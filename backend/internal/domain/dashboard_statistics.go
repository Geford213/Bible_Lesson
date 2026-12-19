package domain

import "time"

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

// DashboardStatistics — агрегированная проекция главной страницы staff-кабинета.
// Scope равен "global" для администратора и "assigned_students" для куратора.
type DashboardStatistics struct {
	GeneratedAt   time.Time                   `json:"generated_at"`
	Timezone      string                      `json:"timezone"`
	Scope         string                      `json:"scope"`
	Participants  DashboardParticipantCounts  `json:"participants"`
	Curators      *DashboardCuratorCounts     `json:"curators,omitempty"`
	Registrations DashboardRegistrationCounts `json:"registrations"`
}

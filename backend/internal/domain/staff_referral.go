package domain

import "time"

type StaffReferralCode struct {
	StaffID         int64     `json:"staff_id"`
	Code            string    `json:"code"`
	CuratorOnlyCode string    `json:"curator_only_code"`
	CreatedAt       time.Time `json:"created_at"`
}

type ReferralAssignmentResult struct {
	CuratorStaffID   int64  `json:"curator_staff_id"`
	Assigned         bool   `json:"assigned"`
	AlreadyAssigned  bool   `json:"already_assigned"`
	CourseModePolicy string `json:"course_mode_policy"`
}

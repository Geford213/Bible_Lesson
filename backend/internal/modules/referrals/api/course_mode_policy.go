package api

import "context"

// CourseModePolicy is the public value returned by Referrals. A missing
// student override is represented as Choice.
type CourseModePolicy string

const (
	CourseModePolicyChoice      CourseModePolicy = "choice"
	CourseModePolicyCuratorOnly CourseModePolicy = "curator_only"
)

// StudentCourseModePolicyReader is the public in-process contract for reading
// referral-derived mode policy. Consumers must first verify the student under
// the same Unit of Work through Identity & Access.
type StudentCourseModePolicyReader interface {
	GetForStudent(context.Context, int64) (CourseModePolicy, error)
}

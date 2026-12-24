package domain

// StudentID identifies the student whose referral-derived policy is read.
type StudentID int64

func (id StudentID) IsValid() bool {
	return id > 0
}

// CourseModePolicy is the referral-derived restriction for future course runs.
// Choice is the default and is represented by the absence of an override row.
type CourseModePolicy string

const (
	CourseModePolicyChoice      CourseModePolicy = "choice"
	CourseModePolicyCuratorOnly CourseModePolicy = "curator_only"
)

func (policy CourseModePolicy) IsValid() bool {
	return policy == CourseModePolicyChoice || policy == CourseModePolicyCuratorOnly
}

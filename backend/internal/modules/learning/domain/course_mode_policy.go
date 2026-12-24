package domain

// CourseModePolicy controls how the mode is selected for future course runs.
// It never changes the mode stored in an existing run.
type CourseModePolicy string

const (
	CourseModePolicyChoice      CourseModePolicy = "choice"
	CourseModePolicyCuratorOnly CourseModePolicy = "curator_only"
)

func ParseCourseModePolicy(value string) (CourseModePolicy, error) {
	policy := CourseModePolicy(value)
	if !policy.IsValid() {
		return "", ErrInvalidCourseModePolicy
	}
	return policy, nil
}

func (policy CourseModePolicy) IsValid() bool {
	return policy == CourseModePolicyChoice || policy == CourseModePolicyCuratorOnly
}

// EffectiveMode applies the referral policy to a requested mode for a new run.
func (policy CourseModePolicy) EffectiveMode(requested CourseRunMode) (CourseRunMode, error) {
	if !policy.IsValid() {
		return "", ErrInvalidCourseModePolicy
	}
	if !requested.IsValid() {
		return "", ErrInvalidCourseRunMode
	}
	if policy == CourseModePolicyCuratorOnly {
		return CourseRunModeCurator, nil
	}
	return requested, nil
}

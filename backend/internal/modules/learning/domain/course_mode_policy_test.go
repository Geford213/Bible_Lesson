package domain

import (
	"errors"
	"testing"
)

func TestParseCourseModePolicy(t *testing.T) {
	for _, value := range []string{"choice", "curator_only"} {
		policy, err := ParseCourseModePolicy(value)
		if err != nil || string(policy) != value || !policy.IsValid() {
			t.Fatalf("policy %q must be valid: policy=%q err=%v", value, policy, err)
		}
	}
	if _, err := ParseCourseModePolicy("unknown"); !errors.Is(err, ErrInvalidCourseModePolicy) {
		t.Fatalf("unknown policy must be rejected, got %v", err)
	}
}

func TestCourseModePolicyOnlyOverridesNewRunMode(t *testing.T) {
	mode, err := CourseModePolicyCuratorOnly.EffectiveMode(CourseRunModeAI)
	if err != nil || mode != CourseRunModeCurator {
		t.Fatalf("curator-only policy must force curator mode: mode=%q err=%v", mode, err)
	}
	mode, err = CourseModePolicyChoice.EffectiveMode(CourseRunModeAI)
	if err != nil || mode != CourseRunModeAI {
		t.Fatalf("choice policy must preserve requested mode: mode=%q err=%v", mode, err)
	}
	if _, err := CourseModePolicy("invalid").EffectiveMode(CourseRunModeAI); !errors.Is(err, ErrInvalidCourseModePolicy) {
		t.Fatalf("invalid policy must be rejected, got %v", err)
	}
	if _, err := CourseModePolicyChoice.EffectiveMode("invalid"); !errors.Is(err, ErrInvalidCourseRunMode) {
		t.Fatalf("invalid requested mode must be rejected, got %v", err)
	}
}

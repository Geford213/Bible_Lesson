package domain

import (
	"errors"
	"testing"
)

func testRunLesson(t *testing.T, lessonID, versionID int64, position int) CourseRunLesson {
	t.Helper()
	lesson, err := NewCourseRunLesson(LessonID(lessonID), LessonVersionID(versionID), LessonPosition(position))
	if err != nil {
		t.Fatalf("create snapshot lesson: %v", err)
	}
	return lesson
}

func TestNewCourseRunSnapshotSortsByPosition(t *testing.T) {
	snapshot, err := NewCourseRunSnapshot([]CourseRunLesson{
		testRunLesson(t, 30, 300, 30),
		testRunLesson(t, 10, 100, 10),
		testRunLesson(t, 20, 200, 20),
	})
	if err != nil {
		t.Fatalf("create snapshot: %v", err)
	}

	lessons := snapshot.Lessons()
	for index, expected := range []LessonID{10, 20, 30} {
		if lessons[index].LessonID() != expected {
			t.Fatalf("snapshot order mismatch at %d: got lesson %d want %d", index, lessons[index].LessonID(), expected)
		}
	}
	if snapshot.Len() != 3 {
		t.Fatalf("snapshot length = %d, want 3", snapshot.Len())
	}
}

func TestNewCourseRunSnapshotRejectsEmptySnapshot(t *testing.T) {
	for _, lessons := range [][]CourseRunLesson{nil, {}} {
		if _, err := NewCourseRunSnapshot(lessons); !errors.Is(err, ErrEmptyCourseRunSnapshot) {
			t.Fatalf("empty snapshot must be rejected, got %v", err)
		}
	}
}

func TestNewCourseRunSnapshotRejectsDuplicateLesson(t *testing.T) {
	_, err := NewCourseRunSnapshot([]CourseRunLesson{
		testRunLesson(t, 1, 101, 1),
		testRunLesson(t, 1, 102, 2),
	})
	if !errors.Is(err, ErrDuplicateSnapshotLesson) {
		t.Fatalf("duplicate lesson must be rejected, got %v", err)
	}
}

func TestNewCourseRunSnapshotRejectsDuplicateVersion(t *testing.T) {
	_, err := NewCourseRunSnapshot([]CourseRunLesson{
		testRunLesson(t, 1, 101, 1),
		testRunLesson(t, 2, 101, 2),
	})
	if !errors.Is(err, ErrDuplicateSnapshotVersion) {
		t.Fatalf("duplicate version must be rejected, got %v", err)
	}
}

func TestNewCourseRunSnapshotRejectsDuplicatePosition(t *testing.T) {
	_, err := NewCourseRunSnapshot([]CourseRunLesson{
		testRunLesson(t, 1, 101, 1),
		testRunLesson(t, 2, 102, 1),
	})
	if !errors.Is(err, ErrDuplicateSnapshotPosition) {
		t.Fatalf("duplicate position must be rejected, got %v", err)
	}
}

func TestCourseRunLessonRejectsInvalidIDsAndPosition(t *testing.T) {
	if _, err := NewCourseRunLesson(0, 10, 1); !errors.Is(err, ErrInvalidIdentifier) {
		t.Fatalf("invalid lesson id must be rejected, got %v", err)
	}
	if _, err := NewCourseRunLesson(1, 0, 1); !errors.Is(err, ErrInvalidIdentifier) {
		t.Fatalf("invalid lesson version id must be rejected, got %v", err)
	}
	if _, err := NewCourseRunLesson(1, 10, 0); !errors.Is(err, ErrInvalidLessonPosition) {
		t.Fatalf("invalid position must be rejected, got %v", err)
	}
}

func TestCourseRunSnapshotIsImmutableToCallers(t *testing.T) {
	first := testRunLesson(t, 1, 101, 1)
	second := testRunLesson(t, 2, 102, 2)
	snapshot, err := NewCourseRunSnapshot([]CourseRunLesson{first, second})
	if err != nil {
		t.Fatalf("create snapshot: %v", err)
	}

	returned := snapshot.Lessons()
	returned[0] = second
	if actual, ok := snapshot.Lesson(1); !ok || actual.LessonVersionID() != 101 {
		t.Fatalf("mutating returned slice changed the snapshot: lesson=%+v found=%v", actual, ok)
	}
}

func TestCourseRunSnapshotCanOpenLessonsSequentially(t *testing.T) {
	snapshot, err := NewCourseRunSnapshot([]CourseRunLesson{
		testRunLesson(t, 1, 101, 1),
		testRunLesson(t, 2, 102, 2),
		testRunLesson(t, 3, 103, 3),
	})
	if err != nil {
		t.Fatalf("create snapshot: %v", err)
	}

	if err := snapshot.CanOpenLesson(1, nil); err != nil {
		t.Fatalf("first lesson must be openable: %v", err)
	}
	if err := snapshot.CanOpenLesson(2, nil); !errors.Is(err, ErrPreviousLessonIncomplete) {
		t.Fatalf("second lesson must remain locked: %v", err)
	}
	if err := snapshot.CanOpenLesson(3, map[LessonID]CourseRunLessonStatus{
		1: CourseRunLessonStatusCompleted,
	}); !errors.Is(err, ErrPreviousLessonIncomplete) {
		t.Fatalf("third lesson must remain locked until second is complete: %v", err)
	}
	if err := snapshot.CanOpenLesson(3, map[LessonID]CourseRunLessonStatus{
		1: CourseRunLessonStatusCompleted,
		2: CourseRunLessonStatusCompleted,
	}); err != nil {
		t.Fatalf("third lesson must open after all previous lessons complete: %v", err)
	}
}

func TestCourseRunSnapshotUsesPositionRatherThanInputOrder(t *testing.T) {
	snapshot, err := NewCourseRunSnapshot([]CourseRunLesson{
		testRunLesson(t, 200, 2000, 2),
		testRunLesson(t, 100, 1000, 1),
	})
	if err != nil {
		t.Fatalf("create snapshot: %v", err)
	}
	if err := snapshot.CanOpenLesson(200, map[LessonID]CourseRunLessonStatus{
		100: CourseRunLessonStatusCompleted,
	}); err != nil {
		t.Fatalf("later-position lesson should open after earlier-position lesson: %v", err)
	}
}

func TestCourseRunSnapshotRejectsInvalidPreviousStatus(t *testing.T) {
	snapshot, err := NewCourseRunSnapshot([]CourseRunLesson{
		testRunLesson(t, 1, 101, 1),
		testRunLesson(t, 2, 102, 2),
	})
	if err != nil {
		t.Fatalf("create snapshot: %v", err)
	}
	if err := snapshot.CanOpenLesson(2, map[LessonID]CourseRunLessonStatus{
		1: "corrupt",
	}); !errors.Is(err, ErrInvalidLessonRunStatus) {
		t.Fatalf("invalid previous status must be rejected explicitly, got %v", err)
	}
}

func TestCourseRunSnapshotRejectsInvalidTargetID(t *testing.T) {
	snapshot, err := NewCourseRunSnapshot([]CourseRunLesson{testRunLesson(t, 1, 101, 1)})
	if err != nil {
		t.Fatalf("create snapshot: %v", err)
	}
	if err := snapshot.CanOpenLesson(0, nil); !errors.Is(err, ErrInvalidIdentifier) {
		t.Fatalf("invalid target id must be rejected, got %v", err)
	}
}

func TestCourseRunSnapshotRejectsLessonOutsideSnapshot(t *testing.T) {
	snapshot, err := NewCourseRunSnapshot([]CourseRunLesson{testRunLesson(t, 1, 101, 1)})
	if err != nil {
		t.Fatalf("create snapshot: %v", err)
	}
	if err := snapshot.CanOpenLesson(2, nil); !errors.Is(err, ErrLessonNotInSnapshot) {
		t.Fatalf("unknown lesson must be rejected, got %v", err)
	}
}

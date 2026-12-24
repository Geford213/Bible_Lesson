package domain

import "sort"

// CourseRunSnapshot is the immutable curriculum selected for one course run.
// Its lesson list is sorted by the persisted position and cannot be mutated by
// callers because the backing slice and lesson fields are private.
type CourseRunSnapshot struct {
	lessons []CourseRunLesson
}

func NewCourseRunSnapshot(lessons []CourseRunLesson) (CourseRunSnapshot, error) {
	if len(lessons) == 0 {
		return CourseRunSnapshot{}, ErrEmptyCourseRunSnapshot
	}

	ordered := append([]CourseRunLesson(nil), lessons...)
	seenLessons := make(map[LessonID]struct{}, len(ordered))
	seenVersions := make(map[LessonVersionID]struct{}, len(ordered))
	seenPositions := make(map[LessonPosition]struct{}, len(ordered))

	for _, lesson := range ordered {
		if !lesson.lessonID.IsValid() || !lesson.lessonVersionID.IsValid() {
			return CourseRunSnapshot{}, ErrInvalidIdentifier
		}
		if !lesson.position.IsValid() {
			return CourseRunSnapshot{}, ErrInvalidLessonPosition
		}
		if _, exists := seenLessons[lesson.lessonID]; exists {
			return CourseRunSnapshot{}, ErrDuplicateSnapshotLesson
		}
		if _, exists := seenVersions[lesson.lessonVersionID]; exists {
			return CourseRunSnapshot{}, ErrDuplicateSnapshotVersion
		}
		if _, exists := seenPositions[lesson.position]; exists {
			return CourseRunSnapshot{}, ErrDuplicateSnapshotPosition
		}
		seenLessons[lesson.lessonID] = struct{}{}
		seenVersions[lesson.lessonVersionID] = struct{}{}
		seenPositions[lesson.position] = struct{}{}
	}

	sort.Slice(ordered, func(i, j int) bool {
		return ordered[i].position < ordered[j].position
	})

	return CourseRunSnapshot{lessons: ordered}, nil
}

// Lessons returns a copy so changing the returned slice cannot alter the snapshot.
func (snapshot CourseRunSnapshot) Lessons() []CourseRunLesson {
	return append([]CourseRunLesson(nil), snapshot.lessons...)
}

func (snapshot CourseRunSnapshot) Len() int { return len(snapshot.lessons) }

func (snapshot CourseRunSnapshot) Lesson(lessonID LessonID) (CourseRunLesson, bool) {
	for _, lesson := range snapshot.lessons {
		if lesson.lessonID == lessonID {
			return lesson, true
		}
	}
	return CourseRunLesson{}, false
}

// CanOpenLesson enforces sequential access against the lesson progress already
// loaded by the application. Every snapshot lesson before the target must have
// a completed lesson enrollment. A missing status is treated as not completed.
func (snapshot CourseRunSnapshot) CanOpenLesson(
	lessonID LessonID,
	statuses map[LessonID]CourseRunLessonStatus,
) error {
	if !lessonID.IsValid() {
		return ErrInvalidIdentifier
	}
	targetIndex := -1
	for index, lesson := range snapshot.lessons {
		if lesson.lessonID == lessonID {
			targetIndex = index
			break
		}
	}
	if targetIndex < 0 {
		return ErrLessonNotInSnapshot
	}

	for _, previousLesson := range snapshot.lessons[:targetIndex] {
		status, exists := statuses[previousLesson.lessonID]
		if exists && !status.IsValid() {
			return ErrInvalidLessonRunStatus
		}
		if !exists || status != CourseRunLessonStatusCompleted {
			return ErrPreviousLessonIncomplete
		}
	}
	return nil
}

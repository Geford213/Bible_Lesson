package domain

// LessonPosition is the one-based position captured when a course run starts.
type LessonPosition int

func NewLessonPosition(value int) (LessonPosition, error) {
	if value <= 0 {
		return 0, ErrInvalidLessonPosition
	}
	return LessonPosition(value), nil
}

func (position LessonPosition) IsValid() bool { return position > 0 }

// CourseRunLesson is the immutable part of one lesson in a course run.
// Progress status is deliberately not stored here: lesson_enrollments owns
// mutable progress, while this value preserves the selected lesson/version/order.
type CourseRunLesson struct {
	lessonID        LessonID
	lessonVersionID LessonVersionID
	position        LessonPosition
}

func NewCourseRunLesson(
	lessonID LessonID,
	lessonVersionID LessonVersionID,
	position LessonPosition,
) (CourseRunLesson, error) {
	if !lessonID.IsValid() || !lessonVersionID.IsValid() {
		return CourseRunLesson{}, ErrInvalidIdentifier
	}
	if !position.IsValid() {
		return CourseRunLesson{}, ErrInvalidLessonPosition
	}
	return CourseRunLesson{
		lessonID:        lessonID,
		lessonVersionID: lessonVersionID,
		position:        position,
	}, nil
}

func (lesson CourseRunLesson) LessonID() LessonID               { return lesson.lessonID }
func (lesson CourseRunLesson) LessonVersionID() LessonVersionID { return lesson.lessonVersionID }
func (lesson CourseRunLesson) Position() LessonPosition         { return lesson.position }

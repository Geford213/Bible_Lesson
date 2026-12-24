package domain

// Identifiers are module-owned types. Their constructors reject zero and
// negative values before an identifier enters a Domain object.
type CourseRunID int64
type StudentID int64
type CourseID int64
type LessonID int64
type LessonVersionID int64

func NewCourseRunID(value int64) (CourseRunID, error) {
	if value <= 0 {
		return 0, ErrInvalidIdentifier
	}
	return CourseRunID(value), nil
}

func NewStudentID(value int64) (StudentID, error) {
	if value <= 0 {
		return 0, ErrInvalidIdentifier
	}
	return StudentID(value), nil
}

func NewCourseID(value int64) (CourseID, error) {
	if value <= 0 {
		return 0, ErrInvalidIdentifier
	}
	return CourseID(value), nil
}

func NewLessonID(value int64) (LessonID, error) {
	if value <= 0 {
		return 0, ErrInvalidIdentifier
	}
	return LessonID(value), nil
}

func NewLessonVersionID(value int64) (LessonVersionID, error) {
	if value <= 0 {
		return 0, ErrInvalidIdentifier
	}
	return LessonVersionID(value), nil
}

func (id CourseRunID) IsValid() bool       { return id > 0 }
func (id StudentID) IsValid() bool         { return id > 0 }
func (id CourseID) IsValid() bool          { return id > 0 }
func (id LessonID) IsValid() bool          { return id > 0 }
func (id LessonVersionID) IsValid() bool   { return id > 0 }

// RunNumber is the one-based ordinal of a student's run of a particular course.
type RunNumber int

func NewRunNumber(value int) (RunNumber, error) {
	if value <= 0 {
		return 0, ErrInvalidRunNumber
	}
	return RunNumber(value), nil
}

func (number RunNumber) IsValid() bool { return number > 0 }

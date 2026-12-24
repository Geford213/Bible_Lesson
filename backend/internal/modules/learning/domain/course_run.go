package domain

// NewCourseRunParams describes a newly persisted run. The ID is supplied by
// the caller; ID generation and persistence are outside the Domain layer.
type NewCourseRunParams struct {
	ID        CourseRunID
	StudentID StudentID
	CourseID  CourseID
	RunNumber RunNumber
	Mode      CourseRunMode
	Lessons   []CourseRunLesson
}

// CourseRunState is the persisted state used to restore an existing run.
// It intentionally has no separate requested mode: restoring a run always
// restores its stored mode and exposes no mode mutation operation.
type CourseRunState struct {
	ID        CourseRunID
	StudentID StudentID
	CourseID  CourseID
	RunNumber RunNumber
	Mode      CourseRunMode
	Status    CourseRunStatus
	Lessons   []CourseRunLesson
}

// CourseRun owns the immutable identity, selected mode and curriculum snapshot
// of one student's run of a course.
type CourseRun struct {
	id        CourseRunID
	studentID StudentID
	courseID  CourseID
	runNumber RunNumber
	mode      CourseRunMode
	status    CourseRunStatus
	snapshot  CourseRunSnapshot
}

func NewCourseRun(params NewCourseRunParams) (CourseRun, error) {
	return buildCourseRun(CourseRunState{
		ID:        params.ID,
		StudentID: params.StudentID,
		CourseID:  params.CourseID,
		RunNumber: params.RunNumber,
		Mode:      params.Mode,
		Status:    CourseRunStatusInProgress,
		Lessons:   params.Lessons,
	})
}

func RestoreCourseRun(state CourseRunState) (CourseRun, error) {
	return buildCourseRun(state)
}

func buildCourseRun(state CourseRunState) (CourseRun, error) {
	if !state.ID.IsValid() || !state.StudentID.IsValid() || !state.CourseID.IsValid() {
		return CourseRun{}, ErrInvalidIdentifier
	}
	if !state.RunNumber.IsValid() {
		return CourseRun{}, ErrInvalidRunNumber
	}
	if !state.Mode.IsValid() {
		return CourseRun{}, ErrInvalidCourseRunMode
	}
	if !state.Status.IsValid() {
		return CourseRun{}, ErrInvalidCourseRunStatus
	}

	snapshot, err := NewCourseRunSnapshot(state.Lessons)
	if err != nil {
		return CourseRun{}, err
	}

	return CourseRun{
		id:        state.ID,
		studentID: state.StudentID,
		courseID:  state.CourseID,
		runNumber: state.RunNumber,
		mode:      state.Mode,
		status:    state.Status,
		snapshot:  snapshot,
	}, nil
}

func (run CourseRun) ID() CourseRunID         { return run.id }
func (run CourseRun) StudentID() StudentID    { return run.studentID }
func (run CourseRun) CourseID() CourseID      { return run.courseID }
func (run CourseRun) RunNumber() RunNumber    { return run.runNumber }
func (run CourseRun) Mode() CourseRunMode     { return run.mode }
func (run CourseRun) Status() CourseRunStatus { return run.status }

// MarkCoordinatorAssigned advances a run waiting for a curator to in_progress.
// An already in-progress curator run remains unchanged; every other state is
// rejected so the application cannot activate completed or paused runs here.
func (run CourseRun) MarkCoordinatorAssigned() (CourseRun, error) {
	switch run.status {
	case CourseRunStatusAwaitingCurator:
		run.status = CourseRunStatusInProgress
		return run, nil
	case CourseRunStatusInProgress:
		return run, nil
	default:
		return CourseRun{}, ErrCourseRunNotAwaitingCoordinator
	}
}

func (run CourseRun) Snapshot() CourseRunSnapshot {
	return CourseRunSnapshot{lessons: run.snapshot.Lessons()}
}

// CanOpenLesson also protects the run-level state: only an in-progress course
// run can start or resume one of its lessons through the current workflow.
func (run CourseRun) CanOpenLesson(
	lessonID LessonID,
	statuses map[LessonID]CourseRunLessonStatus,
) error {
	if run.status != CourseRunStatusInProgress {
		return ErrCourseRunNotInProgress
	}
	return run.snapshot.CanOpenLesson(lessonID, statuses)
}

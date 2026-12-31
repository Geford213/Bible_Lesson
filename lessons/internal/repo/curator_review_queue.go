package repository

import (
 "context"
 "errors"
 "github.com/Quantum103/Tele_arch/lessons/internal/clients"
 "github.com/Quantum103/Tele_arch/lessons/internal/domain"
 "github.com/jackc/pgx/v5"
 "github.com/jackc/pgx/v5/pgtype"
 "github.com/jackc/pgx/v5/pgxpool"
)

// CuratorLearningRepository owns educational review state only. The User Service
// supplies current assignments and performs authoritative access validation.
type CuratorLearningRepository struct {
 pool DatabaseExecutor
 users CuratorLearningUserService
}

func NewCuratorLearningRepository(pool *pgxpool.Pool) *CuratorLearningRepository {
 return &CuratorLearningRepository{pool:pool}
}
func NewCuratorLearningRepositoryWithUserService(pool *pgxpool.Pool, users CuratorLearningUserService) *CuratorLearningRepository {
 return &CuratorLearningRepository{pool:pool,users:users}
}
func NewCuratorLearningRepositoryWithExecutor(pool DatabaseExecutor, users CuratorLearningUserService) *CuratorLearningRepository {
 return &CuratorLearningRepository{pool:pool,users:users}
}

type CuratorLearningUserService interface {
 ListAssignedStudents(context.Context,int64)([]clients.AssignedStudent,error)
 AuthorizeCourseAccess(context.Context,int64,int64,int64)error
 AuthorizeAttemptReview(context.Context,int64,int64,int64)error
 CreateCuratorReviewFeedback(context.Context,int64,int64,int64,string)error
}

func (r *CuratorLearningRepository) ListReviewQueue(ctx context.Context, staffID int64) ([]domain.CuratorReviewQueueItem,error) {
 if staffID<=0{return nil,ErrInvalidInput}
 if r.users==nil{return nil,errors.New("User Service authorization client is not configured")}
 assigned,err:=r.users.ListAssignedStudents(ctx,staffID)
 if err!=nil{return nil,err}
 ids:=make([]int64,0,len(assigned));names:=make(map[int64]string,len(assigned))
 for _,student:=range assigned{if student.ID>0{ids=append(ids,student.ID);names[student.ID]=student.DisplayName}}
 if len(ids)==0{return []domain.CuratorReviewQueueItem{},nil}
 rows,err:=r.pool.Query(ctx,`
  SELECT ce.student_id,ce.course_id,course.title,ce.id,cel.lesson_id,lv.title,
         min(latest.created_at) FILTER(WHERE latest.processing_status='pending' AND review.id IS NULL),
         count(*) FILTER(WHERE latest.id IS NOT NULL AND latest.processing_status='pending' AND review.id IS NULL)::INTEGER,
         count(*) FILTER(WHERE review.id IS NOT NULL)::INTEGER,
         count(question.id)::INTEGER,lesson.status
  FROM course_enrollments ce
  JOIN courses course ON course.id=ce.course_id
  JOIN course_enrollment_lessons cel ON cel.course_enrollment_id=ce.id
  JOIN lesson_versions lv ON lv.id=cel.lesson_version_id AND lv.lesson_id=cel.lesson_id
  JOIN lesson_enrollments lesson ON lesson.course_enrollment_id=ce.id
       AND lesson.lesson_id=cel.lesson_id AND lesson.lesson_version_id=cel.lesson_version_id
  JOIN lesson_questions question ON question.lesson_version_id=cel.lesson_version_id
  LEFT JOIN LATERAL(
    SELECT attempt.id,attempt.created_at,attempt.processing_status
    FROM answer_attempts attempt
    WHERE attempt.enrollment_id=lesson.id AND attempt.question_id=question.id
    ORDER BY attempt.created_at DESC,attempt.id DESC LIMIT 1
  ) latest ON TRUE
  LEFT JOIN answer_attempt_reviews review ON review.answer_attempt_id=latest.id
  WHERE ce.student_id=ANY($1::bigint[]) AND ce.mode='curator'
    AND ce.status IN('in_progress','completed') AND lesson.status='completed'
  GROUP BY ce.student_id,ce.course_id,course.title,ce.id,cel.lesson_id,lv.title,lesson.status
  HAVING count(*) FILTER(WHERE latest.id IS NOT NULL AND latest.processing_status='pending' AND review.id IS NULL)>0
  ORDER BY min(latest.created_at) FILTER(WHERE latest.processing_status='pending' AND review.id IS NULL),ce.student_id,ce.id,cel.lesson_id
 `,ids)
 if err!=nil{return nil,mapDatabaseError("получить очередь проверки куратора",err)}
 defer rows.Close()
 items:=make([]domain.CuratorReviewQueueItem,0)
 for rows.Next(){
  var item domain.CuratorReviewQueueItem
  if err:=rows.Scan(&item.StudentID,&item.CourseID,&item.CourseTitle,&item.CourseEnrollmentID,&item.LessonID,&item.LessonTitle,&item.FirstSubmittedAt,&item.PendingAnswers,&item.ReviewedAnswers,&item.TotalQuestions,&item.LessonStatus);err!=nil{return nil,mapDatabaseError("прочитать задание из очереди проверки",err)}
  item.StudentName=names[item.StudentID]
  items=append(items,item)
 }
 if err:=rows.Err();err!=nil{return nil,mapDatabaseError("обойти очередь проверки куратора",err)}
 return items,nil
}

func (r *CuratorLearningRepository) ListCourseLessons(ctx context.Context, curatorStaffID,studentID,courseEnrollmentID int64)(domain.CuratorCourseAccess,error){
 if curatorStaffID<=0||studentID<=0||courseEnrollmentID<=0{return domain.CuratorCourseAccess{},ErrInvalidInput}
 if r.users==nil{return domain.CuratorCourseAccess{},errors.New("User Service authorization client is not configured")}
 if err:=r.users.AuthorizeCourseAccess(ctx,curatorStaffID,studentID,courseEnrollmentID);err!=nil{return domain.CuratorCourseAccess{},ErrNotFound}
 tx,err:=r.pool.BeginTx(ctx,pgx.TxOptions{})
 if err!=nil{return domain.CuratorCourseAccess{},mapDatabaseError("начать чтение курса куратора",err)}
 defer func(){_=tx.Rollback(ctx)}()
 var result domain.CuratorCourseAccess
 var curatorID pgtype.Int8
 var startedAt,completedAt pgtype.Timestamptz
 err=tx.QueryRow(ctx,`
  SELECT ce.id,ce.student_id,ce.course_id,c.title,ce.run_number,ce.mode,ce.curator_staff_id,
         ce.status,ce.started_at,ce.completed_at,ce.created_at,ce.updated_at
  FROM course_enrollments ce JOIN courses c ON c.id=ce.course_id
  WHERE ce.id=$1 AND ce.student_id=$2 AND ce.mode='curator'
 `,courseEnrollmentID,studentID).Scan(
  &result.Enrollment.ID,&result.Enrollment.StudentID,&result.Enrollment.CourseID,&result.Enrollment.CourseTitle,
  &result.Enrollment.RunNumber,&result.Enrollment.Mode,&curatorID,&result.Enrollment.Status,
  &startedAt,&completedAt,&result.Enrollment.CreatedAt,&result.Enrollment.UpdatedAt)
 if err!=nil{if errors.Is(err,pgx.ErrNoRows){return domain.CuratorCourseAccess{},ErrNotFound};return domain.CuratorCourseAccess{},mapDatabaseError("получить курс ученика",err)}
 if curatorID.Valid{v:=curatorID.Int64;result.Enrollment.CuratorStaffID=&v}
 if startedAt.Valid{v:=startedAt.Time;result.Enrollment.StartedAt=&v}
 if completedAt.Valid{v:=completedAt.Time;result.Enrollment.CompletedAt=&v}
 rows,err:=tx.Query(ctx,`
  SELECT cel.lesson_id,cel.lesson_version_id,cel.position,lv.title,le.id,COALESCE(le.status,'not_started'),
         (SELECT count(*)::INTEGER FROM lesson_questions q WHERE q.lesson_version_id=cel.lesson_version_id),
         (SELECT count(*)::INTEGER FROM student_answers sa WHERE sa.enrollment_id=le.id AND sa.lesson_version_id=cel.lesson_version_id),
         (SELECT count(*)::INTEGER FROM lesson_questions q
          JOIN LATERAL(SELECT aa.id,aa.processing_status FROM answer_attempts aa
             WHERE aa.enrollment_id=le.id AND aa.question_id=q.id ORDER BY aa.created_at DESC,aa.id DESC LIMIT 1) latest ON TRUE
          LEFT JOIN answer_attempt_reviews review ON review.answer_attempt_id=latest.id
          WHERE q.lesson_version_id=cel.lesson_version_id AND $2='curator' AND le.status='completed'
            AND latest.processing_status='pending' AND review.id IS NULL),
         (SELECT CASE WHEN EXISTS(
            SELECT 1 FROM lesson_questions q
            JOIN LATERAL(SELECT aa.id FROM answer_attempts aa WHERE aa.enrollment_id=le.id AND aa.question_id=q.id ORDER BY aa.created_at DESC,aa.id DESC LIMIT 1) latest ON TRUE
            JOIN answer_attempt_reviews review ON review.answer_attempt_id=latest.id
            WHERE q.lesson_version_id=cel.lesson_version_id AND $2='curator' AND le.status='completed' AND review.decision='needs_revision'
          ) THEN 1 ELSE 0 END),
         (SELECT count(*)::INTEGER FROM lesson_questions q
          JOIN LATERAL(SELECT aa.id FROM answer_attempts aa WHERE aa.enrollment_id=le.id AND aa.question_id=q.id ORDER BY aa.created_at DESC,aa.id DESC LIMIT 1) latest ON TRUE
          JOIN answer_attempt_reviews review ON review.answer_attempt_id=latest.id
          WHERE q.lesson_version_id=cel.lesson_version_id AND $2='curator' AND le.status='completed' AND review.decision='needs_revision')
  FROM course_enrollment_lessons cel
  JOIN lesson_versions lv ON lv.id=cel.lesson_version_id AND lv.lesson_id=cel.lesson_id
  LEFT JOIN lesson_enrollments le ON le.course_enrollment_id=cel.course_enrollment_id AND le.lesson_id=cel.lesson_id AND le.lesson_version_id=cel.lesson_version_id
  WHERE cel.course_enrollment_id=$1
  ORDER BY cel.position,cel.lesson_id
 `,courseEnrollmentID,result.Enrollment.Mode)
 if err!=nil{return domain.CuratorCourseAccess{},mapDatabaseError("получить уроки закреплённого курса",err)}
 result.Lessons=make([]domain.CourseEnrollmentLesson,0)
 for rows.Next(){var item domain.CourseEnrollmentLesson;var enrollmentID pgtype.Int8
  if err:=rows.Scan(&item.LessonID,&item.LessonVersionID,&item.Position,&item.Title,&enrollmentID,&item.Status,&item.TotalQuestions,&item.AnsweredQuestions,&item.PendingReviews,&item.NeedsRevision,&item.NeedsRevisionAnswers);err!=nil{rows.Close();return domain.CuratorCourseAccess{},mapDatabaseError("прочитать урок закреплённого курса",err)}
  if enrollmentID.Valid{v:=enrollmentID.Int64;item.EnrollmentID=&v};result.Lessons=append(result.Lessons,item)
 }
 if err:=rows.Err();err!=nil{rows.Close();return domain.CuratorCourseAccess{},mapDatabaseError("обойти уроки закреплённого курса",err)}
 rows.Close()
 if err:=r.users.AuthorizeCourseAccess(ctx,curatorStaffID,studentID,courseEnrollmentID);err!=nil{return domain.CuratorCourseAccess{},ErrNotFound}
 if err:=tx.Commit(ctx);err!=nil{return domain.CuratorCourseAccess{},mapDatabaseError("зафиксировать чтение курса куратора",err)}
 return result,nil
}

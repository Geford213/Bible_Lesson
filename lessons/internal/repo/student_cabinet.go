package repository

import (
 "context"
 "github.com/Quantum103/Tele_arch/lessons/internal/domain"
)

func(r *CourseEnrollmentRepository)GetStudentCabinetCourses(ctx context.Context,studentID int64)([]domain.StudentCabinetCourse,int,int,error){
 ctx=withStudentRLS(ctx,studentID)
 if studentID<=0{return nil,0,0,ErrInvalidInput}
 var completedCourses,completedLessons int
 if err:=r.pool.QueryRow(ctx,`
  SELECT (SELECT count(DISTINCT course_id)::INTEGER FROM course_enrollments WHERE student_id=$1 AND status='completed'),
         (SELECT count(*)::INTEGER FROM lesson_enrollments WHERE student_id=$1 AND status='completed')
 `,studentID).Scan(&completedCourses,&completedLessons);err!=nil{return nil,0,0,mapDatabaseError("получить сводку прохождения ученика",err)}
 rows,err:=r.pool.Query(ctx,`
 WITH latest_runs AS (
  SELECT DISTINCT ON(course_id) id,course_id,mode,status,updated_at
  FROM course_enrollments WHERE student_id=$1 AND status NOT IN('cancelled','superseded')
  ORDER BY course_id,run_number DESC,id DESC
 )
 SELECT run.course_id,course.title,run.mode,run.status,
        count(cel.lesson_id)::INTEGER,
        count(cel.lesson_id) FILTER(WHERE lesson.status='completed')::INTEGER,
        COALESCE(review_totals.pending_reviews,0)::INTEGER,
        COALESCE(review_totals.needs_revision_answers,0)::INTEGER
 FROM latest_runs run
 JOIN courses course ON course.id=run.course_id
 LEFT JOIN course_enrollment_lessons cel ON cel.course_enrollment_id=run.id
 LEFT JOIN lesson_enrollments lesson ON lesson.course_enrollment_id=run.id
      AND lesson.lesson_id=cel.lesson_id AND lesson.lesson_version_id=cel.lesson_version_id
 LEFT JOIN LATERAL(
  SELECT
   count(*) FILTER(WHERE le.status='completed' AND latest.processing_status='pending' AND review.id IS NULL)::INTEGER pending_reviews,
   count(*) FILTER(WHERE le.status='completed' AND review.decision='needs_revision')::INTEGER needs_revision_answers
  FROM course_enrollment_lessons cel2
  JOIN lesson_enrollments le ON le.course_enrollment_id=cel2.course_enrollment_id
      AND le.lesson_id=cel2.lesson_id AND le.lesson_version_id=cel2.lesson_version_id
  JOIN lesson_questions question ON question.lesson_version_id=cel2.lesson_version_id
  LEFT JOIN LATERAL(
   SELECT attempt.id,attempt.processing_status
   FROM answer_attempts attempt
   WHERE attempt.enrollment_id=le.id AND attempt.question_id=question.id
   ORDER BY attempt.created_at DESC,attempt.id DESC LIMIT 1
  ) latest ON TRUE
  LEFT JOIN answer_attempt_reviews review ON review.answer_attempt_id=latest.id
  WHERE cel2.course_enrollment_id=run.id AND run.mode='curator'
 ) review_totals ON TRUE
 GROUP BY run.course_id,course.title,run.mode,run.status,run.updated_at,
          review_totals.pending_reviews,review_totals.needs_revision_answers
 ORDER BY run.updated_at DESC,run.course_id
 `,studentID)
 if err!=nil{return nil,0,0,mapDatabaseError("получить курсы личного кабинета ученика",err)}
 defer rows.Close()
 items:=make([]domain.StudentCabinetCourse,0)
 for rows.Next(){var item domain.StudentCabinetCourse
  if err:=rows.Scan(&item.CourseID,&item.Title,&item.Mode,&item.Status,&item.TotalLessons,&item.CompletedLessons,&item.PendingReviews,&item.NeedsRevisionAnswers);err!=nil{return nil,0,0,mapDatabaseError("прочитать курс личного кабинета",err)}
  items=append(items,item)
 }
 if err:=rows.Err();err!=nil{return nil,0,0,mapDatabaseError("обойти курсы личного кабинета",err)}
 return items,completedCourses,completedLessons,nil
}

package repository

import (
 "context"
 "time"
 "github.com/Quantum103/Tele_arch/lessons/internal/domain"
 "github.com/jackc/pgx/v5/pgxpool"
)

type DashboardStatisticsRepository struct{pool DatabaseExecutor}
func NewDashboardStatisticsRepository(pool *pgxpool.Pool)*DashboardStatisticsRepository{return NewDashboardStatisticsRepositoryWithExecutor(pool)}
func NewDashboardStatisticsRepositoryWithExecutor(pool DatabaseExecutor)*DashboardStatisticsRepository{return &DashboardStatisticsRepository{pool:pool}}
func(r *DashboardStatisticsRepository)AddLearningAnalytics(ctx context.Context,studentIDs []int64,timezone string,stats *domain.DashboardStatistics)error{
 if stats==nil{return domain.ErrInvalidInput}
 if len(studentIDs)==0{
  stats.Learning=domain.DashboardLearningSummary{}
  stats.CourseProgress=domain.DashboardCourseProgress{ByCourse:[]domain.DashboardCourseProgressItem{}}
  stats.LessonCompletionSeries=emptyLessonCompletionSeries(time.Now(),timezone)
  stats.Distributions.LearningActivity=[]domain.DashboardDistributionItem{}
  stats.Distributions.CourseModes=[]domain.DashboardDistributionItem{}
  return nil
 }
 var active,completedLessons,completedCourses,aiRuns,curatorRuns int64
 err:=r.pool.QueryRow(ctx,`
 WITH latest_runs AS (
  SELECT DISTINCT ON(student_id,course_id) id,student_id,course_id,mode,status
  FROM course_enrollments WHERE student_id=ANY($1::bigint[])
  ORDER BY student_id,course_id,run_number DESC,id DESC
 )
 SELECT count(DISTINCT lr.student_id) FILTER(WHERE lr.status='in_progress'),
        count(DISTINCT le.student_id) FILTER(WHERE le.status='completed'),
        count(DISTINCT lr.student_id) FILTER(WHERE lr.status='completed'),
        count(*) FILTER(WHERE lr.mode='ai'),count(*) FILTER(WHERE lr.mode='curator')
 FROM latest_runs lr LEFT JOIN lesson_enrollments le ON le.course_enrollment_id=lr.id
 `,studentIDs).Scan(&active,&completedLessons,&completedCourses,&aiRuns,&curatorRuns)
 if err!=nil{return mapDatabaseError("получить сводную аналитику обучения",err)}
 stats.Learning.ActiveParticipants=active
 stats.Learning.NotLearningParticipants=max64(0,int64(len(studentIDs))-active)
 stats.Learning.CompletedLessonParticipants=completedLessons
 stats.Learning.CompletedCourseParticipants=completedCourses
 stats.Distributions.LearningActivity=distribution(int64(len(studentIDs)),
  domain.DashboardDistributionItem{Key:"learning",Label:"Есть активное обучение",Count:active},
  domain.DashboardDistributionItem{Key:"not_learning",Label:"Нет активного обучения",Count:max64(0,int64(len(studentIDs))-active)})
 stats.Distributions.CourseModes=distribution(aiRuns+curatorRuns,
  domain.DashboardDistributionItem{Key:"ai",Label:"Самостоятельно",Count:aiRuns},
  domain.DashboardDistributionItem{Key:"curator",Label:"С куратором",Count:curatorRuns})

 rows,err:=r.pool.Query(ctx,`
 WITH latest_runs AS (
  SELECT DISTINCT ON(student_id,course_id) id,student_id,course_id
  FROM course_enrollments WHERE student_id=ANY($1::bigint[])
  ORDER BY student_id,course_id,run_number DESC,id DESC
 ), progress AS (
  SELECT lr.course_id,c.title,count(DISTINCT lr.student_id)::bigint participants,
         count(cel.lesson_id)::bigint total_lessons,
         count(cel.lesson_id) FILTER(WHERE le.status='completed')::bigint completed_lessons
  FROM latest_runs lr JOIN courses c ON c.id=lr.course_id
  JOIN course_enrollment_lessons cel ON cel.course_enrollment_id=lr.id
  LEFT JOIN lesson_enrollments le ON le.course_enrollment_id=lr.id AND le.lesson_id=cel.lesson_id
       AND le.lesson_version_id=cel.lesson_version_id
  GROUP BY lr.course_id,c.title
 )
 SELECT course_id,title,participants,total_lessons,completed_lessons FROM progress ORDER BY title,course_id
 `,studentIDs)
 if err!=nil{return mapDatabaseError("получить прогресс по курсам",err)}
 items:=make([]domain.DashboardCourseProgressItem,0);var totalP,totalL,totalC int64
 for rows.Next(){var item domain.DashboardCourseProgressItem
  if err:=rows.Scan(&item.CourseID,&item.CourseTitle,&item.Participants,&item.TotalLessons,&item.CompletedLessons);err!=nil{rows.Close();return mapDatabaseError("прочитать прогресс курса",err)}
  item.Percentage=percent(item.CompletedLessons,item.TotalLessons);items=append(items,item)
  totalP+=item.Participants;totalL+=item.TotalLessons;totalC+=item.CompletedLessons
 }
 if err:=rows.Err();err!=nil{rows.Close();return mapDatabaseError("обойти прогресс по курсам",err)};rows.Close()
 stats.CourseProgress=domain.DashboardCourseProgress{Participants:totalP,Courses:int64(len(items)),TotalLessons:totalL,CompletedLessons:totalC,Percentage:percent(totalC,totalL),ByCourse:items}

 series,err:=r.pool.Query(ctx,`
 SELECT to_char(calendar.day,'YYYY-MM-DD'),to_char(calendar.day,'DD.MM'),to_char(calendar.day,'DD.MM.YYYY'),count(le.id)::bigint
 FROM generate_series(
  (now() AT TIME ZONE $2)::date-13,
  (now() AT TIME ZONE $2)::date,
  interval '1 day'
 ) AS calendar(day)
 LEFT JOIN lesson_enrollments le ON le.completed_at >= (calendar.day AT TIME ZONE $2)
  AND le.completed_at < ((calendar.day+interval '1 day') AT TIME ZONE $2)
  AND le.student_id=ANY($1::bigint[]) AND le.status='completed'
 GROUP BY calendar.day ORDER BY calendar.day
 `,studentIDs,timezone)
 if err!=nil{return mapDatabaseError("получить динамику завершения уроков",err)}
 stats.LessonCompletionSeries=make([]domain.DashboardLessonCompletionBucket,0,14)
 for series.Next(){var b domain.DashboardLessonCompletionBucket;if err:=series.Scan(&b.Key,&b.Label,&b.Title,&b.Count);err!=nil{series.Close();return mapDatabaseError("прочитать динамику завершения уроков",err)};stats.LessonCompletionSeries=append(stats.LessonCompletionSeries,b)}
 if err:=series.Err();err!=nil{series.Close();return mapDatabaseError("обойти динамику завершения уроков",err)};series.Close()
 if len(stats.LessonCompletionSeries)!=14{return domain.ErrInvalidState}
 return nil
}
func distribution(total int64,items ...domain.DashboardDistributionItem)[]domain.DashboardDistributionItem{
 out:=make([]domain.DashboardDistributionItem,0,len(items));for _,item:=range items{if total>0{item.Percentage=float64(item.Count)*100/float64(total)};out=append(out,item)};return out
}
func percent(n,d int64)int{if d<=0{return 0};return int(n*100/d)}
func max64(a,b int64)int64{if a>b{return a};return b}
func emptyLessonCompletionSeries(now time.Time,zone string)[]domain.DashboardLessonCompletionBucket{
 loc,err:=time.LoadLocation(zone);if err!=nil{loc=time.UTC};today:=now.In(loc)
 out:=make([]domain.DashboardLessonCompletionBucket,0,14)
 for i:=13;i>=0;i--{day:=today.AddDate(0,0,-i);out=append(out,domain.DashboardLessonCompletionBucket{Key:day.Format("2006-01-02"),Label:day.Format("02.01"),Title:day.Format("02.01.2006")})}
 return out
}

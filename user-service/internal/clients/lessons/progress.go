package lessonsclient

import (
 "context"
 "fmt"
 "net/http"
 "time"

 models "github.com/Quantum103/Tele_arch/user-service/internal/models"
)

type StudentProgressSummary struct {
 StudentID int64 `json:"student_id"`
 TotalEnrollments int `json:"total_enrollments"`
 InProgressEnrollments int `json:"in_progress_enrollments"`
 CompletedEnrollments int `json:"completed_enrollments"`
 LastLearningActivityAt *time.Time `json:"last_learning_activity_at,omitempty"`
 ActiveCourse *models.StudentActiveCourse `json:"active_course,omitempty"`
}

// StudentProgressSummaries asks Lessons for user IDs only; no cross-service
// table reads are performed by User Service.
func(c *Client)StudentProgressSummaries(ctx context.Context,studentIDs []int64)(map[int64]StudentProgressSummary,error){
 if len(studentIDs)==0{return map[int64]StudentProgressSummary{},nil}
 if len(studentIDs)>500{return nil,fmt.Errorf("too many student IDs")}
 var out struct{Students []StudentProgressSummary `json:"students"`}
 err:=c.request(ctx,http.MethodPost,"/internal/v1/lessons/students/progress/summary",map[string][]int64{"student_ids":studentIDs},&out)
 if err!=nil{return nil,err}
 result:=make(map[int64]StudentProgressSummary,len(out.Students))
 for _,v:=range out.Students{if v.StudentID<=0{return nil,fmt.Errorf("Lessons returned an invalid student summary")};result[v.StudentID]=v}
 return result,nil
}

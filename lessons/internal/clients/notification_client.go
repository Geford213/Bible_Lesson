package clients
import("context";"errors";"net/http";"strconv";"time")
type NotificationClient struct{baseURL,token string;http *http.Client}
func NewNotificationClient(baseURL,token string,httpClient *http.Client)(*NotificationClient,error){
 base,err:=normalizeBaseURL(baseURL);if err!=nil{return nil,err}
 if token==""{return nil,errors.New("INTERNAL_SERVICE_TOKEN is required")}
 if httpClient==nil{httpClient=&http.Client{Timeout:4*time.Second}}
 return &NotificationClient{baseURL:base,token:token,http:httpClient},nil
}
func(c *NotificationClient)NotifyLessonCompleted(ctx context.Context,studentID,enrollmentID int64)error{
 return doInternalJSON(ctx,c.http,c.baseURL,c.token,http.MethodPost,"/internal/v1/notifications/lesson-completed",map[string]any{
  "student_id":studentID,"lesson_enrollment_id":enrollmentID,"idempotency_key":"lesson-completed-"+strconv.FormatInt(enrollmentID,10),
 },nil)
}

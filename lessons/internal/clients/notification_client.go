package clients
import("context";"errors";"fmt";"net/http";"strconv";"strings";"time")
type NotificationClient struct{baseURL,token string;http *http.Client}
func NewNotificationClient(baseURL,token string,httpClient *http.Client)(*NotificationClient,error){
 base,err:=normalizeBaseURL(baseURL);if err!=nil{return nil,err}
 if token==""{return nil,errors.New("INTERNAL_SERVICE_TOKEN is required")}
 if httpClient==nil{httpClient=&http.Client{Timeout:4*time.Second}}
 return &NotificationClient{baseURL:base,token:token,http:httpClient},nil
}
func(c *NotificationClient)NotifyLessonCompleted(ctx context.Context,studentID,enrollmentID int64)error{
 return doInternalJSON(ctx,c.http,c.baseURL,c.token,http.MethodPost,"/internal/v1/users/notifications/lesson-completed",map[string]any{
  "student_id":studentID,"lesson_enrollment_id":enrollmentID,"idempotency_key":"lesson-completed-"+strconv.FormatInt(enrollmentID,10),
 },nil)
}


// CheckReady verifies User Service readiness. Notification delivery persistence
// is owned by User Service, so Lessons does not open its database directly.
func (c *NotificationClient) CheckReady(ctx context.Context) error {
	if c == nil || c.http == nil || strings.TrimSpace(c.baseURL) == "" {
		return ErrDependencyUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/health/ready", nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%w: notification dependency readiness failed: %v", ErrDependencyUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%w: notification dependency returned HTTP %d", ErrDependencyUnavailable, resp.StatusCode)
	}
	return nil
}

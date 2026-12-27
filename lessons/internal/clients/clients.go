package clients

import (
 "bytes"
 "context"
 "encoding/json"
 "errors"
 "fmt"
 "io"
 "net/http"
 "net/url"
 "strconv"
 "strings"
 "time"

 "github.com/Quantum103/Tele_arch/lessons/internal/domain"
 "github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

var ErrDependencyUnavailable = errors.New("required service unavailable")

type Config struct {
 AuthBaseURL string
 UserBaseURL string
 AuthServiceToken string
 UserServiceToken string
 InternalToken string // deprecated; ignored
 HTTPClient *http.Client
}
type AuthClient struct { baseURL,token string; http *http.Client }
type UserClient struct { baseURL,token string; http *http.Client }

type StaffIdentity struct {
 StaffID int64 `json:"staff_id"`
 DisplayName string `json:"display_name"`
 Email string `json:"email"`
 Roles []string `json:"roles"`
 ExpiresAt time.Time `json:"expires_at"`
 MustChangePassword bool `json:"must_change_password"`
 MFAAuthenticated bool `json:"mfa_authenticated"`
}
type MiniAppIdentity struct {
 TelegramID int64 `json:"telegram_id"`
 FirstName string `json:"first_name"`
 LastName string `json:"last_name"`
 Username string `json:"username"`
 ExpiresAt time.Time `json:"expires_at"`
}
type StudentLearningContext struct {
 StudentID int64 `json:"student_id"`
 AccountStatus string `json:"account_status"`
 CourseModePolicy string `json:"course_mode_policy"`
 ActiveCuratorStaffID *int64 `json:"active_curator_staff_id,omitempty"`
}
type AssignedStudent struct {
 ID int64 `json:"id"`
 DisplayName string `json:"display_name"`
}
type accessRequest struct {
 CourseEnrollmentID int64 `json:"course_enrollment_id,omitempty"`
 AttemptID int64 `json:"attempt_id,omitempty"`
}

func New(cfg Config)(*AuthClient,*UserClient,error){
 authToken:=strings.TrimSpace(cfg.AuthServiceToken)
 userToken:=strings.TrimSpace(cfg.UserServiceToken)
 if err:=servicehttp.ValidateInternalServiceTokens(map[string]string{"auth-service":authToken,"user-service":userToken});err!=nil{return nil,nil,fmt.Errorf("service peer credentials: %w",err)}
 client:=internalHTTPClient(cfg.HTTPClient,5*time.Second)
 authURL,err:=normalizeBaseURL(cfg.AuthBaseURL);if err!=nil{return nil,nil,fmt.Errorf("AUTH_SERVICE_URL: %w",err)}
 userURL,err:=normalizeBaseURL(cfg.UserBaseURL);if err!=nil{return nil,nil,fmt.Errorf("USER_SERVICE_URL: %w",err)}
 return &AuthClient{baseURL:authURL,token:authToken,http:client},&UserClient{baseURL:userURL,token:userToken,http:client},nil
}

// internalHTTPClient keeps service credentials inside the intended trust boundary.
func internalHTTPClient(client *http.Client, fallback time.Duration) *http.Client {
 if client==nil { client=&http.Client{Timeout:fallback} }
 clone:=*client
 clone.CheckRedirect=func(_ *http.Request,_ []*http.Request)error{return http.ErrUseLastResponse}
 return &clone
}
func normalizeBaseURL(raw string)(string,error){
 u,err:=url.Parse(strings.TrimSpace(raw))
 if err!=nil||u==nil||(u.Scheme!="http"&&u.Scheme!="https")||u.Host==""||u.User!=nil||u.RawQuery!=""||u.Fragment!=""{return "",errors.New("must be an absolute http(s) URL")}
 return strings.TrimRight(u.String(),"/"),nil
}
func(c *AuthClient)ValidateStaffSession(ctx context.Context,token string)(StaffIdentity,error){
 if strings.TrimSpace(token)==""{return StaffIdentity{},domain.ErrNotFound}
 var out StaffIdentity
 if err:=doInternalJSON(ctx,c.http,c.baseURL,c.token,http.MethodPost,"/internal/v1/auth/session/validate",map[string]string{"session_token":token},&out);err!=nil{return StaffIdentity{},err}
 if out.StaffID<=0||!out.MFAAuthenticated||out.ExpiresAt.IsZero()||!out.ExpiresAt.After(time.Now()){return StaffIdentity{},domain.ErrNotFound}
 return out,nil
}
func(c *AuthClient)ValidateMiniAppSession(ctx context.Context,token,initData string)(MiniAppIdentity,error){
 if strings.TrimSpace(token)==""||strings.TrimSpace(initData)==""{return MiniAppIdentity{},domain.ErrNotFound}
 var out MiniAppIdentity
 if err:=doInternalJSON(ctx,c.http,c.baseURL,c.token,http.MethodPost,"/internal/v1/auth/miniapp/session/validate",map[string]string{"session_token":token,"init_data":initData},&out);err!=nil{return MiniAppIdentity{},err}
 if out.TelegramID<=0||out.ExpiresAt.IsZero()||!out.ExpiresAt.After(time.Now()){return MiniAppIdentity{},domain.ErrNotFound}
 return out,nil
}
func(c *UserClient)GetByID(ctx context.Context,id int64)(domain.Student,error){
 var out domain.Student
 err:=c.request(ctx,http.MethodGet,"/internal/v1/users/students/"+strconv.FormatInt(id,10),nil,&out)
 return out,err
}
func(c *UserClient)GetByTelegramID(ctx context.Context,id int64)(domain.Student,error){
 var out domain.Student
 err:=c.request(ctx,http.MethodGet,"/internal/v1/users/students/by-telegram-id/"+strconv.FormatInt(id,10),nil,&out)
 return out,err
}
func(c *UserClient)GetLearningContext(ctx context.Context,id int64)(StudentLearningContext,error){
 var out StudentLearningContext
 err:=c.request(ctx,http.MethodGet,"/internal/v1/users/students/"+strconv.FormatInt(id,10)+"/learning-context",nil,&out)
 return out,err
}
func(c *UserClient)EnsureCuratorAssignment(ctx context.Context,id int64)(int64,error){
 var out struct{CuratorStaffID int64 `json:"curator_staff_id"`}
 err:=c.request(ctx,http.MethodPost,"/internal/v1/users/students/"+strconv.FormatInt(id,10)+"/curator-assignment/ensure",map[string]any{},&out)
 if err!=nil{return 0,err};if out.CuratorStaffID<=0{return 0,domain.ErrNoCurator};return out.CuratorStaffID,nil
}
func(c *UserClient)ListAssignedStudents(ctx context.Context,staffID int64)([]AssignedStudent,error){
 var out struct{Students []AssignedStudent `json:"students"`}
 err:=c.request(ctx,http.MethodGet,"/internal/v1/users/curators/"+strconv.FormatInt(staffID,10)+"/students",nil,&out)
 if out.Students==nil{out.Students=[]AssignedStudent{}};return out.Students,err
}
func(c *UserClient)AuthorizeCourseAccess(ctx context.Context,staffID,studentID,enrollmentID int64)error{
 path:="/internal/v1/users/curators/"+strconv.FormatInt(staffID,10)+"/students/"+strconv.FormatInt(studentID,10)+"/learning-access/validate"
 return c.request(ctx,http.MethodPost,path,accessRequest{CourseEnrollmentID:enrollmentID},nil)
}
func(c *UserClient)AuthorizeAttemptReview(ctx context.Context,staffID,studentID,attemptID int64)error{
 path:="/internal/v1/users/curators/"+strconv.FormatInt(staffID,10)+"/students/"+strconv.FormatInt(studentID,10)+"/review-access/validate"
 return c.request(ctx,http.MethodPost,path,accessRequest{AttemptID:attemptID},nil)
}
func(c *UserClient)CreateCuratorReviewFeedback(ctx context.Context,studentID,staffID,attemptID int64,feedback string)error{
 path:="/internal/v1/users/students/"+strconv.FormatInt(studentID,10)+"/conversations/curator-review"
 return c.request(ctx,http.MethodPost,path,map[string]any{"curator_staff_id":staffID,"answer_attempt_id":attemptID,"feedback":feedback,"idempotency_key":"review-attempt-"+strconv.FormatInt(attemptID,10)},nil)
}
func(c *UserClient)GetDashboardIdentityStatistics(ctx context.Context,staffID int64,timezone string,periodDays int)(DashboardIdentitySnapshot,error){
 var out DashboardIdentitySnapshot
 q:=url.Values{};q.Set("timezone",timezone);q.Set("curator_period_days",strconv.Itoa(periodDays))
 path:="/internal/v1/users/staff/"+strconv.FormatInt(staffID,10)+"/dashboard/identity-statistics?"+q.Encode()
 err:=c.request(ctx,http.MethodGet,path,nil,&out)
 if out.StudentIDs==nil{out.StudentIDs=[]int64{}}
 return out,err
}
func(c *UserClient)request(ctx context.Context,method,path string,input,output any)error{
 return doInternalJSON(ctx,c.http,c.baseURL,c.token,method,path,input,output)
}
func doInternalJSON(ctx context.Context,client *http.Client,baseURL,token,method,path string,input,output any)error{
 var body io.Reader
 if input!=nil{encoded,err:=json.Marshal(input);if err!=nil{return fmt.Errorf("encode internal request: %w",err)};body=bytes.NewReader(encoded)}
 req,err:=http.NewRequestWithContext(ctx,method,baseURL+path,body);if err!=nil{return fmt.Errorf("create internal request: %w",err)}
 req.Header.Set("X-Internal-Service-Token",token);req.Header.Set("Accept","application/json")
 if input!=nil{req.Header.Set("Content-Type","application/json")}
 resp,err:=client.Do(req);if err!=nil{return fmt.Errorf("%w: %v",ErrDependencyUnavailable,err)}
 defer resp.Body.Close()
 if resp.StatusCode==http.StatusNoContent||output==nil{if resp.StatusCode>=200&&resp.StatusCode<300{return nil};return mapInternalStatus(resp.StatusCode)}
 data,err:=io.ReadAll(io.LimitReader(resp.Body,1<<20));if err!=nil{return fmt.Errorf("%w: read response: %v",ErrDependencyUnavailable,err)}
 if resp.StatusCode<200||resp.StatusCode>=300{return mapInternalStatus(resp.StatusCode)}
 if err:=json.Unmarshal(data,output);err!=nil{return fmt.Errorf("%w: invalid JSON response: %v",ErrDependencyUnavailable,err)}
 return nil
}
func mapInternalStatus(status int)error{
 switch status{
 case http.StatusNotFound,http.StatusUnauthorized:return domain.ErrNotFound
 case http.StatusForbidden:return domain.ErrInvalidState
 case http.StatusConflict:return domain.ErrConflict
 case http.StatusTooManyRequests:return domain.ErrRateLimited
 default:if status>=500{return fmt.Errorf("%w: HTTP %d",ErrDependencyUnavailable,status)};return fmt.Errorf("internal dependency returned HTTP %d",status)
 }
}


// CheckReady verifies Auth Service readiness without using a business endpoint.
func (c *AuthClient) CheckReady(ctx context.Context) error {
	return checkServiceReady(ctx, c.http, c.baseURL)
}

// CheckReady verifies User Service readiness, including its required Auth and DB dependencies.
func (c *UserClient) CheckReady(ctx context.Context) error {
	return checkServiceReady(ctx, c.http, c.baseURL)
}

func checkServiceReady(ctx context.Context, client *http.Client, baseURL string) error {
	if client == nil || strings.TrimSpace(baseURL) == "" {
		return ErrDependencyUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/health/ready", nil)
	if err != nil {
		return fmt.Errorf("%w: create readiness request: %v", ErrDependencyUnavailable, err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: readiness request failed: %v", ErrDependencyUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%w: readiness returned HTTP %d", ErrDependencyUnavailable, resp.StatusCode)
	}
	return nil
}

package authclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

var ErrUnauthorized = errors.New("auth service rejected session")
var ErrForbidden = errors.New("auth service denied the operation")
var ErrNotFound = errors.New("auth service resource not found")
var ErrInvalidInput = errors.New("auth service rejected the request")
var ErrConflict = errors.New("auth service conflict")
var ErrUnavailable = errors.New("auth service unavailable")
var ErrAuthorizationRevisionConflict = errors.New("auth staff authorization revision conflict")

func mapAuthHTTPError(status int) error {
	switch status {
	case http.StatusUnauthorized:
		return ErrUnauthorized
	case http.StatusForbidden:
		return ErrForbidden
	case http.StatusNotFound:
		return ErrNotFound
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return ErrInvalidInput
	case http.StatusConflict, http.StatusPreconditionFailed:
		return ErrConflict
	default:
		return fmt.Errorf("%w: auth endpoint returned HTTP %d", ErrUnavailable, status)
	}
}

type Client struct { baseURL,token string; http *http.Client }
func New(baseURL,token string)*Client{
 client:=&http.Client{Timeout:5*time.Second}
 client.CheckRedirect=func(_ *http.Request,_ []*http.Request)error{return http.ErrUseLastResponse}
 return &Client{baseURL:strings.TrimRight(baseURL,"/"),token:strings.TrimSpace(token),http:client}
}
type StaffIdentity struct {
	StaffID int64 `json:"staff_id"`
	DisplayName string `json:"display_name"`
	Email string `json:"email"`
	Roles []string `json:"roles"`
	Permissions []string `json:"permissions"`
	ExpiresAt time.Time `json:"expires_at"`
	MustChangePassword bool `json:"must_change_password"`
	MFAAuthenticated bool `json:"mfa_authenticated"`
	AuthorizationRevision int64 `json:"authorization_revision"`
}
type MiniAppIdentity struct {
	TelegramID int64 `json:"telegram_id"`
	FirstName string `json:"first_name"`
	LastName string `json:"last_name"`
	Username string `json:"username"`
	ExpiresAt time.Time `json:"expires_at"`
}
func(c *Client) post(ctx context.Context,path string,input,output any)error{
	if c==nil||c.baseURL==""||c.token==""{return ErrUnavailable}
	body,err:=json.Marshal(input);if err!=nil{return err}
	req,err:=http.NewRequestWithContext(ctx,http.MethodPost,c.baseURL+path,bytes.NewReader(body));if err!=nil{return err}
	req.Header.Set("Content-Type","application/json");req.Header.Set("X-Internal-Service-Token",c.token)
	resp,err:=c.http.Do(req);if err!=nil{return fmt.Errorf("%w: %v",ErrUnavailable,err)};defer resp.Body.Close()
	if resp.StatusCode==http.StatusUnauthorized||resp.StatusCode==http.StatusForbidden{return ErrUnauthorized}
	if resp.StatusCode<200||resp.StatusCode>=300{return fmt.Errorf("%w: auth endpoint returned %d",ErrUnavailable,resp.StatusCode)}
	if output==nil{return nil};if err:=json.NewDecoder(resp.Body).Decode(output);err!=nil{return fmt.Errorf("%w: invalid auth response",ErrUnavailable)};return nil
}
func(c *Client) ValidateStaff(ctx context.Context,token string)(StaffIdentity,error){
	var out StaffIdentity
	err:=c.post(ctx,"/internal/v1/auth/session/validate",map[string]string{"session_token":token},&out)
	if err!=nil{return out,err}
	if out.StaffID<=0||out.Email==""||!out.MFAAuthenticated||out.ExpiresAt.IsZero()||!out.ExpiresAt.After(time.Now()){
		return out,ErrUnauthorized
	}

	// Roles/revision are fetched from Auth's authoritative versioned snapshot
	// contract, not trusted from a potentially stale session projection.
	snapshot,err:=c.GetStaffAuthorizationSnapshot(ctx,out.StaffID)
	if err!=nil {
		// Once session validation has succeeded, a missing authoritative snapshot
		// endpoint means the Auth authorization contract is unavailable. Do not
		// misreport a broken service contract as a missing user resource.
		if errors.Is(err, ErrNotFound) {
			return StaffIdentity{}, fmt.Errorf("%w: Auth authorization snapshot endpoint is missing", ErrUnavailable)
		}
		return out,err
	}
	if snapshot.AuthStatus!="active"||snapshot.AuthorizationRevision<=0||
		(!containsRole(snapshot.RoleCodes,"administrator")&&!containsRole(snapshot.RoleCodes,"curator")){
		return StaffIdentity{},ErrUnauthorized
	}
	out.Roles=append([]string(nil),snapshot.RoleCodes...)
	out.Permissions=append([]string{},snapshot.Permissions...)
	out.AuthorizationRevision=snapshot.AuthorizationRevision
	return out,nil
}

func containsRole(roles []string,want string)bool{
	for _,role:=range roles{if role==want{return true}}
	return false
}
func(c *Client) ValidateMiniApp(ctx context.Context,sessionToken,initData string)(MiniAppIdentity,error){
	var out MiniAppIdentity
	err:=c.post(ctx,"/internal/v1/auth/miniapp/session/validate",map[string]string{"session_token":sessionToken,"init_data":initData},&out)
	if err!=nil{return out,err};if out.TelegramID<=0||out.ExpiresAt.IsZero()||!out.ExpiresAt.After(time.Now()){return out,ErrUnauthorized}
	return out,nil
}
func(c *Client) RevokeMiniAppSessions(ctx context.Context,telegramID int64)error{
	if telegramID<=0{return fmt.Errorf("invalid Telegram ID")}
	return c.post(ctx,"/internal/v1/auth/miniapp/sessions/revoke-user",map[string]int64{"telegram_id":telegramID},nil)
}


// CheckReady verifies Auth Service readiness without performing a user/session operation.
func (c *Client) CheckReady(ctx context.Context) error {
	if c == nil || c.baseURL == "" {
		return ErrUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/health/ready", nil)
	if err != nil {
		return fmt.Errorf("%w: create readiness request: %v", ErrUnavailable, err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%w: auth readiness returned HTTP %d", ErrUnavailable, resp.StatusCode)
	}
	return nil
}

package lessonsclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

 models "github.com/Quantum103/Tele_arch/user-service/internal/models"
)

// Client isolates learning-data privacy operations from User Service persistence.
// The client keeps student-learning export, deletion and progress reads inside Lessons Service.
type Client struct { baseURL,token string; http *http.Client }
func New(baseURL,token string)*Client{
 client:=&http.Client{Timeout:30*time.Second}
 client.CheckRedirect=func(_ *http.Request,_ []*http.Request)error{return http.ErrUseLastResponse}
 return &Client{baseURL:strings.TrimRight(baseURL,"/"),token:strings.TrimSpace(token),http:client}
}
func(c *Client) request(ctx context.Context,method,path string,body any,out any)error{
	if c==nil||c.baseURL==""||c.token==""{return fmt.Errorf("Lessons privacy contract is not configured")}
	var b bytes.Buffer;if body!=nil{if err:=json.NewEncoder(&b).Encode(body);err!=nil{return err}}
	req,err:=http.NewRequestWithContext(ctx,method,c.baseURL+path,&b);if err!=nil{return err}
	req.Header.Set("X-Internal-Service-Token",c.token);if body!=nil{req.Header.Set("Content-Type","application/json")}
	resp,err:=c.http.Do(req);if err!=nil{return fmt.Errorf("Lessons Service unavailable: %w",err)};defer resp.Body.Close()
	if resp.StatusCode<200||resp.StatusCode>=300{return fmt.Errorf("Lessons privacy contract returned HTTP %d",resp.StatusCode)}
	if out!=nil{if err:=json.NewDecoder(resp.Body).Decode(out);err!=nil{return err}};return nil
}
func(c *Client) Export(ctx context.Context,studentID int64)(json.RawMessage,error){
	var out struct{Data json.RawMessage `json:"data"`}
	err:=c.request(ctx,http.MethodPost,"/internal/v1/lessons/privacy/export",map[string]int64{"student_id":studentID},&out)
	if err!=nil{return nil,err};if !json.Valid(out.Data){return nil,fmt.Errorf("Lessons returned invalid privacy export")};return out.Data,nil
}
func(c *Client) Delete(ctx context.Context,studentID int64)error{
	return c.request(ctx,http.MethodPost,"/internal/v1/lessons/privacy/delete",map[string]int64{"student_id":studentID},nil)
}

func(c *Client) StudentCabinet(ctx context.Context,studentID int64)(models.StudentCabinet,error){
 if studentID<=0{return models.StudentCabinet{},fmt.Errorf("invalid student id")}
 var out models.StudentCabinet
 err:=c.request(ctx,http.MethodGet,fmt.Sprintf("/internal/v1/lessons/students/%d/cabinet",studentID),nil,&out)
 return out,err
}

// CheckReady verifies Lessons Service readiness without accessing its database.
func (c *Client) CheckReady(ctx context.Context) error {
	if c == nil || c.baseURL == "" {
		return fmt.Errorf("Lessons Service URL is not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/health/ready", nil)
	if err != nil {
		return fmt.Errorf("create Lessons readiness request: %w", err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("Lessons Service unavailable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Lessons readiness returned HTTP %d", resp.StatusCode)
	}
	return nil
}

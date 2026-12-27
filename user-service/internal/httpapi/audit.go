package httpapi

import (
 "context"
 "log/slog"
 "net"
 "net/http"
 "strconv"
 "strings"
 "time"

 "github.com/Quantum103/Tele_arch/user-service/internal/middleware"
)

type StaffAuditRecorder interface {
 RecordStaffAudit(context.Context,*int64,string,string,string,string,int,string,string)error
}
type auditResponseWriter struct {
 http.ResponseWriter
 status int
}
func(w *auditResponseWriter)WriteHeader(code int){if w.status==0{w.status=code};w.ResponseWriter.WriteHeader(code)}
func(w *auditResponseWriter)Write(body []byte)(int,error){if w.status==0{w.status=http.StatusOK};return w.ResponseWriter.Write(body)}
func(w *auditResponseWriter)Unwrap()http.ResponseWriter{return w.ResponseWriter}
func(w *auditResponseWriter)statusCode()int{if w.status==0{return http.StatusOK};return w.status}

func(s *Server)auditStaffRequests(next http.Handler)http.Handler{
 return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  if s.deps.Audit==nil||!shouldAuditStaffRequest(r){next.ServeHTTP(w,r);return}
  recorder:=&auditResponseWriter{ResponseWriter:w}
  defer func(){
   var actor *int64
   if identity,ok:=middleware.StaffIdentity(r);ok{x:=identity.StaffID;actor=&x}
   action:=strings.ToLower(r.Method)+" "+strings.TrimPrefix(r.URL.Path,"/api/v1/staff/")
   method:=strings.ToUpper(r.Method)
   path:=truncateAudit(r.URL.EscapedPath(),2048)
   userAgent:=truncateAudit(r.UserAgent(),512)
   outcome:="success"
   status:=recorder.statusCode()
   switch{case status==http.StatusUnauthorized||status==http.StatusForbidden||status==http.StatusTooManyRequests:outcome="denied";case status>=400:outcome="failure"}
   sourceIP:=""
   host,_,err:=net.SplitHostPort(r.RemoteAddr);if err!=nil{host=r.RemoteAddr}
   if ip:=net.ParseIP(strings.Trim(host,"[]"));ip!=nil{sourceIP=ip.String()}
   ctx,cancel:=context.WithTimeout(context.Background(),1500*time.Millisecond);defer cancel()
   if err:=s.deps.Audit.RecordStaffAudit(ctx,actor,truncateAudit(action,256),outcome,truncateAudit(method,16),path,status,sourceIP,userAgent);err!=nil{
    slog.Default().Warn("failed to persist staff audit event","action",action,"status",status,"error",err)
   }
  }()
  next.ServeHTTP(recorder,r)
 })
}
func shouldAuditStaffRequest(r *http.Request)bool{
 if r==nil||!strings.HasPrefix(r.URL.Path,"/api/v1/staff/"){return false}
 if r.Method!=http.MethodGet&&r.Method!=http.MethodHead&&r.Method!=http.MethodOptions{return true}
 path:=r.URL.Path
 return strings.HasPrefix(path,"/api/v1/staff/admin/")||
  strings.HasPrefix(path,"/api/v1/staff/students/")||
  path=="/api/v1/staff/referral-link"||strings.HasSuffix(path,"/messages")
}
func truncateAudit(value string,max int)string{if max<1{return ""};r:=[]rune(value);if len(r)>max{return string(r[:max])};return value}
var _ = strconv.IntSize

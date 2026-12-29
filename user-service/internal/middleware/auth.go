package middleware

import (
 "context"
 "crypto/subtle"
 "errors"
 "net"
 "net/http"
 "net/url"
 "strings"
 "time"

 authclient "github.com/Quantum103/Tele_arch/user-service/internal/clients/auth"
 repo "github.com/Quantum103/Tele_arch/user-service/internal/repo"
)

type identityKey struct{}
type miniAppIdentityKey struct{}

func StaffIdentity(r *http.Request)(authclient.StaffIdentity,bool){v,ok:=r.Context().Value(identityKey{}).(authclient.StaffIdentity);return v,ok&&v.StaffID>0}
func MiniAppIdentity(r *http.Request)(authclient.MiniAppIdentity,bool){v,ok:=r.Context().Value(miniAppIdentityKey{}).(authclient.MiniAppIdentity);return v,ok&&v.TelegramID>0}
func HasRole(i authclient.StaffIdentity,role string)bool{for _,v:=range i.Roles{if v==role{return true}};return false}

func StaffSession(client *authclient.Client,next http.Handler,trusted ...*net.IPNet)http.Handler{
 return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  noStore(w)
  cookie,err:=r.Cookie("staff_session")
  if err!=nil||cookie.Value==""{jsonError(w,http.StatusUnauthorized,"unauthorized");return}
  identity,err:=client.ValidateStaff(r.Context(),cookie.Value)
  if errors.Is(err,authclient.ErrUnauthorized){jsonError(w,http.StatusUnauthorized,"unauthorized");return}
  if err!=nil{jsonError(w,http.StatusServiceUnavailable,"auth_service_unavailable");return}
  if identity.MustChangePassword&&r.URL.Path!="/api/v1/staff/auth/password"{jsonError(w,http.StatusForbidden,"password_change_required");return}
  if unsafe(r.Method)||isWebSocketUpgrade(r){
   if !sameOrigin(r,trusted){jsonError(w,http.StatusForbidden,"origin_not_allowed");return}
   if unsafe(r.Method)&&!csrfMatches(r){jsonError(w,http.StatusForbidden,"csrf_token_invalid");return}
  }
  ctx:=context.WithValue(r.Context(),identityKey{},identity)
  ctx=repo.WithActorRLS(ctx,identity.StaffID,identity.AuthorizationRevision,cookie.Value)
  next.ServeHTTP(w,r.WithContext(ctx))
 })
}
func MiniAppSession(client *authclient.Client,next http.Handler,trusted ...*net.IPNet)http.Handler{
 return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  noStore(w)
  cookie,err:=r.Cookie("miniapp_session")
  if err!=nil||cookie.Value==""{jsonError(w,http.StatusUnauthorized,"telegram_auth_invalid");return}
  identity,err:=client.ValidateMiniApp(r.Context(),cookie.Value,r.Header.Get("X-Telegram-Init-Data"))
  if errors.Is(err,authclient.ErrUnauthorized){jsonError(w,http.StatusUnauthorized,"telegram_auth_invalid");return}
  if err!=nil{jsonError(w,http.StatusServiceUnavailable,"auth_service_unavailable");return}
  if (unsafe(r.Method)||isWebSocketUpgrade(r))&&!sameOrigin(r,trusted){jsonError(w,http.StatusForbidden,"origin_not_allowed");return}
  ctx:=context.WithValue(r.Context(),miniAppIdentityKey{},identity)
  next.ServeHTTP(w,r.WithContext(ctx))
 })
}
func unsafe(method string)bool{return method!=http.MethodGet&&method!=http.MethodHead&&method!=http.MethodOptions}
func sameOrigin(r *http.Request,trusted []*net.IPNet)bool{
 values:=r.Header.Values("Origin");if len(values)!=1{return false}
 raw:=values[0];if raw==""||strings.TrimSpace(raw)!=raw||strings.ContainsAny(raw,"?#"){return false}
 u,err:=url.Parse(raw)
 if err!=nil||u.Scheme==""||u.Host==""||u.User!=nil||u.Path!=""||u.RawQuery!=""||u.Fragment!=""{return false}
 scheme:="http"
 if r.TLS!=nil{scheme="https"}else if isTrustedProxy(r.RemoteAddr,trusted){
  forwarded:=r.Header.Values("X-Forwarded-Proto");if len(forwarded)!=1{return false}
  switch strings.ToLower(strings.TrimSpace(forwarded[0])){case "http":scheme="http";case "https":scheme="https";default:return false}
 }
 return strings.EqualFold(u.Scheme,scheme)&&strings.EqualFold(u.Host,r.Host)
}
func isTrustedProxy(remote string,networks []*net.IPNet)bool{
 host,_,err:=net.SplitHostPort(remote);if err!=nil{host=remote}
 ip:=net.ParseIP(strings.Trim(host,"[]"));if ip==nil{return false}
 for _,network:=range networks{if network!=nil&&network.Contains(ip){return true}}
 return false
}
func csrfMatches(r *http.Request)bool{
 header:=r.Header.Get("X-CSRF-Token");if header==""||len(header)>128{return false}
 for _,cookie:=range r.Cookies(){if cookie.Name=="staff_csrf"&&len(cookie.Value)==len(header)&&subtle.ConstantTimeCompare([]byte(cookie.Value),[]byte(header))==1{return true}}
 return false
}
func noStore(w http.ResponseWriter){w.Header().Set("Cache-Control","no-store");w.Header().Set("Pragma","no-cache")}
func jsonError(w http.ResponseWriter,status int,code string){w.Header().Set("Content-Type","application/json; charset=utf-8");w.WriteHeader(status);_,_=w.Write([]byte("{\"error\":\""+code+"\"}\n"))}
func WithRequestTimeout(d time.Duration,next http.Handler)http.Handler{return http.TimeoutHandler(next,d,"")}

func isWebSocketUpgrade(r *http.Request)bool{
 return r!=nil&&strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")),"websocket")&&strings.Contains(strings.ToLower(r.Header.Get("Connection")),"upgrade")
}

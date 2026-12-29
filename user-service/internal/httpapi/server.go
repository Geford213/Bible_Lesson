package httpapi

import (
 "context"
 "encoding/json"
 "errors"
 "fmt"
 "io"
 "log/slog"
 "net/http"
 "net"
 "mime"
 "strconv"
 "strings"
 "sync"
 "time"

 "github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
 authclient "github.com/Quantum103/Tele_arch/user-service/internal/clients/auth"
 lessonsclient "github.com/Quantum103/Tele_arch/user-service/internal/clients/lessons"
 "github.com/Quantum103/Tele_arch/user-service/internal/middleware"
 models "github.com/Quantum103/Tele_arch/user-service/internal/models"
 "github.com/Quantum103/Tele_arch/user-service/internal/service"
 "github.com/coder/websocket"
)

type NotificationEvents interface {
 EnqueueStudentLessonCompleted(context.Context,int64,int64)error
 ClaimDueStaffEventNotification(context.Context,time.Duration)(models.StaffEventNotification,error)
 AuthorizeStaffEventNotification(context.Context,int64,int)(models.StaffNotificationAuthorization,error)
 MarkStaffEventNotificationSent(context.Context,int64,...int)error
 DeferStaffEventNotification(context.Context,int64,time.Time,...int)error
 ScheduleStaffEventNotificationRetry(context.Context,int64,string,time.Duration,...int)error
 MarkStaffEventNotificationFailed(context.Context,int64,string,...int)error
 MarkStaffEventNotificationCancelled(context.Context,int64,...int)error
}
type ConversationDeliveries interface {
 ClaimDueDelivery(context.Context,time.Duration,...string)(models.ConversationDelivery,error)
 AuthorizeDelivery(context.Context,int64,int)(models.DeliveryAuthorization,error)
 AuthorizeStudentDelivery(context.Context,int64,int)(models.DeliveryAuthorization,error)
 MarkDeliverySent(context.Context,int64,...int)error
 DeferDelivery(context.Context,int64,time.Time,...int)error
 ScheduleDeliveryRetry(context.Context,int64,string,time.Duration,...int)error
 MarkDeliveryFailed(context.Context,int64,string,...int)error
 MarkDeliveryCancelled(context.Context,int64,...int)error
}
type TelegramUpdateReceipts interface {
 ClaimUpdate(context.Context,string,int64)(string,bool,bool,error)
 MarkUpdateProcessed(context.Context,string,int64,string)error
 ReleaseUpdateClaim(context.Context,string,int64,string)error
}

type Dependencies struct {
 Auth *authclient.Client
 Lessons *lessonsclient.Client
 Students *service.StudentService
 Management *service.StaffManagementService
 Conversations *service.ConversationService
 Referrals *service.StaffReferralService
 StaffTelegram *service.StaffTelegramService
 NotificationEvents NotificationEvents
 ConversationDeliveries ConversationDeliveries
 TelegramUpdateReceipts TelegramUpdateReceipts
 InternalServiceTokens map[string]string
 Audit StaffAuditRecorder
 CookieSecure bool
 BotUsername string
 TrustedProxyCIDRs []*net.IPNet
 ReadyCheck func(context.Context) error
}
type Server struct {
 deps Dependencies
 mux *http.ServeMux
 limiter *localLimiter
 webSocketMu sync.Mutex
 webSockets map[*websocket.Conn]struct{}
 webSocketsClosing bool
}

func (s *Server) staffSession(next http.Handler) http.Handler {
	return middleware.StaffSession(s.deps.Auth, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identity, ok := middleware.StaffIdentity(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if s.deps.Management == nil {
			writeError(w, http.StatusServiceUnavailable, "staff_authorization_unavailable")
			return
		}
		if err := s.deps.Management.SyncStaffActorProjection(r.Context(), identity); err != nil {
			mapError(w, err)
			return
		}
		next.ServeHTTP(w, r)
	}), s.deps.TrustedProxyCIDRs...)
}

func New(d Dependencies) http.Handler {
 handler, _ := NewWithShutdown(d)
 return handler
}

// NewWithShutdown returns a callback for closing upgraded WebSocket connections.
// net/http.Server.Shutdown does not manage connections hijacked by handlers.
func NewWithShutdown(d Dependencies) (http.Handler, func() error) {
 s:=&Server{
  deps:d,mux:http.NewServeMux(),limiter:newLocalLimiter(100,time.Minute),
  webSockets:make(map[*websocket.Conn]struct{}),
 }
 s.routes()
 return securityHeaders(s.mux), s.closeWebSocketConnections
}

func (s *Server) registerWebSocket(conn *websocket.Conn) func() {
 s.webSocketMu.Lock()
 if s.webSocketsClosing {
  s.webSocketMu.Unlock()
  if err:=conn.CloseNow();err!=nil{slog.Warn("close WebSocket accepted during shutdown", "error", err)}
  return func() {}
 }
 s.webSockets[conn] = struct{}{}
 s.webSocketMu.Unlock()
 return func() {
  s.webSocketMu.Lock()
  delete(s.webSockets, conn)
  s.webSocketMu.Unlock()
 }
}

func (s *Server) closeWebSocketConnections() error {
 s.webSocketMu.Lock()
 s.webSocketsClosing = true
 connections := make([]*websocket.Conn, 0, len(s.webSockets))
 for conn := range s.webSockets {
  connections = append(connections, conn)
 }
 clear(s.webSockets)
 s.webSocketMu.Unlock()

 var closeErrors []error
 for _, conn := range connections {
  if err := conn.CloseNow(); err != nil {
   closeErrors = append(closeErrors, fmt.Errorf("close upgraded WebSocket connection: %w", err))
  }
 }
 return errors.Join(closeErrors...)
}
func(s *Server)routes(){
 s.mux.HandleFunc("GET /health/live",func(w http.ResponseWriter,r *http.Request){w.WriteHeader(http.StatusNoContent)})
 s.mux.HandleFunc("GET /health/ready",s.ready)

 mini:=http.NewServeMux()
 mini.HandleFunc("POST /api/v1/miniapp/registration",s.miniRegister)
 mini.HandleFunc("GET /api/v1/miniapp/privacy",s.miniPrivacyExport)
 mini.HandleFunc("GET /api/v1/miniapp/privacy/export",s.miniPrivacyExport)
 mini.HandleFunc("DELETE /api/v1/miniapp/privacy",s.miniPrivacyDelete)
 mini.HandleFunc("DELETE /api/v1/miniapp/privacy/data",s.miniPrivacyDelete)
 mini.HandleFunc("GET /api/v1/miniapp/conversation",s.miniConversationGet)
 mini.HandleFunc("GET /api/v1/miniapp/conversation/unread",s.miniConversationUnread)
 mini.HandleFunc("GET /api/v1/miniapp/conversation/messages",s.miniConversationMessages)
 mini.HandleFunc("POST /api/v1/miniapp/conversation/messages",s.miniConversationSend)
 mini.HandleFunc("POST /api/v1/miniapp/conversation/read",s.miniConversationRead)
 s.mux.Handle("/api/v1/miniapp/",middleware.MiniAppSession(s.deps.Auth,s.limit(40,time.Minute,mini)))

 admin:=http.NewServeMux()
 admin.HandleFunc("GET /api/v1/staff/admin/students",s.staffAdminStudents)
 admin.HandleFunc("GET /api/v1/staff/admin/audit-events",s.staffAuditEvents)
 admin.HandleFunc("PUT /api/v1/staff/admin/students/{studentID}/curator",s.staffAdminAssignCurator)
 admin.HandleFunc("DELETE /api/v1/staff/admin/students/{studentID}/curator",s.staffAdminEndCurator)
 admin.HandleFunc("POST /api/v1/staff/admin/staff/{staffID}/roles",s.staffAssignRole)
 admin.HandleFunc("DELETE /api/v1/staff/admin/staff/{staffID}/roles/{roleCode}",s.staffRevokeRole)
 // Auth owns credentials, MFA challenges, and staff account lifecycle. The
 // current Auth contract does not expose those operations, so fail closed.
 admin.HandleFunc("GET /api/v1/staff/admin/staff",s.staffListAccounts)
 admin.HandleFunc("POST /api/v1/staff/admin/staff",s.staffCreateAccount)
 admin.HandleFunc("PATCH /api/v1/staff/admin/staff/{staffID}/status",s.staffSetAccountStatus)
 admin.HandleFunc("POST /api/v1/staff/admin/staff/{staffID}/reset-password",s.staffResetPassword)
 admin.HandleFunc("POST /api/v1/staff/admin/staff/{staffID}/reset-mfa",s.staffResetMFA)
 s.mux.Handle("/api/v1/staff/admin/",s.staffSession(s.limit(30,time.Minute,s.auditStaffRequests(requireRoles(admin,"administrator")))))

 studentStaff:=http.NewServeMux()
 studentStaff.HandleFunc("GET /api/v1/staff/students",s.staffStudentsList)
 studentStaff.HandleFunc("POST /api/v1/staff/students/{studentID}/conversation",s.staffEnsureConversation)
 studentStaff.HandleFunc("PUT /api/v1/staff/students/{studentID}/label",s.staffSetStudentLabel)
 s.mux.Handle("/api/v1/staff/students",s.staffSession(s.limit(90,time.Minute,s.auditStaffRequests(requireRoles(studentStaff,"curator","administrator")))))
 s.mux.Handle("/api/v1/staff/students/",s.staffSession(s.limit(90,time.Minute,s.auditStaffRequests(requireRoles(studentStaff,"curator","administrator")))))

 conversations:=http.NewServeMux()
 conversations.HandleFunc("GET /api/v1/staff/conversations",s.staffConversationsList)
 conversations.HandleFunc("GET /api/v1/staff/conversations/unread",s.staffConversationsUnread)
 conversations.HandleFunc("GET /api/v1/staff/conversations/events",s.staffConversationEvents)
 conversations.HandleFunc("GET /api/v1/staff/conversations/{conversationID}/messages",s.staffConversationMessages)
 conversations.HandleFunc("POST /api/v1/staff/conversations/{conversationID}/messages",s.staffConversationSend)
 conversations.HandleFunc("POST /api/v1/staff/conversations/{conversationID}/read",s.staffConversationRead)
 s.mux.Handle("/api/v1/staff/conversations",s.staffSession(s.limit(120,time.Minute,s.auditStaffRequests(requireRoles(conversations,"curator","administrator")))))
 s.mux.Handle("/api/v1/staff/conversations/",s.staffSession(s.limit(120,time.Minute,s.auditStaffRequests(requireRoles(conversations,"curator","administrator")))))

 referral:=http.NewServeMux()
 referral.HandleFunc("GET /api/v1/staff/referral-link",s.staffReferralGet)
 referral.HandleFunc("POST /api/v1/staff/referral-link",s.staffReferralCreate)
 referral.HandleFunc("POST /api/v1/staff/referral-link/lesson",s.staffCreateLessonReferralLink)
 s.mux.Handle("/api/v1/staff/referral-link",s.staffSession(s.limit(30,time.Minute,s.auditStaffRequests(requireRoles(referral,"curator","administrator")))))
 s.mux.Handle("/api/v1/staff/referral-link/",s.staffSession(s.limit(30,time.Minute,s.auditStaffRequests(requireRoles(referral,"curator","administrator")))))

 telegram:=http.NewServeMux()
 telegram.HandleFunc("GET /api/v1/staff/telegram/status",s.staffTelegramStatus)
 telegram.HandleFunc("GET /api/v1/staff/telegram/notifications",s.staffTelegramNotifications)
 telegram.HandleFunc("GET /api/v1/staff/telegram/preferences",s.staffTelegramPreferences)
 telegram.HandleFunc("PUT /api/v1/staff/telegram/preferences",s.staffTelegramPreferences)
 telegram.HandleFunc("POST /api/v1/staff/telegram/link-token",s.staffTelegramLinkToken)
 s.mux.Handle("/api/v1/staff/telegram/",s.staffSession(s.limit(60,time.Minute,s.auditStaffRequests(requireRoles(telegram,"curator","administrator")))))

 internal:=http.NewServeMux()
 internal.HandleFunc("GET /internal/v1/users/students/telegram/{telegramID}",s.internalStudentByTelegram)
 internal.HandleFunc("GET /internal/v1/users/students/by-telegram-id/{telegramID}",s.internalStudentByTelegram)
 internal.HandleFunc("POST /internal/v1/users/students/ensure",s.internalStudentEnsure)
 internal.HandleFunc("GET /internal/v1/users/students/{studentID}",s.internalStudentByID)
 internal.HandleFunc("POST /internal/v1/users/students/{studentID}/curator/ensure",s.internalStudentEnsureCurator)
 internal.HandleFunc("GET /internal/v1/users/students/{studentID}/profile",s.internalStudentProfile)
 internal.HandleFunc("GET /internal/v1/users/students/{studentID}/learning-context",s.internalStudentLearningContext)
 internal.HandleFunc("POST /internal/v1/users/students/{studentID}/curator-assignment/ensure",s.internalStudentEnsureCuratorAssignment)
 internal.HandleFunc("PATCH /internal/v1/users/students/{studentID}/interaction-mode",s.internalStudentInteractionMode)
 internal.HandleFunc("GET /internal/v1/users/students/{studentID}/interaction-mode",s.internalStudentInteractionMode)
 internal.HandleFunc("GET /internal/v1/users/students/{studentID}/course-mode-policy",s.internalStudentCourseModePolicy)
 internal.HandleFunc("GET /internal/v1/users/students/{studentID}/curator-assignment",s.internalStudentCuratorAssignment)
 internal.HandleFunc("POST /internal/v1/users/students/{studentID}/conversations/{conversationID}/read",s.internalStudentConversationRead)
 internal.HandleFunc("GET /internal/v1/users/students/{studentID}/cabinet",s.internalStudentCabinet)
 internal.HandleFunc("GET /internal/v1/users/curators/{staffID}/students",s.internalCuratorStudents)
 internal.HandleFunc("POST /internal/v1/users/curators/{staffID}/students/{studentID}/learning-access/validate",s.internalCuratorAccessValidate)
 internal.HandleFunc("POST /internal/v1/users/curators/{staffID}/students/{studentID}/review-access/validate",s.internalCuratorAccessValidate)
 internal.HandleFunc("POST /internal/v1/users/students/{studentID}/conversations/curator-review",s.internalCuratorReviewFeedback)
 internal.HandleFunc("POST /internal/v1/users/students/referrals/redeem",s.internalReferralRedeem)
 internal.HandleFunc("POST /internal/v1/users/students/referrals/lesson-redeem",s.internalLessonReferralRedeem)
 internal.HandleFunc("GET /internal/v1/users/staff/telegram/{telegramID}",s.internalStaffByTelegram)
 internal.HandleFunc("POST /internal/v1/users/staff/telegram/bind",s.internalStaffTelegramBind)
 internal.HandleFunc("GET /internal/v1/users/staff/{staffID}/notifications/preferences",s.internalStaffPreferences)
 internal.HandleFunc("PUT /internal/v1/users/staff/{staffID}/notifications/preferences",s.internalStaffPreferences)
 internal.HandleFunc("GET /internal/v1/users/staff/{staffID}/notifications",s.internalStaffNotifications)
 internal.HandleFunc("GET /internal/v1/users/staff/{staffID}/dashboard/identity-statistics",s.internalDashboardIdentityStatistics)
 internal.HandleFunc("GET /internal/v1/users/staff/{staffID}/notifications/unread-reminder-interval",s.internalStaffUnreadReminderInterval)
 internal.HandleFunc("PUT /internal/v1/users/staff/{staffID}/notifications/unread-reminder-interval",s.internalStaffUnreadReminderInterval)
 internal.HandleFunc("POST /internal/v1/users/staff/{staffID}/notifications/restore",s.internalStaffNotificationsRestore)
 internal.HandleFunc("POST /internal/v1/users/telegram/update-receipts/claim",s.internalTelegramUpdateClaim)
 internal.HandleFunc("POST /internal/v1/users/telegram/update-receipts/complete",s.internalTelegramUpdateComplete)
 internal.HandleFunc("POST /internal/v1/users/telegram/update-receipts/release",s.internalTelegramUpdateRelease)
 internal.HandleFunc("POST /internal/v1/users/notifications/lesson-completed",s.internalNotifyLessonCompleted)
 internal.HandleFunc("POST /internal/v1/users/staff/event-notifications/claim",s.internalEventOutboxClaim)
 internal.HandleFunc("POST /internal/v1/users/staff/event-notifications/{eventID}/authorize",s.internalEventAuthorize)
 internal.HandleFunc("POST /internal/v1/users/staff/event-notifications/{eventID}/complete",s.internalEventComplete)
 internal.HandleFunc("POST /internal/v1/users/staff/event-notifications/{eventID}/fail",s.internalEventFail)
 internal.HandleFunc("POST /internal/v1/users/conversation-deliveries/student/claim",s.internalStudentDeliveryClaim)
 internal.HandleFunc("POST /internal/v1/users/conversation-deliveries/student/{deliveryID}/authorize",s.internalStudentDeliveryAuthorize)
 internal.HandleFunc("POST /internal/v1/users/conversation-deliveries/student/{deliveryID}/sent",s.internalStudentDeliverySent)
 internal.HandleFunc("POST /internal/v1/users/conversation-deliveries/student/{deliveryID}/retry",s.internalStudentDeliveryRetry)
 internal.HandleFunc("POST /internal/v1/users/conversation-deliveries/student/{deliveryID}/failed",s.internalStudentDeliveryFailed)
 internal.HandleFunc("POST /internal/v1/users/conversation-deliveries/student/{deliveryID}/cancelled",s.internalStudentDeliveryCancelled)
 internal.HandleFunc("POST /internal/v1/users/conversation-deliveries/student/{deliveryID}/defer",s.internalStudentDeliveryDefer)
 internal.HandleFunc("POST /internal/v1/users/conversations/delivery-outbox/claim",s.internalConversationDeliveryClaim)
 internal.HandleFunc("POST /internal/v1/users/conversations/delivery-outbox/{deliveryID}/authorize",s.internalConversationDeliveryAuthorize)
 internal.HandleFunc("POST /internal/v1/users/conversations/delivery-outbox/{deliveryID}/complete",s.internalConversationDeliveryComplete)
 internal.HandleFunc("POST /internal/v1/users/conversations/delivery-outbox/{deliveryID}/fail",s.internalConversationDeliveryFail)
 internal.HandleFunc("GET /internal/v1/users/students/{studentID}/conversation",s.internalConversationGet)
 internal.HandleFunc("GET /internal/v1/users/students/{studentID}/conversation/messages",s.internalConversationMessages)
 internal.HandleFunc("POST /internal/v1/users/students/{studentID}/conversation/messages",s.internalConversationStudentSend)
 internal.HandleFunc("POST /internal/v1/users/conversations/{conversationID}/staff-messages",s.internalConversationStaffSend)
 internal.HandleFunc("POST /internal/v1/users/conversations/{conversationID}/read",s.internalConversationMarkRead)
 s.mux.Handle("/internal/v1/users/",servicehttp.RequireInternalServiceTokenRoutes(s.deps.InternalServiceTokens, userServiceInternalRoutes(), internal))
}

func securityHeaders(next http.Handler)http.Handler{return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){w.Header().Set("X-Content-Type-Options","nosniff");w.Header().Set("Referrer-Policy","same-origin");w.Header().Set("Cache-Control","no-store");next.ServeHTTP(w,r)})}
func requireRoles(next http.Handler,roles ...string)http.Handler{return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){identity,ok:=middleware.StaffIdentity(r);if !ok{writeError(w,http.StatusUnauthorized,"unauthorized");return};for _,role:=range roles{if middleware.HasRole(identity,role){next.ServeHTTP(w,r);return}};writeError(w,http.StatusForbidden,"insufficient_permissions")})}
func(s *Server)limit(max int,period time.Duration,next http.Handler)http.Handler{return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){key:=r.RemoteAddr;if id,ok:=middleware.StaffIdentity(r);ok{key=fmt.Sprintf("staff:%d",id.StaffID)}else if id,ok:=middleware.MiniAppIdentity(r);ok{key=fmt.Sprintf("miniapp:%d",id.TelegramID)};if !s.limiter.Allow(key,max,period){writeError(w,http.StatusTooManyRequests,"rate_limited");return};next.ServeHTTP(w,r)})}
func writeJSON(w http.ResponseWriter,status int,v any){w.Header().Set("Content-Type","application/json; charset=utf-8");w.WriteHeader(status);_ = json.NewEncoder(w).Encode(v)}
func writeError(w http.ResponseWriter,status int,code string){writeJSON(w,status,map[string]string{"error":code})}
func decodeJSON(w http.ResponseWriter,r *http.Request,dst any,max int64)error{defer r.Body.Close();media,_,e:=mime.ParseMediaType(r.Header.Get("Content-Type"));if e!=nil||media!="application/json"{return fmt.Errorf("content_type_must_be_json")};dec:=json.NewDecoder(http.MaxBytesReader(w,r.Body,max));dec.DisallowUnknownFields();if e=dec.Decode(dst);e!=nil{return e};var extra any;if e=dec.Decode(&extra);!errors.Is(e,io.EOF){return fmt.Errorf("invalid_json_body")};return nil}
func decodeJSONRequest(w http.ResponseWriter,r *http.Request,dst any,max int64)bool{
 err:=decodeJSON(w,r,dst,max)
 if err==nil{return true}
 var tooLarge *http.MaxBytesError
 if errors.As(err,&tooLarge){writeError(w,http.StatusRequestEntityTooLarge,"request_too_large");return false}
 if err.Error()=="content_type_must_be_json"{writeError(w,http.StatusUnsupportedMediaType,"content_type_must_be_json");return false}
 writeError(w,http.StatusBadRequest,"invalid_request")
 return false
}
func idParam(r *http.Request,name string)(int64,error){v,e:=strconv.ParseInt(r.PathValue(name),10,64);if e!=nil||v<=0{return 0,fmt.Errorf("invalid id")};return v,nil}
func queryID(r *http.Request,name string)(int64,error){raw:=r.URL.Query().Get(name);if raw==""{return 0,nil};v,e:=strconv.ParseInt(raw,10,64);if e!=nil||v<0{return 0,fmt.Errorf("invalid query id")};return v,nil}
func mapError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, authclient.ErrUnauthorized):
		writeError(w, http.StatusUnauthorized, "unauthorized")
	case errors.Is(err, authclient.ErrForbidden):
		writeError(w, http.StatusForbidden, "insufficient_permissions")
	case errors.Is(err, authclient.ErrNotFound), errors.Is(err, models.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found")
	case errors.Is(err, authclient.ErrInvalidInput), errors.Is(err, models.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "invalid_request")
	case errors.Is(err, authclient.ErrAuthorizationRevisionConflict),
		errors.Is(err, authclient.ErrConflict), errors.Is(err, models.ErrNoCurator),
		errors.Is(err, models.ErrConflict), errors.Is(err, models.ErrActiveCourse),
		errors.Is(err, models.ErrLegacyProgress), errors.Is(err, models.ErrInvalidState):
		writeError(w, http.StatusConflict, "invalid_state")
	case errors.Is(err, authclient.ErrUnavailable), errors.Is(err, models.ErrServiceUnavailable):
		writeError(w, http.StatusServiceUnavailable, "service_dependency_unavailable")
	case errors.Is(err, models.ErrRateLimited):
		writeError(w, http.StatusTooManyRequests, "rate_limited")
	default:
		writeError(w, http.StatusInternalServerError, "internal_error")
	}
}
func staffID(r *http.Request)(int64,error){identity,ok:=middleware.StaffIdentity(r);if !ok{return 0,fmt.Errorf("unauthorized")};return identity.StaffID,nil}
func miniIdentity(r *http.Request)(authclient.MiniAppIdentity,error){v,ok:=middleware.MiniAppIdentity(r);if !ok{return authclient.MiniAppIdentity{},fmt.Errorf("unauthorized")};return v,nil}
func clearMiniAppCookie(w http.ResponseWriter,secure bool){http.SetCookie(w,&http.Cookie{Name:"miniapp_session",Value:"",Path:"/api/v1/miniapp/",MaxAge:-1,HttpOnly:true,Secure:secure,SameSite:http.SameSiteLaxMode})}
func (s *Server)ensureConfigured(w http.ResponseWriter,ok bool){if !ok{writeError(w,http.StatusServiceUnavailable,"service_dependency_unavailable")}}

type localLimiter struct{mu sync.Mutex;entries map[string]bucket;max int;period time.Duration}
type bucket struct{count int;reset time.Time}
func newLocalLimiter(max int,period time.Duration)*localLimiter{return &localLimiter{entries:map[string]bucket{},max:max,period:period}}
func(l *localLimiter)Allow(key string,max int,period time.Duration)bool{l.mu.Lock();defer l.mu.Unlock();now:=time.Now();b:=l.entries[key];if b.reset.Before(now){b=bucket{reset:now.Add(period)}};b.count++;l.entries[key]=b;if len(l.entries)>10000{for k,v:=range l.entries{if v.reset.Before(now){delete(l.entries,k)}}};return b.count<=max}


func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	if s.deps.ReadyCheck == nil {
		writeError(w, http.StatusServiceUnavailable, "readiness_check_not_configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := s.deps.ReadyCheck(ctx); err != nil {
		writeError(w, http.StatusServiceUnavailable, "dependencies_not_ready")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

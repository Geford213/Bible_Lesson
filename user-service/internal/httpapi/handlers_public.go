package httpapi

import (
 "context"
 "encoding/hex"
 "encoding/json"
 "log/slog"
 "errors"
 "net/http"
 "net/url"
 "strconv"
 "strings"
 "time"

 models "github.com/Quantum103/Tele_arch/user-service/internal/models"
 "github.com/Quantum103/Tele_arch/user-service/internal/middleware"
 "github.com/coder/websocket"
)


type miniConversationInfo struct { ID int64 `json:"id"`; Status string `json:"status"` }
type miniConversationMessage struct {
 ID int64 `json:"id"`
 SenderType string `json:"sender_type"`
 MessageType string `json:"message_type"`
 BodyText *string `json:"body_text,omitempty"`
 CreatedAt time.Time `json:"created_at"`
}
type miniConversationResponse struct {
 Conversation miniConversationInfo `json:"conversation"`
 Messages []miniConversationMessage `json:"messages"`
 HasMore bool `json:"has_more"`
 UnreadCount int64 `json:"unread_count"`
}
type miniConversationMessagesResponse struct {
 Messages []miniConversationMessage `json:"messages"`
 HasMore bool `json:"has_more"`
}
func miniConversationMessagesFromDomain(messages []models.ConversationMessage)[]miniConversationMessage{
 out:=make([]miniConversationMessage,0,len(messages));for _,m:=range messages{out=append(out,miniConversationMessageFromDomain(m))};return out
}
func miniConversationMessageFromDomain(m models.ConversationMessage)miniConversationMessage{
 return miniConversationMessage{ID:m.ID,SenderType:m.SenderType,MessageType:m.MessageType,BodyText:m.BodyText,CreatedAt:m.CreatedAt}
}

func(s *Server)miniRegister(w http.ResponseWriter,r *http.Request){
 if s.deps.Students==nil{writeError(w,http.StatusServiceUnavailable,"student_service_unavailable");return}
 identity,err:=miniIdentity(r);if err!=nil{writeError(w,http.StatusUnauthorized,"telegram_auth_invalid");return}
 display:=strings.TrimSpace(strings.Join([]string{identity.FirstName,identity.LastName}," "));if display==""{display="Ученик"}
 student,err:=s.deps.Students.EnsureByTelegramID(r.Context(),models.EnsureStudentParams{TelegramID:identity.TelegramID,DisplayName:display,TelegramUsername:optional(identity.Username)})
 if err!=nil{mapError(w,err);return}
 if err=s.deps.Students.EnsureCuratorAssigned(r.Context(),student.ID);err!=nil&&!errors.Is(err,models.ErrNoCurator){mapError(w,err);return}
 w.WriteHeader(http.StatusNoContent)
}
func optional(v string)*string{v=strings.TrimSpace(v);if v==""{return nil};return &v}

func(s *Server)miniStudent(w http.ResponseWriter,r *http.Request,allowInactive bool)(models.Student,bool){
 identity,err:=miniIdentity(r);if err!=nil{writeError(w,http.StatusUnauthorized,"telegram_auth_invalid");return models.Student{},false}
 student,err:=s.deps.Students.GetByTelegramID(r.Context(),identity.TelegramID);if err!=nil{mapError(w,err);return models.Student{},false}
 if student.ID<=0||student.TelegramID!=identity.TelegramID||(!allowInactive&&student.AccountStatus!="active"){writeError(w,http.StatusForbidden,"invalid_state");return models.Student{},false}
 return student,true
}
func(s *Server)miniPrivacyExport(w http.ResponseWriter,r *http.Request){
 if s.deps.Students==nil||s.deps.Lessons==nil{writeError(w,http.StatusServiceUnavailable,"personal_data_unavailable");return}
 student,ok:=s.miniStudent(w,r,true);if !ok{return}
 userData,err:=s.deps.Students.ExportPersonalData(r.Context(),student.ID);if err!=nil{mapError(w,err);return}
 learningData,err:=s.deps.Lessons.Export(r.Context(),student.ID);if err!=nil{writeError(w,http.StatusServiceUnavailable,"personal_data_unavailable");return}
 var combined map[string]json.RawMessage
 if err=json.Unmarshal(userData,&combined);err!=nil{writeError(w,http.StatusInternalServerError,"personal_data_unavailable");return}
 var learning map[string]json.RawMessage
 if err=json.Unmarshal(learningData,&learning);err!=nil{writeError(w,http.StatusServiceUnavailable,"personal_data_unavailable");return}
 for k,v:=range learning{combined[k]=v}
 payload,err:=json.Marshal(combined);if err!=nil{writeError(w,http.StatusInternalServerError,"personal_data_unavailable");return}
 w.Header().Set("Content-Type","application/json; charset=utf-8");w.Header().Set("Content-Disposition","attachment; filename=\"bible-lesson-personal-data.json\"");w.WriteHeader(http.StatusOK);_,_=w.Write(payload)
}
func(s *Server)miniPrivacyDelete(w http.ResponseWriter,r *http.Request){
 if s.deps.Students==nil||s.deps.Lessons==nil||s.deps.Auth==nil{writeError(w,http.StatusServiceUnavailable,"personal_data_unavailable");return}
 student,ok:=s.miniStudent(w,r,true);if !ok{return}
 var body struct{Confirmation string `json:"confirmation"`}
 if !decodeJSONRequest(w,r,&body,4<<10){return}
 if strings.TrimSpace(body.Confirmation)!="DELETE"{writeError(w,http.StatusBadRequest,"confirmation_required");return}
 if err:=s.deps.Auth.RevokeMiniAppSessions(r.Context(),student.TelegramID);err!=nil{writeError(w,http.StatusServiceUnavailable,"personal_data_unavailable");return}
 if err:=s.deps.Lessons.Delete(r.Context(),student.ID);err!=nil{writeError(w,http.StatusServiceUnavailable,"personal_data_unavailable");return}
  if err:=s.deps.Students.DeletePersonalData(r.Context(),student.ID);err!=nil{mapError(w,err);return}
 clearMiniAppCookie(w,s.deps.CookieSecure);w.WriteHeader(http.StatusNoContent)
}
func(s *Server)miniConversationGet(w http.ResponseWriter,r *http.Request){
 student,ok:=s.miniStudent(w,r,false);if !ok{return};if s.deps.Conversations==nil{writeError(w,http.StatusServiceUnavailable,"conversation_unavailable");return}
 conv,err:=s.deps.Conversations.GetForStudent(r.Context(),student.ID);if errors.Is(err,models.ErrNotFound){conv=models.Conversation{StudentID:student.ID,Status:"not_created"}}else if err!=nil{mapError(w,err);return}
 messages:=make([]models.ConversationMessage,0);if conv.ID>0{messages,err=s.deps.Conversations.ListMessagesForStudent(r.Context(),student.ID,conv.ID,0,51);if err!=nil{mapError(w,err);return}}
 more:=len(messages)>50;if more{messages=messages[:50]};unread,err:=s.deps.Conversations.UnreadCountForStudent(r.Context(),student.ID);if err!=nil{mapError(w,err);return}
 writeJSON(w,http.StatusOK,miniConversationResponse{Conversation:miniConversationInfo{ID:conv.ID,Status:conv.Status},Messages:miniConversationMessagesFromDomain(messages),HasMore:more,UnreadCount:unread})
}
func(s *Server)miniConversationUnread(w http.ResponseWriter,r *http.Request){student,ok:=s.miniStudent(w,r,false);if !ok{return};n,err:=s.deps.Conversations.UnreadCountForStudent(r.Context(),student.ID);if err!=nil{mapError(w,err);return};writeJSON(w,http.StatusOK,map[string]int64{"unread_count":n})}
func(s *Server)miniConversationMessages(w http.ResponseWriter,r *http.Request){
 student,ok:=s.miniStudent(w,r,false);if !ok{return};before,err:=queryID(r,"before_message_id");if err!=nil||before==0{writeError(w,http.StatusBadRequest,"invalid_before_message_id");return}
 conv,err:=s.deps.Conversations.GetForStudent(r.Context(),student.ID);if errors.Is(err,models.ErrNotFound){writeJSON(w,http.StatusOK,map[string]any{"messages":[]models.ConversationMessage{},"has_more":false});return};if err!=nil{mapError(w,err);return}
 messages,err:=s.deps.Conversations.ListMessagesForStudent(r.Context(),student.ID,conv.ID,before,51);if err!=nil{mapError(w,err);return};more:=len(messages)>50;if more{messages=messages[:50]};if messages==nil{messages=[]models.ConversationMessage{}}
 writeJSON(w,http.StatusOK,miniConversationMessagesResponse{Messages:miniConversationMessagesFromDomain(messages),HasMore:more})
}
func(s *Server)miniConversationRead(w http.ResponseWriter,r *http.Request){student,ok:=s.miniStudent(w,r,false);if !ok{return};conv,err:=s.deps.Conversations.GetOrCreateForStudent(r.Context(),student.ID);if err!=nil{mapError(w,err);return};if _,err=s.deps.Conversations.MarkReadForStudent(r.Context(),student.ID,conv.ID);err!=nil{mapError(w,err);return};w.WriteHeader(http.StatusNoContent)}
func(s *Server)miniConversationSend(w http.ResponseWriter,r *http.Request){
 student,ok:=s.miniStudent(w,r,false);if !ok{return};var body struct{IdempotencyKey string `json:"idempotency_key"`;BodyText string `json:"body_text"`}
 if !decodeJSONRequest(w,r,&body,16<<10){return};if strings.TrimSpace(body.IdempotencyKey)==""||len(body.IdempotencyKey)>128{writeError(w,http.StatusBadRequest,"invalid_message");return}
 conv,err:=s.deps.Conversations.GetOrCreateForStudent(r.Context(),student.ID);if err!=nil{mapError(w,err);return}
 msg,err:=s.deps.Conversations.CreateStudentMiniAppMessage(r.Context(),models.CreateStudentMiniAppConversationMessageParams{StudentID:student.ID,ConversationID:conv.ID,ClientMessageID:body.IdempotencyKey,BodyText:body.BodyText})
 if err!=nil{mapError(w,err);return};writeJSON(w,http.StatusCreated,miniConversationMessageFromDomain(msg))
}

func(s *Server)studentListForStaff(w http.ResponseWriter,r *http.Request,actor int64){
 items,err:=s.deps.Management.ListStudents(r.Context(),actor);if err!=nil{mapError(w,err);return}
 if len(items)>0{
  if s.deps.Lessons==nil{writeError(w,http.StatusServiceUnavailable,"student_learning_summary_unavailable");return}
  ids:=make([]int64,0,len(items));for _,v:=range items{ids=append(ids,v.ID)}
  summaries,err:=s.deps.Lessons.StudentProgressSummaries(r.Context(),ids);if err!=nil{writeError(w,http.StatusServiceUnavailable,"student_learning_summary_unavailable");return}
  for i:=range items{v,ok:=summaries[items[i].ID];if !ok{writeError(w,http.StatusBadGateway,"invalid_lessons_summary");return}
   items[i].TotalEnrollments=v.TotalEnrollments;items[i].InProgressEnrollments=v.InProgressEnrollments;items[i].CompletedEnrollments=v.CompletedEnrollments;items[i].LastLearningActivityAt=v.LastLearningActivityAt;items[i].ActiveCourse=v.ActiveCourse
  }
 }
 if items==nil{items=[]models.AdminStudent{}}
 writeJSON(w,http.StatusOK,map[string]any{"students":items})
}
func(s *Server)staffAdminStudents(w http.ResponseWriter,r *http.Request){id,err:=staffID(r);if err!=nil{writeError(w,http.StatusUnauthorized,"unauthorized");return};s.studentListForStaff(w,r,id)}
func(s *Server)staffStudentsList(w http.ResponseWriter,r *http.Request){id,err:=staffID(r);if err!=nil{writeError(w,http.StatusUnauthorized,"unauthorized");return};s.studentListForStaff(w,r,id)}
func(s *Server)staffAdminAssignCurator(w http.ResponseWriter,r *http.Request){actor,err:=staffID(r);if err!=nil{writeError(w,401,"unauthorized");return};studentID,err:=idParam(r,"studentID");if err!=nil{writeError(w,400,"invalid_id");return};var body struct{CuratorStaffID int64 `json:"curator_staff_id"`};if !decodeJSONRequest(w,r,&body,4<<10){return};if body.CuratorStaffID<=0{writeError(w,400,"invalid_request");return};if err=s.deps.Management.AssignCurator(r.Context(),actor,studentID,body.CuratorStaffID);err!=nil{mapError(w,err);return};w.WriteHeader(http.StatusNoContent)}
func(s *Server)staffAdminEndCurator(w http.ResponseWriter,r *http.Request){actor,err:=staffID(r);if err!=nil{writeError(w,401,"unauthorized");return};studentID,err:=idParam(r,"studentID");if err!=nil{writeError(w,400,"invalid_id");return};if err=s.deps.Management.EndCuratorAssignment(r.Context(),actor,studentID);err!=nil{mapError(w,err);return};w.WriteHeader(http.StatusNoContent)}
func staffRoleCommandIdempotencyKey(r *http.Request) (string, bool) {
	values := r.Header.Values("Idempotency-Key")
	if len(values) != 1 {
		return "", false
	}
	key := strings.ToLower(strings.TrimSpace(values[0]))
	if len(key) != 64 {
		return "", false
	}
	if _, err := hex.DecodeString(key); err != nil {
		return "", false
	}
	return key, true
}

func(s *Server)staffAssignRole(w http.ResponseWriter,r *http.Request){
	actor,e:=staffID(r);if e!=nil{writeError(w,401,"unauthorized");return}
	target,e:=idParam(r,"staffID");if e!=nil{writeError(w,400,"invalid_id");return}
	key,ok:=staffRoleCommandIdempotencyKey(r);if !ok{writeError(w,400,"idempotency_key_required");return}
	var body struct{RoleCode string `json:"role_code"`}
	if !decodeJSONRequest(w,r,&body,4<<10){return}
	if actor==target{writeError(w,400,"self_role_change_forbidden");return}
	body.RoleCode=strings.TrimSpace(body.RoleCode)
	if body.RoleCode!="administrator"&&body.RoleCode!="curator"{writeError(w,400,"invalid_role");return}
	if e=s.deps.Management.AssignStaffRoleWithIdempotencyKey(r.Context(),actor,target,body.RoleCode,key);e!=nil{mapError(w,e);return}
	writeJSON(w,http.StatusCreated,map[string]any{"staff_id":target,"role_code":body.RoleCode})
}
func(s *Server)staffRevokeRole(w http.ResponseWriter,r *http.Request){
	actor,e:=staffID(r);if e!=nil{writeError(w,401,"unauthorized");return}
	target,e:=idParam(r,"staffID");if e!=nil{writeError(w,400,"invalid_id");return}
	key,ok:=staffRoleCommandIdempotencyKey(r);if !ok{writeError(w,400,"idempotency_key_required");return}
	role:=r.PathValue("roleCode")
	if actor==target{writeError(w,400,"self_role_change_forbidden");return}
	if role!="administrator"&&role!="curator"{writeError(w,400,"invalid_role");return}
	if e=s.deps.Management.RevokeStaffRoleWithIdempotencyKey(r.Context(),actor,target,role,key);e!=nil{mapError(w,e);return}
	w.WriteHeader(http.StatusNoContent)
}
func(s *Server)staffSetStudentLabel(w http.ResponseWriter,r *http.Request){actor,e:=staffID(r);if e!=nil{writeError(w,401,"unauthorized");return};studentID,e:=idParam(r,"studentID");if e!=nil{writeError(w,400,"invalid_id");return};var body struct{Label *string `json:"label"`};if !decodeJSONRequest(w,r,&body,4<<10){return};if body.Label==nil{writeError(w,400,"invalid_input");return};if e=s.deps.Management.SetStudentLabel(r.Context(),actor,studentID,*body.Label);e!=nil{mapError(w,e);return};w.WriteHeader(http.StatusNoContent)}
func(s *Server)staffEnsureConversation(w http.ResponseWriter,r *http.Request){actor,e:=staffID(r);if e!=nil{writeError(w,401,"unauthorized");return};studentID,e:=idParam(r,"studentID");if e!=nil{writeError(w,400,"invalid_id");return};c,e:=s.deps.Conversations.EnsureForCurator(r.Context(),actor,studentID);if e!=nil{mapError(w,e);return};writeJSON(w,http.StatusOK,c)}

func(s *Server)staffConversationsList(w http.ResponseWriter,r *http.Request){actor,e:=staffID(r);if e!=nil{writeError(w,401,"unauthorized");return};items,e:=s.deps.Conversations.ListForCurator(r.Context(),actor);if e!=nil{mapError(w,e);return};if items==nil{items=[]models.ConversationSummary{}};writeJSON(w,200,map[string]any{"conversations":items})}
func(s *Server)staffConversationsUnread(w http.ResponseWriter,r *http.Request){actor,e:=staffID(r);if e!=nil{writeError(w,401,"unauthorized");return};n,e:=s.deps.Conversations.UnreadCountForCurator(r.Context(),actor);if e!=nil{mapError(w,e);return};writeJSON(w,200,map[string]int64{"unread_count":n})}
func(s *Server)staffConversationMessages(w http.ResponseWriter,r *http.Request){actor,e:=staffID(r);if e!=nil{writeError(w,401,"unauthorized");return};cid,e:=idParam(r,"conversationID");if e!=nil{writeError(w,400,"invalid_id");return};before,e:=queryID(r,"before_message_id");if e!=nil{writeError(w,400,"invalid_before_message_id");return};limit:=50;if raw:=r.URL.Query().Get("limit");raw!=""{n,x:=strconv.Atoi(raw);if x!=nil||n<1||n>100{writeError(w,400,"invalid_limit");return};limit=n};items,e:=s.deps.Conversations.ListMessagesForCurator(r.Context(),actor,cid,before,limit);if e!=nil{mapError(w,e);return};if items==nil{items=[]models.ConversationMessage{}};writeJSON(w,200,map[string]any{"messages":items})}
func(s *Server)staffConversationSend(w http.ResponseWriter,r *http.Request){actor,e:=staffID(r);if e!=nil{writeError(w,401,"unauthorized");return};cid,e:=idParam(r,"conversationID");if e!=nil{writeError(w,400,"invalid_id");return};var body struct{BodyText string `json:"body_text"`};if !decodeJSONRequest(w,r,&body,16<<10){return};msg,e:=s.deps.Conversations.SendCuratorMessage(r.Context(),actor,cid,strings.TrimSpace(body.BodyText));if e!=nil{mapError(w,e);return};writeJSON(w,http.StatusCreated,msg)}
func(s *Server)staffConversationRead(w http.ResponseWriter,r *http.Request){actor,e:=staffID(r);if e!=nil{writeError(w,401,"unauthorized");return};cid,e:=idParam(r,"conversationID");if e!=nil{writeError(w,400,"invalid_id");return};n,e:=s.deps.Conversations.MarkReadForCurator(r.Context(),actor,cid);if e!=nil{mapError(w,e);return};writeJSON(w,200,map[string]int64{"marked_read":n})}
func(s *Server)staffConversationEvents(w http.ResponseWriter,r *http.Request){
 identity,ok:=middleware.StaffIdentity(r);if !ok{writeError(w,401,"unauthorized");return}
 conn,e:=websocket.Accept(w,r,nil);if e!=nil{return}
 unregister:=s.registerWebSocket(conn);defer unregister()
 defer func(){if err:=conn.CloseNow();err!=nil{slog.Warn("close conversation WebSocket", "error", err)}}()
 events,unsubscribe:=s.deps.Conversations.SubscribeConversationEvents();defer unsubscribe()
 ctx:=conn.CloseRead(r.Context());heartbeat:=time.NewTicker(25*time.Second);defer heartbeat.Stop();recheck:=time.NewTicker(30*time.Second);defer recheck.Stop()
 for{select{
 case <-ctx.Done():return
 case _,open:=<-events:
  if !open{return}
  writeCtx,cancel:=context.WithTimeout(ctx,10*time.Second)
  err:=conn.Write(writeCtx,websocket.MessageText,[]byte("{\"type\":\"conversation_changed\"}"))
  cancel()
  if err!=nil{return}
 case <-heartbeat.C:
  pingCtx,cancel:=context.WithTimeout(ctx,10*time.Second)
  err:=conn.Ping(pingCtx)
  cancel()
  if err!=nil{return}
 case <-recheck.C:
  cookie,err:=r.Cookie("staff_session");if err!=nil{return}
  authCtx,cancel:=context.WithTimeout(ctx,5*time.Second)
  current,err:=s.deps.Auth.ValidateStaff(authCtx,cookie.Value)
  cancel()
  if err!=nil||current.StaffID!=identity.StaffID||(!middleware.HasRole(current,"curator")&&!middleware.HasRole(current,"administrator")){_ = conn.Close(websocket.StatusPolicyViolation,"staff session is no longer valid");return}
 }}
}
func(s *Server)staffReferralGet(w http.ResponseWriter,r *http.Request){actor,e:=staffID(r);if e!=nil{writeError(w,401,"unauthorized");return};v,e:=s.deps.Referrals.GetReferralCode(r.Context(),actor);if e!=nil{mapError(w,e);return};s.writeReferral(w,r,v)}
func(s *Server)staffReferralCreate(w http.ResponseWriter,r *http.Request){actor,e:=staffID(r);if e!=nil{writeError(w,401,"unauthorized");return};v,e:=s.deps.Referrals.GetOrCreateReferralCode(r.Context(),actor);if e!=nil{mapError(w,e);return};s.writeReferral(w,r,v)}
func(s *Server)writeReferral(w http.ResponseWriter,r *http.Request,v models.StaffReferralCode){bot:=strings.TrimPrefix(strings.TrimSpace(s.deps.BotUsername),"@");resp:=map[string]any{"code":v.Code,"curator_only_code":v.CuratorOnlyCode};if validBotUsername(bot){resp["url"]="https://t.me/"+bot+"?start="+url.QueryEscape(v.Code);resp["curator_only_url"]="https://t.me/"+bot+"?start="+url.QueryEscape(v.CuratorOnlyCode)};writeJSON(w,200,resp)}
func validBotUsername(v string)bool{if len(v)<5||len(v)>32{return false};for _,c:=range v{if(c>='a'&&c<='z')||(c>='A'&&c<='Z')||(c>='0'&&c<='9')||c=='_'{continue};return false};return true}
func(s *Server)staffTelegramStatus(w http.ResponseWriter,r *http.Request){id,e:=staffID(r);if e!=nil{writeError(w,401,"unauthorized");return};v,e:=s.deps.StaffTelegram.GetBindingStatus(r.Context(),id);if e!=nil{mapError(w,e);return};writeJSON(w,200,v)}
func(s *Server)staffTelegramLinkToken(w http.ResponseWriter,r *http.Request){
 id,e:=staffID(r);if e!=nil{writeError(w,401,"unauthorized");return}
 var body struct{}
 if !decodeJSONRequest(w,r,&body,2<<10){return}
 v,e:=s.deps.StaffTelegram.IssueLinkToken(r.Context(),id);if e!=nil{mapError(w,e);return}
 writeJSON(w,http.StatusCreated,v)
}
func(s *Server)staffTelegramNotifications(w http.ResponseWriter,r *http.Request){id,e:=staffID(r);if e!=nil{writeError(w,401,"unauthorized");return};v,e:=s.deps.StaffTelegram.ListNotifications(r.Context(),id);if e!=nil{mapError(w,e);return};if v==nil{v=[]models.CuratorNotification{}};writeJSON(w,200,map[string]any{"notifications":v})}
func(s *Server)staffTelegramPreferences(w http.ResponseWriter,r *http.Request){id,e:=staffID(r);if e!=nil{writeError(w,401,"unauthorized");return};if r.Method==http.MethodGet{v,e:=s.deps.StaffTelegram.GetNotificationPreferences(r.Context(),id);if e!=nil{mapError(w,e);return};writeJSON(w,200,v);return};var v models.StaffNotificationPreferences;if !decodeJSONRequest(w,r,&v,4<<10){return};if e=s.deps.StaffTelegram.UpdateNotificationPreferences(r.Context(),id,v);e!=nil{mapError(w,e);return};writeJSON(w,200,v)}


func(s *Server)staffListAccounts(w http.ResponseWriter,r *http.Request){
 actor,err:=staffID(r);if err!=nil{writeError(w,http.StatusUnauthorized,"unauthorized");return}
 accounts,err:=s.deps.Management.ListStaffAccounts(r.Context(),actor);if err!=nil{mapError(w,err);return}
 if accounts==nil{accounts=[]models.StaffAccountSummary{}}
 writeJSON(w,http.StatusOK,map[string]any{"accounts":accounts})
}

func(s *Server)staffAuditEvents(w http.ResponseWriter,r *http.Request){
 actor,err:=staffID(r);if err!=nil{writeError(w,http.StatusUnauthorized,"unauthorized");return}
 limit:=50
 if raw:=strings.TrimSpace(r.URL.Query().Get("limit"));raw!=""{n,e:=strconv.Atoi(raw);if e!=nil||n<1||n>100{writeError(w,http.StatusBadRequest,"invalid_limit");return};limit=n}
 var before int64
 if raw:=strings.TrimSpace(r.URL.Query().Get("before_id"));raw!=""{n,e:=strconv.ParseInt(raw,10,64);if e!=nil||n<=0{writeError(w,http.StatusBadRequest,"invalid_before_id");return};before=n}
 page,err:=s.deps.Management.ListStaffAuditEvents(r.Context(),actor,limit,before);if err!=nil{mapError(w,err);return}
 writeJSON(w,http.StatusOK,page)
}


// adminNoStore prevents browser and intermediary caches from retaining staff
// credentials, lifecycle state, MFA metadata, reset responses or audit data.
func adminNoStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")
		next.ServeHTTP(w, r)
	})
}

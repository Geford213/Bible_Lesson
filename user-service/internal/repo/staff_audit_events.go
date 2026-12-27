package repository
import(
 "context"
 models "github.com/Quantum103/Tele_arch/user-service/internal/models"
 "github.com/jackc/pgx/v5/pgtype"
)
func(r *StaffManagementRepository)ListStaffAuditEvents(ctx context.Context,actorID int64,limit int,beforeID int64)(models.StaffAuditEventsPage,error){
 if r==nil||r.pool==nil||actorID<=0||limit<1||limit>100||beforeID<0{return models.StaffAuditEventsPage{},ErrInvalidInput}
 if err:=requireActiveRole(ctx,r.pool,actorID,"administrator");err!=nil{return models.StaffAuditEventsPage{},err}
 var before any;if beforeID>0{before=beforeID}
 rows,err:=r.pool.Query(ctx,`SELECT id,occurred_at,actor_staff_id,action,outcome,http_method,request_path,status_code,COALESCE(host(source_ip),''),COALESCE(user_agent,'') FROM public.staff_audit_events WHERE ($1::bigint IS NULL OR id<$1) ORDER BY id DESC LIMIT $2`,before,limit)
 if err!=nil{return models.StaffAuditEventsPage{},mapDatabaseError("read staff audit events",err)};defer rows.Close()
 page:=models.StaffAuditEventsPage{Events:make([]models.StaffAuditEvent,0,limit)}
 for rows.Next(){var v models.StaffAuditEvent;var actor pgtype.Int8;if err:=rows.Scan(&v.ID,&v.OccurredAt,&actor,&v.Action,&v.Outcome,&v.Method,&v.Path,&v.StatusCode,&v.SourceIP,&v.UserAgent);err!=nil{return models.StaffAuditEventsPage{},mapDatabaseError("scan staff audit event",err)};if actor.Valid{x:=actor.Int64;v.ActorStaffID=&x};page.Events=append(page.Events,v)}
 if err:=rows.Err();err!=nil{return models.StaffAuditEventsPage{},mapDatabaseError("iterate staff audit events",err)}
 if len(page.Events)>0{next:=page.Events[len(page.Events)-1].ID;page.NextBeforeID=&next};return page,nil
}

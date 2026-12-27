package repository
import "context"
func(r *StaffManagementRepository)RecordStaffAudit(ctx context.Context,actorID *int64,action,outcome,method,path string,statusCode int,sourceIP,userAgent string)error{
 if r==nil||r.pool==nil{return ErrInvalidState};var actor any;if actorID!=nil&&*actorID>0{actor=*actorID}
 _,err:=r.pool.Exec(ctx,`INSERT INTO public.staff_audit_events(actor_staff_id,action,outcome,http_method,request_path,status_code,source_ip,user_agent) VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,'')::inet,$8)`,actor,action,outcome,method,path,statusCode,sourceIP,userAgent)
 if err!=nil{return mapDatabaseError("write staff audit event",err)};return nil
}

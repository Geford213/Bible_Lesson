package repository

import (
 "context"
 "errors"
 "github.com/jackc/pgx/v5"
)

func(r *StaffManagementRepository)AssignStaffRole(ctx context.Context,actorID,targetID int64,roleCode string)error{
 if r==nil||r.pool==nil||actorID<=0||targetID<=0||actorID==targetID||(roleCode!="administrator"&&roleCode!="curator"){return ErrInvalidInput}
 tx,e:=r.pool.BeginTx(ctx,pgx.TxOptions{});if e!=nil{return mapDatabaseError("begin staff role grant",e)};defer func(){_=tx.Rollback(ctx)}()
 var adminID int64;if e=tx.QueryRow(ctx,`SELECT id FROM "user".staff_roles WHERE role_code='administrator' FOR UPDATE`).Scan(&adminID);e!=nil{if errors.Is(e,pgx.ErrNoRows){return ErrInvalidState};return mapDatabaseError("lock administrator role",e)}
 if e=requireActiveRoleTx(ctx,tx,actorID,"administrator");e!=nil{return e}
 var status string;if e=tx.QueryRow(ctx,`SELECT account_status FROM "user".staff_accounts WHERE id=$1 FOR UPDATE`,targetID).Scan(&status);e!=nil{if errors.Is(e,pgx.ErrNoRows){return ErrNotFound};return mapDatabaseError("lock target staff profile",e)};if status!="active"{return ErrInvalidState}
 var roleID int64;if e=tx.QueryRow(ctx,`SELECT id FROM "user".staff_roles WHERE role_code=$1`,roleCode).Scan(&roleID);e!=nil{if errors.Is(e,pgx.ErrNoRows){return ErrInvalidInput};return mapDatabaseError("resolve target staff role",e)}
 if _,e=tx.Exec(ctx,`INSERT INTO "user".staff_role_assignments(staff_id,role_id,granted_by_staff_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`,targetID,roleID,actorID);e!=nil{return mapDatabaseError("grant staff role",e)}
 if _,e=tx.Exec(ctx,`INSERT INTO audit_events(actor_staff_id,action,entity_type,entity_id,details) VALUES($1,'staff.role.assign','staff_account',$2,jsonb_build_object('role_code',$3::text))`,actorID,targetID,roleCode);e!=nil{return mapDatabaseError("audit staff role grant",e)}
 if e=tx.Commit(ctx);e!=nil{return mapDatabaseError("commit staff role grant",e)};return nil
}
func(r *StaffManagementRepository)RevokeStaffRole(ctx context.Context,actorID,targetID int64,roleCode string)error{
 if r==nil||r.pool==nil||actorID<=0||targetID<=0||actorID==targetID||(roleCode!="administrator"&&roleCode!="curator"){return ErrInvalidInput}
 tx,e:=r.pool.BeginTx(ctx,pgx.TxOptions{});if e!=nil{return mapDatabaseError("begin staff role revoke",e)};defer func(){_=tx.Rollback(ctx)}()
 var adminID,roleID int64;if e=tx.QueryRow(ctx,`SELECT id FROM "user".staff_roles WHERE role_code='administrator' FOR UPDATE`).Scan(&adminID);e!=nil{if errors.Is(e,pgx.ErrNoRows){return ErrInvalidState};return mapDatabaseError("lock administrator role",e)}
 if e=requireActiveRoleTx(ctx,tx,actorID,"administrator");e!=nil{return e}
 if e=tx.QueryRow(ctx,`SELECT id FROM "user".staff_roles WHERE role_code=$1`,roleCode).Scan(&roleID);e!=nil{if errors.Is(e,pgx.ErrNoRows){return ErrInvalidInput};return mapDatabaseError("resolve role to revoke",e)}
 var targetStatus string;if e=tx.QueryRow(ctx,`SELECT account_status FROM "user".staff_accounts WHERE id=$1 FOR UPDATE`,targetID).Scan(&targetStatus);e!=nil{if errors.Is(e,pgx.ErrNoRows){return ErrNotFound};return mapDatabaseError("lock target staff profile",e)};if targetStatus!="active"{return ErrInvalidState}
 var assignmentID int64;if e=tx.QueryRow(ctx,`SELECT id FROM "user".staff_role_assignments WHERE staff_id=$1 AND role_id=$2 AND revoked_at IS NULL FOR UPDATE`,targetID,roleID).Scan(&assignmentID);e!=nil{if errors.Is(e,pgx.ErrNoRows){return ErrNotFound};return mapDatabaseError("find active role assignment",e)}
 if roleCode=="administrator"{var active int;if e=tx.QueryRow(ctx,`SELECT count(*) FROM "user".staff_role_assignments a JOIN "user".staff_accounts s ON s.id=a.staff_id WHERE a.role_id=$1 AND a.revoked_at IS NULL AND s.account_status='active'`,adminID).Scan(&active);e!=nil{return mapDatabaseError("count active administrators",e)};if active<=1{return ErrInvalidState}}
 if _,e=tx.Exec(ctx,`UPDATE "user".staff_role_assignments SET revoked_at=now() WHERE id=$1 AND revoked_at IS NULL`,assignmentID);e!=nil{return mapDatabaseError("revoke staff role",e)}
 if _,e=tx.Exec(ctx,`INSERT INTO audit_events(actor_staff_id,action,entity_type,entity_id,details) VALUES($1,'staff.role.revoke','staff_account',$2,jsonb_build_object('role_code',$3::text))`,actorID,targetID,roleCode);e!=nil{return mapDatabaseError("audit staff role revoke",e)}
 if e=tx.Commit(ctx);e!=nil{return mapDatabaseError("commit staff role revoke",e)};return nil
}

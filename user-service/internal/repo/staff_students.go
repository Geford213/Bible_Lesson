package repository

import (
 "context"
 "errors"
 "strings"
 "unicode/utf8"
 models "github.com/Quantum103/Tele_arch/user-service/internal/models"
 "github.com/jackc/pgx/v5"
 "github.com/jackc/pgx/v5/pgtype"
)
func (r *StaffManagementRepository) ListStudentsForStaff(ctx context.Context, actorID int64) ([]models.AdminStudent,error) {
 if r==nil||r.pool==nil||actorID<=0{return nil,ErrInvalidInput}
 var admin,curator bool
 if err:=r.pool.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM "user".staff_accounts staff JOIN "user".staff_role_assignments a ON a.staff_id=staff.id AND a.revoked_at IS NULL JOIN "user".staff_roles ro ON ro.id=a.role_id WHERE staff.id=$1 AND staff.account_status='active' AND ro.role_code='administrator'),EXISTS(SELECT 1 FROM "user".staff_accounts staff JOIN "user".staff_role_assignments a ON a.staff_id=staff.id AND a.revoked_at IS NULL JOIN "user".staff_roles ro ON ro.id=a.role_id WHERE staff.id=$1 AND staff.account_status='active' AND ro.role_code='curator')`,actorID).Scan(&admin,&curator);err!=nil{return nil,mapDatabaseError("check staff permissions for student list",err)}
 if !admin&&!curator{return nil,ErrInvalidState}
 rows,err:=r.pool.Query(ctx,`SELECT s.id,s.telegram_id,s.display_name,s.telegram_username,s.preferred_name,s.staff_label,s.account_status,COALESCE(NULLIF(s.course_mode_policy,''),'choice'),s.registered_at,s.last_active_at,ca.curator_staff_id,ca.display_name FROM "user".students s LEFT JOIN LATERAL (SELECT a.curator_staff_id,sa.display_name FROM "user".student_curator_assignments a JOIN "user".staff_accounts sa ON sa.id=a.curator_staff_id AND sa.account_status='active' WHERE a.student_id=s.id AND a.status='active' ORDER BY a.assigned_at DESC,a.id DESC LIMIT 1) ca ON TRUE WHERE $2 OR EXISTS(SELECT 1 FROM "user".student_curator_assignments a WHERE a.student_id=s.id AND a.curator_staff_id=$1 AND a.status='active') ORDER BY COALESCE(s.last_active_at,s.registered_at) DESC,s.id DESC`,actorID,admin)
 if err!=nil{return nil,mapDatabaseError("list students for staff",err)};defer rows.Close()
 result:=make([]models.AdminStudent,0)
 for rows.Next(){var v models.AdminStudent;var username,preferred,label,curatorName pgtype.Text;var last pgtype.Timestamptz;var cid pgtype.Int8
  if err:=rows.Scan(&v.ID,&v.TelegramID,&v.DisplayName,&username,&preferred,&label,&v.AccountStatus,&v.CourseModePolicy,&v.RegisteredAt,&last,&cid,&curatorName);err!=nil{return nil,mapDatabaseError("scan staff student list",err)}
  if username.Valid{x:=username.String;v.TelegramUsername=&x};if preferred.Valid{x:=preferred.String;v.PreferredName=&x};if label.Valid{x:=label.String;v.StaffLabel=&x};if last.Valid{x:=last.Time;v.LastActiveAt=&x};if cid.Valid{x:=cid.Int64;v.CuratorStaffID=&x};if curatorName.Valid{x:=curatorName.String;v.CuratorDisplayName=&x}
  result=append(result,v)
 }
 if err:=rows.Err();err!=nil{return nil,mapDatabaseError("iterate staff student list",err)};return result,nil
}
func (r *StaffManagementRepository) SetStudentLabel(ctx context.Context,actorID,studentID int64,label string)error{
 label=strings.TrimSpace(label);if actorID<=0||studentID<=0||!utf8.ValidString(label)||utf8.RuneCountInString(label)>120||strings.ContainsAny(label,"\r\n\t"){return ErrInvalidInput}
 tx,err:=r.pool.BeginTx(ctx,pgx.TxOptions{});if err!=nil{return mapDatabaseError("begin student label update",err)};defer func(){_=tx.Rollback(ctx)}()
 var allowed bool;err=tx.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM "user".staff_role_assignments a JOIN "user".staff_roles r ON r.id=a.role_id WHERE a.staff_id=$1 AND a.revoked_at IS NULL AND (r.role_code='administrator' OR (r.role_code='curator' AND EXISTS(SELECT 1 FROM "user".student_curator_assignments s WHERE s.student_id=$2 AND s.curator_staff_id=$1 AND s.status='active'))))`,actorID,studentID).Scan(&allowed)
 if err!=nil{return mapDatabaseError("check permission to update student label",err)};if !allowed{return ErrNotFound}
 var status string;if err:=tx.QueryRow(ctx,"SELECT account_status FROM \"user\".students WHERE id=$1 FOR UPDATE",studentID).Scan(&status);err!=nil{if errors.Is(err,pgx.ErrNoRows){return ErrNotFound};return mapDatabaseError("lock student for label update",err)}
 if status!="active"{return ErrInvalidState}
 // Recheck the actor role and curator assignment after locking the student row.
 allowed=false
 if err:=tx.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM "user".staff_accounts staff JOIN "user".staff_role_assignments a ON a.staff_id=staff.id AND a.revoked_at IS NULL JOIN "user".staff_roles r ON r.id=a.role_id WHERE staff.id=$1 AND staff.account_status='active' AND (r.role_code='administrator' OR (r.role_code='curator' AND EXISTS(SELECT 1 FROM "user".student_curator_assignments s WHERE s.student_id=$2 AND s.curator_staff_id=$1 AND s.status='active'))))`,actorID,studentID).Scan(&allowed);err!=nil{return mapDatabaseError("recheck permission to update student label",err)}
 if !allowed{return ErrNotFound}
 if _,err:=tx.Exec(ctx,`UPDATE "user".students SET staff_label=NULLIF($2,''),updated_at=now() WHERE id=$1`,studentID,label);err!=nil{return mapDatabaseError("update student label",err)}
 if _,err:=tx.Exec(ctx,`INSERT INTO "user".audit_outbox(actor_type,actor_id,action,entity_type,entity_id,details) VALUES('staff',$1::text,'student.staff_label.update','student',$2::text,jsonb_build_object('staff_label_set',$3::boolean))`,actorID,studentID,label!="");err!=nil{return mapDatabaseError("audit student label update",err)}
 if err:=tx.Commit(ctx);err!=nil{return mapDatabaseError("commit student label update",err)};return nil
}


// CanStaffAccessStudent verifies that an active administrator or the student's
// current active curator may access student-owned data. Lessons remains responsible
// for validating its own enrollment/attempt identifiers after this check.
func (r *StaffManagementRepository) CanStaffAccessStudent(ctx context.Context, staffID, studentID int64) error {
	if r == nil || r.pool == nil || staffID <= 0 || studentID <= 0 {
		return ErrInvalidInput
	}
	ctx = withSystemAccess(ctx)
	var studentExists, allowed bool
	if err := r.pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM "user".students WHERE id = $1 AND account_status = 'active')", studentID).Scan(&studentExists); err != nil {
		return mapDatabaseError("check student for staff authorization", err)
	}
	if !studentExists {
		return ErrNotFound
	}
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM "user".staff_accounts actor
			WHERE actor.id = $1 AND actor.account_status = 'active'
			  AND (
				  EXISTS (
					  SELECT 1
					  FROM "user".staff_role_assignments role_assignment
					  JOIN "user".staff_roles role ON role.id = role_assignment.role_id
					  WHERE role_assignment.staff_id = actor.id
					    AND role_assignment.revoked_at IS NULL
					    AND role.role_code = 'administrator'
				  )
				  OR EXISTS (
					  SELECT 1
					  FROM "user".student_curator_assignments assignment
					  JOIN "user".staff_role_assignments role_assignment
					    ON role_assignment.staff_id = actor.id
					   AND role_assignment.revoked_at IS NULL
					  JOIN "user".staff_roles role ON role.id = role_assignment.role_id
					  WHERE assignment.student_id = $2
					    AND assignment.curator_staff_id = actor.id
					    AND assignment.status = 'active'
					    AND role.role_code = 'curator'
				  )
			  )
		)
	`, staffID, studentID).Scan(&allowed)
	if err != nil {
		return mapDatabaseError("authorize staff access to student", err)
	}
	if !allowed {
		return ErrNotFound
	}
	return nil
}

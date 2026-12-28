package repository

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func (r *StaffManagementRepository) AssignStudentCurator(ctx context.Context, actorID, studentID, curatorStaffID int64) error {
	if r == nil || r.pool == nil || actorID <= 0 || studentID <= 0 || curatorStaffID <= 0 {
		return ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return mapDatabaseError("begin curator assignment", err) }
	defer func(){ _ = tx.Rollback(ctx) }()
	if err := requireActiveRoleTx(ctx, tx, actorID, "administrator"); err != nil { return err }
	var status string
	if err := tx.QueryRow(ctx, "SELECT account_status FROM \"user\".students WHERE id=$1 FOR UPDATE", studentID).Scan(&status); err != nil {
		if errors.Is(err, pgx.ErrNoRows) { return ErrNotFound }; return mapDatabaseError("lock student for curator assignment", err)
	}
	if status != "active" { return ErrInvalidState }
	if err := requireActiveRoleTx(ctx, tx, curatorStaffID, "curator"); err != nil { return err }
	var previous pgtype.Int8
	if err := tx.QueryRow(ctx, `SELECT curator_staff_id FROM "user".student_curator_assignments WHERE student_id=$1 AND status='active' ORDER BY assigned_at DESC,id DESC LIMIT 1 FOR UPDATE`, studentID).Scan(&previous); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return mapDatabaseError("read current curator assignment", err)
	}
	action := "student.curator.assign"
	if previous.Valid { action = "student.curator.transfer" }
	if err := assignStudentCuratorTx(ctx, tx, studentID, curatorStaffID, &actorID, previous, action); err != nil { return err }
	if err := tx.Commit(ctx); err != nil { return mapDatabaseError("commit curator assignment", err) }
	return nil
}

// requireActiveRoleTx rechecks the role inside the same transaction as the
// protected mutation. Auth Service separately validates that the session and
// account are active; staff role assignments are owned by this service.
func requireActiveRoleTx(ctx context.Context, tx pgx.Tx, staffID int64, roleCode string) error {
	if staffID <= 0 || (roleCode != "administrator" && roleCode != "curator") {
		return ErrInvalidInput
	}
	actorID, revision, hasActor := ActorRLSIdentity(ctx)
	if !hasActor {
		return models.ErrUnauthorized
	}
	var expectedRevision any
	if staffID == actorID {
		expectedRevision = revision
	}
	var allowed bool
	err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM "user".staff_profiles profile
			JOIN "user".staff_authorization_projection authorization
			  ON authorization.staff_id = profile.staff_id
			WHERE profile.staff_id = $1
			  AND profile.business_status = 'active'
			  AND authorization.auth_status = 'active'
			  AND $2 = ANY (authorization.role_codes)
			  AND ($3::bigint IS NULL OR authorization.authorization_revision = $3)
		)
	`, staffID, roleCode, expectedRevision).Scan(&allowed)
	if err != nil {
		return mapDatabaseError("recheck Auth staff authorization projection", err)
	}
	if !allowed {
		return models.ErrUnauthorized
	}
	return nil
}

func assignStudentCuratorTx(ctx context.Context, tx pgx.Tx, studentID, curatorStaffID int64, actorStaffID *int64, previousCuratorID pgtype.Int8, action string) error {
	var assignedBy any
	var auditActor any
	if actorStaffID != nil { assignedBy = *actorStaffID; auditActor = *actorStaffID }
	if previousCuratorID.Valid {
		if _, err := tx.Exec(ctx, `UPDATE "user".student_curator_assignments SET status='ended', ended_at=GREATEST(clock_timestamp(),assigned_at) WHERE student_id=$1 AND status='active'`, studentID); err != nil {
			return mapDatabaseError("end previous curator assignment", err)
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO "user".student_curator_assignments(student_id,curator_staff_id,assigned_by_staff_id) VALUES($1,$2,$3)`, studentID, curatorStaffID, assignedBy); err != nil {
		return mapDatabaseError("insert curator assignment", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE "user".conversations SET assigned_curator_staff_id=$2, updated_at=now() WHERE student_id=$1 AND status='active'`, studentID, curatorStaffID); err != nil {
		return mapDatabaseError("update conversation curator", err)
	}
	if err := ensureStudentConversationTx(ctx, tx, studentID, curatorStaffID); err != nil { return err }
	if _, err := tx.Exec(ctx, `
		UPDATE "user".conversation_participants p SET left_at=GREATEST(clock_timestamp(),p.joined_at)
		FROM "user".conversations c WHERE c.id=p.conversation_id AND c.student_id=$1 AND c.status='active'
		AND p.staff_id IS NOT NULL AND p.left_at IS NULL AND p.staff_id<>$2
	`, studentID, curatorStaffID); err != nil { return mapDatabaseError("end previous curator conversation memberships", err) }
	if _, err := tx.Exec(ctx, `
		INSERT INTO "user".conversation_participants(conversation_id,staff_id)
		SELECT id,$2 FROM "user".conversations WHERE student_id=$1 AND status='active'
		ON CONFLICT(conversation_id,staff_id) WHERE staff_id IS NOT NULL AND left_at IS NULL DO NOTHING
	`, studentID, curatorStaffID); err != nil { return mapDatabaseError("add new curator to conversation", err) }
	if _, err := tx.Exec(ctx, `
		INSERT INTO "user".conversation_message_reads(message_id,participant_id,conversation_id)
		SELECT m.id,p.id,m.conversation_id FROM "user".conversations c
		JOIN "user".conversation_participants p ON p.conversation_id=c.id AND p.staff_id=$2 AND p.left_at IS NULL
		JOIN "user".conversation_messages m ON m.conversation_id=c.id
		WHERE c.student_id=$1 AND c.status='active'
		ON CONFLICT(message_id,participant_id) DO NOTHING
	`, studentID, curatorStaffID); err != nil { return mapDatabaseError("initialize conversation read cursors", err) }
	if _, err := tx.Exec(ctx, `UPDATE "user".conversation_participants p SET last_read_at=now() FROM "user".conversations c WHERE c.id=p.conversation_id AND c.student_id=$1 AND c.status='active' AND p.staff_id=$2 AND p.left_at IS NULL`, studentID, curatorStaffID); err != nil {
		return mapDatabaseError("advance conversation read cursor", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE "user".conversation_message_deliveries d SET delivery_status='pending',recipient_staff_id=$2,
		attempt_count=0,next_attempt_at=now(),locked_at=NULL,last_error_code=NULL,last_error_at=NULL,updated_at=now()
		FROM "user".conversation_messages m JOIN "user".conversations c ON c.id=m.conversation_id
		WHERE d.message_id=m.id AND c.student_id=$1 AND c.status='active' AND d.channel='curator_telegram'
		AND d.delivery_status IN ('pending','retry','failed','processing','cancelled')
	`, studentID, curatorStaffID); err != nil { return mapDatabaseError("retarget pending curator deliveries", err) }
	if _, err := tx.Exec(ctx, `
		UPDATE "user".conversation_response_waits w SET curator_staff_id=$2,updated_at=now()
		FROM "user".conversations c WHERE c.id=w.conversation_id AND c.student_id=$1 AND c.status='active' AND w.responded_at IS NULL
	`, studentID, curatorStaffID); err != nil { return mapDatabaseError("retarget response waits", err) }
	if _, err := tx.Exec(ctx, `
		INSERT INTO "user".audit_outbox(actor_type,actor_id,action,entity_type,entity_id,details)
		VALUES(CASE WHEN $1::bigint IS NULL THEN 'system' ELSE 'staff' END,$1::text,$2,'student',$3::text,
		       jsonb_build_object('curator_staff_id',$4::bigint,'previous_curator_staff_id',$5::bigint))
	`, auditActor, action, studentID, curatorStaffID, nullableInt64(previousCuratorID)); err != nil {
		return mapDatabaseError("audit curator assignment", err)
	}
	return nil
}

func ensureStudentConversationTx(ctx context.Context, tx pgx.Tx, studentID, curatorStaffID int64) error {
	var conversationID int64
	err := tx.QueryRow(ctx, `SELECT id FROM "user".conversations WHERE student_id=$1 AND status='active' ORDER BY created_at DESC,id DESC LIMIT 1 FOR UPDATE`, studentID).Scan(&conversationID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `INSERT INTO "user".conversations(student_id,assigned_curator_staff_id,status) VALUES($1,$2,'active') RETURNING id`, studentID, curatorStaffID).Scan(&conversationID)
	}
	if err != nil { return mapDatabaseError("create student conversation", err) }
	if _, err := tx.Exec(ctx, `INSERT INTO "user".conversation_participants(conversation_id,student_id) VALUES($1,$2) ON CONFLICT(conversation_id,student_id) WHERE student_id IS NOT NULL DO NOTHING`, conversationID, studentID); err != nil {
		return mapDatabaseError("add student conversation participant", err)
	}
	return nil
}

func (r *StaffManagementRepository) EndStudentCuratorAssignment(ctx context.Context, actorID, studentID int64) error {
	if r == nil || r.pool == nil || actorID <= 0 || studentID <= 0 { return ErrInvalidInput }
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return mapDatabaseError("begin curator assignment end", err) }
	defer func(){ _ = tx.Rollback(ctx) }()
	if err := requireActiveRoleTx(ctx, tx, actorID, "administrator"); err != nil { return err }
	var locked int64
	if err := tx.QueryRow(ctx, "SELECT id FROM "user".students WHERE id=$1 FOR UPDATE", studentID).Scan(&locked); err != nil {
		if errors.Is(err, pgx.ErrNoRows) { return ErrNotFound }; return mapDatabaseError("lock student before ending curator assignment", err)
	}
	var curatorID int64
	if err := tx.QueryRow(ctx, `SELECT curator_staff_id FROM "user".student_curator_assignments WHERE student_id=$1 AND status='active' ORDER BY assigned_at DESC,id DESC LIMIT 1 FOR UPDATE`, studentID).Scan(&curatorID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) { return ErrNotFound }; return mapDatabaseError("read active curator assignment", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE "user".student_curator_assignments SET status='ended',ended_at=GREATEST(clock_timestamp(),assigned_at) WHERE student_id=$1 AND status='active'`, studentID); err != nil {
		return mapDatabaseError("end curator assignment", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE "user".conversations SET assigned_curator_staff_id=NULL,updated_at=now() WHERE student_id=$1 AND status='active'`, studentID); err != nil {
		return mapDatabaseError("clear curator from "user".conversations", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE "user".conversation_participants p SET left_at=GREATEST(clock_timestamp(),p.joined_at) FROM "user".conversations c WHERE c.id=p.conversation_id AND c.student_id=$1 AND c.status='active' AND p.staff_id=$2 AND p.left_at IS NULL`, studentID, curatorID); err != nil {
		return mapDatabaseError("end curator conversation membership", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO "user".audit_outbox(actor_type,actor_id,action,entity_type,entity_id,details) VALUES('staff',$1::text,'student.curator.end','student',$2::text,jsonb_build_object('previous_curator_staff_id',$3::bigint))`, actorID, studentID, curatorID); err != nil {
		return mapDatabaseError("audit curator assignment end", err)
	}
	if err := tx.Commit(ctx); err != nil { return mapDatabaseError("commit curator assignment end", err) }
	return nil
}

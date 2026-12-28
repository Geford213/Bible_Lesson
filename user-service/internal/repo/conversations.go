package repository

import (
	"context"
	"errors"
	"github.com/Quantum103/Tele_arch/user-service/internal/models"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ConversationRepository struct {
	pool DatabaseExecutor
}

func NewConversationRepository(pool *pgxpool.Pool) *ConversationRepository {
	return NewConversationRepositoryWithPools(pool, nil)
}

// NewConversationRepositoryWithExecutor uses the signed User runtime executor.
func NewConversationRepositoryWithExecutor(pool DatabaseExecutor) *ConversationRepository {
	return &ConversationRepository{pool: pool}
}

// NewConversationRepositoryWithPools uses runtime by default. Curator methods
// opt into the trusted pool explicitly after receiving the staff actor identity.
func NewConversationRepositoryWithPools(studentPool, systemPool *pgxpool.Pool) *ConversationRepository {
	return &ConversationRepository{pool: newScopedPoolWithPools(studentPool, systemPool)}
}

// GetOrCreateForStudent сериализует создание через блокировку строки ученика.
// GetForStudent читает существующий активный диалог, не создавая участников и не меняя состояние.
func (r *ConversationRepository) GetForStudent(ctx context.Context, studentID int64) (domain.Conversation, error) {
	ctx = withStudentRLS(ctx, studentID)
	if studentID <= 0 {
		return domain.Conversation{}, ErrInvalidInput
	}
	var conversation domain.Conversation
	err := r.pool.QueryRow(ctx, `
		SELECT conversation.id, conversation.student_id,
		       COALESCE(conversation.assigned_curator_staff_id, 0),
		       conversation.status, conversation.created_at, conversation.updated_at
		FROM "user".conversations conversation
		JOIN "user".students student
		  ON student.id = conversation.student_id AND student.account_status = 'active'
		WHERE conversation.student_id = $1 AND conversation.status = 'active'
		ORDER BY conversation.created_at DESC, conversation.id DESC
		LIMIT 1
	`, studentID).Scan(
		&conversation.ID, &conversation.StudentID, &conversation.AssignedCuratorStaffID,
		&conversation.Status, &conversation.CreatedAt, &conversation.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Conversation{}, ErrNotFound
	}
	if err != nil {
		return domain.Conversation{}, mapDatabaseError("прочитать существующий диалог ученика", err)
	}
	return conversation, nil
}

func (r *ConversationRepository) GetOrCreateForStudent(ctx context.Context, studentID int64) (domain.Conversation, error) {
	ctx = withStudentRLS(ctx, studentID)
	if studentID <= 0 {
		return domain.Conversation{}, ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.Conversation{}, mapDatabaseError("начать получение диалога", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := lockActiveStudent(ctx, tx, studentID); err != nil {
		return domain.Conversation{}, err
	}
	conversation, _, _, err := getOrCreateConversationTx(ctx, tx, studentID)
	if err != nil {
		return domain.Conversation{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Conversation{}, mapDatabaseError("зафиксировать получение диалога", err)
	}
	return conversation, nil
}

// GetOrCreateForCurator repairs or creates the internal conversation for an
// already-assigned student. The assignment is checked while the student row is
// locked, so a curator cannot provision a chat for another curator's student.
func (r *ConversationRepository) GetOrCreateForCurator(ctx context.Context, curatorStaffID, studentID int64) (domain.Conversation, error) {
	ctx = withStudentRLS(ctx, studentID)
	if curatorStaffID <= 0 || studentID <= 0 {
		return domain.Conversation{}, ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.Conversation{}, mapDatabaseError("начать получение диалога куратора", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Reject an unassigned curator before acquiring a lock for a caller-
	// supplied student ID. The assignment is checked again after the student
	// lock to serialize the conversation operation with transfers.
	var authorized bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM "user".students student
			JOIN "user".student_curator_assignments assignment
			  ON assignment.student_id = student.id
			 AND assignment.curator_staff_id = $2
			 AND assignment.status = 'active'
			JOIN "user".staff_accounts staff
			  ON staff.id = assignment.curator_staff_id
			 AND staff.account_status = 'active'
			JOIN "user".staff_role_assignments role_assignment
			  ON role_assignment.staff_id = staff.id AND role_assignment.revoked_at IS NULL
			JOIN "user".staff_roles role
			  ON role.id = role_assignment.role_id AND role.role_code IN ('curator', 'administrator')
			WHERE student.id = $1 AND student.account_status = 'active'
		)
	`, studentID, curatorStaffID).Scan(&authorized); err != nil {
		return domain.Conversation{}, mapDatabaseError("предварительно проверить назначение куратора для диалога", err)
	}
	if !authorized {
		return domain.Conversation{}, ErrNotFound
	}

	if _, err := lockActiveStudent(ctx, tx, studentID); err != nil {
		return domain.Conversation{}, err
	}
	currentCuratorID, err := currentCuratorTx(ctx, tx, studentID)
	if errors.Is(err, ErrInvalidState) || (err == nil && currentCuratorID != curatorStaffID) {
		return domain.Conversation{}, ErrNotFound
	}
	if err != nil {
		return domain.Conversation{}, err
	}

	conversation, _, _, err := getOrCreateConversationTx(ctx, tx, studentID)
	if err != nil {
		return domain.Conversation{}, err
	}
	if conversation.AssignedCuratorStaffID != curatorStaffID {
		return domain.Conversation{}, ErrNotFound
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Conversation{}, mapDatabaseError("зафиксировать получение диалога куратора", err)
	}
	return conversation, nil
}

func lockActiveStudent(ctx context.Context, tx pgx.Tx, studentID int64) (int64, error) {
	var telegramID int64
	var status string
	err := tx.QueryRow(ctx, `
		SELECT telegram_id, account_status FROM "user".students WHERE id = $1 FOR UPDATE
	`, studentID).Scan(&telegramID, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, mapDatabaseError("заблокировать ученика", err)
	}
	if status != "active" {
		return 0, ErrInvalidState
	}
	return telegramID, nil
}

func currentCuratorTx(ctx context.Context, tx pgx.Tx, studentID int64) (int64, error) {
	var curatorID int64
	err := tx.QueryRow(ctx, `SELECT a.curator_staff_id FROM "user".student_curator_assignments a JOIN "user".staff_accounts staff ON staff.id=a.curator_staff_id AND staff.account_status='active' JOIN "user".staff_role_assignments ra ON ra.staff_id=a.curator_staff_id AND ra.revoked_at IS NULL JOIN "user".staff_roles r ON r.id=ra.role_id AND r.role_code IN ('curator','administrator') WHERE a.student_id=$1 AND a.status='active' ORDER BY a.assigned_at DESC,a.id DESC LIMIT 1 FOR UPDATE OF a`, studentID).Scan(&curatorID)
	if errors.Is(err, pgx.ErrNoRows) { return 0, ErrInvalidState }; if err != nil { return 0, mapDatabaseError("get current curator", err) }; return curatorID,nil
}

var errNoAvailableCoordinator = errors.New("no active curator")

// ensureCoordinatorAssignedTx reuses an active assignment or assigns the least-loaded
// active curator. Telegram linkage is only used for notification delivery. The student row must already be locked.
// Global load data is read only through the dedicated bible_system pool. The runtime
// transaction retains the advisory lock until the assignment commits, so concurrent
// automatic allocations see the committed load from the previous allocation.
func ensureCoordinatorAssignedTx(ctx context.Context, tx pgx.Tx, systemPool *pgxpool.Pool, studentID int64, auditAction string) error {
	if _,err:=currentCuratorTx(ctx,tx,studentID);err==nil{return nil}else if !errors.Is(err,ErrInvalidState){return err}
	if systemPool==nil{return errors.New("trusted bible_system PostgreSQL pool is not configured")}
	const lockKey="student_curator_assignments:automatic_least_loaded"
	if _,err:=tx.Exec(ctx,"SELECT pg_advisory_xact_lock(hashtextextended($1,0))",lockKey);err!=nil{return mapDatabaseError("serialize automatic curator allocations",err)}
	var previous pgtype.Int8;err:=tx.QueryRow(ctx,`SELECT curator_staff_id FROM "user".student_curator_assignments WHERE student_id=$1 AND status='active' ORDER BY assigned_at DESC,id DESC LIMIT 1 FOR UPDATE`,studentID).Scan(&previous);if err!=nil&&!errors.Is(err,pgx.ErrNoRows){return mapDatabaseError("read prior curator assignment",err)}
	excluded:=make([]int64,0,2)
	for { var candidate int64;err:=systemPool.QueryRow(ctx,`SELECT eligible.staff_id FROM (SELECT DISTINCT a.staff_id FROM "user".staff_accounts sa JOIN "user".staff_role_assignments a ON a.staff_id=sa.id JOIN "user".staff_roles r ON r.id=a.role_id WHERE sa.account_status='active' AND a.revoked_at IS NULL AND r.role_code='curator') eligible WHERE NOT (eligible.staff_id=ANY($1::bigint[])) ORDER BY (SELECT count(*) FROM "user".student_curator_assignments x JOIN "user".students s ON s.id=x.student_id WHERE x.curator_staff_id=eligible.staff_id AND x.status='active' AND s.account_status='active'),eligible.staff_id LIMIT 1`,excluded).Scan(&candidate);if errors.Is(err,pgx.ErrNoRows){return errNoAvailableCoordinator};if err!=nil{return mapDatabaseError("rank active curator load",err)}
		var locked int64;err=tx.QueryRow(ctx,`SELECT a.staff_id FROM "user".staff_role_assignments a JOIN "user".staff_roles r ON r.id=a.role_id WHERE a.staff_id=$1 AND a.revoked_at IS NULL AND r.role_code='curator' FOR UPDATE OF a`,candidate).Scan(&locked);if errors.Is(err,pgx.ErrNoRows){excluded=append(excluded,candidate);continue};if err!=nil{return mapDatabaseError("recheck selected curator role",err)};return assignStudentCuratorTx(ctx,tx,studentID,locked,nil,previous,auditAction)
	}
}

func assignSupportCoordinatorTx(ctx context.Context, tx pgx.Tx, systemPool *pgxpool.Pool, studentID int64) error {
	err := ensureCoordinatorAssignedTx(ctx, tx, systemPool, studentID, "student.curator.support_assign")
	if errors.Is(err, errNoAvailableCoordinator) {
		return ErrInvalidState
	}
	return err
}

// assignCourseCoordinatorTx is used only for curator-mode course runs. It does not
// change the student's saved learning mode; it only ensures a current coordinator.
func assignCourseCoordinatorTx(ctx context.Context, tx pgx.Tx, systemPool *pgxpool.Pool, studentID int64) error {
	err := ensureCoordinatorAssignedTx(ctx, tx, systemPool, studentID, "student.curator.course_assign")
	if errors.Is(err, errNoAvailableCoordinator) {
		return domain.ErrNoCurator
	}
	return err
}

func getOrCreateConversationTx(ctx context.Context, tx pgx.Tx, studentID int64) (domain.Conversation, int64, int64, error) {
	curatorID, err := currentCuratorTx(ctx, tx, studentID)
	if errors.Is(err, ErrInvalidState) {
		// Ученик может начать диалог до назначения куратора; задача уведомления останется в outbox.
		curatorID = 0
	} else if err != nil {
		return domain.Conversation{}, 0, 0, err
	}
	var conversation domain.Conversation
	err = tx.QueryRow(ctx, `
		SELECT id, student_id, COALESCE(assigned_curator_staff_id, 0), status, created_at, updated_at
		FROM "user".conversations
		WHERE student_id = $1 AND status = 'active'
		ORDER BY created_at DESC, id DESC LIMIT 1 FOR UPDATE
	`, studentID).Scan(
		&conversation.ID, &conversation.StudentID, &conversation.AssignedCuratorStaffID,
		&conversation.Status, &conversation.CreatedAt, &conversation.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `
			INSERT INTO "user".conversations (student_id, assigned_curator_staff_id, status)
			VALUES ($1, NULLIF($2, 0), 'active')
			RETURNING id, student_id, COALESCE(assigned_curator_staff_id, 0), status, created_at, updated_at
		`, studentID, curatorID).Scan(
			&conversation.ID, &conversation.StudentID, &conversation.AssignedCuratorStaffID,
			&conversation.Status, &conversation.CreatedAt, &conversation.UpdatedAt,
		)
	}
	if err != nil {
		return domain.Conversation{}, 0, 0, mapDatabaseError("получить или создать диалог", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO "user".conversation_participants (conversation_id, student_id)
		VALUES ($1, $2)
		ON CONFLICT (conversation_id, student_id) WHERE student_id IS NOT NULL DO NOTHING
	`, conversation.ID, studentID); err != nil {
		return domain.Conversation{}, 0, 0, mapDatabaseError("добавить ученика в диалог", err)
	}
	var studentParticipantID int64
	if err := tx.QueryRow(ctx, `
		SELECT id FROM "user".conversation_participants
		WHERE conversation_id = $1 AND student_id = $2 AND left_at IS NULL
	`, conversation.ID, studentID).Scan(&studentParticipantID); err != nil {
		return domain.Conversation{}, 0, 0, mapDatabaseError("получить участника-ученика", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE "user".conversation_participants SET left_at = GREATEST(clock_timestamp(), joined_at)
		WHERE conversation_id = $1 AND staff_id IS NOT NULL
		  AND left_at IS NULL AND staff_id <> $2
	`, conversation.ID, curatorID); err != nil {
		return domain.Conversation{}, 0, 0, mapDatabaseError("закрыть прежних участников-кураторов", err)
	}
	var curatorParticipantID int64
	if curatorID > 0 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO "user".conversation_participants (conversation_id, staff_id)
			VALUES ($1, $2)
			ON CONFLICT (conversation_id, staff_id)
			WHERE staff_id IS NOT NULL AND left_at IS NULL DO NOTHING
		`, conversation.ID, curatorID); err != nil {
			return domain.Conversation{}, 0, 0, mapDatabaseError("добавить текущего куратора", err)
		}
		if err := tx.QueryRow(ctx, `
			SELECT id FROM "user".conversation_participants
			WHERE conversation_id = $1 AND staff_id = $2 AND left_at IS NULL
		`, conversation.ID, curatorID).Scan(&curatorParticipantID); err != nil {
			return domain.Conversation{}, 0, 0, mapDatabaseError("получить участника-куратора", err)
		}
	}
	if conversation.AssignedCuratorStaffID != curatorID {
		if _, err := tx.Exec(ctx, `UPDATE "user".conversations SET assigned_curator_staff_id = NULLIF($2, 0), updated_at = now() WHERE id = $1`, conversation.ID, curatorID); err != nil {
			return domain.Conversation{}, 0, 0, mapDatabaseError("синхронизировать куратора диалога", err)
		}
		conversation.AssignedCuratorStaffID = curatorID
	}
	return conversation, studentParticipantID, curatorParticipantID, nil
}

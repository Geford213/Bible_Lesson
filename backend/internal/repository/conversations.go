package repository

import (
	"context"
	"errors"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ConversationRepository struct {
	pool          *scopedPool
	runtimeRunner platformTransactionRunner
	systemRunner  platformTransactionRunner
}

func NewConversationRepository(pool *pgxpool.Pool) *ConversationRepository {
	return NewConversationRepositoryWithPools(pool, pool)
}

// NewConversationRepositoryWithPools uses runtime by default. Curator methods
// opt into the trusted pool explicitly after receiving the staff actor identity.
func NewConversationRepositoryWithPools(studentPool, systemPool *pgxpool.Pool) *ConversationRepository {
	return &ConversationRepository{
		pool:          newScopedPoolWithPools(studentPool, systemPool),
		runtimeRunner: platformpostgres.NewTransactionRunner(studentPool),
		systemRunner:  platformpostgres.NewTransactionRunner(systemPool),
	}
}

// GetOrCreateForStudent сериализует создание через блокировку строки ученика.
// GetForStudent читает существующий активный диалог, не создавая участников и не меняя состояние.

var ErrNoAvailableCoordinator = errNoAvailableCoordinator

// EnsureCourseCoordinatorInTransaction allocates or restores the current
// curator inside the caller-owned Learning StudentUnitOfWork transaction.
// It deliberately does not begin, commit or roll back a transaction.
func (r *ConversationRepository) EnsureCourseCoordinatorInTransaction(
	ctx context.Context,
	studentID int64,
) (int64, error) {
	if r == nil || r.pool == nil || r.pool.systemPool == nil || studentID <= 0 {
		return 0, ErrInvalidInput
	}
	executor, transactionStudentID, ok := platformpostgres.StudentTransactionFromContext(ctx)
	if !ok || transactionStudentID != studentID {
		return 0, ErrInvalidState
	}
	if err := ensureCoordinatorAssignedTx(
		ctx, executor, r.pool.systemPool, studentID, "student.curator.auto_assign",
	); err != nil {
		return 0, err
	}
	return currentCuratorTx(ctx, executor, studentID)
}

func (r *ConversationRepository) GetForStudent(ctx context.Context, studentID int64) (domain.Conversation, error) {
	ctx = withStudentRLS(ctx, studentID)
	if studentID <= 0 {
		return domain.Conversation{}, ErrInvalidInput
	}
	queryCtx, executor, err := r.executorForStudent(ctx, studentID)
	if err != nil {
		return domain.Conversation{}, err
	}
	var conversation domain.Conversation
	err = executor.QueryRow(queryCtx, `
		SELECT conversation.id, conversation.student_id,
		       COALESCE(conversation.assigned_curator_staff_id, 0),
		       conversation.status, conversation.created_at, conversation.updated_at
		FROM conversations conversation
		JOIN students student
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
	var conversation domain.Conversation
	err := withinPlatformTransaction(ctx, r.transactionRunner(ctx), func(transactionCtx context.Context, _ platformpostgres.Executor) error {
		queryCtx, executor, err := r.executorForStudent(transactionCtx, studentID)
		if err != nil {
			return err
		}
		if _, err := lockActiveStudent(queryCtx, executor, studentID); err != nil {
			return err
		}
		value, _, _, err := getOrCreateConversationTx(queryCtx, executor, studentID)
		if err != nil {
			return err
		}
		conversation = value
		return nil
	})
	if err != nil {
		return domain.Conversation{}, err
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
	var conversation domain.Conversation
	err := withinPlatformTransaction(ctx, r.transactionRunner(ctx), func(transactionCtx context.Context, _ platformpostgres.Executor) error {
		queryCtx, executor, err := r.executorForStudent(transactionCtx, studentID)
		if err != nil {
			return err
		}
		var authorized bool
		if err := executor.QueryRow(queryCtx, `
			SELECT EXISTS (
				SELECT 1
				FROM students student
				JOIN student_curator_assignments assignment
				  ON assignment.student_id = student.id
				 AND assignment.curator_staff_id = $2
				 AND assignment.status = 'active'
				JOIN staff_accounts staff
				  ON staff.id = assignment.curator_staff_id
				 AND staff.account_status = 'active'
				JOIN staff_role_assignments role_assignment
				  ON role_assignment.staff_id = staff.id AND role_assignment.revoked_at IS NULL
				JOIN staff_roles role
				  ON role.id = role_assignment.role_id AND role.role_code IN ('curator', 'administrator')
				WHERE student.id = $1 AND student.account_status = 'active'
			)
		`, studentID, curatorStaffID).Scan(&authorized); err != nil {
			return mapDatabaseError("предварительно проверить назначение куратора для диалога", err)
		}
		if !authorized {
			return ErrNotFound
		}
		if _, err := lockActiveStudent(queryCtx, executor, studentID); err != nil {
			return err
		}
		currentCuratorID, err := currentCuratorTx(queryCtx, executor, studentID)
		if errors.Is(err, ErrInvalidState) || (err == nil && currentCuratorID != curatorStaffID) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		value, _, _, err := getOrCreateConversationTx(queryCtx, executor, studentID)
		if err != nil {
			return err
		}
		if value.AssignedCuratorStaffID != curatorStaffID {
			return ErrNotFound
		}
		conversation = value
		return nil
	})
	if err != nil {
		return domain.Conversation{}, err
	}
	return conversation, nil
}

func lockActiveStudent(ctx context.Context, tx platformpostgres.Executor, studentID int64) (int64, error) {
	var telegramID int64
	var status string
	err := tx.QueryRow(ctx, `
		SELECT telegram_id, account_status FROM students WHERE id = $1 FOR UPDATE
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

func currentCuratorTx(ctx context.Context, tx platformpostgres.Executor, studentID int64) (int64, error) {
	var curatorID int64
	err := tx.QueryRow(ctx, `
		SELECT assignment.curator_staff_id
		FROM student_curator_assignments assignment
		JOIN staff_accounts staff ON staff.id = assignment.curator_staff_id
		JOIN staff_role_assignments role_assignment
		  ON role_assignment.staff_id = staff.id AND role_assignment.revoked_at IS NULL
		JOIN staff_roles role
		  ON role.id = role_assignment.role_id AND role.role_code IN ('curator', 'administrator')
		WHERE assignment.student_id = $1 AND assignment.status = 'active'
		  AND staff.account_status = 'active'
		ORDER BY assignment.assigned_at DESC, assignment.id DESC
		LIMIT 1 FOR UPDATE OF assignment
	`, studentID).Scan(&curatorID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrInvalidState
	}
	if err != nil {
		return 0, mapDatabaseError("получить текущего куратора", err)
	}
	return curatorID, nil
}

var errNoAvailableCoordinator = errors.New("no active curator")

// ensureCoordinatorAssignedTx reuses an active assignment or assigns the least-loaded
// active curator. Telegram linkage is only used for notification delivery. The student row must already be locked.
// Global load data is read only through the dedicated bible_system pool. The runtime
// transaction retains the advisory lock until the assignment commits, so concurrent
// automatic allocations see the committed load from the previous allocation.
func ensureCoordinatorAssignedTx(
	ctx context.Context,
	tx platformpostgres.Executor,
	systemPool *pgxpool.Pool,
	studentID int64,
	auditAction string,
) error {
	if _, err := currentCuratorTx(ctx, tx, studentID); err == nil {
		return nil
	} else if !errors.Is(err, ErrInvalidState) {
		return err
	}
	if systemPool == nil {
		return errors.New("trusted bible_system PostgreSQL pool is not configured")
	}

	// Serialize automatic allocations in the student transaction. The lock is
	// held until the caller commits, while the separate system pool performs
	// only the global read needed to rank eligible coordinators.
	const automaticAssignmentLock = "student_curator_assignments:automatic_least_loaded"
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", automaticAssignmentLock); err != nil {
		return mapDatabaseError("сериализовать автоматическое распределение учеников", err)
	}

	var previousCuratorID pgtype.Int8
	err := tx.QueryRow(ctx, `
		SELECT curator_staff_id
		FROM student_curator_assignments
		WHERE student_id = $1 AND status = 'active'
		ORDER BY assigned_at DESC, id DESC
		LIMIT 1 FOR UPDATE
	`, studentID).Scan(&previousCuratorID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return mapDatabaseError("получить прежнее назначение перед выбором координатора", err)
	}

	excludedCuratorIDs := make([]int64, 0, 2)
	for {
		var curatorStaffID int64
		err := systemPool.QueryRow(ctx, `
			SELECT staff.id
			FROM public.staff_accounts staff
			WHERE staff.account_status = 'active'
			  AND EXISTS (
			      SELECT 1
			      FROM public.staff_role_assignments role_assignment
			      JOIN public.staff_roles role ON role.id = role_assignment.role_id
			      WHERE role_assignment.staff_id = staff.id
			        AND role_assignment.revoked_at IS NULL
			        AND role.role_code = 'curator'
			  )
			  AND NOT (staff.id = ANY($1::BIGINT[]))
			ORDER BY (
			    SELECT count(*)
			    FROM public.student_curator_assignments assignment
			    JOIN public.students student ON student.id = assignment.student_id
			    WHERE assignment.curator_staff_id = staff.id
			      AND assignment.status = 'active'
			      AND student.account_status = 'active'
			), staff.id
			LIMIT 1
		`, excludedCuratorIDs).Scan(&curatorStaffID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoAvailableCoordinator
		}
		if err != nil {
			return mapDatabaseError("получить глобальную нагрузку координаторов через bible_system", err)
		}

		// Recheck and lock the candidate in the original runtime transaction.
		// If the account or curator role changed after the system-pool read,
		// exclude that candidate and ask bible_system for the next eligible one.
		var lockedCuratorID int64
		err = tx.QueryRow(ctx, `
			SELECT staff.id
			FROM public.staff_accounts staff
			JOIN public.staff_role_assignments role_assignment
			  ON role_assignment.staff_id = staff.id
			 AND role_assignment.revoked_at IS NULL
			JOIN public.staff_roles role
			  ON role.id = role_assignment.role_id
			 AND role.role_code = 'curator'
			WHERE staff.id = $1
			  AND staff.account_status = 'active'
			FOR UPDATE OF staff, role_assignment
		`, curatorStaffID).Scan(&lockedCuratorID)
		if errors.Is(err, pgx.ErrNoRows) {
			excludedCuratorIDs = append(excludedCuratorIDs, curatorStaffID)
			continue
		}
		if err != nil {
			return mapDatabaseError("повторно проверить и заблокировать выбранного координатора", err)
		}

		return assignStudentCuratorTx(
			ctx, tx, studentID, lockedCuratorID, nil, previousCuratorID, auditAction,
		)
	}
}

func assignSupportCoordinatorTx(ctx context.Context, tx platformpostgres.Executor, systemPool *pgxpool.Pool, studentID int64) error {
	err := ensureCoordinatorAssignedTx(ctx, tx, systemPool, studentID, "student.curator.support_assign")
	if errors.Is(err, errNoAvailableCoordinator) {
		return ErrInvalidState
	}
	return err
}

// assignCourseCoordinatorTx is used only for curator-mode course runs. It does not
// change the student's saved learning mode; it only ensures a current coordinator.
func assignCourseCoordinatorTx(ctx context.Context, tx platformpostgres.Executor, systemPool *pgxpool.Pool, studentID int64) error {
	err := ensureCoordinatorAssignedTx(ctx, tx, systemPool, studentID, "student.curator.course_assign")
	if errors.Is(err, errNoAvailableCoordinator) {
		return domain.ErrNoCurator
	}
	return err
}

func getOrCreateConversationTx(ctx context.Context, tx platformpostgres.Executor, studentID int64) (domain.Conversation, int64, int64, error) {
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
		FROM conversations
		WHERE student_id = $1 AND status = 'active'
		ORDER BY created_at DESC, id DESC LIMIT 1 FOR UPDATE
	`, studentID).Scan(
		&conversation.ID, &conversation.StudentID, &conversation.AssignedCuratorStaffID,
		&conversation.Status, &conversation.CreatedAt, &conversation.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `
			INSERT INTO conversations (student_id, assigned_curator_staff_id, status)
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
		INSERT INTO conversation_participants (conversation_id, student_id)
		VALUES ($1, $2)
		ON CONFLICT (conversation_id, student_id) WHERE student_id IS NOT NULL DO NOTHING
	`, conversation.ID, studentID); err != nil {
		return domain.Conversation{}, 0, 0, mapDatabaseError("добавить ученика в диалог", err)
	}
	var studentParticipantID int64
	if err := tx.QueryRow(ctx, `
		SELECT id FROM conversation_participants
		WHERE conversation_id = $1 AND student_id = $2 AND left_at IS NULL
	`, conversation.ID, studentID).Scan(&studentParticipantID); err != nil {
		return domain.Conversation{}, 0, 0, mapDatabaseError("получить участника-ученика", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE conversation_participants SET left_at = GREATEST(clock_timestamp(), joined_at)
		WHERE conversation_id = $1 AND staff_id IS NOT NULL
		  AND left_at IS NULL AND staff_id <> $2
	`, conversation.ID, curatorID); err != nil {
		return domain.Conversation{}, 0, 0, mapDatabaseError("закрыть прежних участников-кураторов", err)
	}
	var curatorParticipantID int64
	if curatorID > 0 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO conversation_participants (conversation_id, staff_id)
			VALUES ($1, $2)
			ON CONFLICT (conversation_id, staff_id)
			WHERE staff_id IS NOT NULL AND left_at IS NULL DO NOTHING
		`, conversation.ID, curatorID); err != nil {
			return domain.Conversation{}, 0, 0, mapDatabaseError("добавить текущего куратора", err)
		}
		if err := tx.QueryRow(ctx, `
			SELECT id FROM conversation_participants
			WHERE conversation_id = $1 AND staff_id = $2 AND left_at IS NULL
		`, conversation.ID, curatorID).Scan(&curatorParticipantID); err != nil {
			return domain.Conversation{}, 0, 0, mapDatabaseError("получить участника-куратора", err)
		}
	}
	if conversation.AssignedCuratorStaffID != curatorID {
		if _, err := tx.Exec(ctx, "UPDATE conversations SET assigned_curator_staff_id = NULLIF($2, 0), updated_at = now() WHERE id = $1", conversation.ID, curatorID); err != nil {
			return domain.Conversation{}, 0, 0, mapDatabaseError("синхронизировать куратора диалога", err)
		}
		conversation.AssignedCuratorStaffID = curatorID
	}
	return conversation, studentParticipantID, curatorParticipantID, nil
}

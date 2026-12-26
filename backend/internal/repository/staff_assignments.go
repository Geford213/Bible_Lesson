package repository

import (
	"context"
	"errors"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	platformpostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/platform/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// AssignStudentCurator assigns or transfers a student under a curator in one transaction.
// It updates active conversations in the same transaction so a transfer is reflected consistently.
func (r *StaffManagementRepository) AssignStudentCurator(ctx context.Context, actorID, studentID, curatorStaffID int64) error {
	if actorID <= 0 || studentID <= 0 || curatorStaffID <= 0 {
		return ErrInvalidInput
	}
	if r == nil || r.pool == nil || r.systemRunner == nil {
		return ErrInvalidState
	}
	if err := validateStandaloneSystemTransactionContext(ctx); err != nil {
		return err
	}
	return withinSystemPlatformTransaction(ctx, r.systemRunner, func(transactionCtx context.Context, tx platformpostgres.Executor) error {
		ctx = transactionCtx
		var adminRoleID int64
		if err := tx.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = 'administrator'").Scan(&adminRoleID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrInvalidState
			}
			return mapDatabaseError("заблокировать роль администратора при назначении куратора", err)
		}
		var actorIsAdmin bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM staff_role_assignments assignment
				JOIN staff_accounts actor ON actor.id = assignment.staff_id
				WHERE assignment.staff_id = $1 AND assignment.role_id = $2
				  AND assignment.revoked_at IS NULL AND actor.account_status = 'active'
			)
		`, actorID, adminRoleID).Scan(&actorIsAdmin); err != nil {
			return mapDatabaseError("проверить право назначать куратора", err)
		}
		if !actorIsAdmin {
			return ErrInvalidState
		}

		var studentStatus string
		if err := tx.QueryRow(ctx, "SELECT account_status FROM students WHERE id = $1 FOR UPDATE", studentID).Scan(&studentStatus); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return mapDatabaseError("проверить ученика для назначения куратора", err)
		}
		if studentStatus != "active" {
			return ErrInvalidState
		}

		var curatorStatus string
		if err := tx.QueryRow(ctx, `
			SELECT staff.account_status
			FROM staff_accounts staff
			JOIN staff_role_assignments assignment ON assignment.staff_id = staff.id AND assignment.revoked_at IS NULL
			JOIN staff_roles role ON role.id = assignment.role_id AND role.role_code = 'curator'
			WHERE staff.id = $1
			FOR UPDATE OF staff
		`, curatorStaffID).Scan(&curatorStatus); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return mapDatabaseError("проверить назначаемого куратора", err)
		}
		if curatorStatus != "active" {
			return ErrInvalidState
		}

		var previousCuratorID pgtype.Int8
		if err := tx.QueryRow(ctx, `
			SELECT curator_staff_id FROM student_curator_assignments
			WHERE student_id = $1 AND status = 'active'
			ORDER BY assigned_at DESC, id DESC LIMIT 1 FOR UPDATE
		`, studentID).Scan(&previousCuratorID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return mapDatabaseError("получить текущее назначение куратора", err)
		}
		action := "student.curator.assign"
		if previousCuratorID.Valid {
			action = "student.curator.transfer"
		}
		if err := assignStudentCuratorTx(ctx, tx, studentID, curatorStaffID, &actorID, previousCuratorID, action); err != nil {
			return err
		}
		return nil
	})
}

// EnsureStudentAssigned preserves an existing active assignment and otherwise
// allocates the least-loaded active curator under the same runtime transaction
// and RLS scope used by Learning/Conversations.
func (r *StaffManagementRepository) EnsureStudentAssigned(ctx context.Context, studentID int64) error {
	if r == nil || r.pool == nil || r.studentRunner == nil || studentID <= 0 {
		return ErrInvalidInput
	}
	return withinPlatformTransaction(ctx, r.studentRunner, func(transactionCtx context.Context, executor platformpostgres.Executor) error {
		scopedCtx, err := withStudentTransactionScope(transactionCtx, executor, studentID)
		if err != nil {
			return err
		}
		if _, err := lockActiveStudent(scopedCtx, executor, studentID); err != nil {
			return err
		}
		if err := ensureCoordinatorAssignedTx(scopedCtx, executor, r.pool, studentID, "student.curator.auto_assign"); err != nil {
			if errors.Is(err, errNoAvailableCoordinator) {
				return domain.ErrNoCurator
			}
			return err
		}
		return nil
	})
}

func assignStudentCuratorTx(
	ctx context.Context,
	tx platformpostgres.Executor,
	studentID, curatorStaffID int64,
	actorStaffID *int64,
	previousCuratorID pgtype.Int8,
	action string,
) error {
	var assignedByStaffID any
	var auditActorID any
	if actorStaffID != nil {
		assignedByStaffID = *actorStaffID
		auditActorID = *actorStaffID
	}

	if previousCuratorID.Valid && previousCuratorID.Int64 == curatorStaffID {
		if _, err := tx.Exec(ctx, `
			UPDATE course_enrollments
			SET curator_staff_id = $2,
			    status = CASE WHEN status = 'awaiting_curator' THEN 'in_progress' ELSE status END,
			    updated_at = now()
			WHERE student_id = $1 AND mode = 'curator'
			  AND (
			    status IN ('in_progress', 'awaiting_curator')
			    OR (
			        status = 'completed'
			        AND EXISTS (
			            SELECT 1
			            FROM course_enrollment_lessons cel
			            JOIN lesson_enrollments lesson
			              ON lesson.course_enrollment_id = cel.course_enrollment_id
			             AND lesson.lesson_id = cel.lesson_id
			             AND lesson.lesson_version_id = cel.lesson_version_id
			            JOIN lesson_questions question
			              ON question.lesson_version_id = cel.lesson_version_id
			            JOIN LATERAL (
			                SELECT attempt.id, attempt.processing_status
			                FROM answer_attempts attempt
			                WHERE attempt.enrollment_id = lesson.id
			                  AND attempt.question_id = question.id
			                ORDER BY attempt.created_at DESC, attempt.id DESC
			                LIMIT 1
			            ) latest ON TRUE
			            LEFT JOIN answer_attempt_reviews review
			              ON review.answer_attempt_id = latest.id
			            WHERE cel.course_enrollment_id = course_enrollments.id
			              AND lesson.status = 'completed'
			              AND latest.processing_status = 'pending'
			              AND review.id IS NULL
			        )
			    )
			)
		`, studentID, curatorStaffID); err != nil {
			return mapDatabaseError("синхронизировать куратора активного курса", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE conversations SET assigned_curator_staff_id = $2, updated_at = now()
			WHERE student_id = $1 AND status = 'active'
		`, studentID, curatorStaffID); err != nil {
			return mapDatabaseError("синхронизировать назначение куратора в диалогах", err)
		}
		if err := ensureStudentConversationTx(ctx, tx, studentID, curatorStaffID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE conversation_participants participant
			SET left_at = GREATEST(clock_timestamp(), participant.joined_at)
			FROM conversations conversation
			WHERE conversation.id = participant.conversation_id
			  AND conversation.student_id = $1 AND conversation.status = 'active'
			  AND participant.staff_id IS NOT NULL AND participant.left_at IS NULL
			  AND participant.staff_id <> $2
		`, studentID, curatorStaffID); err != nil {
			return mapDatabaseError("синхронизировать прежние участия кураторов", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO conversation_participants (conversation_id, staff_id)
			SELECT conversation.id, $2
			FROM conversations conversation
			WHERE conversation.student_id = $1 AND conversation.status = 'active'
			ON CONFLICT (conversation_id, staff_id)
			WHERE staff_id IS NOT NULL AND left_at IS NULL DO NOTHING
		`, studentID, curatorStaffID); err != nil {
			return mapDatabaseError("синхронизировать участие текущего куратора", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO conversation_message_reads (message_id, participant_id, conversation_id)
			SELECT message.id, participant.id, message.conversation_id
			FROM conversations conversation
			JOIN conversation_participants participant
			  ON participant.conversation_id = conversation.id
			 AND participant.staff_id = $2 AND participant.left_at IS NULL
			JOIN conversation_messages message ON message.conversation_id = conversation.id
			WHERE conversation.student_id = $1 AND conversation.status = 'active'
			ON CONFLICT (message_id, participant_id) DO NOTHING
		`, studentID, curatorStaffID); err != nil {
			return mapDatabaseError("отметить прежнюю историю прочитанной для текущего куратора", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE conversation_participants participant
			SET last_read_at = now()
			FROM conversations conversation
			WHERE conversation.id = participant.conversation_id
			  AND conversation.student_id = $1 AND conversation.status = 'active'
			  AND participant.staff_id = $2 AND participant.left_at IS NULL
		`, studentID, curatorStaffID); err != nil {
			return mapDatabaseError("обновить отметку прочтения текущего куратора", err)
		}
		return nil
	}
	if previousCuratorID.Valid {
		if _, err := tx.Exec(ctx, `
			UPDATE student_curator_assignments
		SET status = 'ended',
		    ended_at = GREATEST(clock_timestamp(), assigned_at)
			WHERE student_id = $1 AND status = 'active'
		`, studentID); err != nil {
			return mapDatabaseError("завершить предыдущее назначение куратора", err)
		}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO student_curator_assignments (student_id, curator_staff_id, assigned_by_staff_id)
		VALUES ($1, $2, $3)
	`, studentID, curatorStaffID, assignedByStaffID); err != nil {
		return mapDatabaseError("создать назначение куратора", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE conversations SET assigned_curator_staff_id = $2, updated_at = now()
		WHERE student_id = $1 AND status = 'active'
	`, studentID, curatorStaffID); err != nil {
		return mapDatabaseError("обновить назначение куратора в активных диалогах", err)
	}
	if err := ensureStudentConversationTx(ctx, tx, studentID, curatorStaffID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE course_enrollments
		SET curator_staff_id = $2,
		    status = CASE WHEN status = 'awaiting_curator' THEN 'in_progress' ELSE status END,
		    updated_at = now()
		WHERE student_id = $1 AND mode = 'curator'
		  AND (
			    status IN ('in_progress', 'awaiting_curator')
			    OR (
			        status = 'completed'
			        AND EXISTS (
			            SELECT 1
			            FROM course_enrollment_lessons cel
			            JOIN lesson_enrollments lesson
			              ON lesson.course_enrollment_id = cel.course_enrollment_id
			             AND lesson.lesson_id = cel.lesson_id
			             AND lesson.lesson_version_id = cel.lesson_version_id
			            JOIN lesson_questions question
			              ON question.lesson_version_id = cel.lesson_version_id
			            JOIN LATERAL (
			                SELECT attempt.id, attempt.processing_status
			                FROM answer_attempts attempt
			                WHERE attempt.enrollment_id = lesson.id
			                  AND attempt.question_id = question.id
			                ORDER BY attempt.created_at DESC, attempt.id DESC
			                LIMIT 1
			            ) latest ON TRUE
			            LEFT JOIN answer_attempt_reviews review
			              ON review.answer_attempt_id = latest.id
			            WHERE cel.course_enrollment_id = course_enrollments.id
			              AND lesson.status = 'completed'
			              AND latest.processing_status = 'pending'
			              AND review.id IS NULL
			        )
			    )
			)
	`, studentID, curatorStaffID); err != nil {
		return mapDatabaseError("передать активный курс новому куратору", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE conversation_participants participant
		SET left_at = GREATEST(clock_timestamp(), participant.joined_at)
		FROM conversations conversation
		WHERE conversation.id = participant.conversation_id
		  AND conversation.student_id = $1 AND conversation.status = 'active'
		  AND participant.staff_id IS NOT NULL AND participant.left_at IS NULL
		  AND participant.staff_id <> $2
	`, studentID, curatorStaffID); err != nil {
		return mapDatabaseError("завершить участие прежнего куратора в диалогах", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO conversation_participants (conversation_id, staff_id)
		SELECT conversation.id, $2
		FROM conversations conversation
		WHERE conversation.student_id = $1 AND conversation.status = 'active'
		ON CONFLICT (conversation_id, staff_id)
		WHERE staff_id IS NOT NULL AND left_at IS NULL DO NOTHING
	`, studentID, curatorStaffID); err != nil {
		return mapDatabaseError("добавить нового куратора в диалоги", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO conversation_message_reads (message_id, participant_id, conversation_id)
		SELECT message.id, participant.id, message.conversation_id
		FROM conversations conversation
		JOIN conversation_participants participant
		  ON participant.conversation_id = conversation.id
		 AND participant.staff_id = $2 AND participant.left_at IS NULL
		JOIN conversation_messages message ON message.conversation_id = conversation.id
		WHERE conversation.student_id = $1 AND conversation.status = 'active'
		ON CONFLICT (message_id, participant_id) DO NOTHING
	`, studentID, curatorStaffID); err != nil {
		return mapDatabaseError("отметить прежнюю историю прочитанной для нового куратора", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE conversation_participants participant
		SET last_read_at = now()
		FROM conversations conversation
		WHERE conversation.id = participant.conversation_id
		  AND conversation.student_id = $1 AND conversation.status = 'active'
		  AND participant.staff_id = $2 AND participant.left_at IS NULL
	`, studentID, curatorStaffID); err != nil {
		return mapDatabaseError("обновить отметку прочтения нового куратора", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, $2, 'student', $3,
		        jsonb_build_object('curator_staff_id', $4::bigint, 'previous_curator_staff_id', $5::bigint))
	`, auditActorID, action, studentID, curatorStaffID, nullableInt64(previousCuratorID)); err != nil {
		return mapDatabaseError("записать аудит назначения куратора", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE conversation_message_deliveries delivery
		SET delivery_status = 'pending', recipient_staff_id = $2,
		    attempt_count = 0, next_attempt_at = now(), locked_at = NULL,
		    last_error_code = NULL, last_error_at = NULL, updated_at = now()
		FROM conversation_messages message
		JOIN conversations conversation ON conversation.id = message.conversation_id
		WHERE delivery.message_id = message.id AND conversation.student_id = $1
		  AND conversation.status = 'active' AND delivery.channel = 'curator_telegram'
		  AND delivery.delivery_status IN ('pending', 'retry', 'failed', 'processing', 'cancelled')
	`, studentID, curatorStaffID); err != nil {
		return mapDatabaseError("перенаправить незавершённые уведомления новому куратору", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE conversation_response_waits wait
		SET curator_staff_id = $2, updated_at = now()
		FROM conversations conversation
		WHERE conversation.id = wait.conversation_id
		  AND conversation.student_id = $1 AND conversation.status = 'active'
		  AND wait.responded_at IS NULL
	`, studentID, curatorStaffID); err != nil {
		return mapDatabaseError("обновить ответственного в состоянии ожидания ответа", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE conversation_message_deliveries delivery
		SET delivery_status = 'pending', recipient_staff_id = $2,
		    attempt_count = 0, next_attempt_at = GREATEST(delivery.next_attempt_at, now()),
		    locked_at = NULL, last_error_code = NULL, last_error_at = NULL, updated_at = now()
		FROM conversation_response_waits wait
		JOIN conversations conversation ON conversation.id = wait.conversation_id
		WHERE delivery.response_wait_id = wait.id
		  AND delivery.response_wait_generation = wait.generation
		  AND delivery.message_id = wait.student_message_id
		  AND conversation.student_id = $1 AND conversation.status = 'active'
		  AND wait.responded_at IS NULL
		  AND delivery.channel IN ('curator_reminder_4h', 'curator_reminder_24h')
		  AND delivery.delivery_status IN ('pending', 'retry', 'failed', 'processing', 'cancelled')
	`, studentID, curatorStaffID); err != nil {
		return mapDatabaseError("перенаправить напоминания новому куратору", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO conversation_message_deliveries
			(message_id, channel, recipient_staff_id, delivery_status, next_attempt_at,
			 response_wait_id, response_wait_generation)
		SELECT wait.student_message_id, 'curator_transfer', $2, 'pending', now(),
		       wait.id, wait.generation
		FROM conversation_response_waits wait
		JOIN conversations conversation ON conversation.id = wait.conversation_id
		WHERE conversation.student_id = $1 AND conversation.status = 'active'
		  AND conversation.assigned_curator_staff_id = $2
		  AND wait.curator_staff_id = $2 AND wait.responded_at IS NULL
		ON CONFLICT (response_wait_id, response_wait_generation, channel)
		WHERE response_wait_id IS NOT NULL
		DO UPDATE SET recipient_staff_id = EXCLUDED.recipient_staff_id,
			delivery_status = 'pending', attempt_count = 0, next_attempt_at = now(),
			locked_at = NULL, last_error_code = NULL, last_error_at = NULL, updated_at = now()
	`, studentID, curatorStaffID); err != nil {
		return mapDatabaseError("создать уведомление о передаче диалога новому куратору", err)
	}
	return nil
}

// ensureStudentConversationTx creates the student's chat at assignment time.
// The student row is already locked by the caller, so concurrent assignment paths
// cannot create more than one active conversation for the same student.
func ensureStudentConversationTx(ctx context.Context, tx platformpostgres.Executor, studentID, curatorStaffID int64) error {
	var conversationID int64
	err := tx.QueryRow(ctx, `
		SELECT id
		FROM conversations
		WHERE student_id = $1 AND status = 'active'
		ORDER BY created_at DESC, id DESC
		LIMIT 1
		FOR UPDATE
	`, studentID).Scan(&conversationID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `
			INSERT INTO conversations (student_id, assigned_curator_staff_id, status)
			VALUES ($1, $2, 'active')
			RETURNING id
		`, studentID, curatorStaffID).Scan(&conversationID)
	}
	if err != nil {
		return mapDatabaseError("создать диалог при назначении куратора", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO conversation_participants (conversation_id, student_id)
		VALUES ($1, $2)
		ON CONFLICT (conversation_id, student_id)
		WHERE student_id IS NOT NULL DO NOTHING
	`, conversationID, studentID); err != nil {
		return mapDatabaseError("добавить ученика в новый диалог", err)
	}
	return nil
}

func (r *StaffManagementRepository) EndStudentCuratorAssignment(ctx context.Context, actorID, studentID int64) error {
	if actorID <= 0 || studentID <= 0 {
		return ErrInvalidInput
	}
	if r == nil || r.pool == nil || r.systemRunner == nil {
		return ErrInvalidState
	}
	if err := validateStandaloneSystemTransactionContext(ctx); err != nil {
		return err
	}
	return withinSystemPlatformTransaction(ctx, r.systemRunner, func(transactionCtx context.Context, tx platformpostgres.Executor) error {
		ctx = transactionCtx
		var adminRoleID int64
		if err := tx.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = 'administrator'").Scan(&adminRoleID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrInvalidState
			}
			return mapDatabaseError("заблокировать роль администратора при завершении назначения", err)
		}
		var actorIsAdmin bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM staff_role_assignments assignment
				JOIN staff_accounts actor ON actor.id = assignment.staff_id
				WHERE assignment.staff_id = $1 AND assignment.role_id = $2
				  AND assignment.revoked_at IS NULL AND actor.account_status = 'active'
			)
		`, actorID, adminRoleID).Scan(&actorIsAdmin); err != nil {
			return mapDatabaseError("проверить право завершать назначение куратора", err)
		}
		if !actorIsAdmin {
			return ErrInvalidState
		}
		var lockedStudentID int64
		if err := tx.QueryRow(ctx, "SELECT id FROM students WHERE id = $1 FOR UPDATE", studentID).Scan(&lockedStudentID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return mapDatabaseError("заблокировать ученика при завершении назначения куратора", err)
		}
		var curatorStaffID int64
		if err := tx.QueryRow(ctx, `
			SELECT curator_staff_id FROM student_curator_assignments
			WHERE student_id = $1 AND status = 'active'
			ORDER BY assigned_at DESC, id DESC LIMIT 1 FOR UPDATE
		`, studentID).Scan(&curatorStaffID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return mapDatabaseError("найти активное назначение для завершения", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE student_curator_assignments
			SET status = 'ended',
			    ended_at = GREATEST(clock_timestamp(), assigned_at)
			WHERE student_id = $1 AND status = 'active'
		`, studentID); err != nil {
			return mapDatabaseError("завершить назначение куратора", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE conversations SET assigned_curator_staff_id = NULL, updated_at = now()
			WHERE student_id = $1 AND status = 'active'
		`, studentID); err != nil {
			return mapDatabaseError("снять куратора с активных диалогов", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE course_enrollments
			SET curator_staff_id = NULL, status = 'awaiting_curator', updated_at = now()
			WHERE student_id = $1 AND mode = 'curator' AND status = 'in_progress'
		`, studentID); err != nil {
			return mapDatabaseError("приостановить курс без назначенного куратора", err)
		}

		if _, err := tx.Exec(ctx, `
			UPDATE conversation_participants participant
			SET left_at = GREATEST(clock_timestamp(), participant.joined_at)
			FROM conversations conversation
			WHERE conversation.id = participant.conversation_id
			  AND conversation.student_id = $1 AND conversation.status = 'active'
			  AND participant.staff_id = $2 AND participant.left_at IS NULL
		`, studentID, curatorStaffID); err != nil {
			return mapDatabaseError("завершить участие куратора в диалогах", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
			VALUES ($1, 'student.curator.end', 'student', $2,
			        jsonb_build_object('previous_curator_staff_id', $3::bigint))
		`, actorID, studentID, curatorStaffID); err != nil {
			return mapDatabaseError("записать аудит завершения назначения куратора", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE conversation_response_waits wait
			SET curator_staff_id = NULL, updated_at = now()
			FROM conversations conversation
			WHERE conversation.id = wait.conversation_id
			  AND conversation.student_id = $1 AND wait.responded_at IS NULL
		`, studentID); err != nil {
			return mapDatabaseError("снять ответственного в состоянии ожидания ответа", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE conversation_message_deliveries delivery
			SET delivery_status = 'pending', recipient_staff_id = NULL,
			    attempt_count = 0, next_attempt_at = GREATEST(delivery.next_attempt_at, now()),
			    locked_at = NULL, last_error_code = NULL, last_error_at = NULL, updated_at = now()
			FROM conversation_response_waits wait
			JOIN conversations conversation ON conversation.id = wait.conversation_id
			WHERE delivery.response_wait_id = wait.id
			  AND delivery.response_wait_generation = wait.generation
			  AND delivery.message_id = wait.student_message_id
			  AND conversation.student_id = $1 AND wait.responded_at IS NULL
			  AND delivery.channel IN ('curator_reminder_4h', 'curator_reminder_24h')
			  AND delivery.delivery_status IN ('pending', 'retry', 'failed', 'processing')
		`, studentID); err != nil {
			return mapDatabaseError("приостановить напоминания без назначенного куратора", err)
		}
		return nil
	})
}

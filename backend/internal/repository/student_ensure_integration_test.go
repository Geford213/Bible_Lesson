package repository

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestEnsureByTelegramIDOnlyWritesWhenNeeded(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	repo := NewStudentRepository(pool)
	telegramID := time.Now().UnixNano()
	username := "initial_user"
	preferredName := "Initial"
	params := EnsureStudentParams{
		TelegramID: telegramID, DisplayName: "Initial Display",
		TelegramUsername: &username, PreferredName: &preferredName,
	}
	student, err := repo.EnsureByTelegramID(ctx, params)
	if err != nil {
		t.Fatalf("первичная регистрация: %v", err)
	}

	// Повторный callback в пределах минуты не должен физически обновлять строку.
	const sentinel = "2000-01-01 00:00:00+00"
	if _, err := pool.Exec(ctx, `
		UPDATE students
		SET last_active_at = now(), updated_at = $2::timestamptz
		WHERE id = $1
	`, student.ID, sentinel); err != nil {
		t.Fatalf("подготовить строку для проверки повторной регистрации: %v", err)
	}
	before := readStudentWriteState(t, ctx, pool, student.ID)
	again, err := repo.EnsureByTelegramID(ctx, params)
	if err != nil {
		t.Fatalf("повторная регистрация: %v", err)
	}
	after := readStudentWriteState(t, ctx, pool, student.ID)
	if again.ID != student.ID {
		t.Fatalf("повторная регистрация изменила внутренний ID: before=%d after=%d", student.ID, again.ID)
	}
	if before.xmin != after.xmin || !before.updatedAt.Equal(after.updatedAt) ||
		!before.lastActiveAt.Equal(after.lastActiveAt) {
		t.Fatalf("повторная регистрация без изменений создала UPDATE: before=%+v after=%+v", before, after)
	}

	// Профиль обновляется при реальном изменении, но preferred_name сохраняет
	// прежнюю семантику: заполняется только пока он NULL.
	changedUsername := "changed_user"
	changed, err := repo.EnsureByTelegramID(ctx, EnsureStudentParams{
		TelegramID: telegramID, DisplayName: "Changed Display",
		TelegramUsername: &changedUsername, PreferredName: stringPointer("Changed Preferred"),
	})
	if err != nil {
		t.Fatalf("обновить изменившийся профиль: %v", err)
	}
	if changed.DisplayName != "Changed Display" || changed.TelegramUsername == nil ||
		*changed.TelegramUsername != changedUsername || changed.PreferredName == nil ||
		*changed.PreferredName != preferredName {
		t.Fatalf("изменения профиля применены неверно: %+v", changed)
	}
	if changed.LastActiveAt == nil || !changed.LastActiveAt.Equal(before.lastActiveAt) {
		t.Fatalf("изменение профиля преждевременно обновило last_active_at: before=%v after=%v", before.lastActiveAt, changed.LastActiveAt)
	}

	// Пока с последней активности прошло меньше минуты, повторный callback
	// не должен менять ни last_active_at, ни updated_at, ни xmin.
	if _, err := pool.Exec(ctx, `
		UPDATE students
		SET last_active_at = now() - interval '30 seconds', updated_at = $2::timestamptz
		WHERE id = $1
	`, student.ID, sentinel); err != nil {
		t.Fatalf("подготовить интервал менее минуты: %v", err)
	}
	before = readStudentWriteState(t, ctx, pool, student.ID)
	if _, err := repo.EnsureByTelegramID(ctx, EnsureStudentParams{
		TelegramID: telegramID, DisplayName: "Changed Display", TelegramUsername: &changedUsername,
	}); err != nil {
		t.Fatalf("проверить ограничение обновления активности: %v", err)
	}
	after = readStudentWriteState(t, ctx, pool, student.ID)
	if before.xmin != after.xmin || !before.updatedAt.Equal(after.updatedAt) ||
		!before.lastActiveAt.Equal(after.lastActiveAt) {
		t.Fatalf("last_active_at обновился раньше минуты: before=%+v after=%+v", before, after)
	}

	// После истечения минуты активность обновляется.
	if _, err := pool.Exec(ctx, `
		UPDATE students
		SET last_active_at = now() - interval '90 seconds', updated_at = $2::timestamptz
		WHERE id = $1
	`, student.ID, sentinel); err != nil {
		t.Fatalf("подготовить интервал более минуты: %v", err)
	}
	due, err := repo.EnsureByTelegramID(ctx, EnsureStudentParams{
		TelegramID: telegramID, DisplayName: "Changed Display", TelegramUsername: &changedUsername,
	})
	if err != nil {
		t.Fatalf("обновить время активности: %v", err)
	}
	if due.LastActiveAt == nil || time.Since(*due.LastActiveAt) > 5*time.Second {
		t.Fatalf("last_active_at не обновился после истечения минуты: %v", due.LastActiveAt)
	}
	if !due.UpdatedAt.After(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("updated_at не обновился вместе с last_active_at: %v", due.UpdatedAt)
	}

	// Допустимый inactive-аккаунт восстанавливается без преждевременного
	// обновления last_active_at.
	if _, err := pool.Exec(ctx, `
		UPDATE students
		SET account_status = 'inactive', last_active_at = now(),
		    updated_at = $2::timestamptz
		WHERE id = $1
	`, student.ID, sentinel); err != nil {
		t.Fatalf("перевести ученика в inactive для теста: %v", err)
	}
	inactiveBefore := readStudentWriteState(t, ctx, pool, student.ID)
	restored, err := repo.EnsureByTelegramID(ctx, EnsureStudentParams{
		TelegramID: telegramID, DisplayName: "Changed Display", TelegramUsername: &changedUsername,
	})
	if err != nil {
		t.Fatalf("восстановить inactive-аккаунт: %v", err)
	}
	if restored.AccountStatus != "active" {
		t.Fatalf("inactive-аккаунт не восстановлен: %+v", restored)
	}
	inactiveAfter := readStudentWriteState(t, ctx, pool, student.ID)
	if inactiveBefore.lastActiveAt.IsZero() || !inactiveBefore.lastActiveAt.Equal(inactiveAfter.lastActiveAt) {
		t.Fatalf("восстановление inactive без необходимости изменило last_active_at: before=%v after=%v", inactiveBefore.lastActiveAt, inactiveAfter.lastActiveAt)
	}

	// Заблокированный аккаунт нельзя восстановить или изменить через Ensure.
	if _, err := pool.Exec(ctx, `
		UPDATE students
		SET account_status = 'blocked', display_name = 'blocked-original'
		WHERE id = $1
	`, student.ID); err != nil {
		t.Fatalf("заблокировать ученика для теста: %v", err)
	}
	_, err = repo.EnsureByTelegramID(ctx, EnsureStudentParams{
		TelegramID: telegramID, DisplayName: "must-not-be-applied",
		TelegramUsername: stringPointer("must_not_be_applied"),
	})
	if !errors.Is(err, ErrInvalidState) {
		t.Fatalf("для заблокированного аккаунта ожидалась ErrInvalidState, получено %v", err)
	}
	var status, displayNameStored string
	if err := pool.QueryRow(ctx, `
		SELECT account_status, display_name FROM students WHERE id = $1
	`, student.ID).Scan(&status, &displayNameStored); err != nil {
		t.Fatalf("проверить заблокированный аккаунт: %v", err)
	}
	if status != "blocked" || displayNameStored != "blocked-original" {
		t.Fatalf("Ensure изменил заблокированный аккаунт: status=%q display_name=%q", status, displayNameStored)
	}
}

func TestEnsureByTelegramIDConcurrentRegistrationIsAtomic(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	repo := NewStudentRepository(pool)
	telegramID := time.Now().UnixNano()
	const workers = 8

	type result struct {
		student Student
		err     error
	}
	results := make(chan result, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			student, err := repo.EnsureByTelegramID(ctx, EnsureStudentParams{
				TelegramID: telegramID, DisplayName: fmt.Sprintf("parallel-%d", telegramID),
			})
			results <- result{student: student, err: err}
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	var studentID int64
	for result := range results {
		if result.err != nil {
			t.Fatalf("параллельная регистрация завершилась ошибкой: %v", result.err)
		}
		if studentID == 0 {
			studentID = result.student.ID
		}
		if result.student.ID != studentID {
			t.Fatalf("для одного Telegram ID созданы разные ученики: %d и %d", studentID, result.student.ID)
		}
	}

	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM students WHERE telegram_id = $1", telegramID).Scan(&count); err != nil {
		t.Fatalf("посчитать записи ученика: %v", err)
	}
	if count != 1 {
		t.Fatalf("для Telegram ID создано %d строк вместо одной", count)
	}
}

type studentWriteState struct {
	xmin         string
	updatedAt    time.Time
	lastActiveAt time.Time
}

func readStudentWriteState(t *testing.T, ctx context.Context, pool *pgxpool.Pool, studentID int64) studentWriteState {
	t.Helper()
	var state studentWriteState
	if err := pool.QueryRow(ctx, `
		SELECT xmin::text, updated_at, last_active_at
		FROM students WHERE id = $1
	`, studentID).Scan(&state.xmin, &state.updatedAt, &state.lastActiveAt); err != nil {
		t.Fatalf("прочитать состояние строки ученика: %v", err)
	}
	return state
}

func stringPointer(value string) *string {
	return &value
}

func TestEnsureCuratorAssignedSelectsLeastLoadedCurator(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	var curatorRoleID, curatorID, studentID int64
	if err := pool.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = 'curator'").Scan(&curatorRoleID); err != nil {
		t.Fatalf("получить роль куратора: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO staff_accounts (display_name, email, password_hash, account_status, telegram_id)
		VALUES ($1, $2, 'test-hash', 'active', $3)
		RETURNING id
	`, "auto-assignment-curator-"+suffix, "auto-assignment-"+suffix+"@example.test", time.Now().UnixNano()).Scan(&curatorID); err != nil {
		t.Fatalf("создать тестового куратора: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO staff_role_assignments (staff_id, role_id) VALUES ($1, $2)
	`, curatorID, curatorRoleID); err != nil {
		t.Fatalf("назначить роль тестовому куратору: %v", err)
	}
	student, err := NewStudentRepository(pool).EnsureByTelegramID(ctx, EnsureStudentParams{
		TelegramID: time.Now().UnixNano(), DisplayName: "Ученик для автоматического распределения",
	})
	if err != nil {
		t.Fatalf("создать тестового ученика: %v", err)
	}
	studentID = student.ID

	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cleanupCancel()
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM audit_events WHERE entity_type = 'student' AND entity_id = $1", studentID); err != nil {
			t.Errorf("очистить аудит автоматического назначения: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM student_curator_assignments WHERE student_id = $1", studentID); err != nil {
			t.Errorf("очистить автоматическое назначение: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, `
			DELETE FROM conversation_participants participant
			USING conversations conversation
			WHERE participant.conversation_id = conversation.id
			  AND conversation.student_id = $1
		`, studentID); err != nil {
			t.Errorf("очистить участника автоматического диалога: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM conversations WHERE student_id = $1", studentID); err != nil {
			t.Errorf("очистить автоматический диалог: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM students WHERE id = $1", studentID); err != nil {
			t.Errorf("очистить тестового ученика: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM staff_role_assignments WHERE staff_id = $1", curatorID); err != nil {
			t.Errorf("очистить роль тестового куратора: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM staff_accounts WHERE id = $1", curatorID); err != nil {
			t.Errorf("очистить тестового куратора: %v", err)
		}
	})

	var expectedCuratorID int64
	if err := pool.QueryRow(ctx, `
		SELECT staff.id
		FROM staff_accounts staff
		WHERE staff.account_status = 'active'
		  AND staff.telegram_id IS NOT NULL
		  AND staff.telegram_id > 0
		  AND EXISTS (
		      SELECT 1
		      FROM staff_role_assignments role_assignment
		      JOIN staff_roles role ON role.id = role_assignment.role_id
		      WHERE role_assignment.staff_id = staff.id
		        AND role_assignment.revoked_at IS NULL
		        AND role.role_code = 'curator'
		  )
		ORDER BY (
		    SELECT count(*)
		    FROM student_curator_assignments assignment
		    JOIN students active_student ON active_student.id = assignment.student_id
		    WHERE assignment.curator_staff_id = staff.id
		      AND assignment.status = 'active'
		      AND active_student.account_status = 'active'
		), staff.id
		LIMIT 1
	`).Scan(&expectedCuratorID); err != nil {
		t.Fatalf("определить наименее загруженного куратора: %v", err)
	}

	repo := NewStudentRepository(pool)
	if err := repo.EnsureCuratorAssigned(ctx, studentID); err != nil {
		t.Fatalf("автоматически назначить куратора: %v", err)
	}
	var assignedCuratorID int64
	if err := pool.QueryRow(ctx, `
		SELECT curator_staff_id
		FROM student_curator_assignments
		WHERE student_id = $1 AND status = 'active'
	`, studentID).Scan(&assignedCuratorID); err != nil {
		t.Fatalf("получить назначенного куратора: %v", err)
	}
	if assignedCuratorID != expectedCuratorID {
		t.Fatalf("назначен куратор %d вместо наименее загруженного %d", assignedCuratorID, expectedCuratorID)
	}

	if err := repo.EnsureCuratorAssigned(ctx, studentID); err != nil {
		t.Fatalf("повторно проверить назначение: %v", err)
	}
	var stillAssignedCuratorID int64
	if err := pool.QueryRow(ctx, `
		SELECT curator_staff_id
		FROM student_curator_assignments
		WHERE student_id = $1 AND status = 'active'
	`, studentID).Scan(&stillAssignedCuratorID); err != nil {
		t.Fatalf("проверить повторное назначение: %v", err)
	}
	if stillAssignedCuratorID != assignedCuratorID {
		t.Fatalf("повторная проверка изменила назначение: было %d, стало %d", assignedCuratorID, stillAssignedCuratorID)
	}
}

// Test the production pool split: the runtime transaction cannot see another
// student's assignment, but the trusted system pool must use global load data
// to select a curator rather than choosing the lowest staff ID.
func TestEnsureCuratorAssignedUsesSystemPoolForGlobalLoad(t *testing.T) {
	adminPool := roleRegressionPool(t, "TEST_DATABASE_URL")
	runtimePool := roleRegressionPool(t, "RUNTIME_DATABASE_URL")
	systemPool := roleRegressionPool(t, "SYSTEM_DATABASE_URL")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	var curatorRoleID int64
	if err := adminPool.QueryRow(ctx,
		"SELECT id FROM staff_roles WHERE role_code = 'curator'",
	).Scan(&curatorRoleID); err != nil {
		t.Fatalf("получить роль куратора: %v", err)
	}

	staffIDs := make([]int64, 0, 2)
	studentIDs := make([]int64, 0, 2)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()

		// Automatic assignment provisions a conversation and active participants.
		// Remove dependent rows first so the fixture leaves no FK-blocking records.
		if len(studentIDs) > 0 {
			cleanupStatements := []struct {
				name string
				sql  string
			}{
				{
					name: "прочитанные отметки тестовых диалогов",
					sql: `DELETE FROM conversation_message_reads read_mark
						USING conversation_messages message
						JOIN conversations conversation ON conversation.id = message.conversation_id
						WHERE read_mark.message_id = message.id
						  AND conversation.student_id = ANY($1::BIGINT[])`,
				},
				{
					name: "задания доставки тестовых диалогов",
					sql: `DELETE FROM conversation_message_deliveries delivery
						USING conversation_messages message
						JOIN conversations conversation ON conversation.id = message.conversation_id
						WHERE delivery.message_id = message.id
						  AND conversation.student_id = ANY($1::BIGINT[])`,
				},
				{
					name: "ожидания ответа тестовых диалогов",
					sql: `DELETE FROM conversation_response_waits wait
						USING conversations conversation
						WHERE wait.conversation_id = conversation.id
						  AND conversation.student_id = ANY($1::BIGINT[])`,
				},
				{
					name: "сообщения тестовых диалогов",
					sql: `DELETE FROM conversation_messages message
						USING conversations conversation
						WHERE message.conversation_id = conversation.id
						  AND conversation.student_id = ANY($1::BIGINT[])`,
				},
				{
					name: "участники тестовых диалогов",
					sql: `DELETE FROM conversation_participants participant
						USING conversations conversation
						WHERE participant.conversation_id = conversation.id
						  AND conversation.student_id = ANY($1::BIGINT[])`,
				},
				{
					name: "тестовые диалоги",
					sql:  `DELETE FROM conversations WHERE student_id = ANY($1::BIGINT[])`,
				},
				{
					name: "аудит автоматического назначения",
					sql: `DELETE FROM audit_events
						WHERE entity_type = 'student' AND entity_id = ANY($1::BIGINT[])`,
				},
				{
					name: "назначения тестовых учеников",
					sql: `DELETE FROM student_curator_assignments
						WHERE student_id = ANY($1::BIGINT[])`,
				},
				{
					name: "тестовые ученики",
					sql:  `DELETE FROM students WHERE id = ANY($1::BIGINT[])`,
				},
			}
			for _, statement := range cleanupStatements {
				if _, err := adminPool.Exec(cleanupCtx, statement.sql, studentIDs); err != nil {
					t.Errorf("очистить %s: %v", statement.name, err)
					return
				}
			}
		}
		if len(staffIDs) > 0 {
			if _, err := adminPool.Exec(cleanupCtx,
				"DELETE FROM staff_role_assignments WHERE staff_id = ANY($1::BIGINT[])",
				staffIDs,
			); err != nil {
				t.Errorf("очистить роли тестовых кураторов: %v", err)
				return
			}
			if _, err := adminPool.Exec(cleanupCtx,
				"DELETE FROM staff_accounts WHERE id = ANY($1::BIGINT[])",
				staffIDs,
			); err != nil {
				t.Errorf("очистить тестовых кураторов: %v", err)
			}
		}
	})

	telegramBase := time.Now().UnixNano()
	createCurator := func(curatorSuffix string, telegramID int64) int64 {
		t.Helper()
		var staffID int64
		if err := adminPool.QueryRow(ctx, `
			INSERT INTO staff_accounts (
				display_name, email, password_hash, account_status, telegram_id
			)
			VALUES ($1, $2, 'test-hash', 'active', $3)
			RETURNING id
		`, "system-load-curator-"+curatorSuffix, "system-load-"+curatorSuffix+"@example.test", telegramID).Scan(&staffID); err != nil {
			t.Fatalf("создать тестового куратора: %v", err)
		}
		staffIDs = append(staffIDs, staffID)
		if _, err := adminPool.Exec(ctx, `
			INSERT INTO staff_role_assignments (staff_id, role_id)
			VALUES ($1, $2)
		`, staffID, curatorRoleID); err != nil {
			t.Fatalf("назначить роль тестовому куратору: %v", err)
		}
		return staffID
	}
	createCurator("a-"+suffix, telegramBase+1)
	createCurator("b-"+suffix, telegramBase+2)

	var lowestCuratorID int64
	if err := systemPool.QueryRow(ctx, `
		SELECT staff.id
		FROM staff_accounts staff
		WHERE staff.account_status = 'active'
		  AND staff.telegram_id IS NOT NULL
		  AND staff.telegram_id > 0
		  AND EXISTS (
		      SELECT 1
		      FROM staff_role_assignments role_assignment
		      JOIN staff_roles role ON role.id = role_assignment.role_id
		      WHERE role_assignment.staff_id = staff.id
		        AND role_assignment.revoked_at IS NULL
		        AND role.role_code = 'curator'
		  )
		ORDER BY staff.id
		LIMIT 1
	`).Scan(&lowestCuratorID); err != nil {
		t.Fatalf("определить минимальный ID доступного куратора: %v", err)
	}

	telegramBase += 10
	var loadStudentID, targetStudentID int64
	if err := adminPool.QueryRow(ctx, `
		INSERT INTO students (telegram_id, display_name)
		VALUES ($1, $2) RETURNING id
	`, telegramBase, "Ученик с назначением для проверки глобальной нагрузки").Scan(&loadStudentID); err != nil {
		t.Fatalf("создать ученика с существующим назначением: %v", err)
	}
	studentIDs = append(studentIDs, loadStudentID)
	if _, err := adminPool.Exec(ctx, `
		INSERT INTO student_curator_assignments (student_id, curator_staff_id)
		VALUES ($1, $2)
	`, loadStudentID, lowestCuratorID); err != nil {
		t.Fatalf("создать контрольную нагрузку для минимального ID куратора: %v", err)
	}

	if err := adminPool.QueryRow(ctx, `
		INSERT INTO students (telegram_id, display_name)
		VALUES ($1, $2) RETURNING id
	`, telegramBase+1, "Ученик для автоматического назначения через system pool").Scan(&targetStudentID); err != nil {
		t.Fatalf("создать ученика для автоматического назначения: %v", err)
	}
	studentIDs = append(studentIDs, targetStudentID)

	// A runtime-scoped transaction for the target student must not see the
	// load row belonging to another student.
	scoped := newScopedPoolWithPools(runtimePool, systemPool)
	var runtimeVisible int
	if err := scoped.QueryRow(
		withStudentRLS(ctx, targetStudentID),
		"SELECT count(*) FROM student_curator_assignments WHERE student_id = $1",
		loadStudentID,
	).Scan(&runtimeVisible); err != nil {
		t.Fatalf("проверить изоляцию runtime от назначения другого ученика: %v", err)
	}
	if runtimeVisible != 0 {
		t.Fatalf("runtime увидел %d чужих назначений вместо 0", runtimeVisible)
	}

	var expectedCuratorID int64
	if err := systemPool.QueryRow(ctx, `
		SELECT staff.id
		FROM public.staff_accounts staff
		WHERE staff.account_status = 'active'
		  AND staff.telegram_id IS NOT NULL
		  AND staff.telegram_id > 0
		  AND EXISTS (
		      SELECT 1
		      FROM public.staff_role_assignments role_assignment
		      JOIN public.staff_roles role ON role.id = role_assignment.role_id
		      WHERE role_assignment.staff_id = staff.id
		        AND role_assignment.revoked_at IS NULL
		        AND role.role_code = 'curator'
		  )
		ORDER BY (
		    SELECT count(*)
		    FROM public.student_curator_assignments assignment
		    JOIN public.students student ON student.id = assignment.student_id
		    WHERE assignment.curator_staff_id = staff.id
		      AND assignment.status = 'active'
		      AND student.account_status = 'active'
		), staff.id
		LIMIT 1
	`).Scan(&expectedCuratorID); err != nil {
		t.Fatalf("определить наименее загруженного куратора через system pool: %v", err)
	}
	if expectedCuratorID == lowestCuratorID {
		t.Fatalf("тестовые данные не различают глобальную нагрузку и сортировку по ID: curator_id=%d", lowestCuratorID)
	}

	repo := NewStudentRepositoryWithPools(runtimePool, systemPool)
	if err := repo.EnsureCuratorAssigned(ctx, targetStudentID); err != nil {
		t.Fatalf("автоматически назначить куратора через разделённые пулы: %v", err)
	}

	var assignedCuratorID int64
	if err := adminPool.QueryRow(ctx, `
		SELECT curator_staff_id
		FROM student_curator_assignments
		WHERE student_id = $1 AND status = 'active'
	`, targetStudentID).Scan(&assignedCuratorID); err != nil {
		t.Fatalf("получить назначенного куратора: %v", err)
	}
	if assignedCuratorID != expectedCuratorID {
		t.Fatalf("назначен куратор %d вместо глобально наименее загруженного %d", assignedCuratorID, expectedCuratorID)
	}

	if err := repo.EnsureCuratorAssigned(ctx, targetStudentID); err != nil {
		t.Fatalf("повторно проверить назначение: %v", err)
	}
	var stillAssignedCuratorID int64
	if err := adminPool.QueryRow(ctx, `
		SELECT curator_staff_id
		FROM student_curator_assignments
		WHERE student_id = $1 AND status = 'active'
	`, targetStudentID).Scan(&stillAssignedCuratorID); err != nil {
		t.Fatalf("повторно прочитать назначение: %v", err)
	}
	if stillAssignedCuratorID != assignedCuratorID {
		t.Fatalf("повторный вызов изменил куратора: было %d, стало %d", assignedCuratorID, stillAssignedCuratorID)
	}
}

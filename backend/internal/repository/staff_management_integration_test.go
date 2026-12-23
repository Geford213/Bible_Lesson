package repository

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestStudentCuratorAssignmentScopesStudentsAndTransfersAtomically(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	var adminID, firstCuratorID, secondCuratorID, studentID, otherStudentID int64
	var err error
	createStaff := func(name, email string) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO staff_accounts (display_name, email, account_status)
			VALUES ($1, $2, 'active') RETURNING id
		`, name, email).Scan(&id); err != nil {
			t.Fatalf("создать тестового сотрудника %q: %v", email, err)
		}
		return id
	}
	adminID = createStaff("assignment-admin", "assignment-admin-"+suffix+"@example.test")
	firstCuratorID = createStaff("assignment-curator-1", "assignment-curator-1-"+suffix+"@example.test")
	secondCuratorID = createStaff("assignment-curator-2", "assignment-curator-2-"+suffix+"@example.test")

	var adminRoleID, curatorRoleID int64
	if err := pool.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = 'administrator'").Scan(&adminRoleID); err != nil {
		t.Fatalf("получить роль администратора: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = 'curator'").Scan(&curatorRoleID); err != nil {
		t.Fatalf("получить роль куратора: %v", err)
	}
	for staffID, roleID := range map[int64]int64{adminID: adminRoleID, firstCuratorID: curatorRoleID, secondCuratorID: curatorRoleID} {
		if _, err := pool.Exec(ctx, "INSERT INTO staff_role_assignments (staff_id, role_id, granted_by_staff_id) VALUES ($1, $2, $3)", staffID, roleID, adminID); err != nil {
			t.Fatalf("назначить тестовую роль сотруднику %d: %v", staffID, err)
		}
	}
	createStudent := func(telegramID int64, name string) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, "INSERT INTO students (telegram_id, display_name) VALUES ($1, $2) RETURNING id", telegramID, name).Scan(&id); err != nil {
			t.Fatalf("создать тестового ученика: %v", err)
		}
		return id
	}
	studentTelegramID := time.Now().UnixNano()
	studentID = createStudent(studentTelegramID, "student-assigned")
	otherStudentID = createStudent(time.Now().UnixNano()+1, "student-not-assigned")

	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cleanupCancel()
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM audit_events WHERE entity_type = 'student' AND entity_id IN ($1, $2)", studentID, otherStudentID); err != nil {
			t.Errorf("очистить события аудита назначения куратора: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM student_curator_assignments WHERE student_id IN ($1, $2)", studentID, otherStudentID); err != nil {
			t.Errorf("очистить назначения кураторов: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, `
			DELETE FROM conversation_message_reads read_mark
			USING conversations conversation
			WHERE read_mark.conversation_id = conversation.id
			  AND conversation.student_id IN ($1, $2)
		`, studentID, otherStudentID); err != nil {
			t.Errorf("очистить отметки прочтения тестовых диалогов: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, `
			DELETE FROM conversation_message_deliveries delivery
			USING conversation_messages message, conversations conversation
			WHERE delivery.message_id = message.id
			  AND message.conversation_id = conversation.id
			  AND conversation.student_id IN ($1, $2)
		`, studentID, otherStudentID); err != nil {
			t.Errorf("очистить доставки тестовых сообщений: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, `
			DELETE FROM conversation_messages message
			USING conversations conversation
			WHERE message.conversation_id = conversation.id
			  AND conversation.student_id IN ($1, $2)
		`, studentID, otherStudentID); err != nil {
			t.Errorf("очистить сообщения тестовых диалогов: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, `
			DELETE FROM conversation_participants participant
			USING conversations conversation
			WHERE participant.conversation_id = conversation.id
			  AND conversation.student_id IN ($1, $2)
		`, studentID, otherStudentID); err != nil {
			t.Errorf("очистить участников тестовых диалогов: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM conversations WHERE student_id IN ($1, $2)", studentID, otherStudentID); err != nil {
			t.Errorf("очистить тестовые диалоги: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM staff_role_assignments WHERE staff_id IN ($1, $2, $3)", adminID, firstCuratorID, secondCuratorID); err != nil {
			t.Errorf("очистить роли тестовых сотрудников: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM students WHERE id IN ($1, $2)", studentID, otherStudentID); err != nil {
			t.Errorf("очистить тестовых учеников: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM staff_accounts WHERE id IN ($1, $2, $3)", adminID, firstCuratorID, secondCuratorID); err != nil {
			t.Errorf("очистить тестовых сотрудников: %v", err)
		}
	})

	repo := NewStaffManagementRepository(pool)
	staffAccounts := newIdentityStaffAccountsRepository(pool)

	if _, err := staffAccounts.ListStaffAccounts(ctx, firstCuratorID); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("куратор получил доступ к списку учётных записей сотрудников: %v", err)
	}
	accounts, err := staffAccounts.ListStaffAccounts(ctx, adminID)
	if err != nil {
		t.Fatalf("администратор не получил полный список сотрудников: %v", err)
	}
	found := map[int64]bool{adminID: false, firstCuratorID: false, secondCuratorID: false}
	for _, account := range accounts {
		if _, expected := found[account.ID]; expected {
			found[account.ID] = true
		}
	}
	for staffID, exists := range found {
		if !exists {
			t.Fatalf("список Identity & Access не содержит тестовую учётную запись %d: %+v", staffID, accounts)
		}
	}
	if err := repo.AssignStudentCurator(ctx, adminID, studentID, firstCuratorID); err != nil {
		t.Fatalf("первое назначение куратора: %v", err)
	}
	conversationRepo := NewConversationRepository(pool)
	firstDialogs, err := conversationRepo.ListForCurator(ctx, firstCuratorID)
	if err != nil {
		t.Fatalf("получить диалоги сразу после назначения: %v", err)
	}
	if len(firstDialogs) != 1 || firstDialogs[0].StudentID != studentID {
		t.Fatalf("диалог должен появиться у куратора сразу после назначения, получено: %+v", firstDialogs)
	}
	conversationID := firstDialogs[0].ID
	firstMessages, err := conversationRepo.ListMessagesForCurator(ctx, firstCuratorID, conversationID, 0, 50)
	if err != nil {
		t.Fatalf("открыть пустой диалог до первого сообщения ученика: %v", err)
	}
	if len(firstMessages) != 0 {
		t.Fatalf("новый диалог должен быть пустым до первого сообщения: %+v", firstMessages)
	}
	var studentParticipants, curatorParticipants int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE student_id = $2),
		       count(*) FILTER (WHERE staff_id = $3 AND left_at IS NULL)
		FROM conversation_participants
		WHERE conversation_id = $1
	`, conversationID, studentID, firstCuratorID).Scan(&studentParticipants, &curatorParticipants); err != nil {
		t.Fatalf("проверить участников нового диалога: %v", err)
	}
	if studentParticipants != 1 || curatorParticipants != 1 {
		t.Fatalf("новый диалог должен сразу включать ученика и куратора: student=%d curator=%d", studentParticipants, curatorParticipants)
	}
	firstReply, err := conversationRepo.SendCuratorMessage(ctx, firstCuratorID, conversationID, "Здравствуйте! Это первое сообщение куратора.")
	if err != nil {
		t.Fatalf("куратор должен иметь возможность написать первым в пустом диалоге: %v", err)
	}
	var deliveryStatus string
	var recipientChatID int64
	if err := pool.QueryRow(ctx, `
		SELECT delivery_status, recipient_chat_id
		FROM conversation_message_deliveries
		WHERE message_id = $1 AND channel = 'telegram'
	`, firstReply.ID).Scan(&deliveryStatus, &recipientChatID); err != nil {
		t.Fatalf("получить Telegram-доставку первого сообщения куратора: %v", err)
	}
	if deliveryStatus != "pending" || recipientChatID != studentTelegramID {
		t.Fatalf("первое сообщение куратора должно быть поставлено в Telegram outbox: status=%s recipient=%d", deliveryStatus, recipientChatID)
	}
	firstView, err := repo.ListStudentsForStaff(ctx, firstCuratorID)
	if err != nil {
		t.Fatalf("получить учеников первого куратора: %v", err)
	}
	if len(firstView) != 1 || firstView[0].ID != studentID || firstView[0].CuratorStaffID == nil || *firstView[0].CuratorStaffID != firstCuratorID {
		t.Fatalf("куратор должен видеть только назначенного ему ученика, получено: %+v", firstView)
	}
	if err := repo.AssignStudentCurator(ctx, adminID, studentID, secondCuratorID); err != nil {
		t.Fatalf("перевести ученика второму куратору: %v", err)
	}
	firstDialogs, err = conversationRepo.ListForCurator(ctx, firstCuratorID)
	if err != nil {
		t.Fatalf("получить диалоги прежнего куратора после передачи: %v", err)
	}
	if len(firstDialogs) != 0 {
		t.Fatalf("прежний куратор сохранил доступ к диалогу после передачи: %+v", firstDialogs)
	}
	secondDialogs, err := conversationRepo.ListForCurator(ctx, secondCuratorID)
	if err != nil {
		t.Fatalf("получить диалоги нового куратора после передачи: %v", err)
	}
	if len(secondDialogs) != 1 || secondDialogs[0].ID != conversationID || secondDialogs[0].StudentID != studentID {
		t.Fatalf("при передаче должен сохраниться тот же диалог и появиться у нового куратора: %+v", secondDialogs)
	}
	firstView, err = repo.ListStudentsForStaff(ctx, firstCuratorID)
	if err != nil {
		t.Fatalf("повторно получить учеников первого куратора: %v", err)
	}
	if len(firstView) != 0 {
		t.Fatalf("бывший куратор сохранил доступ к ученику после перевода: %+v", firstView)
	}
	secondView, err := repo.ListStudentsForStaff(ctx, secondCuratorID)
	if err != nil {
		t.Fatalf("получить учеников второго куратора: %v", err)
	}
	if len(secondView) != 1 || secondView[0].ID != studentID {
		t.Fatalf("новый куратор не видит назначенного ученика: %+v", secondView)
	}
	adminView, err := repo.ListStudentsForStaff(ctx, adminID)
	if err != nil {
		t.Fatalf("получить список учеников администратором: %v", err)
	}
	if len(adminView) != 2 {
		t.Fatalf("администратор должен видеть всех тестовых учеников, got %d rows", len(adminView))
	}

	for _, student := range adminView {
		if student.ID != studentID && student.ID != otherStudentID {
			continue
		}
		if student.TotalEnrollments != 0 || student.InProgressEnrollments != 0 || student.CompletedEnrollments != 0 {
			t.Errorf("новый ученик должен иметь нулевой прогресс, получено: %+v", student)
		}
	}

	var activeCount, endedCount int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE status = 'active'), count(*) FILTER (WHERE status = 'ended')
		FROM student_curator_assignments WHERE student_id = $1
	`, studentID).Scan(&activeCount, &endedCount); err != nil {
		t.Fatalf("проверить историю назначений: %v", err)
	}
	if activeCount != 1 || endedCount != 1 {
		t.Fatalf("активных/завершённых назначений = %d/%d, want 1/1", activeCount, endedCount)
	}

	// Removing a role must immediately remove access to the corresponding directory.
	if _, err := pool.Exec(ctx, `
		UPDATE staff_role_assignments SET revoked_at = now()
		WHERE staff_id = $1 AND role_id = $2 AND revoked_at IS NULL
	`, firstCuratorID, curatorRoleID); err != nil {
		t.Fatalf("отозвать роль первого куратора: %v", err)
	}
	if students, err := repo.ListStudentsForStaff(ctx, firstCuratorID); !errors.Is(err, ErrInvalidState) || len(students) != 0 {
		t.Fatalf("бывший куратор сохранил доступ после отзыва роли: students=%+v err=%v", students, err)
	}
	if students, err := repo.listStudentsForCurrentActor(ctx, firstCuratorID); err != nil || len(students) != 0 {
		t.Fatalf("финальный SQL-запрос списка учеников раскрыл данные после отзыва роли куратора: students=%+v err=%v", students, err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE staff_role_assignments SET revoked_at = now()
		WHERE staff_id = $1 AND role_id = $2 AND revoked_at IS NULL
	`, adminID, adminRoleID); err != nil {
		t.Fatalf("отозвать роль администратора: %v", err)
	}
	if students, err := repo.ListStudentsForStaff(ctx, adminID); !errors.Is(err, ErrInvalidState) || len(students) != 0 {
		t.Fatalf("бывший администратор сохранил доступ к списку учеников: students=%+v err=%v", students, err)
	}
	if students, err := repo.listStudentsForCurrentActor(ctx, adminID); err != nil || len(students) != 0 {
		t.Fatalf("финальный SQL-запрос списка учеников раскрыл данные после отзыва роли администратора: students=%+v err=%v", students, err)
	}
	if accounts, err := staffAccounts.ListStaffAccounts(ctx, adminID); !errors.Is(err, ErrInvalidState) || len(accounts) != 0 {
		t.Fatalf("бывший администратор сохранил доступ к списку сотрудников: accounts=%+v err=%v", accounts, err)
	}
}

func TestConcurrentCuratorTransfersKeepOneActiveAssignment(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	student, err := NewStudentRepository(pool).Create(ctx, CreateStudentParams{
		TelegramID: time.Now().UnixNano(), DisplayName: "concurrent-curator-transfer-test",
	})
	if err != nil {
		t.Fatalf("создать ученика: %v", err)
	}
	adminID := createStaffForCourseTest(t, ctx, pool, "administrator")
	firstCuratorID := createStaffForCourseTest(t, ctx, pool, "curator")
	secondCuratorID := createStaffForCourseTest(t, ctx, pool, "curator")

	const workers = 12
	start := make(chan struct{})
	errs := make(chan error, workers)
	var wait sync.WaitGroup
	staff := NewStaffManagementRepository(pool)
	for i := 0; i < workers; i++ {
		curatorID := firstCuratorID
		if i%2 == 1 {
			curatorID = secondCuratorID
		}
		wait.Add(1)
		go func(targetCuratorID int64) {
			defer wait.Done()
			<-start
			errs <- staff.AssignStudentCurator(ctx, adminID, student.ID, targetCuratorID)
		}(curatorID)
	}
	close(start)
	wait.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("параллельное назначение куратора завершилось ошибкой: %v", err)
		}
	}

	var assignmentCount int
	var activeCuratorID int64
	if err := pool.QueryRow(ctx, `
		SELECT count(*), COALESCE(max(curator_staff_id), 0)
		FROM student_curator_assignments
		WHERE student_id = $1 AND status = 'active'
	`, student.ID).Scan(&assignmentCount, &activeCuratorID); err != nil {
		t.Fatalf("получить итоговое назначение: %v", err)
	}
	if assignmentCount != 1 || (activeCuratorID != firstCuratorID && activeCuratorID != secondCuratorID) {
		t.Fatalf("после конкурентных назначений ожидалась одна активная запись: count=%d curator=%d",
			assignmentCount, activeCuratorID)
	}

	var conversationCount int
	var conversationCuratorID int64
	if err := pool.QueryRow(ctx, `
		SELECT count(*), COALESCE(max(assigned_curator_staff_id), 0)
		FROM conversations
		WHERE student_id = $1 AND status = 'active'
	`, student.ID).Scan(&conversationCount, &conversationCuratorID); err != nil {
		t.Fatalf("проверить синхронизацию активного диалога: %v", err)
	}
	if conversationCount != 1 || conversationCuratorID != activeCuratorID {
		t.Fatalf("назначение и активный диалог расходятся: conversations=%d curator=%d assignment=%d",
			conversationCount, conversationCuratorID, activeCuratorID)
	}
}

func TestAssignStudentCuratorRollsBackEntireTransferWhenPostgresInsertFails(t *testing.T) {
	pool := integrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	fixture := createConversationFixture(t, pool, true)
	conversationRepo := NewConversationRepository(pool)
	conversation, err := conversationRepo.GetOrCreateForStudent(ctx, fixture.studentID)
	if err != nil {
		t.Fatalf("создать диалог до проверки отката: %v", err)
	}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	functionName := "reject_curator_participant_" + suffix
	triggerName := functionName + "_trigger"
	functionSQL := fmt.Sprintf(`
		CREATE FUNCTION %s() RETURNS trigger
		LANGUAGE plpgsql
		AS $$
		BEGIN
			IF NEW.staff_id = %d THEN
				RAISE EXCEPTION 'forced curator participant insert failure';
			END IF;
			RETURN NEW;
		END;
		$$
	`, functionName, fixture.curator2ID)
	if _, err := pool.Exec(ctx, functionSQL); err != nil {
		t.Fatalf("создать функцию принудительной ошибки PostgreSQL: %v", err)
	}
	if _, err := pool.Exec(ctx, fmt.Sprintf(`
		CREATE TRIGGER %s
		BEFORE INSERT ON conversation_participants
		FOR EACH ROW EXECUTE FUNCTION %s()
	`, triggerName, functionName)); err != nil {
		t.Fatalf("создать триггер принудительной ошибки PostgreSQL: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := pool.Exec(cleanupCtx, fmt.Sprintf("DROP TRIGGER IF EXISTS %s ON conversation_participants", triggerName)); err != nil {
			t.Errorf("удалить триггер проверки отката: %v", err)
		}
		if _, err := pool.Exec(cleanupCtx, fmt.Sprintf("DROP FUNCTION IF EXISTS %s()", functionName)); err != nil {
			t.Errorf("удалить функцию проверки отката: %v", err)
		}
	})

	err = NewStaffManagementRepository(pool).AssignStudentCurator(
		ctx, fixture.adminID, fixture.studentID, fixture.curator2ID,
	)
	if err == nil {
		t.Fatal("перевод куратора завершился успешно, несмотря на принудительную ошибку PostgreSQL")
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "P0001" {
		t.Fatalf("ожидалась ошибка P0001 от тестового триггера PostgreSQL, получено: %v", err)
	}

	var activeCount, endedCount int
	var activeCuratorID int64
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE status = 'active'),
		       count(*) FILTER (WHERE status = 'ended'),
		       COALESCE(max(curator_staff_id) FILTER (WHERE status = 'active'), 0)
		FROM student_curator_assignments
		WHERE student_id = $1
	`, fixture.studentID).Scan(&activeCount, &endedCount, &activeCuratorID); err != nil {
		t.Fatalf("проверить назначения после неудачного перевода: %v", err)
	}
	if activeCount != 1 || endedCount != 0 || activeCuratorID != fixture.curator1ID {
		t.Fatalf("частичное назначение не откатилось: active=%d ended=%d curator=%d",
			activeCount, endedCount, activeCuratorID)
	}

	var conversationCuratorID int64
	if err := pool.QueryRow(ctx, `
		SELECT assigned_curator_staff_id
		FROM conversations
		WHERE id = $1
	`, conversation.ID).Scan(&conversationCuratorID); err != nil {
		t.Fatalf("проверить назначение куратора в диалоге после отката: %v", err)
	}
	if conversationCuratorID != fixture.curator1ID {
		t.Fatalf("диалог частично переведён на нового куратора: got=%d want=%d",
			conversationCuratorID, fixture.curator1ID)
	}

	var previousCuratorActive, newCuratorActive int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE staff_id = $2 AND left_at IS NULL),
		       count(*) FILTER (WHERE staff_id = $3 AND left_at IS NULL)
		FROM conversation_participants
		WHERE conversation_id = $1
	`, conversation.ID, fixture.curator1ID, fixture.curator2ID).Scan(
		&previousCuratorActive, &newCuratorActive,
	); err != nil {
		t.Fatalf("проверить участников диалога после отката: %v", err)
	}
	if previousCuratorActive != 1 || newCuratorActive != 0 {
		t.Fatalf("участники диалога изменились частично: previous=%d new=%d",
			previousCuratorActive, newCuratorActive)
	}

	var transferAuditCount int
	if err := pool.QueryRow(ctx, `
		SELECT count(*)
		FROM audit_events
		WHERE entity_type = 'student' AND entity_id = $1
		  AND action = 'student.curator.transfer'
	`, fixture.studentID).Scan(&transferAuditCount); err != nil {
		t.Fatalf("проверить аудит неудачного перевода: %v", err)
	}
	if transferAuditCount != 0 {
		t.Fatalf("неудачный перевод оставил %d записей аудита, want 0", transferAuditCount)
	}
}

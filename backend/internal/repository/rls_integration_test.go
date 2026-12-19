package repository

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// This test uses the real bible_runtime role. It intentionally omits
// student_id predicates from the SELECT/UPDATE statements: RLS must enforce
// ownership independently of application SQL filters.
func TestRuntimeRLSBlocksCrossStudentQueriesAndWrites(t *testing.T) {
	adminPool := roleRegressionPool(t, "TEST_DATABASE_URL")
	runtimePool := roleRegressionPool(t, "RUNTIME_DATABASE_URL")
	systemPool := roleRegressionPool(t, "SYSTEM_DATABASE_URL")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	var studentA, studentB, courseID int64
	if err := adminPool.QueryRow(ctx, `
		INSERT INTO students (telegram_id, display_name)
		VALUES ($1, $2) RETURNING id
	`, time.Now().UnixNano(), "rls-student-a-"+suffix).Scan(&studentA); err != nil {
		t.Fatalf("create student A: %v", err)
	}
	if err := adminPool.QueryRow(ctx, `
		INSERT INTO students (telegram_id, display_name)
		VALUES ($1, $2) RETURNING id
	`, time.Now().UnixNano()+1, "rls-student-b-"+suffix).Scan(&studentB); err != nil {
		t.Fatalf("create student B: %v", err)
	}
	if err := adminPool.QueryRow(ctx, `
		INSERT INTO courses (slug, title, status, published_at)
		VALUES ($1, $2, 'published', now()) RETURNING id
	`, "rls-course-"+suffix, "RLS test course").Scan(&courseID); err != nil {
		t.Fatalf("create RLS test course: %v", err)
	}
	for i, studentID := range []int64{studentA, studentB} {
		if _, err := adminPool.Exec(ctx, `
			INSERT INTO course_enrollments (student_id, course_id, run_number, mode, status)
			VALUES ($1, $2, 1, 'ai', 'in_progress')
		`, studentID, courseID); err != nil {
			t.Fatalf("create course enrollment %d: %v", i, err)
		}
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		_, _ = adminPool.Exec(cleanupCtx, "DELETE FROM course_enrollments WHERE student_id = ANY($1)", []int64{studentA, studentB})
		_, _ = adminPool.Exec(cleanupCtx, "DELETE FROM courses WHERE id = $1", courseID)
		_, _ = adminPool.Exec(cleanupCtx, "DELETE FROM students WHERE id = ANY($1)", []int64{studentA, studentB})
	})

	// Runtime sessions are deny-by-default, and the old system-access GUC
	// can no longer turn off RLS for bible_runtime.
	var visibleRuns int
	if err := runtimePool.QueryRow(ctx,
		"SELECT count(*) FROM course_enrollments WHERE student_id = ANY($1)",
		[]int64{studentA, studentB},
	).Scan(&visibleRuns); err != nil {
		t.Fatalf("read with unscoped runtime role: %v", err)
	}
	if visibleRuns != 0 {
		t.Fatalf("unscoped bible_runtime saw %d course runs, want 0", visibleRuns)
	}

	runtimeConn, err := runtimePool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire runtime connection for GUC bypass test: %v", err)
	}
	if _, err := runtimeConn.Exec(ctx, "SELECT set_config('app.rls_system_access', 'on', false)"); err != nil {
		runtimeConn.Release()
		t.Fatalf("set legacy system-access GUC as runtime: %v", err)
	}
	if err := runtimeConn.QueryRow(ctx,
		"SELECT count(*) FROM course_enrollments WHERE student_id = ANY($1)",
		[]int64{studentA, studentB},
	).Scan(&visibleRuns); err != nil {
		runtimeConn.Release()
		t.Fatalf("recheck runtime visibility after setting legacy GUC: %v", err)
	}
	runtimeConn.Release()
	if visibleRuns != 0 {
		t.Fatalf("setting app.rls_system_access exposed %d course runs to bible_runtime, want 0", visibleRuns)
	}

	// Execute the actual 000036 rollback SQL with the migration owner and
	// repeat the attack. A downgrade must not reintroduce a user-controlled
	// switch that grants bible_runtime unscoped access.
	migratorPool := roleRegressionPool(t, "MIGRATIONS_DATABASE_URL")
	downMigrationPath := filepath.Join("..", "..", "db", "migrations", "000036_separate_runtime_system_rls_roles.down.sql")
	downMigration, err := os.ReadFile(downMigrationPath)
	if err != nil {
		t.Fatalf("read 000036 down migration: %v", err)
	}
	if _, err := migratorPool.Exec(ctx, string(downMigration)); err != nil {
		t.Fatalf("execute 000036 down migration: %v", err)
	}

	rollbackConn, err := runtimePool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire runtime connection after migration rollback: %v", err)
	}
	if _, err := rollbackConn.Exec(ctx, "SELECT set_config('app.rls_system_access', 'on', false)"); err != nil {
		rollbackConn.Release()
		t.Fatalf("set legacy system-access GUC after migration rollback: %v", err)
	}
	if err := rollbackConn.QueryRow(ctx,
		"SELECT count(*) FROM course_enrollments WHERE student_id = ANY($1)",
		[]int64{studentA, studentB},
	).Scan(&visibleRuns); err != nil {
		rollbackConn.Release()
		t.Fatalf("recheck runtime visibility after 000036 rollback: %v", err)
	}
	rollbackConn.Release()
	if visibleRuns != 0 {
		t.Fatalf("rolling back 000036 and setting app.rls_system_access exposed %d course runs to bible_runtime, want 0", visibleRuns)
	}

	if err := systemPool.QueryRow(ctx,
		"SELECT count(*) FROM course_enrollments WHERE student_id = ANY($1)",
		[]int64{studentA, studentB},
	).Scan(&visibleRuns); err != nil {
		t.Fatalf("read test learner runs with trusted system role: %v", err)
	}
	if visibleRuns != 2 {
		t.Fatalf("bible_system saw %d seeded course runs, want 2", visibleRuns)
	}

	scoped := newScopedPoolWithPools(runtimePool, systemPool)
	studentCtx := withStudentRLS(ctx, studentA)

	var visibleStudents int
	if err := scoped.QueryRow(studentCtx, "SELECT count(*) FROM students").Scan(&visibleStudents); err != nil {
		t.Fatalf("read student rows under RLS: %v", err)
	}
	if visibleStudents != 1 {
		t.Fatalf("student-scoped SELECT saw %d students, want exactly 1", visibleStudents)
	}
	if err := scoped.QueryRow(studentCtx, "SELECT count(*) FROM course_enrollments").Scan(&visibleRuns); err != nil {
		t.Fatalf("read course enrollment rows under RLS: %v", err)
	}
	if visibleRuns != 1 {
		t.Fatalf("student-scoped SELECT saw %d course runs, want exactly 1", visibleRuns)
	}

	tag, err := scoped.Exec(studentCtx,
		"UPDATE course_enrollments SET status = 'cancelled' WHERE student_id = $1", studentB)
	if err != nil {
		t.Fatalf("attempt to update another student's run: %v", err)
	}
	if tag.RowsAffected() != 0 {
		t.Fatalf("student-scoped UPDATE changed %d rows owned by another student", tag.RowsAffected())
	}

	_, err = scoped.Exec(studentCtx, `
		INSERT INTO course_enrollments (student_id, course_id, run_number, mode, status)
		VALUES ($1, $2, 99, 'ai', 'in_progress')
	`, studentB, courseID)
	var postgresError *pgconn.PgError
	if !errors.As(err, &postgresError) || postgresError.Code != "42501" {
		t.Fatalf("cross-student INSERT error = %v, want PostgreSQL insufficient_privilege (42501)", err)
	}

	// A missing scope must fail closed even when a trusted pool is available.
	if err := scoped.QueryRow(ctx, "SELECT count(*) FROM course_enrollments").Scan(&visibleRuns); err != nil {
		t.Fatalf("read with no repository scope after student transaction: %v", err)
	}
	if visibleRuns != 0 {
		t.Fatalf("unmarked scoped-pool query saw %d course runs, want 0", visibleRuns)
	}

	// Only the explicit internal service marker selects bible_system.
	if err := scoped.QueryRow(withSystemAccess(ctx), "SELECT count(*) FROM course_enrollments").Scan(&visibleRuns); err != nil {
		t.Fatalf("read with explicit trusted service scope: %v", err)
	}
	if visibleRuns != 2 {
		t.Fatalf("explicit system-scoped query saw %d course runs, want 2", visibleRuns)
	}
}

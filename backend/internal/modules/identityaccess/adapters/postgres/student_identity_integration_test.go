package postgres

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

func studentIdentityRuntimeIntegrationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()

	dsn := os.Getenv("RUNTIME_DATABASE_URL")
	if dsn == "" {
		t.Skip("RUNTIME_DATABASE_URL is not set; student RLS integration tests require the bible_runtime role")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse RUNTIME_DATABASE_URL: %v", err)
	}
	if !strings.Contains(strings.ToLower(cfg.ConnConfig.Database), "test") {
		t.Fatalf("refusing student identity integration test against non-test runtime database %q", cfg.ConnConfig.Database)
	}
	cfg.MaxConns = 20
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatalf("create runtime test pool: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("ping runtime test database: %v", err)
	}
	var currentRole string
	if err := pool.QueryRow(ctx, "SELECT current_user").Scan(&currentRole); err != nil {
		pool.Close()
		t.Fatalf("read runtime database role: %v", err)
	}
	if currentRole != "bible_runtime" {
		pool.Close()
		t.Fatalf("RLS integration test connected as %q, want bible_runtime", currentRole)
	}
	t.Cleanup(pool.Close)
	return pool
}

func studentIdentityTestTelegramID() domain.TelegramUserID {
	// UnixNano is a positive int64 and gives each test invocation a practically
	// unique Telegram ID without relying on process-global mutable state.
	return domain.TelegramUserID(time.Now().UnixNano())
}

func createStudentIdentityFixture(t *testing.T, ctx context.Context, adminPool *pgxpool.Pool, telegramID domain.TelegramUserID, displayName string) domain.StudentID {
	t.Helper()
	var studentID int64
	query := "INSERT INTO public.students (telegram_id, display_name) " +
		"VALUES ($1, $2) RETURNING id"
	if err := adminPool.QueryRow(ctx, query, int64(telegramID), displayName).Scan(&studentID); err != nil {
		t.Fatalf("create student identity fixture %d: %v", telegramID, err)
	}
	return domain.StudentID(studentID)
}

func cleanupStudentIdentityFixtures(t *testing.T, adminPool *pgxpool.Pool, telegramIDs ...domain.TelegramUserID) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, telegramID := range telegramIDs {
			if _, err := adminPool.Exec(ctx, "DELETE FROM public.students WHERE telegram_id = $1", int64(telegramID)); err != nil {
				t.Errorf("cleanup student identity fixture %d: %v", telegramID, err)
			}
		}
	})
}

func TestStudentIdentityEnsureByTelegramIDConcurrentRegistration(t *testing.T) {
	adminPool := staffAuditIntegrationPool(t)
	runtimePool := studentIdentityRuntimeIntegrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	telegramID := studentIdentityTestTelegramID()
	cleanupStudentIdentityFixtures(t, adminPool, telegramID)

	repository := NewStudentIdentityRepository(runtimePool, nil)
	const workers = 16
	const displayName = "Concurrent Student Identity"
	username := "concurrent_identity_test"
	preferredName := "Concurrent"

	type registrationResult struct {
		student domain.Student
		err     error
	}
	results := make(chan registrationResult, workers)
	start := make(chan struct{})
	var wait sync.WaitGroup
	wait.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wait.Done()
			<-start
			student, err := repository.EnsureByTelegramID(ctx, domain.EnsureStudent{
				TelegramID: telegramID, DisplayName: displayName,
				TelegramUsername: &username, PreferredName: &preferredName,
			})
			results <- registrationResult{student: student, err: err}
		}()
	}
	close(start)
	wait.Wait()
	close(results)

	var canonicalID domain.StudentID
	for result := range results {
		if result.err != nil {
			t.Fatalf("concurrent EnsureByTelegramID returned an error: %v", result.err)
		}
		if result.student.TelegramID != telegramID {
			t.Fatalf("registered Telegram ID = %d, want %d", result.student.TelegramID, telegramID)
		}
		if result.student.DisplayName != displayName {
			t.Fatalf("registered display name = %q, want %q", result.student.DisplayName, displayName)
		}
		if result.student.TelegramUsername == nil || *result.student.TelegramUsername != username {
			t.Fatalf("registered Telegram username = %v, want %q", result.student.TelegramUsername, username)
		}
		if result.student.PreferredName == nil || *result.student.PreferredName != preferredName {
			t.Fatalf("registered preferred name = %v, want %q", result.student.PreferredName, preferredName)
		}
		if canonicalID == 0 {
			canonicalID = result.student.ID
		} else if result.student.ID != canonicalID {
			t.Fatalf("concurrent registrations created different student IDs: %d and %d", canonicalID, result.student.ID)
		}
	}

	var rows int64
	if err := adminPool.QueryRow(ctx,
		"SELECT count(*) FROM public.students WHERE telegram_id = $1",
		int64(telegramID),
	).Scan(&rows); err != nil {
		t.Fatalf("count concurrent registration rows: %v", err)
	}
	if rows != 1 {
		t.Fatalf("rows for Telegram ID %d = %d, want exactly one", telegramID, rows)
	}

	stored, err := repository.GetByTelegramID(ctx, telegramID)
	if err != nil {
		t.Fatalf("read concurrently registered student: %v", err)
	}
	if stored.ID != canonicalID {
		t.Fatalf("stored student ID = %d, want canonical ID %d", stored.ID, canonicalID)
	}
}

func TestStudentIdentityRepositoryEnforcesStudentRLSScopes(t *testing.T) {
	adminPool := staffAuditIntegrationPool(t)
	runtimePool := studentIdentityRuntimeIntegrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	telegramA := studentIdentityTestTelegramID()
	telegramB := telegramA + 1
	studentA := createStudentIdentityFixture(t, ctx, adminPool, telegramA, "RLS Student A")
	studentB := createStudentIdentityFixture(t, ctx, adminPool, telegramB, "RLS Student B")
	cleanupStudentIdentityFixtures(t, adminPool, telegramA, telegramB)

	repository := NewStudentIdentityRepository(runtimePool, nil)

	// The adapter scopes GetByTelegramID by Telegram identity and GetByID by
	// student identity. Both operations must return only the selected account.
	gotA, err := repository.GetByTelegramID(ctx, telegramA)
	if err != nil {
		t.Fatalf("GetByTelegramID for student A: %v", err)
	}
	if gotA.ID != studentA || gotA.TelegramID != telegramA {
		t.Fatalf("GetByTelegramID returned %+v, want student A (%d)", gotA, studentA)
	}
	gotB, err := repository.GetByID(ctx, studentB)
	if err != nil {
		t.Fatalf("GetByID for student B: %v", err)
	}
	if gotB.ID != studentB || gotB.TelegramID != telegramB {
		t.Fatalf("GetByID returned %+v, want student B (%d)", gotB, studentB)
	}

	// A runtime connection without either scope must see neither row. This also
	// proves transaction-local settings used by the adapter do not leak to the
	// next borrower of a pooled connection.
	var unscopedRows int64
	if err := runtimePool.QueryRow(ctx,
		"SELECT count(*) FROM public.students WHERE id IN ($1, $2)",
		int64(studentA), int64(studentB),
	).Scan(&unscopedRows); err != nil {
		t.Fatalf("count students without RLS scope: %v", err)
	}
	if unscopedRows != 0 {
		t.Fatalf("unscoped runtime query saw %d students, want 0", unscopedRows)
	}

	assertScopedVisibility := func(setting, value string, visibleID, hiddenID domain.StudentID) {
		t.Helper()
		tx, err := runtimePool.Begin(ctx)
		if err != nil {
			t.Fatalf("begin %s RLS transaction: %v", setting, err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, "SELECT set_config($1, $2, true)", setting, value); err != nil {
			t.Fatalf("set %s RLS scope: %v", setting, err)
		}
		var visibleRows, hiddenRows int64
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM public.students WHERE id = $1", int64(visibleID)).Scan(&visibleRows); err != nil {
			t.Fatalf("read visible student under %s scope: %v", setting, err)
		}
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM public.students WHERE id = $1", int64(hiddenID)).Scan(&hiddenRows); err != nil {
			t.Fatalf("read hidden student under %s scope: %v", setting, err)
		}
		if visibleRows != 1 || hiddenRows != 0 {
			t.Fatalf("%s scope %q visibility = visible:%d hidden:%d, want visible:1 hidden:0", setting, value, visibleRows, hiddenRows)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("commit %s RLS transaction: %v", setting, err)
		}
	}

	assertScopedVisibility("app.rls_student_id", fmt.Sprint(int64(studentA)), studentA, studentB)
	assertScopedVisibility("app.rls_telegram_id", fmt.Sprint(int64(telegramB)), studentB, studentA)

	// An inaccessible row is indistinguishable from a missing row at the
	// repository boundary; no identity data from another student is returned.
	wrongTelegramID := domain.TelegramUserID(int64(telegramA) + 2)
	_, err = repository.GetByTelegramID(ctx, wrongTelegramID)
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("GetByTelegramID for an unknown Telegram ID error = %v, want ErrNotFound", err)
	}
}

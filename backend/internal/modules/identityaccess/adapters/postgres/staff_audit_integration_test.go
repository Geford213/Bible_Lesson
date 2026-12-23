package postgres

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

func staffAuditIntegrationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	if !strings.Contains(strings.ToLower(cfg.ConnConfig.Database), "test") {
		t.Fatalf("refusing audit integration test against non-test database %q", cfg.ConnConfig.Database)
	}
	cfg.MaxConns = 3
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatalf("create test pool: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("ping test database: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestStaffAuditReadRequiresActiveAdministratorAndUsesCursor(t *testing.T) {
	pool := staffAuditIntegrationPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	suffix := fmt.Sprintf("identity-audit-%d", time.Now().UnixNano())
	var administratorID, curatorID int64
	if err := pool.QueryRow(ctx,
		"INSERT INTO staff_accounts (display_name, email, account_status) VALUES ('Audit administrator', $1, 'active') RETURNING id",
		suffix+"-admin@example.test",
	).Scan(&administratorID); err != nil {
		t.Fatalf("create administrator account: %v", err)
	}
	if err := pool.QueryRow(ctx,
		"INSERT INTO staff_accounts (display_name, email, account_status) VALUES ('Audit curator', $1, 'active') RETURNING id",
		suffix+"-curator@example.test",
	).Scan(&curatorID); err != nil {
		t.Fatalf("create curator account: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM staff_audit_events WHERE action LIKE $1", suffix+"%")
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM staff_role_assignments WHERE staff_id IN ($1, $2)", administratorID, curatorID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM staff_accounts WHERE id IN ($1, $2)", administratorID, curatorID)
	})

	var administratorRoleID, curatorRoleID int64
	if err := pool.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = 'administrator'").Scan(&administratorRoleID); err != nil {
		t.Fatalf("read administrator role: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT id FROM staff_roles WHERE role_code = 'curator'").Scan(&curatorRoleID); err != nil {
		t.Fatalf("read curator role: %v", err)
	}
	if _, err := pool.Exec(ctx,
		"INSERT INTO staff_role_assignments (staff_id, role_id) VALUES ($1, $2)",
		administratorID, administratorRoleID,
	); err != nil {
		t.Fatalf("grant administrator role: %v", err)
	}
	if _, err := pool.Exec(ctx,
		"INSERT INTO staff_role_assignments (staff_id, role_id) VALUES ($1, $2)",
		curatorID, curatorRoleID,
	); err != nil {
		t.Fatalf("grant curator role: %v", err)
	}

	insertEvent := func(action, outcome string) int64 {
		t.Helper()
		var id int64
		const query = "INSERT INTO public.staff_audit_events " +
			"(actor_staff_id, action, outcome, http_method, request_path, status_code, source_ip, user_agent) " +
			"VALUES ($1, $2, $3, 'POST', '/api/v1/staff/admin/test', 200, '192.0.2.20', 'Audit Test Browser') " +
			"RETURNING id"
		if err := pool.QueryRow(ctx, query, administratorID, action, outcome).Scan(&id); err != nil {
			t.Fatalf("insert audit event: %v", err)
		}
		return id
	}
	olderID := insertEvent(suffix+".older", "success")
	newerID := insertEvent(suffix+".newer", "denied")

	repository := NewStaffAudit(pool)
	unauthorizedPage, err := repository.ListStaffAuditEvents(ctx, domain.StaffID(curatorID), 50, nil)
	if err == nil || len(unauthorizedPage.Events) != 0 {
		t.Fatalf("curator audit read page/error = %+v/%v, want denied", unauthorizedPage, err)
	}
	if err != domain.ErrInvalidState {
		t.Fatalf("curator audit read error = %v, want ErrInvalidState", err)
	}

	firstPage, err := repository.ListStaffAuditEvents(ctx, domain.StaffID(administratorID), 1, nil)
	if err != nil {
		t.Fatalf("administrator first audit page: %v", err)
	}
	if len(firstPage.Events) != 1 || firstPage.Events[0].ID != newerID ||
		firstPage.Events[0].Outcome != domain.StaffAuditOutcomeDenied ||
		firstPage.Events[0].Action != suffix+".newer" {
		t.Fatalf("unexpected first audit page: %+v", firstPage)
	}
	if firstPage.Events[0].ActorStaffID == nil || int64(*firstPage.Events[0].ActorStaffID) != administratorID {
		t.Fatalf("audit actor = %v, want %d", firstPage.Events[0].ActorStaffID, administratorID)
	}
	if firstPage.NextBeforeID == nil || *firstPage.NextBeforeID != newerID {
		t.Fatalf("first page cursor = %v, want %d", firstPage.NextBeforeID, newerID)
	}

	secondPage, err := repository.ListStaffAuditEvents(ctx, domain.StaffID(administratorID), 1, firstPage.NextBeforeID)
	if err != nil {
		t.Fatalf("administrator second audit page: %v", err)
	}
	if len(secondPage.Events) != 1 || secondPage.Events[0].ID != olderID ||
		secondPage.Events[0].Outcome != domain.StaffAuditOutcomeSuccess {
		t.Fatalf("unexpected second audit page: %+v", secondPage)
	}

	if _, err := pool.Exec(ctx, "UPDATE staff_accounts SET account_status = 'inactive' WHERE id = $1", administratorID); err != nil {
		t.Fatalf("deactivate administrator: %v", err)
	}
	if _, err := repository.ListStaffAuditEvents(ctx, domain.StaffID(administratorID), 50, nil); err != domain.ErrInvalidState {
		t.Fatalf("inactive administrator audit read error = %v, want ErrInvalidState", err)
	}
}

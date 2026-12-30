package database

import (
 "context"
 "fmt"
 "time"

 "github.com/jackc/pgx/v5/pgxpool"
)

var requiredLessonsTables = []string{
 "course_categories", "courses", "course_lessons", "lessons", "lesson_versions",
 "lesson_questions", "question_options", "question_criteria", "question_common_mistakes",
 "bible_passages", "question_bible_passages", "course_enrollments",
 "course_enrollment_lessons", "lesson_enrollments", "student_answers",
 "student_answer_options", "answer_attempts", "answer_attempt_options",
 "answer_attempt_reviews", "bible_chapters", "bible_chapter_telegraph_links",
 "bible_chapter_telegraph_jobs", "audit_events",
}

func OpenPool(ctx context.Context, dsn string, maxConnections int32, expectedRole string, expectBypass bool) (*pgxpool.Pool, error) {
 cfg, err := pgxpool.ParseConfig(dsn)
 if err != nil { return nil, fmt.Errorf("parse PostgreSQL DSN: %w", err) }
 configurePoolConfig(cfg, maxConnections)
 pool, err := pgxpool.NewWithConfig(ctx, cfg)
 if err != nil { return nil, fmt.Errorf("create PostgreSQL pool: %w", err) }
 pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
 defer cancel()
 if err := pool.Ping(pingCtx); err != nil {
  pool.Close()
  return nil, fmt.Errorf("ping PostgreSQL: %w", err)
 }
 if err := verifyRoleIdentity(pingCtx, pool, expectedRole, expectBypass); err != nil {
  pool.Close()
  return nil, err
 }
 return pool, nil
}

func configurePoolConfig(cfg *pgxpool.Config, maxConnections int32) {
 cfg.MaxConns = maxConnections
 cfg.MinConns = 1
 cfg.MaxConnLifetime = 30*time.Minute
 cfg.MaxConnIdleTime = 5*time.Minute
 if cfg.ConnConfig.RuntimeParams == nil { cfg.ConnConfig.RuntimeParams = make(map[string]string) }
 cfg.ConnConfig.RuntimeParams["search_path"] = "pg_catalog, lessons"
}

// VerifyLessonsSchema makes readiness fail closed when domain DDL is absent or
// any Lessons-owned relation has lost forced RLS.
func VerifyLessonsSchema(ctx context.Context, pool *pgxpool.Pool) error {
 if pool == nil { return fmt.Errorf("Lessons PostgreSQL pool is not configured") }
 rows, err := pool.Query(ctx, `
  SELECT expected.name, relation.oid IS NOT NULL,
         COALESCE(relation.relrowsecurity, false),
         COALESCE(relation.relforcerowsecurity, false)
  FROM unnest($1::text[]) AS expected(name)
  LEFT JOIN pg_catalog.pg_class relation
    ON relation.relnamespace = 'lessons'::regnamespace
   AND relation.relname = expected.name
   AND relation.relkind IN ('r', 'p')
  ORDER BY expected.name
 `, requiredLessonsTables)
 if err != nil { return fmt.Errorf("inspect Lessons schema: %w", err) }
 defer rows.Close()
 missing := make([]string, 0)
 unprotected := make([]string, 0)
 for rows.Next() {
  var name string
  var exists, rlsEnabled, rlsForced bool
  if err := rows.Scan(&name, &exists, &rlsEnabled, &rlsForced); err != nil {
   return fmt.Errorf("read Lessons schema inspection: %w", err)
  }
  if !exists { missing = append(missing, name); continue }
  if !rlsEnabled || !rlsForced { unprotected = append(unprotected, name) }
 }
 if err := rows.Err(); err != nil { return fmt.Errorf("iterate Lessons schema inspection: %w", err) }
 if len(missing) > 0 { return fmt.Errorf("Lessons schema is incomplete; missing tables: %v", missing) }
 if len(unprotected) > 0 { return fmt.Errorf("Lessons RLS must be enabled and forced on: %v", unprotected) }
 var verifiedContextExists bool
 if err := pool.QueryRow(ctx, "SELECT pg_catalog.to_regprocedure('lessons.verified_context()') IS NOT NULL").Scan(&verifiedContextExists); err != nil {
  return fmt.Errorf("inspect Lessons signed RLS verifier: %w", err)
 }
 if !verifiedContextExists { return fmt.Errorf("Lessons signed RLS verifier lessons.verified_context() is missing") }
 return nil
}

func verifyRoleIdentity(ctx context.Context, pool *pgxpool.Pool, expectedRole string, expectBypass bool) error {
 var current string
 var bypass, super bool
 if err := pool.QueryRow(ctx, `
  SELECT current_user, r.rolbypassrls, r.rolsuper
  FROM pg_catalog.pg_roles r WHERE r.rolname = current_user
 `).Scan(&current, &bypass, &super); err != nil {
  return fmt.Errorf("inspect Lessons PostgreSQL role: %w", err)
 }
 return validateRoleIdentity(current, bypass, super, expectedRole, expectBypass)
}

func validateRoleIdentity(current string, bypass, super bool, expectedRole string, expectBypass bool) error {
 if current != expectedRole || bypass != expectBypass || super {
  return fmt.Errorf("Lessons PostgreSQL role mismatch: expected %s with BYPASSRLS=%t and NOSUPERUSER (got %s, BYPASSRLS=%t, SUPERUSER=%t)", expectedRole, expectBypass, current, bypass, super)
 }
 return nil
}

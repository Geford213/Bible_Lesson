package database

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strconv"

	"github.com/Quantum103/Tele_arch/user-service/internal/config"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Pools struct {
	Runtime *pgxpool.Pool
}

func (p *Pools) Close() {
	if p == nil {
		return
	}
	if p.Runtime != nil {
		p.Runtime.Close()
	}
}

func Open(ctx context.Context, cfg config.DatabaseConfig) (*Pools, error) {
	if cfg.MaxConns < 1 {
		return nil, fmt.Errorf("DATABASE_MAX_CONNS must be positive")
	}
	runtime, err := openPool(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open user_runtime pool: %w", err)
	}
	return &Pools{Runtime: runtime}, nil
}

func openPool(ctx context.Context, cfg config.DatabaseConfig) (*pgxpool.Pool, error) {
	if cfg.User != "user_runtime" {
		return nil, fmt.Errorf("User Service database connections must use user_runtime")
	}
	u := url.URL{
		Scheme: "postgres",
		User: url.UserPassword(cfg.User, cfg.Password),
		Host: net.JoinHostPort(cfg.Host, strconv.Itoa(int(cfg.Port))),
		Path: "/" + cfg.Name,
	}
	q := url.Values{}
	q.Set("sslmode", cfg.SSLMode)
	q.Set("search_path", "pg_catalog,\"user\"")
	u.RawQuery = q.Encode()

	pc, err := pgxpool.ParseConfig(u.String())
	if err != nil {
		return nil, err
	}
	pc.MaxConns = cfg.MaxConns
	pc.MinConns = cfg.MinConns
	pc.ConnConfig.ConnectTimeout = cfg.ConnectTimeout
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	if err := verifyRuntimeDatabase(ctx, pool, cfg); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

func validateRoleIdentity(currentRole string, bypassRLS, superuser bool, expectedRole string, expectedBypassRLS bool) error {
	if currentRole != expectedRole {
		return fmt.Errorf("current PostgreSQL role %q does not match expected role %q", currentRole, expectedRole)
	}
	if bypassRLS != expectedBypassRLS {
		return fmt.Errorf("PostgreSQL role %q BYPASSRLS=%t, want %t", currentRole, bypassRLS, expectedBypassRLS)
	}
	if superuser {
		return fmt.Errorf("PostgreSQL role %q must not be a superuser", currentRole)
	}
	return nil
}

func verifyRuntimeDatabase(ctx context.Context, pool *pgxpool.Pool, cfg config.DatabaseConfig) error {
	var currentUser, sessionUser, databaseName string
	var bypass, super bool
	var schemaOwner string
	if err := pool.QueryRow(ctx, `
		SELECT current_user,
		       session_user,
		       current_database(),
		       role.rolbypassrls,
		       role.rolsuper,
		       pg_catalog.pg_get_userbyid(schema.nspowner)
		FROM pg_catalog.pg_roles role
		CROSS JOIN pg_catalog.pg_namespace schema
		WHERE role.rolname = current_user
		  AND schema.nspname = 'user'
	`).Scan(&currentUser, &sessionUser, &databaseName, &bypass, &super, &schemaOwner); err != nil {
		return fmt.Errorf("inspect User PostgreSQL runtime identity and schema: %w", err)
	}
	if currentUser != "user_runtime" || sessionUser != "user_runtime" || databaseName != cfg.Name || schemaOwner != "user_owner" {
		return fmt.Errorf("unsafe User PostgreSQL identity: current_user=%s session_user=%s database=%s user_schema_owner=%s",
			currentUser, sessionUser, databaseName, schemaOwner)
	}
	if err := validateRoleIdentity(currentUser, bypass, super, "user_runtime", false); err != nil {
		return fmt.Errorf("unsafe User PostgreSQL role: %w", err)
	}

	var hasCreate, hasUserUsage, hasAuthUsage, hasLessonsUsage bool
	if err := pool.QueryRow(ctx, `
		SELECT
			pg_catalog.has_schema_privilege(current_user, 'user', 'CREATE'),
			pg_catalog.has_schema_privilege(current_user, 'user', 'USAGE'),
			pg_catalog.has_schema_privilege(current_user, 'auth', 'USAGE'),
			pg_catalog.has_schema_privilege(current_user, 'lessons', 'USAGE')
	`).Scan(&hasCreate, &hasUserUsage, &hasAuthUsage, &hasLessonsUsage); err != nil {
		return fmt.Errorf("inspect User schema privileges: %w", err)
	}
	if hasCreate || !hasUserUsage || hasAuthUsage || hasLessonsUsage {
		return fmt.Errorf("User schema privilege invariant failed: user_create=%t user_usage=%t auth_usage=%t lessons_usage=%t",
			hasCreate, hasUserUsage, hasAuthUsage, hasLessonsUsage)
	}
	return nil
}

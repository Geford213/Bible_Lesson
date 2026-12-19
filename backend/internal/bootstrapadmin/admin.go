// Package bootstrapadmin creates the first administrator for local installations.
package bootstrapadmin

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"os"
	"path/filepath"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/auth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultAdminEmail = "admin@localhost.test"
	adminDisplayName  = "Администратор"

	// A transaction-scoped lock serializes the first-admin bootstrap across
	// backend instances without requiring UPDATE on the read-only staff_roles table.
	initialAdministratorBootstrapLockID int64 = 0x4249424c450001
)

var errBootstrapAlreadyCompleted = errors.New("initial administrator bootstrap has already been completed; use the audited operator recovery procedure")

// Result describes the one-time administrator initialization result.
// PasswordFileReady indicates that a generated password can be consumed once
// using the bootstrap-admin-password-once command. The password itself is
// never returned from this package or written to application logs.
type Result struct {
	Created           bool
	Email             string
	PasswordFileReady bool
}

// EnsureInitialAdministrator creates the first administrator only on an
// uninitialized installation. If an active administrator exists it is a no-op;
// if an administrator role was assigned in the past but none is active, it fails
// closed and requires the audited operator recovery procedure. A transaction-level
// advisory lock serializes concurrent backend starts without widening staff_roles
// privileges. When password is empty, the generated password is written to a
// restricted, persistent file before account commit.
func EnsureInitialAdministrator(
	ctx context.Context,
	pool *pgxpool.Pool,
	email string,
	password string,
	passwordOutputFile string,
) (Result, error) {
	if pool == nil {
		return Result{}, errors.New("PostgreSQL pool is nil")
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("begin administrator bootstrap transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	// staff_roles is intentionally read-only for bible_runtime. Use a
	// transaction-scoped advisory lock instead of SELECT ... FOR UPDATE, which
	// would require UPDATE privilege on the role catalog table.
	if _, err := tx.Exec(ctx, `
		SELECT pg_catalog.pg_advisory_xact_lock($1)
	`, initialAdministratorBootstrapLockID); err != nil {
		return Result{}, fmt.Errorf("lock administrator bootstrap: %w", err)
	}

	var administratorRoleID int64
	if err := tx.QueryRow(ctx, `
		SELECT id FROM staff_roles WHERE role_code = 'administrator'
	`).Scan(&administratorRoleID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Result{}, errors.New("administrator role is missing; apply database migrations first")
		}
		return Result{}, fmt.Errorf("lock administrator role: %w", err)
	}

	var hasActiveAdministrator bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM staff_role_assignments assignment
			JOIN staff_accounts account ON account.id = assignment.staff_id
			WHERE assignment.role_id = $1
				AND assignment.revoked_at IS NULL
				AND account.account_status = 'active'
		)
	`, administratorRoleID).Scan(&hasActiveAdministrator); err != nil {
		return Result{}, fmt.Errorf("check for an existing administrator: %w", err)
	}
	if hasActiveAdministrator {
		return Result{}, nil
	}

	// Bootstrap is strictly one-time. A disabled account or revoked historical
	// administrator assignment must not cause a fresh privileged account to be
	// created automatically on a later backend restart.
	var administratorWasPreviouslyAssigned bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM staff_role_assignments
			WHERE role_id = $1
		)
	`, administratorRoleID).Scan(&administratorWasPreviouslyAssigned); err != nil {
		return Result{}, fmt.Errorf("check administrator bootstrap history: %w", err)
	}
	if administratorWasPreviouslyAssigned {
		return Result{}, errBootstrapAlreadyCompleted
	}

	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		email = defaultAdminEmail
	}
	if err := validateEmail(email); err != nil {
		return Result{}, err
	}

	passwordFileReady := false
	if password == "" {
		// Keep the pending secret after database errors. A failed COMMIT can
		// have an ambiguous outcome; the next startup will either reuse this
		// password or observe the already-created administrator.
		password, _, err = prepareInitialPasswordFile(passwordOutputFile)
		if err != nil {
			return Result{}, fmt.Errorf("prepare initial administrator password delivery: %w", err)
		}
		passwordFileReady = true
	} else if strings.TrimSpace(password) == "" {
		return Result{}, errors.New("BOOTSTRAP_ADMIN_PASSWORD cannot contain only whitespace")
	}

	passwordHash, err := auth.HashPassword(password)
	if err != nil {
		return Result{}, fmt.Errorf("hash initial administrator password: %w", err)
	}

	var staffID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO staff_accounts (display_name, email, password_hash, account_status, must_change_password)
		VALUES ($1, $2, $3, 'active', TRUE)
		RETURNING id
	`, adminDisplayName, email, passwordHash).Scan(&staffID); err != nil {
		return Result{}, fmt.Errorf("create initial administrator account for %q: %w", email, err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO staff_role_assignments (staff_id, role_id, granted_by_staff_id)
		VALUES ($1, $2, NULL)
	`, staffID, administratorRoleID); err != nil {
		return Result{}, fmt.Errorf("assign administrator role: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES (NULL, 'staff.bootstrap.admin_created', 'staff_account', $1,
			jsonb_build_object('role_code', 'administrator', 'source', 'startup'))
	`, staffID); err != nil {
		return Result{}, fmt.Errorf("record initial administrator creation: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return Result{}, fmt.Errorf("commit initial administrator creation: %w", err)
	}
	return Result{
		Created: true, Email: email, PasswordFileReady: passwordFileReady,
	}, nil
}

func newPassword() (string, error) {
	value := make([]byte, 32)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(value), nil
}

func prepareInitialPasswordFile(path string) (string, bool, error) {
	if err := validatePasswordOutputPath(path); err != nil {
		return "", false, err
	}

	existingPassword, err := readInitialPasswordFile(path)
	if err == nil {
		// Reuse a password left by a process that stopped between writing the
		// secret and committing the account. This keeps restart recovery safe.
		return existingPassword, false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", false, err
	}

	password, err := newPassword()
	if err != nil {
		return "", false, fmt.Errorf("generate initial administrator password: %w", err)
	}

	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		// Another backend instance may have created the file after the first
		// read. Reuse it rather than overwrite or expose a second password.
		existingPassword, readErr := readInitialPasswordFile(path)
		return existingPassword, false, readErr
	}
	if err != nil {
		return "", false, fmt.Errorf("create restricted password file: %w", err)
	}

	if _, err := io.WriteString(file, password+"\n"); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return "", false, fmt.Errorf("write restricted password file: %w", err)
	}
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return "", false, fmt.Errorf("restrict password file permissions: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return "", false, fmt.Errorf("sync restricted password file: %w", err)
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return "", false, fmt.Errorf("close restricted password file: %w", err)
	}

	return password, true, nil
}

func validatePasswordOutputPath(path string) error {
	path = strings.TrimSpace(path)
	if path == "" || !filepath.IsAbs(path) {
		return errors.New("BOOTSTRAP_ADMIN_PASSWORD_OUTPUT_FILE must be an absolute path in a private persistent directory")
	}

	dirInfo, err := os.Lstat(filepath.Dir(path))
	if err != nil {
		return fmt.Errorf("inspect password output directory: %w", err)
	}
	if dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() || dirInfo.Mode().Perm()&0o077 != 0 {
		return errors.New("password output directory must be a non-symlink directory accessible only to its owner")
	}
	return nil
}

func readInitialPasswordFile(path string) (string, error) {
	if err := validatePasswordOutputPath(path); err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return "", errors.New("initial administrator password file must be a private regular file with mode 0600 or stricter")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read restricted password file: %w", err)
	}
	password := strings.TrimSuffix(string(data), "\n")
	if len(password) < 12 || len(password) > 1024 || strings.ContainsAny(password, "\r\n\t ") {
		return "", errors.New("initial administrator password file contains an invalid value")
	}
	return password, nil
}

// ConsumeInitialPasswordFile writes the pending password to the caller's
// private terminal/output stream and removes the file after successful output.
// It is intended for an explicit operator command, never application logging.
func ConsumeInitialPasswordFile(path string, output io.Writer) error {
	if output == nil {
		return errors.New("password output writer is nil")
	}
	password, err := readInitialPasswordFile(path)
	if err != nil {
		return fmt.Errorf("read one-time initial administrator password: %w", err)
	}
	if _, err := io.WriteString(output, password+"\n"); err != nil {
		return fmt.Errorf("deliver one-time initial administrator password: %w", err)
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove delivered initial administrator password file: %w", err)
	}
	return nil
}

func validateEmail(email string) error {
	if len(email) == 0 || len(email) > 254 {
		return errors.New("BOOTSTRAP_ADMIN_EMAIL must contain 1–254 characters")
	}
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || strings.ContainsAny(email, "\r\n") {
		return errors.New("BOOTSTRAP_ADMIN_EMAIL must be a plain email address")
	}
	return nil
}

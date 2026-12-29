package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/Quantum103/Tele_arch/user-service/internal/models"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrNotFound           = domain.ErrNotFound
	ErrConflict           = domain.ErrConflict
	ErrInvalidInput       = domain.ErrInvalidInput
	ErrInvalidState       = domain.ErrInvalidState
	ErrUnauthorized       = domain.ErrUnauthorized
	ErrNoPreviousQuestion = domain.ErrNoPreviousQuestion
	ErrNoNextQuestion     = domain.ErrNoNextQuestion
)

// DatabaseExecutor is the narrow pgx-compatible interface shared by repositories.
// The signed scoped executor implements it and wraps every statement in a
// transaction-local Platform-verified RLS context.
type DatabaseExecutor interface {
	Begin(context.Context) (pgx.Tx, error)
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

func mapDatabaseError(operation string, err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			return fmt.Errorf("%s: %w", operation, ErrConflict)
		case "23503", "23514", "22P02":
			return fmt.Errorf("%s: %w", operation, ErrInvalidInput)
		}
	}
	return fmt.Errorf("%s: %w", operation, err)
}

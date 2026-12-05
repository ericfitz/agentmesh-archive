package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"

	"github.com/ericfitz/agentmesh/internal/store"
)

// tx implements store.Tx over one database transaction.
type tx struct {
	tx       *sqlx.Tx
	d        Dialect
	append   bool // created by Store.Append
	readOnly bool // created by Store.Read
	log      *slog.Logger
}

var _ store.Tx = (*tx)(nil)

// writable is the read-only guard; every write entry point calls it first
// (Review Focus 10).
func (t *tx) writable() error {
	if t.readOnly {
		return store.ErrReadOnly
	}
	return nil
}

func (t *tx) rebind(q string) string { return sqlx.Rebind(t.d.BindType(), q) }

// get and sel are for SELECT only. A mutating statement, even with
// RETURNING, goes through getW, selW or execW. Every helper refuses a string
// argument failing names.TextRule (textArgs) after the read-only guard.
func (t *tx) get(ctx context.Context, dest any, q string, args ...any) error {
	if err := textArgs(args); err != nil {
		return err
	}
	return t.tx.GetContext(ctx, dest, t.rebind(q), args...)
}

func (t *tx) sel(ctx context.Context, dest any, q string, args ...any) error {
	if err := textArgs(args); err != nil {
		return err
	}
	return t.tx.SelectContext(ctx, dest, t.rebind(q), args...)
}

func (t *tx) execW(ctx context.Context, q string, args ...any) (sql.Result, error) {
	if err := t.writable(); err != nil {
		return nil, err
	}
	if err := textArgs(args); err != nil {
		return nil, err
	}
	return t.tx.ExecContext(ctx, t.rebind(q), args...)
}

func (t *tx) getW(ctx context.Context, dest any, q string, args ...any) error {
	if err := t.writable(); err != nil {
		return err
	}
	if err := textArgs(args); err != nil {
		return err
	}
	return t.tx.GetContext(ctx, dest, t.rebind(q), args...)
}

func (t *tx) selW(ctx context.Context, dest any, q string, args ...any) error {
	if err := t.writable(); err != nil {
		return err
	}
	if err := textArgs(args); err != nil {
		return err
	}
	return t.tx.SelectContext(ctx, dest, t.rebind(q), args...)
}

// constraintErr reports a Postgres error with the given SQLSTATE.
func constraintErr(err error, pgState string) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == pgState
}

// isConflict reports a unique or primary-key violation (SQLSTATE 23505).
func isConflict(err error) bool {
	return constraintErr(err, "23505")
}

// uniqueOn reports whether a unique violation names the given constraint
// (Postgres puts the constraint name in the error), to tell two unique
// constraints on one table apart.
func uniqueOn(err error, pgConstraint string) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.ConstraintName == pgConstraint
}

// isForeignKey reports a foreign-key violation (SQLSTATE 23503).
func isForeignKey(err error) bool {
	return constraintErr(err, "23503")
}

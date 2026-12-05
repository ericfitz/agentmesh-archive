package postgres

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestConstraintClassifiers(t *testing.T) {
	pg := func(code, constraint string) error {
		return fmt.Errorf("wrapped: %w", &pgconn.PgError{Code: code, ConstraintName: constraint})
	}
	for _, c := range []struct {
		name                       string
		err                        error
		conflict, foreign, uniqueX bool
	}{
		{"unique violation", pg("23505", "x"), true, false, true},
		{"unique violation of another constraint", pg("23505", "y"), true, false, false},
		{"foreign key violation", pg("23503", "x"), false, true, false},
		{"another SQLSTATE", pg("40001", "x"), false, false, false},
		{"not a Postgres error", errors.New("UNIQUE constraint failed"), false, false, false},
		{"nil", nil, false, false, false},
	} {
		if got := isConflict(c.err); got != c.conflict {
			t.Errorf("%s: isConflict = %v, want %v", c.name, got, c.conflict)
		}
		if got := isForeignKey(c.err); got != c.foreign {
			t.Errorf("%s: isForeignKey = %v, want %v", c.name, got, c.foreign)
		}
		// uniqueOn is asked only of a unique violation (callers test isConflict first).
		if got := uniqueOn(c.err, "x"); c.conflict && got != c.uniqueX {
			t.Errorf("%s: uniqueOn(x) = %v, want %v", c.name, got, c.uniqueX)
		}
	}
}

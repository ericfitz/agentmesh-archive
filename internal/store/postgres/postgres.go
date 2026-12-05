// Package postgres is the one implementation of the store contract, written
// in SQL over Postgres (ADR 0030): Open, the transaction kinds, the queries of
// every aggregate and the embedded migration set.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" driver
	"github.com/jmoiron/sqlx"

	"github.com/ericfitz/agentmesh/internal/store"
)

// TxAttempts is the Decision 69 retry count for serialization failures
// (choice 5). Decision (Eric, 2026-10-21): Gate 0 item 3.
const TxAttempts = 5

// Options configures Open.
type Options struct {
	Migrations []Migration  // nil: Migrations(); tests may pass that set plus extra steps
	TxAttempts int          // 0: TxAttempts
	Now        func() int64 // nil: time.Now().UnixMilli(); schema_meta.created_at only
	// Logger receives the error logged when a read finds an identity row
	// that is an administrator or a human holding a scope (spec 4.3, 4.5).
	// nil: slog.Default().
	Logger *slog.Logger
}

// Open opens the database named by dsn under the Decision 34 rules, creating
// and migrating it when empty. Error text never includes the DSN.
func Open(ctx context.Context, dsn string, opts Options) (store.Store, error) {
	if _, err := pgx.ParseConfig(dsn); err != nil {
		cause := "invalid connection string"
		var pce *pgconn.ParseConfigError
		if errors.As(err, &pce) {
			if inner := pce.Unwrap(); inner != nil {
				cause = inner.Error()
			}
		}
		return nil, fmt.Errorf("postgres: %s", cause)
	}
	db, err := sqlx.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("postgres: open: %w", err)
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("postgres: unreachable: %w", err)
	}
	if err := checkLocale(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	if opts.Migrations == nil {
		opts.Migrations = Migrations()
	}
	s, err := openDB(ctx, db, opts)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// checkLocale refuses a database whose text-search normalization would not
// match the earlier engine's (Decision (Eric, 2026-10-21), Milestone 2 Gate 0 item 6).
// tsNormalize relies on [[:alnum:]] covering non-ASCII letters, which needs a
// UTF-8 character classification.
//
// Provider choice: with the libc provider (the only one before PostgreSQL 15,
// and the default since) the regex classes follow pg_database.datctype, so
// datctype must name a UTF-8 locale. With an ICU or builtin provider
// (datlocprovider i or b) datctype is only the libc fallback and the regex
// classes follow the ICU or builtin locale, so datctype says nothing about
// them; there the database encoding must be UTF8 instead (a UTF8 database
// classifies by Unicode code point). datlocprovider is absent before
// PostgreSQL 15 and is read through to_jsonb so the query works on every
// version.
func checkLocale(ctx context.Context, db *sqlx.DB) error {
	var ctype, encoding, provider string
	err := db.QueryRowContext(ctx, `SELECT datctype, pg_encoding_to_char(encoding), coalesce(to_jsonb(d)->>'datlocprovider', 'c')
FROM pg_database d WHERE datname = current_database()`).Scan(&ctype, &encoding, &provider)
	if err != nil {
		return fmt.Errorf("postgres: read database locale: %w", err)
	}
	return classifyLocale(ctype, encoding, provider)
}

// classifyLocale is checkLocale's decision over the values it read.
func classifyLocale(ctype, encoding, provider string) error {
	if provider == "i" || provider == "b" {
		if strings.EqualFold(encoding, "UTF8") {
			return nil
		}
		return fmt.Errorf("%w: database encoding is %q with locale provider %q; a UTF8 encoding is required for text-search normalization",
			store.ErrSchemaInvalid, encoding, provider)
	}
	if utf8Ctype(ctype) {
		return nil
	}
	return fmt.Errorf("%w: database ctype is %q; a UTF-8 ctype is required for text-search normalization (create the database with LC_CTYPE 'en_US.UTF-8' or 'C.UTF-8')",
		store.ErrSchemaInvalid, ctype)
}

// utf8Ctype reports whether a libc ctype names a UTF-8 locale: en_US.utf8,
// en_US.UTF-8 and C.UTF-8 do; C, POSIX, en_US.ISO8859-1 and "" do not.
func utf8Ctype(ctype string) bool {
	c := strings.ToLower(ctype)
	return strings.Contains(c, "utf-8") || strings.Contains(c, "utf8")
}

var schemaName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

// WithSearchPath returns dsn with search_path=<schema> added as a runtime
// parameter (pgx treats unknown DSN keys as runtime parameters). It is for
// tests and tools that isolate a database inside one schema. The schema must
// match ^[a-z][a-z0-9_]{0,62}$ (ErrInvalid otherwise). Both the URL and the
// keyword/value DSN forms are accepted.
func WithSearchPath(dsn, schema string) (string, error) {
	if !schemaName.MatchString(schema) {
		return "", fmt.Errorf("%w: schema name must match %s", store.ErrInvalid, schemaName)
	}
	if !strings.Contains(dsn, "://") {
		return dsn + " search_path=" + schema, nil
	}
	u, err := url.Parse(dsn)
	if err != nil {
		return "", errors.New("postgres: invalid DSN")
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return "", errors.New("postgres: invalid DSN query")
	}
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

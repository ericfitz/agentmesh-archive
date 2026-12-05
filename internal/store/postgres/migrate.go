package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/ericfitz/agentmesh/internal/store"
)

const appName = "agentmesh"

// Migration is one schema step; Version is the version reached by running Up.
type Migration struct {
	Version int
	// Tables names the tables the step creates (CreatedTables of its SQL).
	// Open refuses a database at or past this version that lacks one of them
	// (issue #42); a step with no Tables is not checked.
	Tables []string
	// Columns maps each table the step creates with CREATE TABLE to its
	// column names (CreatedColumns of its SQL); Open refuses a table that
	// lacks one (issue #53). Columns come only from CREATE TABLE statements, so
	// a later step that adds a column with ALTER TABLE ADD COLUMN is not
	// checked unless its Columns say so.
	Columns map[string][]string
	Up      func(ctx context.Context, tx *sqlx.Tx) error
}

// validateMigrations requires versions exactly 1..n in order (Decision 53).
func validateMigrations(ms []Migration) error {
	if len(ms) == 0 {
		return fmt.Errorf("%w: no migrations", store.ErrSchemaInvalid)
	}
	for i, m := range ms {
		if m.Version != i+1 {
			return fmt.Errorf("%w: migration %d has version %d, want %d", store.ErrSchemaInvalid, i, m.Version, i+1)
		}
		if m.Up == nil {
			return fmt.Errorf("%w: migration version %d has no Up", store.ErrSchemaInvalid, m.Version)
		}
	}
	return nil
}

// openDB applies the Decision 34 rules to db, migrates it under the Decision 68
// lock and returns the Store. It closes db on error.
func openDB(ctx context.Context, db *sqlx.DB, opts Options) (*Store, error) {
	s, err := open(ctx, db, opts)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func open(ctx context.Context, db *sqlx.DB, opts Options) (*Store, error) {
	if err := validateMigrations(opts.Migrations); err != nil {
		return nil, err
	}
	latest := len(opts.Migrations)
	now := opts.Now
	if now == nil {
		now = func() int64 { return time.Now().UnixMilli() }
	}
	attempts := opts.TxAttempts
	if attempts <= 0 {
		attempts = TxAttempts
	}

	empty, err := isEmpty(ctx, db)
	if err != nil {
		return nil, err
	}
	if empty {
		if err := bootstrap(ctx, db, now()); err != nil {
			return nil, err
		}
	} else {
		ok, err := tableExists(ctx, db, "schema_meta")
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("%w: no schema_meta table", store.ErrNotAgentmesh)
		}
	}

	cur, err := readMeta(ctx, db, latest)
	if err != nil {
		return nil, err
	}
	if err := checkTables(ctx, db, opts.Migrations[:cur]); err != nil {
		return nil, err
	}
	for v := cur; v < latest; v++ {
		if err := runStep(ctx, db, v, opts.Migrations[v]); err != nil {
			return nil, fmt.Errorf("migrate schema version %d to %d: %w", v, v+1, err)
		}
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Store{db: db, attempts: attempts, log: logger, held: map[string]string{}, conns: map[string]*sql.Conn{}}, nil
}

// bootstrap creates schema_meta at version 0 under the migration lock. It
// begins with the engine's default isolation, never Store.Tx (Review Focus 4).
func bootstrap(ctx context.Context, db *sqlx.DB, now int64) error {
	t, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = t.Rollback() }()
	if err := lockMigrations(ctx, t); err != nil {
		return err
	}
	if _, err := t.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_meta (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  app TEXT NOT NULL,
  schema_version BIGINT NOT NULL,
  engine TEXT NOT NULL,
  created_at BIGINT NOT NULL)`); err != nil {
		return err
	}
	q := sqlx.Rebind(sqlx.DOLLAR, "INSERT INTO schema_meta (id, app, schema_version, engine, created_at) VALUES (1, ?, 0, ?, ?) ON CONFLICT (id) DO NOTHING")
	if _, err := t.ExecContext(ctx, q, appName, string(store.EnginePostgres), now); err != nil {
		return err
	}
	return t.Commit()
}

// readMeta applies the row checks of Decision 34 and returns schema_version.
func readMeta(ctx context.Context, db *sqlx.DB, latest int) (int, error) {
	var app, engine string
	var version int64
	err := db.QueryRowxContext(ctx, "SELECT app, schema_version, engine FROM schema_meta WHERE id = 1").Scan(&app, &version, &engine)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("%w: schema_meta has no row", store.ErrNotAgentmesh)
	}
	if err != nil {
		return 0, err
	}
	switch {
	case app != appName:
		return 0, fmt.Errorf("%w: app %q", store.ErrNotAgentmesh, app)
	case engine != string(store.EnginePostgres):
		return 0, fmt.Errorf("%w: engine %q, want %q", store.ErrSchemaInvalid, engine, store.EnginePostgres)
	case version < 0:
		return 0, fmt.Errorf("%w: schema_version %d", store.ErrSchemaInvalid, version)
	case version > int64(latest):
		return 0, fmt.Errorf("%w (database has version %d, this binary %d)", store.ErrUpgradeNeeded, version, latest)
	}
	return int(version), nil
}

// createTableRE finds a table-creating statement at the start of a line and
// captures the table name, which may be quoted ("name", `name`, [name]) and
// schema-qualified (main.name; the qualifier is dropped). The schema files
// use neither form today; the pattern still accepts both so a later file
// cannot make a table vanish from the list silently (the count in
// TestMigrationTablesCoverSchemaFile would also catch that). Not matched: a
// statement that does not begin its line, and a CREATE TEMP TABLE.
var createTableRE = regexp.MustCompile(`(?im)^\s*CREATE\s+(VIRTUAL\s+)?TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?(?:[\w"` + "`" + `\[\]]+\s*\.\s*)?["` + "`" + `\[]?([A-Za-z_][A-Za-z0-9_]*)["` + "`" + `\]]?`)

// CreatedTables lists the tables a schema file creates, in order, so an
// engine derives Migration.Tables from the embedded file itself.
func CreatedTables(schemaSQL string) []string {
	var names []string
	for _, m := range createTableRE.FindAllStringSubmatch(schemaSQL, -1) {
		names = append(names, m[2])
	}
	return names
}

// CreatedColumns maps each table a schema file creates with CREATE TABLE to
// the names of its columns, so an engine derives Migration.Columns from the
// embedded file (issue #53). Table constraints
// (PRIMARY KEY, UNIQUE, FOREIGN KEY, CHECK, CONSTRAINT) are not columns.
func CreatedColumns(schemaSQL string) map[string][]string {
	out := map[string][]string{}
	for _, loc := range createTableRE.FindAllStringSubmatchIndex(schemaSQL, -1) {
		if loc[2] >= 0 { // VIRTUAL
			continue
		}
		name := schemaSQL[loc[4]:loc[5]]
		rest := schemaSQL[loc[1]:]
		open := strings.IndexByte(rest, '(')
		if open < 0 {
			continue
		}
		var cols []string
		for _, item := range splitTopLevel(rest[open+1:]) {
			if c := columnName(item); c != "" {
				cols = append(cols, c)
			}
		}
		out[name] = cols
	}
	return out
}

// splitTopLevel returns the comma-separated items of a table body that
// starts just after its opening parenthesis and ends at the matching one,
// skipping -- comments and single-quoted strings.
func splitTopLevel(body string) []string {
	var items []string
	depth, start := 0, 0
	for i := 0; i < len(body); i++ {
		switch c := body[i]; {
		case c == '-' && i+1 < len(body) && body[i+1] == '-':
			for i < len(body) && body[i] != '\n' {
				i++
			}
		case c == '\'':
			for i++; i < len(body); i++ {
				if body[i] == '\'' {
					if i+1 < len(body) && body[i+1] == '\'' {
						i++
						continue
					}
					break
				}
			}
		case c == '(':
			depth++
		case c == ')':
			if depth == 0 {
				return append(items, body[start:i])
			}
			depth--
		case c == ',' && depth == 0:
			items = append(items, body[start:i])
			start = i + 1
		}
	}
	return append(items, body[start:])
}

var constraintStartRE = regexp.MustCompile(`(?i)^(PRIMARY|UNIQUE|FOREIGN|CHECK|CONSTRAINT)\b`)

// columnName returns the column a definition item declares ("" for a table
// constraint or an empty item), after dropping leading -- comments.
func columnName(item string) string {
	var lines []string
	for _, l := range strings.Split(item, "\n") {
		if i := strings.Index(l, "--"); i >= 0 {
			l = l[:i]
		}
		lines = append(lines, l)
	}
	t := strings.TrimSpace(strings.Join(lines, " "))
	if t == "" || constraintStartRE.MatchString(t) {
		return ""
	}
	end := strings.IndexAny(t, " \t\r\n")
	if end < 0 {
		end = len(t)
	}
	return strings.Trim(t[:end], "\"`[]")
}

// checkTables refuses a database whose recorded version includes steps whose
// tables or columns are not all present: an earlier pre-release build created
// it, and before the first release such a database is recreated, never
// converted (issues #42 and #53; ADR 0004 addendum). One catalog query.
func checkTables(ctx context.Context, db *sqlx.DB, applied []Migration) error {
	var want []string
	cols := map[string][]string{}
	for _, m := range applied {
		want = append(want, m.Tables...)
		for t, c := range m.Columns {
			cols[t] = append(cols[t], c...)
		}
	}
	if len(want) == 0 {
		return nil
	}
	have, err := columns(ctx, db)
	if err != nil {
		return err
	}
	var missing []string
	for _, n := range want {
		got, ok := have[n]
		if !ok {
			missing = append(missing, n)
			continue
		}
		present := make(map[string]bool, len(got))
		for _, c := range got {
			present[c] = true
		}
		var lacks []string
		for _, c := range cols[n] {
			if !present[c] {
				lacks = append(lacks, c)
			}
		}
		if len(lacks) > 0 {
			missing = append(missing, n+" (columns "+strings.Join(lacks, ", ")+")")
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w (database is at version %d but lacks tables or columns of the current schema: %s)", store.ErrUpgradeNeeded, len(applied), strings.Join(missing, ", "))
	}
	return nil
}

// runStep moves schema_version from v to v+1 in one transaction: lock,
// re-read the version, skip if another process got there first, run, stamp,
// commit (v1 internal/bus/migrate.go runMigration, re-keyed to schema_meta).
func runStep(ctx context.Context, db *sqlx.DB, v int, m Migration) error {
	t, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = t.Rollback() }()
	if err := lockMigrations(ctx, t); err != nil {
		return err
	}
	var cur int
	if err := t.GetContext(ctx, &cur, "SELECT schema_version FROM schema_meta WHERE id = 1"); err != nil {
		return err
	}
	if cur != v {
		return nil // another process got here first
	}
	if m.Version != v+1 {
		return fmt.Errorf("%w: no migration to version %d", store.ErrSchemaInvalid, v+1)
	}
	if err := m.Up(ctx, t); err != nil {
		return err
	}
	if _, err := t.ExecContext(ctx, sqlx.Rebind(sqlx.DOLLAR, "UPDATE schema_meta SET schema_version = ? WHERE id = 1"), v+1); err != nil {
		return err
	}
	return t.Commit()
}

// SchemaVersion reads schema_meta.schema_version.
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	if err := s.db.GetContext(ctx, &v, "SELECT schema_version FROM schema_meta WHERE id = 1"); err != nil {
		return 0, err
	}
	return v, nil
}

// isEmpty reports that the current schema holds no tables.
func isEmpty(ctx context.Context, db *sqlx.DB) (bool, error) {
	var n int
	if err := db.GetContext(ctx, &n, "SELECT count(*) FROM information_schema.tables WHERE table_schema = current_schema()"); err != nil {
		return false, err
	}
	return n == 0, nil
}

// columns reads the columns of the current schema's base tables, generated
// columns included, in one catalog query. A table is present exactly when it
// has a key.
func columns(ctx context.Context, db *sqlx.DB) (map[string][]string, error) {
	var rows []struct {
		Tbl string `db:"tbl"`
		Col string `db:"col"`
	}
	if err := db.SelectContext(ctx, &rows, "SELECT c.table_name AS tbl, c.column_name AS col FROM information_schema.columns c JOIN information_schema.tables t ON t.table_schema = c.table_schema AND t.table_name = c.table_name WHERE c.table_schema = current_schema() AND t.table_type = 'BASE TABLE'"); err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, r := range rows {
		out[r.Tbl] = append(out[r.Tbl], r.Col)
	}
	return out, nil
}

// tableExists is the same catalog query for one table. Open asks for
// "schema_meta" before selecting from it, so ErrNotAgentmesh never depends on
// classifying an error.
func tableExists(ctx context.Context, db *sqlx.DB, name string) (bool, error) {
	var n int
	if err := db.GetContext(ctx, &n, "SELECT count(*) FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = $1", name); err != nil {
		return false, err
	}
	return n == 1, nil
}

// lockMigrations takes the per-schema advisory lock (Decision 68). The
// framework calls it inside a READ COMMITTED transaction only (Review Focus 4).
func lockMigrations(ctx context.Context, tx *sqlx.Tx) error {
	_, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtext(current_schema()))")
	return err
}

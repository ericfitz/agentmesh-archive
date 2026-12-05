package postgres

import (
	"fmt"
	"strings"

	"github.com/ericfitz/agentmesh/internal/names"
	"github.com/ericfitz/agentmesh/internal/search"
	"github.com/ericfitz/agentmesh/internal/store"
)

// Every caller-supplied string bound to a TEXT column passes names.TextRule
// before the query (Decision 54): Postgres would fail the statement
// raw (SQLSTATE 22021) on a non-UTF-8 or NUL string and abort the
// transaction. The mapping, as for identities and receipts: the caller's
// own data on a write is ErrInvalid with the field named (checkText); a key
// naming another row answers as for an unknown row, ErrNotFound on a write
// that needs the row, none or a no-op on a lookup or delete (badText).
// textArgs is the backstop under every query helper, so a string a method
// does not check still fails the same way on both engines.

// checkText runs names.TextRule over pairs of (field name, value) and maps
// the first failure to ErrInvalid naming subject and field.
func checkText(subject string, pairs ...string) error {
	for i := 0; i+1 < len(pairs); i += 2 {
		if err := names.TextRule(pairs[i+1]); err != nil {
			return fmt.Errorf("%w: %s %s %s", store.ErrInvalid, subject, pairs[i], err)
		}
	}
	return nil
}

// badText reports whether any of ss fails names.TextRule: no stored row can
// hold such a key.
func badText(ss ...string) bool {
	for _, s := range ss {
		if names.TextRule(s) != nil {
			return true
		}
	}
	return false
}

// textArgs refuses (ErrInvalid) a string query argument failing
// names.TextRule.
func textArgs(args []any) error {
	for i, a := range args {
		if s, ok := a.(string); ok {
			if err := names.TextRule(s); err != nil {
				return fmt.Errorf("%w: query argument %d %s", store.ErrInvalid, i+1, err)
			}
		}
	}
	return nil
}

// SQL fragments of the text-search translation (Decision 51). tsNormalize
// turns every run of non-alphanumeric characters into one space so the
// tokens match the unicode61 tokens of the earlier full-text index; it relies
// on [[:alnum:]] covering non-ASCII letters, which holds for a UTF-8 database
// ctype (checkLocale refuses any other ctype at Open).
const (
	tsNormalize = `regexp_replace(?, '[^[:alnum:]]+', ' ', 'g')`
	tsWord      = `phraseto_tsquery('simple', ` + tsNormalize + `)`
	// tsPrefix puts the :* prefix marker on the last token only.
	tsPrefix = `to_tsquery('simple', regexp_replace(phraseto_tsquery('simple', ` + tsNormalize + `)::text, '''$', ''':*'))`
)

// textSearch translates the query to an AND of per-term conditions over the
// per-column tsvectors, so a phrase never spans the subject/content boundary.
// Each term's text is bound twice, once per column; the condition is on alias
// m and uses ? placeholders.
func textSearch(q search.Query) (string, []any, error) {
	if q.Empty() {
		return "", nil, fmt.Errorf("%w: search query has no searchable terms", store.ErrInvalid)
	}
	conds := make([]string, 0, len(q.Terms))
	args := make([]any, 0, 2*len(q.Terms))
	for _, t := range q.Terms {
		ts := tsWord
		if t.Prefix {
			ts = tsPrefix
		}
		conds = append(conds, "(m.fts_subject @@ "+ts+" OR m.fts_content @@ "+ts+")")
		args = append(args, t.Text, t.Text)
	}
	return strings.Join(conds, " AND "), args, nil
}

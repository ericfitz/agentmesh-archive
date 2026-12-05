package store

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/ericfitz/agentmesh/internal/dbtest"
	ab2store "github.com/ericfitz/agentmesh/internal/store"
	"github.com/ericfitz/agentmesh/internal/store/postgres"
)

// randomJTI is n bytes of random base64: incompressible, so Postgres stores
// it as is.
func randomJTI(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n*3/4)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func putJTI(s ab2store.Store, jti string, exp int64) error {
	return putJTIFor(s, "alice", jti, exp)
}

func putJTIFor(s ab2store.Store, identity, jti string, exp int64) error {
	return s.Tx(context.Background(), func(ctx context.Context, tx ab2store.Tx) error {
		return tx.PutAssertionJTI(ctx, identity, jti, exp)
	})
}

func deleteJTIBefore(t *testing.T, s ab2store.Store, now int64) int {
	t.Helper()
	var n int
	if err := s.Tx(context.Background(), func(ctx context.Context, tx ab2store.Tx) error {
		var err error
		n, err = tx.DeleteAssertionJTIBefore(ctx, now)
		return err
	}); err != nil {
		t.Fatalf("DeleteAssertionJTIBefore(%d): %v", now, err)
	}
	return n
}

func TestReplayPutAndConflict(t *testing.T) {
	dbtest.ForEachEngine(t, func(t *testing.T, e dbtest.Engine) {
		s, _, _ := openStore(t, e, postgres.Options{})
		if err := putJTI(s, "a", 1000); err != nil {
			t.Fatalf("first put: %v", err)
		}
		if err := putJTI(s, "a", 1000); !errors.Is(err, ab2store.ErrConflict) {
			t.Errorf("second put: %v, want ErrConflict", err)
		}
		if err := putJTI(s, "a", 99999); !errors.Is(err, ab2store.ErrConflict) {
			t.Errorf("second put, later expiry: %v, want ErrConflict", err)
		}
		if err := putJTI(s, "b", 1000); err != nil {
			t.Errorf("other jti: %v", err)
		}
		if err := putJTI(s, strings.Repeat("k", ab2store.MaxJTIBytes), 1000); err != nil {
			t.Errorf("jti of MaxJTIBytes: %v", err)
		}
		for name, c := range map[string]struct {
			jti string
			exp int64
		}{
			"empty jti":     {"", 1000},
			"zero expiry":   {"c", 0},
			"negative":      {"c", -5},
			"NUL in jti":    {"a\x00b", 1000},
			"invalid UTF-8": {"\xff", 1000},
			"long jti":      {strings.Repeat("j", ab2store.MaxJTIBytes+1), 1000},
			"random 4 KiB":  {randomJTI(t, 4096), 1000}, // past the Postgres btree entry limit
		} {
			if err := putJTI(s, c.jti, c.exp); !errors.Is(err, ab2store.ErrInvalid) {
				t.Errorf("%s: %v, want ErrInvalid", name, err)
			}
		}
		err := s.Read(context.Background(), func(ctx context.Context, tx ab2store.Tx) error {
			return tx.PutAssertionJTI(ctx, "alice", "r", 1000)
		})
		if !errors.Is(err, ab2store.ErrReadOnly) {
			t.Errorf("Read put: %v, want ErrReadOnly", err)
		}
		err = s.Read(context.Background(), func(ctx context.Context, tx ab2store.Tx) error {
			_, err := tx.DeleteAssertionJTIBefore(ctx, 5)
			return err
		})
		if !errors.Is(err, ab2store.ErrReadOnly) {
			t.Errorf("Read delete: %v, want ErrReadOnly", err)
		}
	})
}

// TestReplayPutConcurrent: eight writers over two Store handles (two
// processes' worth of connections) put one jti; the primary key lets exactly
// one commit.
func TestReplayPutConcurrent(t *testing.T) {
	dbtest.ForEachEngine(t, func(t *testing.T, e dbtest.Engine) {
		s1, reopen, rawDSN := openStore(t, e, postgres.Options{})
		s2, err := reopen(postgres.Options{})
		if err != nil {
			t.Fatalf("second handle: %v", err)
		}
		t.Cleanup(func() { _ = s2.Close() })
		handles := []ab2store.Store{s1, s2}
		const n = 8
		var wg sync.WaitGroup
		errs := make([]error, n)
		start := make(chan struct{})
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				errs[i] = putJTI(handles[i%2], "same", 5000)
			}()
		}
		close(start)
		wg.Wait()
		wins := 0
		for i, err := range errs {
			switch {
			case err == nil:
				wins++
			case errors.Is(err, ab2store.ErrConflict):
			default:
				t.Errorf("put %d: %v", i, err)
			}
		}
		if wins != 1 {
			t.Fatalf("%d puts succeeded, want exactly 1 (errs %v)", wins, errs)
		}
		if got := scalar[int](t, rawDB(t, e, rawDSN), "SELECT count(*) FROM assertion_jti"); got != 1 {
			t.Fatalf("assertion_jti rows = %d, want 1", got)
		}
		// The other handle refuses what the first accepted.
		if err := putJTI(s2, "other", 5000); err != nil {
			t.Fatal(err)
		}
		if err := putJTI(s1, "other", 5000); !errors.Is(err, ab2store.ErrConflict) {
			t.Errorf("cross-handle replay: %v, want ErrConflict", err)
		}
	})
}

func TestReplayExpiry(t *testing.T) {
	dbtest.ForEachEngine(t, func(t *testing.T, e dbtest.Engine) {
		s, _, _ := openStore(t, e, postgres.Options{})
		for jti, exp := range map[string]int64{"x100": 100, "x200": 200, "x300": 300} {
			if err := putJTI(s, jti, exp); err != nil {
				t.Fatal(err)
			}
		}
		if n := deleteJTIBefore(t, s, 250); n != 2 {
			t.Fatalf("delete before 250 = %d, want 2", n)
		}
		if err := putJTI(s, "x300", 300); !errors.Is(err, ab2store.ErrConflict) {
			t.Errorf("surviving row: %v, want ErrConflict", err)
		}
		if n := deleteJTIBefore(t, s, 250); n != 0 {
			t.Errorf("second delete = %d, want 0", n)
		}
		// expires_at < now is strict: a row at exactly now stays.
		if n := deleteJTIBefore(t, s, 300); n != 0 {
			t.Errorf("delete before 300 = %d, want 0 (the row at 300 stays)", n)
		}
		// An expired-and-deleted jti is a new assertion: the bound the docs
		// state (a replay after expiry plus leeway).
		if err := putJTI(s, "x100", 400); err != nil {
			t.Errorf("put after expiry: %v", err)
		}
	})
}

// TestReplayPerIdentity: the key is (identity, jti), so one identity cannot
// consume another's jti, while the same pair twice is a replay.
func TestReplayPerIdentity(t *testing.T) {
	dbtest.ForEachEngine(t, func(t *testing.T, e dbtest.Engine) {
		s, _, _ := openStore(t, e, postgres.Options{})
		if err := putJTIFor(s, "a", "same", 1000); err != nil {
			t.Fatalf("a: %v", err)
		}
		if err := putJTIFor(s, "b", "same", 1000); err != nil {
			t.Fatalf("b, same jti: %v", err)
		}
		if err := putJTIFor(s, "a", "same", 1000); !errors.Is(err, ab2store.ErrConflict) {
			t.Errorf("a again: %v, want ErrConflict", err)
		}
		if err := putJTIFor(s, "b", "same", 9000); !errors.Is(err, ab2store.ErrConflict) {
			t.Errorf("b again: %v, want ErrConflict", err)
		}
		for name, id := range map[string]string{
			"empty identity": "",
			"NUL":            "a\x00b",
			"invalid UTF-8":  "\xff",
			"slash":          "a/b",
			"control":        "a\nb",
			"too long":       strings.Repeat("i", 129),
		} {
			if err := putJTIFor(s, id, "x", 1000); !errors.Is(err, ab2store.ErrInvalid) {
				t.Errorf("%s: %v, want ErrInvalid", name, err)
			}
		}
		if err := putJTIFor(s, strings.Repeat("i", 128), strings.Repeat("k", ab2store.MaxJTIBytes), 1000); err != nil {
			t.Errorf("longest identity and jti: %v", err)
		}
	})
}

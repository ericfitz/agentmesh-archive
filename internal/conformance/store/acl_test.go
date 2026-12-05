package store

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/ericfitz/agentmesh/internal/dbtest"
	ab2store "github.com/ericfitz/agentmesh/internal/store"
	"github.com/ericfitz/agentmesh/internal/store/postgres"
)

type perm = ab2store.Permissions

var rwPerms = []ab2store.Permission{ab2store.PermRead, ab2store.PermWrite}

func aclOf(t *testing.T, s ab2store.Store, id int64) []ab2store.ACLEntry {
	t.Helper()
	var acl []ab2store.ACLEntry
	mustRead(t, s, func(ctx context.Context, tx ab2store.Tx) (err error) {
		acl, err = tx.ACL(ctx, id)
		return err
	})
	return acl
}

func setACL(s ab2store.Store, id int64, acl []ab2store.ACLEntry) error {
	return s.Tx(context.Background(), func(ctx context.Context, tx ab2store.Tx) error { return tx.SetACL(ctx, id, acl) })
}

func wantACL(t *testing.T, got, want []ab2store.ACLEntry) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ACL = %v, want %v", got, want)
	}
}

// wantStored asserts the union of the stored rows naming exactly who on
// channel id. It is a fact about the rows: the rule over them (implicit
// entries, group membership) is internal/core/access, asserted in decide_test.go.
func wantStored(t *testing.T, s ab2store.Store, id int64, who string, want perm) {
	t.Helper()
	var got perm
	mustRead(t, s, func(ctx context.Context, tx ab2store.Tx) error {
		entries, err := tx.ACL(ctx, id)
		for _, e := range entries {
			if e.Identity != who {
				continue
			}
			for _, p := range e.Permissions {
				switch p {
				case ab2store.PermRead:
					got.Read = true
				case ab2store.PermWrite:
					got.Write = true
				case ab2store.PermAdmin:
					got.Admin = true
				}
			}
		}
		return err
	})
	if got != want {
		t.Errorf("stored rows for %s = %+v, want %+v", who, got, want)
	}
}

func TestACLCreatorRecorded(t *testing.T) {
	dbtest.ForEachEngine(t, func(t *testing.T, e dbtest.Engine) {
		s, _, _ := openStore(t, e, postgres.Options{})
		mustIdentity(t, s, "pat")
		ch := mustChannel(t, s, "c", ab2store.KindOrdinary, "pat", nil)
		if ch.Creator != "pat" {
			t.Errorf("Creator = %q, want pat", ch.Creator)
		}
	})
}

func TestACLDefaultRowsStoredWhenCreatedWithoutACL(t *testing.T) {
	dbtest.ForEachEngine(t, func(t *testing.T, e dbtest.Engine) {
		s, _, _ := openStore(t, e, postgres.Options{})
		mustIdentity(t, s, "pat")
		want := []ab2store.ACLEntry{
			{Identity: "everyone", Permissions: rwPerms},
			{Identity: "pat", Permissions: []ab2store.Permission{"read", "write", "admin"}},
			{Identity: "admins", Permissions: []ab2store.Permission{"admin"}},
		}
		a := mustChannel(t, s, "a", ab2store.KindOrdinary, "pat", nil)
		b := mustChannel(t, s, "b", ab2store.KindOrdinary, "pat", ab2store.DefaultACL("pat"))
		wantACL(t, aclOf(t, s, a.ID), want)
		wantACL(t, aclOf(t, s, b.ID), want)
	})
}

func TestACLEmptyListStoresNoRows(t *testing.T) {
	dbtest.ForEachEngine(t, func(t *testing.T, e dbtest.Engine) {
		s, _, _ := openStore(t, e, postgres.Options{})
		mustIdentity(t, s, "pat")
		mustIdentity(t, s, "kim")
		ch := mustChannel(t, s, "c", ab2store.KindOrdinary, "pat", []ab2store.ACLEntry{})
		wantACL(t, aclOf(t, s, ch.ID), nil)
		wantStored(t, s, ch.ID, "kim", perm{})
		wantStored(t, s, ch.ID, "pat", perm{})
	})
}

func TestACLDefaultRowsAbsentWhenCreatedWithOwn(t *testing.T) {
	dbtest.ForEachEngine(t, func(t *testing.T, e dbtest.Engine) {
		s, _, _ := openStore(t, e, postgres.Options{})
		mustIdentity(t, s, "pat")
		mustIdentity(t, s, "kim")
		own := []ab2store.ACLEntry{{Identity: "kim", Permissions: []ab2store.Permission{"read"}}}
		ch := mustChannel(t, s, "c", ab2store.KindOrdinary, "pat", own)
		wantACL(t, aclOf(t, s, ch.ID), own)
		wantStored(t, s, ch.ID, "everyone", perm{})
	})
}

func TestACLDuplicateEntriesAreAdditive(t *testing.T) {
	dbtest.ForEachEngine(t, func(t *testing.T, e dbtest.Engine) {
		s, _, _ := openStore(t, e, postgres.Options{})
		mustIdentity(t, s, "kim")
		acl := []ab2store.ACLEntry{
			{Identity: "kim", Permissions: []ab2store.Permission{"read"}},
			{Identity: "kim", Permissions: []ab2store.Permission{"write"}},
		}
		ch := mustChannel(t, s, "c", ab2store.KindOrdinary, "", acl)
		wantACL(t, aclOf(t, s, ch.ID), acl)
	})
}

func TestACLRejectsUnknownPermissionAndEmptyList(t *testing.T) {
	dbtest.ForEachEngine(t, func(t *testing.T, e dbtest.Engine) {
		s, _, _ := openStore(t, e, postgres.Options{})
		mustIdentity(t, s, "kim")
		orig := []ab2store.ACLEntry{{Identity: "kim", Permissions: []ab2store.Permission{"read"}}}
		ch := mustChannel(t, s, "c", ab2store.KindOrdinary, "", orig)
		for name, acl := range map[string][]ab2store.ACLEntry{
			"unknown permission": {{Identity: "kim", Permissions: []ab2store.Permission{"owner"}}},
			"empty list":         {{Identity: "kim", Permissions: []ab2store.Permission{}}},
			"nil list":           {{Identity: "kim", Permissions: nil}},
			"valid then bad":     {{Identity: "everyone", Permissions: rwPerms}, {Identity: "kim", Permissions: nil}},
			"slash in identity":  {{Identity: "a/b", Permissions: []ab2store.Permission{"read"}}},
		} {
			if err := setACL(s, ch.ID, acl); !errors.Is(err, ab2store.ErrInvalid) {
				t.Errorf("%s: err = %v, want ErrInvalid", name, err)
			}
			wantACL(t, aclOf(t, s, ch.ID), orig)
		}
		if err := setACL(s, 9999, orig); !errors.Is(err, ab2store.ErrNotFound) {
			t.Errorf("unknown channel err = %v, want ErrNotFound", err)
		}
	})
}

func TestACLRejectsUnregisteredIdentity(t *testing.T) {
	dbtest.ForEachEngine(t, func(t *testing.T, e dbtest.Engine) {
		s, _, _ := openStore(t, e, postgres.Options{})
		ch := mustChannel(t, s, "c", ab2store.KindOrdinary, "", nil)
		bad := []ab2store.ACLEntry{{Identity: "ghost", Permissions: []ab2store.Permission{"read"}}}
		if err := setACL(s, ch.ID, bad); !errors.Is(err, ab2store.ErrInvalid) {
			t.Errorf("SetACL err = %v, want ErrInvalid", err)
		}
		wantACL(t, aclOf(t, s, ch.ID), ab2store.DefaultACL(""))
		// The same rejections inside one transaction that goes on to read: a
		// registry check that ran after the DELETE or between the inserts
		// would leave a changed ACL visible here, where a rollback cannot
		// hide it.
		for name, acl := range map[string][]ab2store.ACLEntry{
			"ghost alone":      bad,
			"valid then ghost": {{Identity: "everyone", Permissions: rwPerms}, bad[0]},
			"ghost then valid": {bad[0], {Identity: "everyone", Permissions: rwPerms}},
		} {
			err := s.Tx(context.Background(), func(ctx context.Context, tx ab2store.Tx) error {
				if err := tx.SetACL(ctx, ch.ID, acl); !errors.Is(err, ab2store.ErrInvalid) {
					t.Errorf("%s: SetACL err = %v, want ErrInvalid", name, err)
				}
				got, err := tx.ACL(ctx, ch.ID)
				if err != nil {
					return err
				}
				wantACL(t, got, ab2store.DefaultACL(""))
				return nil
			})
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
		special := []ab2store.ACLEntry{
			{Identity: "everyone", Permissions: []ab2store.Permission{"read"}},
			{Identity: "admins", Permissions: []ab2store.Permission{"admin"}},
		}
		if err := setACL(s, ch.ID, special); err != nil {
			t.Errorf("everyone/admins rejected: %v", err)
		}
		err := s.Tx(context.Background(), func(ctx context.Context, tx ab2store.Tx) error {
			_, err := tx.CreateChannel(ctx, ab2store.ChannelCreate{Name: "d", Kind: ab2store.KindOrdinary, ACL: bad, CreatedAt: fixedNow})
			return err
		})
		if !errors.Is(err, ab2store.ErrInvalid) {
			t.Errorf("CreateChannel err = %v, want ErrInvalid", err)
		}
		mustRead(t, s, func(ctx context.Context, tx ab2store.Tx) error {
			if _, err := tx.ChannelByName(ctx, "d"); !errors.Is(err, ab2store.ErrNotFound) {
				t.Errorf("channel d exists: %v", err)
			}
			return nil
		})
	})
}

func TestACLRejectsNameWithSlash(t *testing.T) {
	dbtest.ForEachEngine(t, func(t *testing.T, e dbtest.Engine) {
		s, _, _ := openStore(t, e, postgres.Options{})
		err := s.Tx(context.Background(), func(ctx context.Context, tx ab2store.Tx) error {
			_, err := tx.CreateChannel(ctx, ab2store.ChannelCreate{Name: "a/b", Kind: ab2store.KindOrdinary, CreatedAt: fixedNow})
			return err
		})
		if !errors.Is(err, ab2store.ErrInvalid) {
			t.Errorf("err = %v, want ErrInvalid", err)
		}
	})
}

func TestACLRejectsUnknownKind(t *testing.T) {
	dbtest.ForEachEngine(t, func(t *testing.T, e dbtest.Engine) {
		s, _, _ := openStore(t, e, postgres.Options{})
		err := s.Tx(context.Background(), func(ctx context.Context, tx ab2store.Tx) error {
			_, err := tx.CreateChannel(ctx, ab2store.ChannelCreate{Name: "x", Kind: "dm", CreatedAt: fixedNow})
			return err
		})
		if !errors.Is(err, ab2store.ErrInvalid) {
			t.Errorf("err = %v, want ErrInvalid", err)
		}
	})
}

func TestACLGeneralHasDefaultAndNoCreator(t *testing.T) {
	dbtest.ForEachEngine(t, func(t *testing.T, e dbtest.Engine) {
		s, _, _ := openStore(t, e, postgres.Options{})
		mustIdentity(t, s, "pat")
		ch := mustChannel(t, s, "general", ab2store.KindOrdinary, "", ab2store.DefaultACL(""))
		wantACL(t, aclOf(t, s, ch.ID), []ab2store.ACLEntry{
			{Identity: "everyone", Permissions: rwPerms},
			{Identity: "admins", Permissions: []ab2store.Permission{"admin"}},
		})
		if ch.Creator != "" {
			t.Errorf("Creator = %q, want empty", ch.Creator)
		}
		wantStored(t, s, ch.ID, "everyone", perm{Read: true, Write: true})
	})
}

func TestACLDeleteChannelRemovesEntries(t *testing.T) {
	TestChannelDeleteRemovesACL(t)
}

func TestACLRowsFor(t *testing.T) {
	dbtest.ForEachEngine(t, func(t *testing.T, e dbtest.Engine) {
		s, _, _ := openStore(t, e, postgres.Options{})
		mustIdentity(t, s, "pat")
		mustIdentity(t, s, "kim")
		rw := []ab2store.Permission{"read", "write"}
		c1 := mustChannel(t, s, "c1", ab2store.KindOrdinary, "", []ab2store.ACLEntry{
			{Identity: "pat", Permissions: rw},
			{Identity: "everyone", Permissions: []ab2store.Permission{"read"}},
			{Identity: "kim", Permissions: []ab2store.Permission{"admin"}},
		})
		c2 := mustChannel(t, s, "c2", ab2store.KindOrdinary, "", []ab2store.ACLEntry{
			{Identity: "pat", Permissions: []ab2store.Permission{"admin"}},
		})
		c3 := mustChannel(t, s, "c3", ab2store.KindOrdinary, "", []ab2store.ACLEntry{
			{Identity: "admins", Permissions: []ab2store.Permission{"admin"}},
			{Identity: "humans", Permissions: []ab2store.Permission{"write"}},
		})
		rows := func(names ...string) []ab2store.ACLRow {
			var got []ab2store.ACLRow
			mustRead(t, s, func(ctx context.Context, tx ab2store.Tx) (err error) {
				got, err = tx.ACLRowsFor(ctx, names...)
				return err
			})
			return got
		}
		want := []ab2store.ACLRow{
			{ChannelID: c1.ID, Identity: "everyone", Read: true},
			{ChannelID: c1.ID, Identity: "pat", Read: true, Write: true},
			{ChannelID: c2.ID, Identity: "pat", Admin: true},
		}
		if got := rows("pat", "everyone"); !reflect.DeepEqual(got, want) {
			t.Errorf("rows(pat, everyone) = %+v, want %+v", got, want)
		}
		if got := rows("pat", "pat", "everyone"); !reflect.DeepEqual(got, want) {
			t.Errorf("a repeated name changed the result: %+v", got)
		}
		// No administrator join and no creator clause: the admins row comes
		// back for whoever asks for it by name.
		if got := rows("admins"); !reflect.DeepEqual(got, []ab2store.ACLRow{{ChannelID: c3.ID, Identity: "admins", Admin: true}}) {
			t.Errorf("rows(admins) = %+v", got)
		}
		if got := rows("humans"); !reflect.DeepEqual(got, []ab2store.ACLRow{{ChannelID: c3.ID, Identity: "humans", Write: true}}) {
			t.Errorf("rows(humans) = %+v", got)
		}
		for _, bad := range []string{"", "bad\x00name", "ghost"} {
			if got := rows(bad); len(got) != 0 {
				t.Errorf("rows(%q) = %+v, want none", bad, got)
			}
		}
		if got := rows(); len(got) != 0 {
			t.Errorf("rows() = %+v, want none", got)
		}
		if got := rows("bad\x00name", "kim"); !reflect.DeepEqual(got, []ab2store.ACLRow{{ChannelID: c1.ID, Identity: "kim", Admin: true}}) {
			t.Errorf("a bad name hid a good one: %+v", got)
		}
	})
}

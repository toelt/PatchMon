package store

import (
	"context"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/google/uuid"
)

func TestPatchPolicyRebootAfterPatchStoreContract(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	policies := NewPatchPoliciesStore(d)
	create := func(t *testing.T, rebootAfterPatch *bool) string {
		t.Helper()
		id, err := policies.Create(ctx, "store-"+uuid.NewString(), "", "immediate", nil, nil, nil, rebootAfterPatch)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = d.Exec(context.Background(), "DELETE FROM patch_policies WHERE id = $1", id)
		})
		return id
	}
	update := func(t *testing.T, id string, rebootAfterPatch *bool) {
		t.Helper()
		if err := policies.Update(ctx, id, "store-"+uuid.NewString(), "", "immediate", nil, nil, nil, rebootAfterPatch); err != nil {
			t.Fatal(err)
		}
	}
	requireValue := func(t *testing.T, id string, want bool) {
		t.Helper()
		policy, err := policies.GetByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if policy == nil {
			t.Fatal("policy not found")
		}
		if policy.RebootAfterPatch != want {
			t.Fatalf("reboot_after_patch = %t, want %t", policy.RebootAfterPatch, want)
		}
	}
	boolPtr := func(value bool) *bool { return &value }

	t.Run("create omitted defaults false", func(t *testing.T) {
		requireValue(t, create(t, nil), false)
	})

	t.Run("create explicit true", func(t *testing.T) {
		requireValue(t, create(t, boolPtr(true)), true)
	})

	t.Run("update explicit false", func(t *testing.T) {
		id := create(t, boolPtr(true))
		update(t, id, boolPtr(false))
		requireValue(t, id, false)
	})

	t.Run("update omitted preserves true", func(t *testing.T) {
		id := create(t, boolPtr(true))
		update(t, id, nil)
		requireValue(t, id, true)
	})
}

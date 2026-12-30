package store

import (
	"context"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/google/uuid"
)

func TestNewCreatePatchRunParamsRebootAfterPatch(t *testing.T) {
	boolPtr := func(value bool) *bool { return &value }
	tests := []struct {
		name string
		opts *CreateRunOpts
		want *bool
	}{
		{name: "nil options remain omitted", opts: nil, want: nil},
		{name: "empty options remain omitted", opts: &CreateRunOpts{}, want: nil},
		{name: "explicit true", opts: &CreateRunOpts{RebootAfterPatch: boolPtr(true)}, want: boolPtr(true)},
		{name: "explicit false remains explicit", opts: &CreateRunOpts{RebootAfterPatch: boolPtr(false)}, want: boolPtr(false)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			params, err := newCreatePatchRunParams("run", "host", "job", "patch_all", nil, nil, nil, false, nil, nil, nil, nil, tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == nil {
				if params.RebootAfterPatch != nil {
					t.Fatalf("RebootAfterPatch = %v, want nil", *params.RebootAfterPatch)
				}
				return
			}
			if params.RebootAfterPatch == nil || *params.RebootAfterPatch != *tc.want {
				t.Fatalf("RebootAfterPatch = %v, want %v", params.RebootAfterPatch, *tc.want)
			}
		})
	}
}

func TestPatchRunRebootAfterPatchStorePersistence(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	runs := NewPatchRunsStore(d)
	boolPtr := func(value bool) *bool { return &value }
	tests := []struct {
		name string
		opts *CreateRunOpts
		want bool
	}{
		{name: "existing callers default false", opts: nil, want: false},
		{name: "explicit true persists", opts: &CreateRunOpts{RebootAfterPatch: boolPtr(true)}, want: true},
		{name: "explicit false persists", opts: &CreateRunOpts{RebootAfterPatch: boolPtr(false)}, want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hostID := uuid.NewString()
			runID := uuid.NewString()
			if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key)
				VALUES ($1, $1, 'ubuntu', '24.04', NOW(), $1, $1)`, hostID); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_, _ = d.Exec(context.Background(), "DELETE FROM patch_runs WHERE id = $1", runID)
				_, _ = d.Exec(context.Background(), "DELETE FROM hosts WHERE id = $1", hostID)
			})

			if _, err := runs.CreateRun(ctx, runID, hostID, "job-"+runID, "patch_all", nil, nil, nil, false, nil, nil, nil, nil, tc.opts); err != nil {
				t.Fatal(err)
			}
			run, err := runs.GetByID(ctx, runID)
			if err != nil {
				t.Fatal(err)
			}
			if run == nil {
				t.Fatal("patch run not found")
			}
			if run.RebootAfterPatch != tc.want {
				t.Fatalf("reboot_after_patch = %t, want %t", run.RebootAfterPatch, tc.want)
			}
		})
	}
}

func TestPatchRunRebootAfterPatchSurvivesPolicyEdits(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	policies := NewPatchPoliciesStore(d)
	runs := NewPatchRunsStore(d)
	tests := []struct {
		name    string
		initial bool
		edited  bool
	}{
		{name: "disabling policy preserves enabled run", initial: true, edited: false},
		{name: "enabling policy preserves disabled run", initial: false, edited: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			initial, edited := tc.initial, tc.edited
			policyName := "policy-" + uuid.NewString()
			policyID, err := policies.Create(ctx, policyName, "", "immediate", nil, nil, nil, &initial)
			if err != nil {
				t.Fatal(err)
			}
			hostID := uuid.NewString()
			runID := uuid.NewString()
			t.Cleanup(func() {
				_, _ = d.Exec(context.Background(), "DELETE FROM patch_runs WHERE id = $1", runID)
				_, _ = d.Exec(context.Background(), "DELETE FROM hosts WHERE id = $1", hostID)
				_, _ = d.Exec(context.Background(), "DELETE FROM patch_policies WHERE id = $1", policyID)
			})
			if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key)
				VALUES ($1, $1, 'ubuntu', '24.04', NOW(), $1, $1)`, hostID); err != nil {
				t.Fatal(err)
			}
			if _, err := runs.CreateRun(ctx, runID, hostID, "job-"+runID, "patch_all", nil, nil, nil, false, nil, &policyID, &policyName, nil, &CreateRunOpts{RebootAfterPatch: &initial}); err != nil {
				t.Fatal(err)
			}

			if err := policies.Update(ctx, policyID, policyName+"-edited", "", "immediate", nil, nil, nil, &edited); err != nil {
				t.Fatal(err)
			}
			policy, err := policies.GetByID(ctx, policyID)
			if err != nil {
				t.Fatal(err)
			}
			if policy == nil || policy.RebootAfterPatch != edited {
				t.Fatalf("policy reboot_after_patch = %v, want %t", policy, edited)
			}
			run, err := runs.GetByID(ctx, runID)
			if err != nil {
				t.Fatal(err)
			}
			if run == nil {
				t.Fatal("patch run not found")
			}
			if run.RebootAfterPatch != initial {
				t.Fatalf("existing run reboot_after_patch = %t, want saved value %t", run.RebootAfterPatch, initial)
			}
		})
	}
}

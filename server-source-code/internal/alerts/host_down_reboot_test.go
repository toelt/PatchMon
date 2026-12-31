package alerts

import (
	"context"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
)

func TestHostExpectsRebootDisconnect(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	runs := store.NewPatchRunsStore(d)

	insertCompleted := func(t *testing.T, rebootAfterPatch, dryRun bool) string {
		t.Helper()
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
		opts := &store.CreateRunOpts{RebootAfterPatch: &rebootAfterPatch}
		if _, err := runs.CreateRun(ctx, runID, hostID, "job-"+runID, "patch_all", nil, nil, nil, dryRun, nil, nil, nil, nil, opts); err != nil {
			t.Fatal(err)
		}
		if dryRun {
			return hostID
		}
		if err := runs.MarkDispatched(ctx, runID); err != nil {
			t.Fatal(err)
		}
		ended, err := runs.UpdateOutput(ctx, runID, "ubuntu", "completed", "done", "")
		if err != nil || !ended {
			t.Fatalf("complete run ended/error = %t/%v", ended, err)
		}
		return hostID
	}

	t.Run("recent completed reboot-after-patch", func(t *testing.T) {
		hostID := insertCompleted(t, true, false)
		if !hostExpectsRebootDisconnect(ctx, d, hostID) {
			t.Fatal("expected reboot disconnect grace for a just-completed opted-in run")
		}
		ids := recentRebootAfterPatchHostIDs(ctx, d)
		if _, ok := ids[hostID]; !ok {
			t.Fatal("batch lookup missed the host in reboot grace")
		}
	})

	t.Run("opted out completed run", func(t *testing.T) {
		hostID := insertCompleted(t, false, false)
		if hostExpectsRebootDisconnect(ctx, d, hostID) {
			t.Fatal("opted-out completed run must not suppress host_down")
		}
	})

	t.Run("dry run", func(t *testing.T) {
		hostID := insertCompleted(t, true, true)
		if hostExpectsRebootDisconnect(ctx, d, hostID) {
			t.Fatal("dry run must not suppress host_down")
		}
	})

	t.Run("grace expired", func(t *testing.T) {
		hostID := insertCompleted(t, true, false)
		if _, err := d.Exec(ctx, `UPDATE patch_runs SET completed_at = NOW() - make_interval(secs => $2) WHERE host_id = $1`, hostID, int(RebootAfterPatchDisconnectGrace.Seconds())+60); err != nil {
			t.Fatal(err)
		}
		if hostExpectsRebootDisconnect(ctx, d, hostID) {
			t.Fatal("expired reboot grace must not suppress host_down")
		}
	})
}

package migrate_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/google/uuid"
)

func TestPatchRunRebootAfterPatchMigration(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	up, err := os.ReadFile("migrations/000066_v2-2-0_patch_run_reboot_after_patch.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	down, err := os.ReadFile("migrations/000066_v2-2-0_patch_run_reboot_after_patch.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...interface{}) {
		t.Helper()
		if _, err := d.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}

	// Simulate a pre-migration table containing an existing historical run.
	exec("ALTER TABLE patch_runs DROP COLUMN IF EXISTS reboot_after_patch")
	hostID := uuid.NewString()
	runID := uuid.NewString()
	exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key)
		VALUES ($1, $1, 'ubuntu', '24.04', NOW(), $1, $1)`, hostID)
	exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, created_at, updated_at)
		VALUES ($1, $2, $1, 'patch_all', 'completed', NOW(), NOW())`, runID, hostID)

	exec(string(up))
	exec(string(up)) // IF NOT EXISTS makes repeated upgrades safe.

	var got bool
	if err := d.RawQueryRow(ctx, "SELECT reboot_after_patch FROM patch_runs WHERE id = $1", runID).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got {
		t.Fatal("existing patch run received reboot_after_patch=true, want false")
	}
	var nullable, defaultValue string
	if err := d.RawQueryRow(ctx, `SELECT is_nullable, column_default
		FROM information_schema.columns
		WHERE table_schema = current_schema()
		  AND table_name = 'patch_runs' AND column_name = 'reboot_after_patch'`).Scan(&nullable, &defaultValue); err != nil {
		t.Fatal(err)
	}
	if nullable != "NO" || !strings.Contains(defaultValue, "false") {
		t.Fatalf("column nullable/default = %q/%q, want NO/false", nullable, defaultValue)
	}

	exec(string(down))
	exec(string(down)) // IF EXISTS makes repeated rollbacks safe.
	var columns int
	if err := d.RawQueryRow(ctx, `SELECT COUNT(*)
		FROM information_schema.columns
		WHERE table_schema = current_schema()
		  AND table_name = 'patch_runs' AND column_name = 'reboot_after_patch'`).Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if columns != 0 {
		t.Fatal("down migration left patch_runs.reboot_after_patch behind")
	}

	// Verify the column can be added again after a rollback.
	exec(string(up))
}

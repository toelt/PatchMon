package migrate_test

import (
	"context"
	"os"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestHostDownAlertDelayMigration(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	up, err := os.ReadFile("migrations/000067_v2-2-0_host_down_alert_delay.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	delay := func() *int {
		t.Helper()
		var v *int
		if err := d.RawQueryRow(ctx, "SELECT alert_delay_seconds FROM alert_config WHERE alert_type = 'host_down'").Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := delay(); v == nil || *v != 120 {
		t.Fatalf("default delay = %v, want 120", v)
	}
	if _, err := d.Exec(ctx, "UPDATE alert_config SET alert_delay_seconds = 300 WHERE alert_type = 'host_down'"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, string(up)); err != nil {
		t.Fatal(err)
	}
	if v := delay(); v == nil || *v != 300 {
		t.Fatalf("a configured delay became %v, want 300", v)
	}
}

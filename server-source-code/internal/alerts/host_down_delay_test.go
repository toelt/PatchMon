package alerts

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

func TestHostDownIsReportedOnlyAfterTheDelay(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	outage := func(t *testing.T, reconnects bool) {
		hostID, destID := uuid.NewString(), uuid.NewString()
		if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key)
			VALUES ($1, $1, 'ubuntu', '24.04', NOW(), $1, $1)`, hostID); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec(ctx, `INSERT INTO notification_destinations (id, channel_type, display_name) VALUES ($1, 'webhook', $1)`, destID); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = d.Exec(context.Background(), "DELETE FROM notification_destinations WHERE id = $1", destID)
			_, _ = d.Exec(context.Background(), "DELETE FROM hosts WHERE id = $1", hostID)
		})
		if _, err := d.Exec(ctx, `INSERT INTO notification_routes (id, destination_id, event_types, host_ids)
			VALUES ($1, $2, '["host_down"]', jsonb_build_array($3::text))`, uuid.NewString(), destID, hostID); err != nil {
			t.Fatal(err)
		}
		mr := miniredis.RunT(t)
		rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
		client := asynq.NewClient(asynq.RedisClientOpt{Addr: mr.Addr()})
		inspector := asynq.NewInspector(asynq.RedisClientOpt{Addr: mr.Addr()})
		t.Cleanup(func() { _ = client.Close(); _ = inspector.Close(); _ = rdb.Close() })
		emit := notifications.NewEmitter(client, rdb, log)

		OnDisconnect(ctx, d, hostID, "", time.Now(), emit, log)
		if reconnects {
			OnConnect(ctx, d, hostID, "", emit, log)
		}

		pending, err := inspector.ListPendingTasks(notifications.QueueNotifications)
		if err != nil {
			t.Fatal(err)
		}
		scheduled, err := inspector.ListScheduledTasks(notifications.QueueNotifications)
		if err != nil {
			t.Fatal(err)
		}
		if len(pending) != 0 || len(scheduled) == 0 {
			t.Fatalf("pending/scheduled = %d/%d, want only scheduled reports", len(pending), len(scheduled))
		}
		for _, task := range scheduled {
			if wait := time.Until(task.NextProcessAt); wait < 110*time.Second || wait > 121*time.Second {
				t.Fatalf("host_down is reported after %s, want about 2 minutes", wait)
			}
			var p notifications.NotificationDeliverPayload
			if err := json.Unmarshal(task.Payload, &p); err != nil {
				t.Fatal(err)
			}
			if got := notifications.IsDelayedCancelled(rdb, p.Host, p.CancelKey, p.EmittedAt); got != reconnects {
				t.Fatalf("report cancelled = %t, want %t", got, reconnects)
			}
		}
	}
	t.Run("host back in time is not reported", func(t *testing.T) { outage(t, true) })
	t.Run("host still down is reported", func(t *testing.T) { outage(t, false) })
}

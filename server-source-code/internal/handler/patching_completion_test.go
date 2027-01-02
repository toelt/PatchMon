package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

type patchCompletionAckResponse struct {
	Completed        *bool `json:"completed"`
	RebootAfterPatch *bool `json:"reboot_after_patch"`
}

func (f *patchRunRebootFixture) postCompletion(t *testing.T, runID string) patchCompletionAckResponse {
	t.Helper()
	payload, err := json.Marshal(map[string]interface{}{
		"stage": "completed", "output": "done", "reboot_required": false,
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/patching/runs/"+runID+"/output", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-ID", f.hostID)
	req.Header.Set("X-API-KEY", f.hostID)
	routeCtx := chi.NewRouteContext()
	routeCtx.URLParams.Add("id", runID)
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, routeCtx))
	rec := httptest.NewRecorder()
	f.h.ServePatchOutput(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("output status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var response patchCompletionAckResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Completed == nil || response.RebootAfterPatch == nil {
		t.Fatalf("completion acknowledgement missing fields: %s", rec.Body.String())
	}
	return response
}

func TestServePatchOutputCompletionAcknowledgement(t *testing.T) {
	for _, savedValue := range []bool{false, true} {
		f := newPatchRunRebootFixture(t, true)
		runID := f.trigger(t, map[string]interface{}{"patch_type": "patch_all", "reboot_after_patch": savedValue})
		ack := f.postCompletion(t, runID)
		if !*ack.Completed {
			t.Error("completed = false, want true")
		}
		if *ack.RebootAfterPatch != savedValue {
			t.Errorf("reboot_after_patch = %t, want %t", *ack.RebootAfterPatch, savedValue)
		}
		if run := f.getRun(t, runID); run.Status != "completed" {
			t.Errorf("status = %q, want completed", run.Status)
		}
	}
}

func TestServePatchOutputCompletionAcknowledgementStopRace(t *testing.T) {
	f := newPatchRunRebootFixture(t, true)
	runID := f.trigger(t, map[string]interface{}{"patch_type": "patch_all", "reboot_after_patch": true})
	rows, err := f.runs.Cancel(context.Background(), runID, "stop before completion")
	if err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Fatalf("cancel rows = %d, want 1", rows)
	}
	ack := f.postCompletion(t, runID)
	if *ack.Completed {
		t.Fatal("completed = true after cancellation won the race, want false")
	}
	if !*ack.RebootAfterPatch {
		t.Fatal("saved reboot preference was not returned")
	}
	if run := f.getRun(t, runID); run.Status != "cancelled" {
		t.Fatalf("status = %q, want cancelled", run.Status)
	}
}

func TestServePatchOutputCompletionAcknowledgementRetry(t *testing.T) {
	f := newPatchRunRebootFixture(t, true)
	runID := f.trigger(t, map[string]interface{}{"patch_type": "patch_all", "reboot_after_patch": true})
	for attempt := 1; attempt <= 2; attempt++ {
		ack := f.postCompletion(t, runID)
		if !*ack.Completed || !*ack.RebootAfterPatch {
			t.Fatalf("attempt %d: completed/reboot = %t/%t, want true/true", attempt, *ack.Completed, *ack.RebootAfterPatch)
		}
	}
}

func (f *patchRunRebootFixture) postAgentStage(t *testing.T, runID string, body map[string]interface{}) {
	t.Helper()
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/patching/runs/"+runID+"/output", bytes.NewReader(payload))
	req.Header.Set("X-API-ID", f.hostID)
	req.Header.Set("X-API-KEY", f.hostID)
	routeCtx := chi.NewRouteContext()
	routeCtx.URLParams.Add("id", runID)
	ctx := hostctx.WithDB(context.WithValue(req.Context(), chi.RouteCtxKey, routeCtx), f.d)
	rec := httptest.NewRecorder()
	f.h.ServePatchOutput(rec, req.WithContext(ctx))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

func (f *patchRunRebootFixture) captureRebootRequired(t *testing.T) (queued func() int) {
	t.Helper()
	ctx := context.Background()
	destID, routeID := uuid.NewString(), uuid.NewString()
	if _, err := f.d.Exec(ctx, `INSERT INTO notification_destinations (id, channel_type, display_name) VALUES ($1, 'webhook', $1)`, destID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.d.Exec(context.Background(), "DELETE FROM notification_destinations WHERE id = $1", destID)
	})
	if _, err := f.d.Exec(ctx, `INSERT INTO notification_routes (id, destination_id, event_types, host_ids)
		VALUES ($1, $2, '["patch_reboot_required"]', jsonb_build_array($3::text))`, routeID, destID, f.hostID); err != nil {
		t.Fatal(err)
	}
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	client := asynq.NewClient(asynq.RedisClientOpt{Addr: mr.Addr()})
	inspector := asynq.NewInspector(asynq.RedisClientOpt{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close(); _ = rdb.Close() })
	f.h.notify = notifications.NewEmitter(client, rdb, f.h.log)
	return func() int {
		queues, err := inspector.Queues()
		if err != nil {
			t.Fatal(err)
		}
		total := 0
		for _, q := range queues {
			info, err := inspector.GetQueueInfo(q)
			if err != nil {
				t.Fatal(err)
			}
			total += info.Size
		}
		return total
	}
}

func TestRebootRequiredSignal(t *testing.T) {
	tests := []struct {
		name          string
		osType        string
		stage         string
		reboot        bool
		required      bool
		hostNeeds     bool
		wantOnEnd     int
		wantOnBlocked int
	}{
		{name: "Ubuntu, reboot off, needed", osType: "ubuntu", required: true, wantOnEnd: 1, wantOnBlocked: 1},
		{name: "Debian, needed", osType: "debian", required: true, wantOnEnd: 1, wantOnBlocked: 1},
		{name: "Ubuntu, reboot off, not needed", osType: "ubuntu"},
		{name: "Ubuntu, reboot on, needed", osType: "ubuntu", reboot: true, required: true, wantOnBlocked: 1},
		{name: "Ubuntu, reboot on, not needed", osType: "ubuntu", reboot: true},
		{name: "Ubuntu, reboot on, needed by the host only", osType: "ubuntu", reboot: true, hostNeeds: true, wantOnBlocked: 1},
		{name: "Ubuntu, reboot off, needed by the host only", osType: "ubuntu", hostNeeds: true},
		{name: "Windows, reboot on, needed by the host only", osType: "windows", reboot: true, hostNeeds: true, wantOnBlocked: 1},
		{name: "Windows, reboot on, needed", osType: "windows", reboot: true, required: true, wantOnBlocked: 1},
		{name: "Windows, reboot on, needed, run failed", osType: "windows", stage: "failed", reboot: true, required: true, wantOnEnd: 1, wantOnBlocked: 1},
		{name: "Windows, reboot on, not needed, run failed", osType: "windows", stage: "failed", reboot: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newPatchRunRebootFixture(t, false)
			apt, version := "apt", MinRebootAfterPatchWindowsAgentVersion
			stage := tc.stage
			if stage == "" {
				stage = "completed"
			}
			f.setHostMetadata(t, tc.osType, &apt, &version)
			if _, err := f.d.Exec(context.Background(), "UPDATE hosts SET needs_reboot = $1 WHERE id = $2", tc.hostNeeds, f.hostID); err != nil {
				t.Fatal(err)
			}
			queued := f.captureRebootRequired(t)
			runID := f.trigger(t, map[string]interface{}{"reboot_after_patch": tc.reboot})
			f.postAgentStage(t, runID, map[string]interface{}{"stage": stage, "output": "done", "reboot_required": tc.required})
			if got := queued(); got != tc.wantOnEnd {
				t.Fatalf("signals after completion = %d, want %d", got, tc.wantOnEnd)
			}
			f.postAgentStage(t, runID, map[string]interface{}{"stage": stageRebootBlocked, "error_message": "apt is running"})
			if got := queued(); got != tc.wantOnBlocked {
				t.Fatalf("signals after a blocked reboot = %d, want %d", got, tc.wantOnBlocked)
			}
			if run := f.getRun(t, runID); run.Status != stage || (stage == "completed" && run.ErrorMessage != nil) {
				t.Fatalf("a blocked reboot changed the run: status %q, error %v", run.Status, run.ErrorMessage)
			}
		})
	}
}

func TestStoppedWindowsRunSignalsNeededReboot(t *testing.T) {
	f := newPatchRunRebootFixture(t, false)
	manager, version := "windows", MinRebootAfterPatchWindowsAgentVersion
	f.setHostMetadata(t, "windows", &manager, &version)
	queued := f.captureRebootRequired(t)
	runID := f.trigger(t, map[string]interface{}{"reboot_after_patch": true})
	if _, err := f.runs.Cancel(context.Background(), runID, "Cancelled by user"); err != nil {
		t.Fatal(err)
	}
	f.postAgentStage(t, runID, map[string]interface{}{"stage": "cancelled", "reboot_required": true})
	if got := queued(); got != 1 {
		t.Fatalf("signals after a stopped run = %d, want 1", got)
	}
}

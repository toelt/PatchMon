package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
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

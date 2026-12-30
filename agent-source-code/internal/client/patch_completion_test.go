package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSendPatchCompletedAcknowledgement(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		response string
		wantAck  PatchCompletionAck
		wantErr  bool
	}{
		{name: "confirmed opt in", status: http.StatusOK, response: `{"ok":true,"completed":true,"reboot_after_patch":true}`, wantAck: PatchCompletionAck{Completed: true, RebootAfterPatch: true}},
		{name: "confirmed opt out", status: http.StatusOK, response: `{"ok":true,"completed":true,"reboot_after_patch":false}`, wantAck: PatchCompletionAck{Completed: true, RebootAfterPatch: false}},
		{name: "unconfirmed completion", status: http.StatusOK, response: `{"ok":true,"completed":false,"reboot_after_patch":true}`, wantAck: PatchCompletionAck{Completed: false, RebootAfterPatch: true}},
		{name: "older server fails closed", status: http.StatusOK, response: `{"ok":true}`, wantAck: PatchCompletionAck{}},
		{name: "invalid acknowledgement", status: http.StatusOK, response: `not-json`, wantErr: true},
		{name: "http failure", status: http.StatusInternalServerError, response: `{"error":"failed"}`, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var request struct {
				Stage          string `json:"stage"`
				Output         string `json:"output"`
				RebootRequired *bool  `json:"reboot_required"`
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Errorf("decode request: %v", err)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.response))
			}))
			t.Cleanup(srv.Close)
			client := newTestClient(t, srv.URL)
			client.client.SetRetryCount(0)
			rebootRequired := true
			ack, err := client.SendPatchCompleted(context.Background(), "run-1", "done", &rebootRequired)
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, wantErr %t", err, tc.wantErr)
			}
			if ack != tc.wantAck {
				t.Errorf("ack = %+v, want %+v", ack, tc.wantAck)
			}
			if request.Stage != "completed" || request.Output != "done" || request.RebootRequired == nil || !*request.RebootRequired {
				t.Errorf("request = %+v, want completed output and reboot_required=true", request)
			}
		})
	}
}

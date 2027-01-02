package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

type rebootNowFixture struct {
	*patchRunRebootFixture
	userID   string
	requests chan string
}

func newRebootNowFixture(t *testing.T) *rebootNowFixture {
	t.Helper()
	f := &rebootNowFixture{patchRunRebootFixture: newPatchRunRebootFixture(t, false), userID: uuid.NewString(), requests: make(chan string, 4)}
	f.setHostMetadata(t, "Rocky Linux", rebootEligibilityStringPtr("dnf"), rebootEligibilityStringPtr(MinRebootNowAgentVersion))
	f.h.registry = agentregistry.New()
	f.h.SetRebootDependencies(NewRebootReplies(), store.NewAuditLogsStore(f.d))
	previousWait := rebootAnswerWait
	t.Cleanup(func() { rebootAnswerWait = previousWait })
	return f
}

func (f *rebootNowFixture) connectAgent(t *testing.T, answer func(requestID string)) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		for {
			var msg struct {
				Type      string `json:"type"`
				RequestID string `json:"request_id"`
			}
			if err := conn.ReadJSON(&msg); err != nil {
				return
			}
			if msg.Type != "reboot_host" || msg.RequestID == "" {
				t.Errorf("the agent got %+v, want reboot_host with a request id", msg)
			}
			f.requests <- msg.RequestID
			if answer != nil {
				answer(msg.RequestID)
			}
		}
	}))
	t.Cleanup(srv.Close)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	f.h.registry.Register(f.hostID, false, "")
	f.h.registry.SetConnection(f.hostID, conn)
}

func (f *rebootNowFixture) deliver(apiID, requestID, status, reason string) {
	msg, _ := json.Marshal(map[string]string{"type": "reboot_result", "request_id": requestID, "status": status, "reason": reason})
	f.h.rebootReplies.Deliver(apiID, msg)
}

func (f *rebootNowFixture) reboot(ctx context.Context, hostID string) *httptest.ResponseRecorder {
	routeCtx := chi.NewRouteContext()
	routeCtx.URLParams.Add("hostId", hostID)
	ctx = context.WithValue(ctx, chi.RouteCtxKey, routeCtx)
	ctx = context.WithValue(ctx, middleware.UserIDKey, f.userID)
	rec := httptest.NewRecorder()
	f.h.RebootHost(rec, httptest.NewRequest(http.MethodPost, "/patching/hosts/"+hostID+"/reboot", nil).WithContext(ctx))
	return rec
}

func (f *rebootNowFixture) requireAudit(t *testing.T, success bool, result string) {
	t.Helper()
	var count int
	if err := f.d.RawQueryRow(context.Background(), `SELECT COUNT(*) FROM audit_logs WHERE event = 'host_reboot' AND user_id = $1 AND success = $2
		AND details::jsonb->>'host_id' = $3 AND details::jsonb->>'result' = $4`, f.userID, success, f.hostID, result).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("audit rows with success=%v result=%s: %d, want 1", success, result, count)
	}
}

func TestRebootHostAnswers(t *testing.T) {
	tests := []struct {
		name     string
		status   string
		reason   string
		wantCode int
		wantBody string
		success  bool
	}{
		{name: "started", status: "started", wantCode: http.StatusOK, wantBody: `"status":"started"`, success: true},
		{name: "refused", status: "refused", reason: "the package manager is busy", wantCode: http.StatusConflict, wantBody: "the package manager is busy"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newRebootNowFixture(t)
			f.connectAgent(t, func(requestID string) { f.deliver(f.hostID, requestID, tc.status, tc.reason) })
			rec := f.reboot(context.Background(), f.hostID)
			if rec.Code != tc.wantCode || !strings.Contains(rec.Body.String(), tc.wantBody) {
				t.Fatalf("status/body = %d/%s, want %d containing %q", rec.Code, rec.Body.String(), tc.wantCode, tc.wantBody)
			}
			f.requireAudit(t, tc.success, tc.status)
		})
	}
}

func TestRebootHostRefusesWithoutAskingTheAgent(t *testing.T) {
	version := rebootEligibilityStringPtr(MinRebootNowAgentVersion)
	tests := []struct {
		name     string
		setup    func(t *testing.T, f *rebootNowFixture)
		wantCode int
		wantBody string
	}{
		{name: "FreeBSD", wantCode: http.StatusBadRequest, wantBody: msgRebootUnsupportedOS, setup: func(t *testing.T, f *rebootNowFixture) {
			f.setHostMetadata(t, "FreeBSD", rebootEligibilityStringPtr("pkg"), version)
		}},
		{name: "old agent", wantCode: http.StatusBadRequest, wantBody: "v" + MinRebootNowAgentVersion, setup: func(t *testing.T, f *rebootNowFixture) {
			f.setHostMetadata(t, "Ubuntu", rebootEligibilityStringPtr("apt"), rebootEligibilityStringPtr("2.3.0"))
		}},
		{name: "not connected", wantCode: http.StatusConflict, wantBody: msgRebootNotConnected, setup: func(_ *testing.T, f *rebootNowFixture) {
			f.h.registry.Unregister(f.hostID)
		}},
		{name: "patch run queued", wantCode: http.StatusConflict, wantBody: msgRebootPatchRun, setup: func(t *testing.T, f *rebootNowFixture) {
			f.trigger(t, nil)
		}},
		{name: "another request pending", wantCode: http.StatusConflict, wantBody: msgRebootPending, setup: func(t *testing.T, f *rebootNowFixture) {
			if _, _, ok := f.h.rebootReplies.expect(f.hostID, "other"); !ok {
				t.Fatal("could not register the other request")
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newRebootNowFixture(t)
			f.connectAgent(t, nil)
			tc.setup(t, f)
			rec := f.reboot(context.Background(), f.hostID)
			if rec.Code != tc.wantCode || !strings.Contains(rec.Body.String(), tc.wantBody) {
				t.Fatalf("status/body = %d/%s, want %d containing %q", rec.Code, rec.Body.String(), tc.wantCode, tc.wantBody)
			}
			select {
			case requestID := <-f.requests:
				t.Fatalf("the agent was asked to reboot (%s)", requestID)
			case <-time.After(50 * time.Millisecond):
			}
			f.requireAudit(t, false, "refused")
		})
	}
}

func TestRebootHostRejectsUnknownHosts(t *testing.T) {
	f := newRebootNowFixture(t)
	for hostID, want := range map[string]int{"not-a-uuid": http.StatusBadRequest, uuid.NewString(): http.StatusNotFound} {
		if rec := f.reboot(context.Background(), hostID); rec.Code != want {
			t.Errorf("host %q: status = %d, want %d", hostID, rec.Code, want)
		}
	}
}

func TestRebootHostIgnoresForeignAnswers(t *testing.T) {
	f := newRebootNowFixture(t)
	rebootAnswerWait = 500 * time.Millisecond
	f.connectAgent(t, func(requestID string) {
		f.deliver(uuid.NewString(), requestID, "started", "")
		f.deliver(f.hostID, uuid.NewString(), "started", "")
		f.deliver(f.hostID, requestID, "something else", "")
		f.h.rebootReplies.Deliver(f.hostID, []byte("not json"))
	})
	rec := f.reboot(context.Background(), f.hostID)
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"status":"unknown"`) || !strings.Contains(rec.Body.String(), "may still reboot") {
		t.Fatalf("status/body = %d/%s, want 202 unknown", rec.Code, rec.Body.String())
	}
	f.requireAudit(t, false, "unknown")

	f.deliver(f.hostID, <-f.requests, "started", "")
	if _, _, ok := f.h.rebootReplies.expect(f.hostID, "next"); !ok {
		t.Fatal("the unanswered request still blocks new ones")
	}
}

func TestRebootHostIsAuditedWhenTheBrowserLeaves(t *testing.T) {
	f := newRebootNowFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.connectAgent(t, func(requestID string) {
		cancel()
		time.Sleep(50 * time.Millisecond)
		f.deliver(f.hostID, requestID, "started", "")
	})
	f.reboot(ctx, f.hostID)
	f.requireAudit(t, true, "started")
}

func TestPreviewRunIncludesRebootNow(t *testing.T) {
	f := newRebootNowFixture(t)
	for _, tc := range []struct {
		version string
		want    string
	}{{MinRebootNowAgentVersion, ""}, {"2.3.0", msgRebootOldAgent}} {
		f.setHostMetadata(t, "Windows Server 2025", rebootEligibilityStringPtr("windows"), &tc.version)
		rec := httptest.NewRecorder()
		f.h.PreviewRun(rec, httptest.NewRequest(http.MethodGet, "/patching/preview-run?host_id="+f.hostID, nil))
		var body struct {
			Supported *bool   `json:"reboot_now_supported"`
			Reason    *string `json:"reboot_now_reason"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Supported == nil || body.Reason == nil {
			t.Fatalf("preview lacks the reboot fields: %s", rec.Body.String())
		}
		if *body.Supported != (tc.want == "") || *body.Reason != tc.want {
			t.Errorf("agent %s: %v/%q, want reason %q", tc.version, *body.Supported, *body.Reason, tc.want)
		}
	}
}

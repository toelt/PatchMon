package queue

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/hibiken/asynq"
)

type runPatchRebootFixture struct {
	d         *database.DB
	runs      *store.PatchRunsStore
	handler   *RunPatchHandler
	registry  *agentregistry.Registry
	inspector *asynq.Inspector
	hostID    string
	apiID     string
}

func newRunPatchRebootFixture(t *testing.T) *runPatchRebootFixture {
	t.Helper()
	d := pgtest.Open(t)
	f := &runPatchRebootFixture{
		d:        d,
		runs:     store.NewPatchRunsStore(d),
		registry: agentregistry.New(),
		hostID:   uuid.NewString(),
		apiID:    "api-" + uuid.NewString(),
	}
	if _, err := d.Exec(context.Background(), `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, package_manager)
		VALUES ($1, $1, 'ubuntu', '24.04', NOW(), $2, $1, 'apt')`, f.hostID, f.apiID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(context.Background(), "DELETE FROM hosts WHERE id = $1", f.hostID)
	})
	mr := miniredis.RunT(t)
	redisOpt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(redisOpt)
	f.inspector = asynq.NewInspector(redisOpt)
	t.Cleanup(func() { _ = client.Close(); _ = f.inspector.Close() })
	f.handler = NewRunPatchHandler(f.registry, f.runs, nil, client, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return f
}

func (f *runPatchRebootFixture) createRun(t *testing.T, value, scheduled bool) string {
	t.Helper()
	runID := uuid.NewString()
	var scheduledAt *time.Time
	if scheduled {
		at := time.Now().Add(time.Hour)
		scheduledAt = &at
	}
	if _, err := f.runs.CreateRun(context.Background(), runID, f.hostID, "job-"+runID, "patch_all", nil, nil, nil, false, scheduledAt, nil, nil, nil, &store.CreateRunOpts{RebootAfterPatch: &value}); err != nil {
		t.Fatal(err)
	}
	return runID
}

func requireRunPatchPayloadOmitsReboot(t *testing.T, payload []byte) {
	t.Helper()
	var body map[string]interface{}
	if err := json.Unmarshal(payload, &body); err != nil {
		t.Fatal(err)
	}
	if _, ok := body["reboot_after_patch"]; ok {
		t.Fatalf("queue payload unexpectedly contains reboot_after_patch: %s", payload)
	}
}

func (f *runPatchRebootFixture) task(t *testing.T, runID string) *asynq.Task {
	t.Helper()
	task, err := NewRunPatchTask(RunPatchPayload{ApiID: f.apiID, PatchRunID: runID, PatchType: "patch_all"})
	if err != nil {
		t.Fatal(err)
	}
	requireRunPatchPayloadOmitsReboot(t, task.Payload())
	return task
}

func (f *runPatchRebootFixture) setRunValue(t *testing.T, runID string, value bool) {
	t.Helper()
	if _, err := f.d.Exec(context.Background(), "UPDATE patch_runs SET reboot_after_patch = $2 WHERE id = $1", runID, value); err != nil {
		t.Fatal(err)
	}
}

func (f *runPatchRebootFixture) connect(t *testing.T) *websocket.Conn {
	t.Helper()
	upgrader := websocket.Upgrader{}
	serverConns := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		serverConns <- conn
	}))
	reader, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		server.Close()
		t.Fatal(err)
	}
	var serverConn *websocket.Conn
	select {
	case serverConn = <-serverConns:
	case <-time.After(5 * time.Second):
		_ = reader.Close()
		server.Close()
		t.Fatal("timed out waiting for test WebSocket upgrade")
	}
	f.registry.Register(f.apiID, false, "")
	f.registry.SetConnection(f.apiID, serverConn)
	t.Cleanup(func() {
		f.registry.Unregister(f.apiID)
		_ = reader.Close()
		_ = serverConn.Close()
		server.Close()
	})
	return reader
}

func readRunPatchMessage(t *testing.T, reader *websocket.Conn) map[string]interface{} {
	t.Helper()
	if err := reader.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	_, payload, err := reader.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	var msg map[string]interface{}
	if err := json.Unmarshal(payload, &msg); err != nil {
		t.Fatal(err)
	}
	return msg
}

func requireRunPatchMessageValue(t *testing.T, msg map[string]interface{}, want bool) {
	t.Helper()
	got, ok := msg["reboot_after_patch"].(bool)
	if !ok || got != want {
		t.Fatalf("WebSocket reboot_after_patch = %v, want %t; message = %+v", msg["reboot_after_patch"], want, msg)
	}
}

func TestBuildRunPatchMessageIncludesSavedRebootValue(t *testing.T) {
	for _, want := range []bool{false, true} {
		msg := buildRunPatchMessage(RunPatchPayload{PatchType: "patch_all"}, &db.GetPatchRunByIDRow{RebootAfterPatch: want}, false, nil)
		requireRunPatchMessageValue(t, msg, want)
	}
}

func TestRunPatchImmediateDispatchUsesReloadedRunValue(t *testing.T) {
	f := newRunPatchRebootFixture(t)
	runID := f.createRun(t, false, false)
	task := f.task(t, runID)
	f.setRunValue(t, runID, true) // The queued task predates the latest saved row value.
	reader := f.connect(t)
	if err := f.handler.ProcessTask(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	requireRunPatchMessageValue(t, readRunPatchMessage(t, reader), true)
	run, err := f.runs.GetByID(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != "running" {
		t.Fatalf("status = %q, want running", run.Status)
	}
}

func TestRunPatchScheduledDispatchPreservesSavedValue(t *testing.T) {
	f := newRunPatchRebootFixture(t)
	runID := f.createRun(t, true, true)
	task := f.task(t, runID)
	reader := f.connect(t)
	if err := f.handler.ProcessTask(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	requireRunPatchMessageValue(t, readRunPatchMessage(t, reader), true)
	run, err := f.runs.GetByID(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != "running" {
		t.Fatalf("status = %q, want running", run.Status)
	}
}

func TestRunPatchOfflineRetryReloadsSavedValue(t *testing.T) {
	f := newRunPatchRebootFixture(t)
	runID := f.createRun(t, true, false)
	task := f.task(t, runID)
	if err := f.handler.ProcessTask(context.Background(), task); err != nil {
		t.Fatal(err)
	}

	retryID := RunPatchRetryTaskIDs(runID)[0]
	info, err := f.inspector.GetTaskInfo(QueuePatching, retryID)
	if err != nil {
		t.Fatal(err)
	}
	if info.State != asynq.TaskStateScheduled {
		t.Fatalf("retry state = %v, want scheduled", info.State)
	}
	requireRunPatchPayloadOmitsReboot(t, info.Payload)

	reader := f.connect(t)
	retry := asynq.NewTask(info.Type, info.Payload, asynq.TaskID(info.ID))
	if err := f.handler.ProcessTask(context.Background(), retry); err != nil {
		t.Fatal(err)
	}
	requireRunPatchMessageValue(t, readRunPatchMessage(t, reader), true)
}

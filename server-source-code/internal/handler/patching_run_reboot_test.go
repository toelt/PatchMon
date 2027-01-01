package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

type patchRunRebootFixture struct {
	d          *database.DB
	h          *PatchingHandler
	runs       *store.PatchRunsStore
	policies   *store.PatchPoliciesStore
	hostID     string
	policyID   string
	policyName string
}

func newPatchRunRebootFixture(t *testing.T, policyDefault bool) *patchRunRebootFixture {
	t.Helper()
	ctx := context.Background()
	d := pgtest.Open(t)
	f := &patchRunRebootFixture{
		d:          d,
		runs:       store.NewPatchRunsStore(d),
		policies:   store.NewPatchPoliciesStore(d),
		hostID:     uuid.NewString(),
		policyName: "policy-" + uuid.NewString(),
	}
	if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, package_manager, agent_version)
		VALUES ($1, $1, 'ubuntu', '24.04', NOW(), $1, $1, 'apt', $2)`, f.hostID, MinRebootAfterPatchAgentVersion); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(context.Background(), "DELETE FROM hosts WHERE id = $1", f.hostID)
	})
	policyID, err := f.policies.Create(ctx, f.policyName, "", "immediate", nil, nil, nil, &policyDefault)
	if err != nil {
		t.Fatal(err)
	}
	f.policyID = policyID
	t.Cleanup(func() {
		_, _ = d.Exec(context.Background(), "DELETE FROM patch_policies WHERE id = $1", f.policyID)
	})
	assignments := store.NewPatchPolicyAssignmentsStore(d)
	if _, err := assignments.Create(ctx, f.policyID, "host", f.hostID); err != nil {
		t.Fatal(err)
	}

	mr := miniredis.RunT(t)
	redisOpt := asynq.RedisClientOpt{Addr: mr.Addr()}
	queueClient := asynq.NewClient(redisOpt)
	queueInspector := asynq.NewInspector(redisOpt)
	t.Cleanup(func() { _ = queueClient.Close(); _ = queueInspector.Close() })
	f.h = &PatchingHandler{
		patchRuns:      f.runs,
		patchPolicies:  f.policies,
		assignments:    assignments,
		exclusions:     store.NewPatchPolicyExclusionsStore(d),
		hosts:          store.NewHostsStore(d),
		cfg:            &config.Config{},
		queueClient:    queueClient,
		queueInspector: queueInspector,
		log:            slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	return f
}

func (f *patchRunRebootFixture) triggerRequest(t *testing.T, body map[string]interface{}) *httptest.ResponseRecorder {
	t.Helper()
	if body == nil {
		body = make(map[string]interface{})
	}
	body["host_id"] = f.hostID
	if _, ok := body["patch_type"]; !ok {
		body["patch_type"] = "patch_all"
	}
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/patching/trigger", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.h.Trigger(rec, req)
	return rec
}

func (f *patchRunRebootFixture) trigger(t *testing.T, body map[string]interface{}) string {
	t.Helper()
	rec := f.triggerRequest(t, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("trigger status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		PatchRunID string `json:"patch_run_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.PatchRunID == "" {
		t.Fatalf("trigger returned no run ID: %s", rec.Body.String())
	}
	return resp.PatchRunID
}

func (f *patchRunRebootFixture) approveRequest(t *testing.T, sourceRunID string, body map[string]interface{}) *httptest.ResponseRecorder {
	t.Helper()
	if body == nil {
		body = make(map[string]interface{})
	}
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return f.approveRaw(sourceRunID, payload)
}

func (f *patchRunRebootFixture) approveRaw(sourceRunID string, payload []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/patching/runs/"+sourceRunID+"/approve", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	routeCtx := chi.NewRouteContext()
	routeCtx.URLParams.Add("id", sourceRunID)
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, routeCtx))
	rec := httptest.NewRecorder()
	f.h.ApproveRun(rec, req)
	return rec
}

func (f *patchRunRebootFixture) approve(t *testing.T, sourceRunID string, body map[string]interface{}) string {
	t.Helper()
	rec := f.approveRequest(t, sourceRunID, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("approve status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		PatchRunID string `json:"patch_run_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.PatchRunID == "" {
		t.Fatalf("approval returned no run ID: %s", rec.Body.String())
	}
	return resp.PatchRunID
}

func (f *patchRunRebootFixture) getRun(t *testing.T, id string) *db.GetPatchRunByIDRow {
	t.Helper()
	run, err := f.runs.GetByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if run == nil {
		t.Fatal("patch run not found")
	}
	return run
}

func (f *patchRunRebootFixture) setPolicyDefault(t *testing.T, value bool) {
	t.Helper()
	if err := f.policies.Update(context.Background(), f.policyID, f.policyName, "", "immediate", nil, nil, nil, &value); err != nil {
		t.Fatal(err)
	}
}

func (f *patchRunRebootFixture) setHostMetadata(t *testing.T, osType string, packageManager, agentVersion *string) {
	t.Helper()
	if _, err := f.d.Exec(context.Background(), "UPDATE hosts SET os_type = $2, package_manager = $3, agent_version = $4 WHERE id = $1", f.hostID, osType, packageManager, agentVersion); err != nil {
		t.Fatal(err)
	}
}

func (f *patchRunRebootFixture) countRuns(t *testing.T) int {
	t.Helper()
	var count int
	if err := f.d.RawQueryRow(context.Background(), "SELECT COUNT(*) FROM patch_runs WHERE host_id = $1", f.hostID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestTriggerPersistsRebootAfterPatch(t *testing.T) {
	tests := []struct {
		name          string
		policyDefault bool
		body          map[string]interface{}
		want          bool
		wantStatus    string
		wantDryRun    bool
	}{
		{
			name: "fresh run inherits enabled policy", policyDefault: true,
			body: map[string]interface{}{"patch_type": "patch_all"}, want: true, wantStatus: "queued",
		},
		{
			name: "fresh run explicit opt out", policyDefault: true,
			body: map[string]interface{}{"patch_type": "patch_all", "reboot_after_patch": false}, want: false, wantStatus: "queued",
		},
		{
			name: "validation inherits enabled policy", policyDefault: true,
			body: map[string]interface{}{"patch_type": "patch_package", "package_name": "curl", "dry_run": true}, want: true, wantStatus: "pending_validation", wantDryRun: true,
		},
		{
			name: "validation explicit opt out", policyDefault: true,
			body: map[string]interface{}{"patch_type": "patch_package", "package_name": "curl", "dry_run": true, "reboot_after_patch": false}, want: false, wantStatus: "pending_validation", wantDryRun: true,
		},
		{
			name: "pending approval inherits enabled policy", policyDefault: true,
			body: map[string]interface{}{"patch_type": "patch_all", "pending_approval": true}, want: true, wantStatus: "pending_approval",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newPatchRunRebootFixture(t, tc.policyDefault)
			runID := f.trigger(t, tc.body)
			run := f.getRun(t, runID)
			if run.RebootAfterPatch != tc.want {
				t.Errorf("reboot_after_patch = %t, want %t", run.RebootAfterPatch, tc.want)
			}
			if run.Status != tc.wantStatus {
				t.Errorf("status = %q, want %q", run.Status, tc.wantStatus)
			}
			if run.DryRun != tc.wantDryRun {
				t.Errorf("dry_run = %t, want %t", run.DryRun, tc.wantDryRun)
			}
		})
	}
}

func TestApproveRunPersistsRebootAfterPatchOverrides(t *testing.T) {
	tests := []struct {
		name          string
		policyDefault bool
		sourceValue   bool
		approvalValue bool
		want          bool
	}{
		{name: "explicit false overrides enabled source", policyDefault: true, sourceValue: true, approvalValue: false, want: false},
		{name: "explicit true overrides disabled source", policyDefault: false, sourceValue: false, approvalValue: true, want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newPatchRunRebootFixture(t, tc.policyDefault)
			sourceID := f.trigger(t, map[string]interface{}{
				"patch_type": "patch_all", "pending_approval": true, "reboot_after_patch": tc.sourceValue,
			})
			executionID := f.approve(t, sourceID, map[string]interface{}{"reboot_after_patch": tc.approvalValue})
			source := f.getRun(t, sourceID)
			if source.RebootAfterPatch != tc.sourceValue || source.Status != "approved" {
				t.Errorf("source run value/status = %t/%q, want %t/approved", source.RebootAfterPatch, source.Status, tc.sourceValue)
			}
			execution := f.getRun(t, executionID)
			if execution.RebootAfterPatch != tc.want {
				t.Errorf("execution reboot_after_patch = %t, want %t", execution.RebootAfterPatch, tc.want)
			}
			if execution.DryRun || execution.Status != "queued" {
				t.Errorf("execution dry_run/status = %t/%q, want false/queued", execution.DryRun, execution.Status)
			}
			if execution.ValidationRunID == nil || *execution.ValidationRunID != sourceID {
				t.Errorf("execution validation_run_id = %v, want %q", execution.ValidationRunID, sourceID)
			}
		})
	}
}

func TestApproveRunRebootAfterPatchSurvivesPolicyEdits(t *testing.T) {
	tests := []struct {
		name           string
		initialDefault bool
		editedDefault  bool
	}{
		{name: "disabling policy after validation preserves enabled source", initialDefault: true, editedDefault: false},
		{name: "enabling policy after validation preserves disabled source", initialDefault: false, editedDefault: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newPatchRunRebootFixture(t, tc.initialDefault)
			sourceID := f.trigger(t, map[string]interface{}{
				"patch_type": "patch_package", "package_name": "curl", "dry_run": true,
			})
			f.setPolicyDefault(t, tc.editedDefault)
			executionID := f.approve(t, sourceID, nil)

			policy, err := f.policies.GetByID(context.Background(), f.policyID)
			if err != nil {
				t.Fatal(err)
			}
			if policy == nil || policy.RebootAfterPatch != tc.editedDefault {
				t.Fatalf("current policy value = %v, want %t", policy, tc.editedDefault)
			}
			source := f.getRun(t, sourceID)
			if source.RebootAfterPatch != tc.initialDefault {
				t.Errorf("source reboot_after_patch = %t, want saved value %t", source.RebootAfterPatch, tc.initialDefault)
			}
			execution := f.getRun(t, executionID)
			if execution.RebootAfterPatch != tc.initialDefault {
				t.Errorf("execution reboot_after_patch = %t, want source value %t", execution.RebootAfterPatch, tc.initialDefault)
			}
		})
	}
}

func TestApproveRunBodyDecoding(t *testing.T) {
	tests := []struct {
		name     string
		payload  string
		wantCode int
		wantRuns int
	}{
		{name: "string instead of boolean", payload: `{"reboot_after_patch":"false"}`, wantCode: http.StatusBadRequest, wantRuns: 1},
		{name: "truncated", payload: `{"reboot_after_patch":fal`, wantCode: http.StatusBadRequest, wantRuns: 1},
		{name: "empty body", payload: "", wantCode: http.StatusOK, wantRuns: 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newPatchRunRebootFixture(t, true)
			sourceID := f.trigger(t, map[string]interface{}{"patch_type": "patch_all", "pending_approval": true})
			rec := f.approveRaw(sourceID, []byte(tc.payload))
			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d, body = %s", rec.Code, tc.wantCode, rec.Body.String())
			}
			if got := f.countRuns(t); got != tc.wantRuns {
				t.Fatalf("runs on host = %d, want %d", got, tc.wantRuns)
			}
		})
	}
}

func TestTriggerAndApproveReturnResolvedRebootAfterPatch(t *testing.T) {
	resolved := func(t *testing.T, rec *httptest.ResponseRecorder) bool {
		t.Helper()
		var resp struct {
			RebootAfterPatch *bool `json:"reboot_after_patch"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusOK || resp.RebootAfterPatch == nil {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		return *resp.RebootAfterPatch
	}
	f := newPatchRunRebootFixture(t, true)
	rec := f.triggerRequest(t, map[string]interface{}{"pending_approval": true})
	if !resolved(t, rec) {
		t.Error("pending approval did not return the inherited policy default")
	}
	var created struct {
		PatchRunID string `json:"patch_run_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if resolved(t, f.approveRequest(t, created.PatchRunID, map[string]interface{}{"reboot_after_patch": false})) {
		t.Error("approval did not return the override")
	}

	pkg, version := "pkg", MinRebootAfterPatchAllLinuxAgentVersion
	freebsd := newPatchRunRebootFixture(t, true)
	freebsd.setHostMetadata(t, "FreeBSD", &pkg, &version)
	if resolved(t, freebsd.triggerRequest(t, nil)) {
		t.Error("an ineligible host must return false for an inherited default")
	}
}

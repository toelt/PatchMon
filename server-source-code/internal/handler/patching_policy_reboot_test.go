package handler

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
)

type policyRebootResponse struct {
	ID               string `json:"id"`
	RebootAfterPatch *bool  `json:"reboot_after_patch"`
}

func newPolicyRebootTestHandler(t *testing.T) (*PatchingHandler, *database.DB) {
	t.Helper()
	d := pgtest.Open(t)
	h := &PatchingHandler{
		patchPolicies: store.NewPatchPoliciesStore(d),
		assignments:   store.NewPatchPolicyAssignmentsStore(d),
		exclusions:    store.NewPatchPolicyExclusionsStore(d),
		log:           slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	return h, d
}

func callPolicyRebootEndpoint(t *testing.T, h *PatchingHandler, method, id, body string, wantStatus int) policyRebootResponse {
	t.Helper()
	path := "/patching/policies"
	if id != "" {
		path += "/" + id
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if id != "" {
		routeCtx := chi.NewRouteContext()
		routeCtx.URLParams.Add("id", id)
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, routeCtx))
	}
	rec := httptest.NewRecorder()
	switch method {
	case http.MethodPost:
		h.CreatePolicy(rec, req)
	case http.MethodPut:
		h.UpdatePolicy(rec, req)
	case http.MethodGet:
		h.GetPolicy(rec, req)
	default:
		t.Fatalf("unsupported method %s", method)
	}
	if rec.Code != wantStatus {
		t.Fatalf("%s %s: status = %d, want %d; body = %s", method, path, rec.Code, wantStatus, rec.Body.String())
	}
	var resp policyRebootResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("%s %s: decode response: %v", method, path, err)
	}
	if resp.RebootAfterPatch == nil {
		t.Fatalf("%s %s: response omitted reboot_after_patch: %s", method, path, rec.Body.String())
	}
	return resp
}

func requirePolicyRebootValue(t *testing.T, resp policyRebootResponse, want bool) {
	t.Helper()
	if resp.RebootAfterPatch == nil || *resp.RebootAfterPatch != want {
		t.Fatalf("reboot_after_patch = %v, want %t", resp.RebootAfterPatch, want)
	}
}

func TestPolicyRebootAfterPatchAPIContract(t *testing.T) {
	h, d := newPolicyRebootTestHandler(t)
	create := func(t *testing.T, body string) policyRebootResponse {
		t.Helper()
		resp := callPolicyRebootEndpoint(t, h, http.MethodPost, "", body, http.StatusCreated)
		t.Cleanup(func() {
			_, _ = d.Exec(context.Background(), "DELETE FROM patch_policies WHERE id = $1", resp.ID)
		})
		return resp
	}
	get := func(t *testing.T, id string) policyRebootResponse {
		t.Helper()
		return callPolicyRebootEndpoint(t, h, http.MethodGet, id, "", http.StatusOK)
	}
	update := func(t *testing.T, id, body string) policyRebootResponse {
		t.Helper()
		return callPolicyRebootEndpoint(t, h, http.MethodPut, id, body, http.StatusOK)
	}

	t.Run("create omitted defaults false", func(t *testing.T) {
		resp := create(t, `{"name":"create omitted","patch_delay_type":"immediate"}`)
		requirePolicyRebootValue(t, resp, false)
		requirePolicyRebootValue(t, get(t, resp.ID), false)
	})

	t.Run("create explicit true", func(t *testing.T) {
		resp := create(t, `{"name":"create true","patch_delay_type":"immediate","reboot_after_patch":true}`)
		requirePolicyRebootValue(t, resp, true)
		requirePolicyRebootValue(t, get(t, resp.ID), true)
	})

	t.Run("update explicit false", func(t *testing.T) {
		created := create(t, `{"name":"update false","patch_delay_type":"immediate","reboot_after_patch":true}`)
		resp := update(t, created.ID, `{"name":"update false","patch_delay_type":"immediate","reboot_after_patch":false}`)
		requirePolicyRebootValue(t, resp, false)
		requirePolicyRebootValue(t, get(t, created.ID), false)
	})

	t.Run("update omitted preserves true", func(t *testing.T) {
		created := create(t, `{"name":"update omitted","patch_delay_type":"immediate","reboot_after_patch":true}`)
		resp := update(t, created.ID, `{"name":"update omitted","patch_delay_type":"immediate"}`)
		requirePolicyRebootValue(t, resp, true)
		requirePolicyRebootValue(t, get(t, created.ID), true)
	})
}

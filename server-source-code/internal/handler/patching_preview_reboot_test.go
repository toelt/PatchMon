package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPreviewRunIncludesRebootDefaultAndEligibility(t *testing.T) {
	f := newPatchRunRebootFixture(t, true)
	preview := func() map[string]interface{} {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/patching/preview-run?host_id="+f.hostID, nil)
		rec := httptest.NewRecorder()
		f.h.PreviewRun(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("preview status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var body map[string]interface{}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body
	}

	body := preview()
	if body["reboot_after_patch"] != true || body["reboot_after_patch_supported"] != true {
		t.Fatalf("supported preview reboot fields = %v/%v, want true/true", body["reboot_after_patch"], body["reboot_after_patch_supported"])
	}
	if body["reboot_after_patch_reason"] != "" {
		t.Fatalf("supported preview reason = %q, want empty", body["reboot_after_patch_reason"])
	}

	f.setHostMetadata(t, "FreeBSD", rebootEligibilityStringPtr("pkg"), rebootEligibilityStringPtr(MinRebootAfterPatchAgentVersion))
	body = preview()
	if body["reboot_after_patch"] != true || body["reboot_after_patch_supported"] != false {
		t.Fatalf("unsupported preview reboot fields = %v/%v, want true/false", body["reboot_after_patch"], body["reboot_after_patch_supported"])
	}
	if !strings.Contains(body["reboot_after_patch_reason"].(string), msgRebootAfterPatchUnsupportedOS) {
		t.Fatalf("unsupported preview reason = %q", body["reboot_after_patch_reason"])
	}
}

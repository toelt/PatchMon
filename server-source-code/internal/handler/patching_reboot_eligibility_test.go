package handler

import (
	"net/http"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

func rebootEligibilityStringPtr(value string) *string { return &value }

func TestRebootAfterPatchEligibilityError(t *testing.T) {
	host := func(osType, packageManager, agentVersion string) *models.Host {
		return &models.Host{OSType: osType, PackageManager: &packageManager, AgentVersion: &agentVersion}
	}
	tests := []struct {
		name      string
		host      *models.Host
		requested bool
		dryRun    bool
		wantError string
	}{
		{name: "explicit false allows unsupported host", host: host("debian", "apt", "2.1.9"), requested: false},
		{name: "dry run allows unsupported host", host: host("debian", "apt", "2.1.9"), requested: true, dryRun: true},
		{name: "Ubuntu APT minimum version", host: host("Ubuntu", "apt", MinRebootAfterPatchAgentVersion), requested: true},
		{name: "Ubuntu version suffix", host: host("Ubuntu 24.04", "apt", MinRebootAfterPatchAgentVersion), requested: true},
		{name: "minimum prerelease", host: host("ubuntu", "apt", MinRebootAfterPatchAgentVersion+"-rc.1"), requested: true},
		{name: "newer agent", host: host("ubuntu", "apt", "2.3.0"), requested: true},
		{name: "Debian rejected", host: host("debian", "apt", MinRebootAfterPatchAgentVersion), requested: true, wantError: "Ubuntu hosts using APT"},
		{name: "Ubuntu derivative rejected", host: host("Pop!_OS", "apt", MinRebootAfterPatchAgentVersion), requested: true, wantError: "Ubuntu hosts using APT"},
		{name: "non APT rejected", host: host("ubuntu", "dnf", MinRebootAfterPatchAgentVersion), requested: true, wantError: "Ubuntu hosts using APT"},
		{name: "missing package manager rejected", host: &models.Host{OSType: "ubuntu", AgentVersion: rebootEligibilityStringPtr(MinRebootAfterPatchAgentVersion)}, requested: true, wantError: "Ubuntu hosts using APT"},
		{name: "old agent rejected", host: host("ubuntu", "apt", "2.1.9"), requested: true, wantError: "v" + MinRebootAfterPatchAgentVersion},
		{name: "missing agent version rejected", host: &models.Host{OSType: "ubuntu", PackageManager: rebootEligibilityStringPtr("apt")}, requested: true, wantError: "v" + MinRebootAfterPatchAgentVersion},
		{name: "empty agent version rejected", host: host("ubuntu", "apt", ""), requested: true, wantError: "v" + MinRebootAfterPatchAgentVersion},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reqErr := rebootAfterPatchEligibilityError(tc.host, tc.requested, tc.dryRun)
			if tc.wantError == "" {
				if reqErr != nil {
					t.Fatalf("unexpected error: %v", reqErr.Body)
				}
				return
			}
			if reqErr == nil {
				t.Fatalf("expected error containing %q", tc.wantError)
			}
			if reqErr.Status != http.StatusBadRequest || !strings.Contains(reqErr.Body["error"].(string), tc.wantError) {
				t.Fatalf("error = %v, want status 400 containing %q", reqErr.Body, tc.wantError)
			}
		})
	}
}

func TestTriggerRejectsUnsupportedOptedInRealRuns(t *testing.T) {
	tests := []struct {
		name           string
		osType         string
		packageManager string
		agentVersion   string
		body           map[string]interface{}
		wantError      string
	}{
		{name: "Debian real run", osType: "debian", packageManager: "apt", agentVersion: MinRebootAfterPatchAgentVersion, body: map[string]interface{}{"patch_type": "patch_all"}, wantError: "Ubuntu hosts using APT"},
		{name: "non APT real run", osType: "ubuntu", packageManager: "dnf", agentVersion: MinRebootAfterPatchAgentVersion, body: map[string]interface{}{"patch_type": "patch_all"}, wantError: "Ubuntu hosts using APT"},
		{name: "old agent real run", osType: "ubuntu", packageManager: "apt", agentVersion: "2.1.9", body: map[string]interface{}{"patch_type": "patch_all"}, wantError: "v" + MinRebootAfterPatchAgentVersion},
		{name: "unsupported pending approval", osType: "debian", packageManager: "apt", agentVersion: MinRebootAfterPatchAgentVersion, body: map[string]interface{}{"patch_type": "patch_all", "pending_approval": true}, wantError: "Ubuntu hosts using APT"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newPatchRunRebootFixture(t, true)
			f.setHostMetadata(t, tc.osType, rebootEligibilityStringPtr(tc.packageManager), rebootEligibilityStringPtr(tc.agentVersion))
			rec := f.triggerRequest(t, tc.body)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), tc.wantError) {
				t.Fatalf("status/body = %d/%s, want 400 containing %q", rec.Code, rec.Body.String(), tc.wantError)
			}
			if count := f.countRuns(t); count != 0 {
				t.Fatalf("created %d runs for rejected trigger, want 0", count)
			}
		})
	}
}

func TestTriggerAllowsExplicitOptOutWithoutRebootSupport(t *testing.T) {
	f := newPatchRunRebootFixture(t, true)
	f.setHostMetadata(t, "debian", rebootEligibilityStringPtr("apt"), rebootEligibilityStringPtr("2.1.9"))
	runID := f.trigger(t, map[string]interface{}{"patch_type": "patch_all", "reboot_after_patch": false})
	run := f.getRun(t, runID)
	if run.RebootAfterPatch || run.Status != "queued" {
		t.Fatalf("run value/status = %t/%q, want false/queued", run.RebootAfterPatch, run.Status)
	}
}

func TestApproveRunRevalidatesEligibilityAfterSafeDryRun(t *testing.T) {
	tests := []struct {
		name         string
		osType       string
		agentVersion string
	}{
		{name: "unsupported OS", osType: "debian", agentVersion: MinRebootAfterPatchAgentVersion},
		{name: "old agent", osType: "ubuntu", agentVersion: "2.1.9"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newPatchRunRebootFixture(t, true)
			f.setHostMetadata(t, tc.osType, rebootEligibilityStringPtr("apt"), rebootEligibilityStringPtr(tc.agentVersion))
			sourceID := f.trigger(t, map[string]interface{}{
				"patch_type": "patch_package", "package_name": "curl", "dry_run": true,
			})
			source := f.getRun(t, sourceID)
			if !source.RebootAfterPatch || !source.DryRun {
				t.Fatalf("safe dry run value/dry_run = %t/%t, want true/true", source.RebootAfterPatch, source.DryRun)
			}

			rec := f.approveRequest(t, sourceID, nil)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("approval status = %d, want 400; body = %s", rec.Code, rec.Body.String())
			}
			if count := f.countRuns(t); count != 1 {
				t.Fatalf("run count after rejected approval = %d, want only source run", count)
			}
			if source = f.getRun(t, sourceID); source.Status != "pending_validation" {
				t.Fatalf("source status = %q, want pending_validation", source.Status)
			}

			executionID := f.approve(t, sourceID, map[string]interface{}{"reboot_after_patch": false})
			execution := f.getRun(t, executionID)
			if execution.RebootAfterPatch {
				t.Fatal("explicit opt-out execution inherited reboot_after_patch=true")
			}
			if count := f.countRuns(t); count != 2 {
				t.Fatalf("run count after opted-out approval = %d, want 2", count)
			}
		})
	}
}

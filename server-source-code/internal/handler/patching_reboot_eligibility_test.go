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
		{name: "Debian", host: host("Debian GNU/Linux", "apt", MinRebootAfterPatchAllLinuxAgentVersion), requested: true},
		{name: "Ubuntu derivative", host: host("Pop!_OS", "apt", MinRebootAfterPatchAllLinuxAgentVersion), requested: true},
		{name: "dnf", host: host("Rocky Linux", "dnf", MinRebootAfterPatchAllLinuxAgentVersion), requested: true},
		{name: "yum", host: host("CentOS Linux", "yum", MinRebootAfterPatchAllLinuxAgentVersion), requested: true},
		{name: "zypper", host: host("openSUSE Leap", "zypper", MinRebootAfterPatchAllLinuxAgentVersion), requested: true},
		{name: "apk", host: host("Alpine Linux", "apk", MinRebootAfterPatchAllLinuxAgentVersion), requested: true},
		{name: "pacman", host: host("Arch Linux", "pacman", MinRebootAfterPatchAllLinuxAgentVersion), requested: true},
		{name: "other Linux prerelease", host: host("Rocky Linux", "dnf", MinRebootAfterPatchAllLinuxAgentVersion+"-rc.1"), requested: true},
		{name: "Debian with an Ubuntu-only agent rejected", host: host("Debian GNU/Linux", "apt", "2.2.2"), requested: true, wantError: "v" + MinRebootAfterPatchAllLinuxAgentVersion},
		{name: "dnf with an Ubuntu-only agent rejected", host: host("Rocky Linux", "dnf", "2.2.2"), requested: true, wantError: "v" + MinRebootAfterPatchAllLinuxAgentVersion},
		{name: "FreeBSD rejected", host: host("FreeBSD", "pkg", MinRebootAfterPatchAllLinuxAgentVersion), requested: true, wantError: msgRebootAfterPatchUnsupportedOS},
		{name: "Windows", host: host("Windows Server 2025", "windows", MinRebootAfterPatchWindowsAgentVersion), requested: true},
		{name: "Windows prerelease", host: host("Windows", "windows", MinRebootAfterPatchWindowsAgentVersion+"-rc.1"), requested: true},
		{name: "Windows without a package manager", host: &models.Host{OSType: "windows", AgentVersion: rebootEligibilityStringPtr(MinRebootAfterPatchWindowsAgentVersion)}, requested: true},
		{name: "Windows with a Linux-only agent rejected", host: host("Windows", "windows", MinRebootAfterPatchAllLinuxAgentVersion), requested: true, wantError: "v" + MinRebootAfterPatchWindowsAgentVersion},
		{name: "missing host rejected", requested: true, wantError: msgRebootAfterPatchUnsupportedOS},
		{name: "missing package manager rejected", host: &models.Host{OSType: "ubuntu", AgentVersion: rebootEligibilityStringPtr(MinRebootAfterPatchAgentVersion)}, requested: true, wantError: msgRebootAfterPatchUnsupportedOS},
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
		{name: "FreeBSD real run", osType: "FreeBSD", packageManager: "pkg", agentVersion: MinRebootAfterPatchAgentVersion, body: map[string]interface{}{"patch_type": "patch_all", "reboot_after_patch": true}, wantError: msgRebootAfterPatchUnsupportedOS},
		{name: "dnf with an Ubuntu-only agent", osType: "Rocky Linux", packageManager: "dnf", agentVersion: "2.2.2", body: map[string]interface{}{"patch_type": "patch_all", "reboot_after_patch": true}, wantError: "v" + MinRebootAfterPatchAllLinuxAgentVersion},
		{name: "old agent real run", osType: "ubuntu", packageManager: "apt", agentVersion: "2.1.9", body: map[string]interface{}{"patch_type": "patch_all", "reboot_after_patch": true}, wantError: "v" + MinRebootAfterPatchAgentVersion},
		{name: "unsupported pending approval", osType: "FreeBSD", packageManager: "pkg", agentVersion: MinRebootAfterPatchAgentVersion, body: map[string]interface{}{"patch_type": "patch_all", "pending_approval": true, "reboot_after_patch": true}, wantError: msgRebootAfterPatchUnsupportedOS},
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

func TestTriggerInheritsPolicyRebootOnlyForEligibleHosts(t *testing.T) {
	tests := []struct {
		name           string
		osType         string
		packageManager string
		agentVersion   string
		body           map[string]interface{}
		wantStatus     string
	}{
		{name: "FreeBSD real run", osType: "FreeBSD", packageManager: "pkg", agentVersion: MinRebootAfterPatchAgentVersion, body: map[string]interface{}{"patch_type": "patch_all"}, wantStatus: "queued"},
		{name: "dnf with an Ubuntu-only agent", osType: "Rocky Linux", packageManager: "dnf", agentVersion: "2.2.2", body: map[string]interface{}{"patch_type": "patch_all"}, wantStatus: "queued"},
		{name: "old agent real run", osType: "ubuntu", packageManager: "apt", agentVersion: "2.1.9", body: map[string]interface{}{"patch_type": "patch_all"}, wantStatus: "queued"},
		{name: "unsupported pending approval", osType: "FreeBSD", packageManager: "pkg", agentVersion: MinRebootAfterPatchAgentVersion, body: map[string]interface{}{"patch_type": "patch_all", "pending_approval": true}, wantStatus: "pending_approval"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newPatchRunRebootFixture(t, true)
			f.setHostMetadata(t, tc.osType, rebootEligibilityStringPtr(tc.packageManager), rebootEligibilityStringPtr(tc.agentVersion))
			runID := f.trigger(t, tc.body)
			run := f.getRun(t, runID)
			if run.RebootAfterPatch || run.Status != tc.wantStatus {
				t.Fatalf("run value/status = %t/%q, want false/%q", run.RebootAfterPatch, run.Status, tc.wantStatus)
			}
		})
	}
}

func TestTriggerInheritsPolicyRebootOnOtherLinuxHosts(t *testing.T) {
	for _, packageManager := range rebootAfterPatchPackageManagers {
		t.Run(packageManager, func(t *testing.T) {
			f := newPatchRunRebootFixture(t, true)
			f.setHostMetadata(t, "Other Linux", rebootEligibilityStringPtr(packageManager), rebootEligibilityStringPtr(MinRebootAfterPatchAllLinuxAgentVersion))
			if run := f.getRun(t, f.trigger(t, map[string]interface{}{"patch_type": "patch_all"})); !run.RebootAfterPatch {
				t.Fatal("the policy default was not applied")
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

func TestApproveRunSkipsInheritedRebootWhenHostCannotHonourIt(t *testing.T) {
	tests := []struct {
		name         string
		osType       string
		manager      string
		agentVersion string
	}{
		{name: "unsupported OS", osType: "FreeBSD", manager: "pkg", agentVersion: MinRebootAfterPatchAgentVersion},
		{name: "old agent", osType: "ubuntu", manager: "apt", agentVersion: "2.1.9"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newPatchRunRebootFixture(t, true)
			f.setHostMetadata(t, tc.osType, rebootEligibilityStringPtr(tc.manager), rebootEligibilityStringPtr(tc.agentVersion))
			sourceID := f.trigger(t, map[string]interface{}{
				"patch_type": "patch_package", "package_name": "curl", "dry_run": true, "reboot_after_patch": true,
			})
			source := f.getRun(t, sourceID)
			if !source.RebootAfterPatch || !source.DryRun {
				t.Fatalf("safe dry run value/dry_run = %t/%t, want true/true", source.RebootAfterPatch, source.DryRun)
			}

			executionID := f.approve(t, sourceID, nil)
			execution := f.getRun(t, executionID)
			if execution.RebootAfterPatch {
				t.Fatal("ineligible approval inherited reboot_after_patch=true")
			}
			if source = f.getRun(t, sourceID); source.Status != "approved" {
				t.Fatalf("source status = %q, want approved", source.Status)
			}
		})
	}
}

func TestApproveRunRejectsExplicitRebootWhenHostCannotHonourIt(t *testing.T) {
	f := newPatchRunRebootFixture(t, false)
	f.setHostMetadata(t, "FreeBSD", rebootEligibilityStringPtr("pkg"), rebootEligibilityStringPtr(MinRebootAfterPatchAgentVersion))
	sourceID := f.trigger(t, map[string]interface{}{
		"patch_type": "patch_package", "package_name": "curl", "dry_run": true,
	})
	rec := f.approveRequest(t, sourceID, map[string]interface{}{"reboot_after_patch": true})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), msgRebootAfterPatchUnsupportedOS) {
		t.Fatalf("status/body = %d/%s, want 400 containing the unsupported OS error", rec.Code, rec.Body.String())
	}
	if count := f.countRuns(t); count != 1 {
		t.Fatalf("run count after rejected approval = %d, want only source run", count)
	}
}

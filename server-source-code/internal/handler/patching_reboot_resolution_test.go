package handler

import (
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

func rebootResolutionBoolPtr(value bool) *bool { return &value }

func rebootResolutionHost(osType, packageManager, agentVersion string) *models.Host {
	return &models.Host{OSType: osType, PackageManager: &packageManager, AgentVersion: &agentVersion}
}

func TestResolveTriggerRebootAfterPatch(t *testing.T) {
	ubuntu := rebootResolutionHost("ubuntu", "apt", MinRebootAfterPatchAgentVersion)
	freebsd := rebootResolutionHost("FreeBSD", "pkg", MinRebootAfterPatchAgentVersion)
	enabled := &db.PatchPolicy{RebootAfterPatch: true}
	disabled := &db.PatchPolicy{RebootAfterPatch: false}
	tests := []struct {
		name     string
		override *bool
		policy   *db.PatchPolicy
		host     *models.Host
		want     bool
	}{
		{name: "omitted without policy defaults false", host: ubuntu, want: false},
		{name: "omitted inherits disabled policy", policy: disabled, host: ubuntu, want: false},
		{name: "omitted inherits enabled policy on Ubuntu", policy: enabled, host: ubuntu, want: true},
		{name: "omitted skips enabled policy on ineligible host", policy: enabled, host: freebsd, want: false},
		{name: "explicit true wins without policy", override: rebootResolutionBoolPtr(true), host: ubuntu, want: true},
		{name: "explicit true on ineligible host is still explicit", override: rebootResolutionBoolPtr(true), policy: disabled, host: freebsd, want: true},
		{name: "explicit true overrides disabled policy", override: rebootResolutionBoolPtr(true), policy: disabled, host: ubuntu, want: true},
		{name: "explicit false overrides enabled policy", override: rebootResolutionBoolPtr(false), policy: enabled, host: ubuntu, want: false},
		{name: "explicit false wins without policy", override: rebootResolutionBoolPtr(false), host: ubuntu, want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveTriggerRebootAfterPatch(tc.override, tc.policy, tc.host); got != tc.want {
				t.Fatalf("resolveTriggerRebootAfterPatch() = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestResolveApprovalRebootAfterPatch(t *testing.T) {
	ubuntu := rebootResolutionHost("ubuntu", "apt", MinRebootAfterPatchAgentVersion)
	freebsd := rebootResolutionHost("FreeBSD", "pkg", MinRebootAfterPatchAgentVersion)
	tests := []struct {
		name      string
		override  *bool
		sourceRun *db.GetPatchRunByIDRow
		host      *models.Host
		want      bool
	}{
		{name: "omitted without source defaults false", host: ubuntu, want: false},
		{name: "omitted copies disabled source", sourceRun: &db.GetPatchRunByIDRow{RebootAfterPatch: false}, host: ubuntu, want: false},
		{name: "omitted copies enabled source on Ubuntu", sourceRun: &db.GetPatchRunByIDRow{RebootAfterPatch: true}, host: ubuntu, want: true},
		{name: "omitted skips enabled source on ineligible host", sourceRun: &db.GetPatchRunByIDRow{RebootAfterPatch: true}, host: freebsd, want: false},
		{name: "explicit true wins without source", override: rebootResolutionBoolPtr(true), host: ubuntu, want: true},
		{name: "explicit true on ineligible host is still explicit", override: rebootResolutionBoolPtr(true), sourceRun: &db.GetPatchRunByIDRow{RebootAfterPatch: false}, host: freebsd, want: true},
		{name: "explicit true overrides disabled source", override: rebootResolutionBoolPtr(true), sourceRun: &db.GetPatchRunByIDRow{RebootAfterPatch: false}, host: ubuntu, want: true},
		{name: "explicit false overrides enabled source", override: rebootResolutionBoolPtr(false), sourceRun: &db.GetPatchRunByIDRow{RebootAfterPatch: true}, host: ubuntu, want: false},
		{name: "explicit false wins without source", override: rebootResolutionBoolPtr(false), host: ubuntu, want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveApprovalRebootAfterPatch(tc.override, tc.sourceRun, tc.host); got != tc.want {
				t.Fatalf("resolveApprovalRebootAfterPatch() = %t, want %t", got, tc.want)
			}
		})
	}
}

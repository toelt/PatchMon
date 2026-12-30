package handler

import (
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

func rebootResolutionBoolPtr(value bool) *bool { return &value }

func TestResolveTriggerRebootAfterPatch(t *testing.T) {
	tests := []struct {
		name     string
		override *bool
		policy   *db.PatchPolicy
		want     bool
	}{
		{name: "omitted without policy defaults false", want: false},
		{name: "omitted inherits disabled policy", policy: &db.PatchPolicy{RebootAfterPatch: false}, want: false},
		{name: "omitted inherits enabled policy", policy: &db.PatchPolicy{RebootAfterPatch: true}, want: true},
		{name: "explicit true wins without policy", override: rebootResolutionBoolPtr(true), want: true},
		{name: "explicit true overrides disabled policy", override: rebootResolutionBoolPtr(true), policy: &db.PatchPolicy{RebootAfterPatch: false}, want: true},
		{name: "explicit false overrides enabled policy", override: rebootResolutionBoolPtr(false), policy: &db.PatchPolicy{RebootAfterPatch: true}, want: false},
		{name: "explicit false wins without policy", override: rebootResolutionBoolPtr(false), want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveTriggerRebootAfterPatch(tc.override, tc.policy); got != tc.want {
				t.Fatalf("resolveTriggerRebootAfterPatch() = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestResolveApprovalRebootAfterPatch(t *testing.T) {
	tests := []struct {
		name      string
		override  *bool
		sourceRun *db.GetPatchRunByIDRow
		want      bool
	}{
		{name: "omitted without source defaults false", want: false},
		{name: "omitted copies disabled source", sourceRun: &db.GetPatchRunByIDRow{RebootAfterPatch: false}, want: false},
		{name: "omitted copies enabled source", sourceRun: &db.GetPatchRunByIDRow{RebootAfterPatch: true}, want: true},
		{name: "explicit true wins without source", override: rebootResolutionBoolPtr(true), want: true},
		{name: "explicit true overrides disabled source", override: rebootResolutionBoolPtr(true), sourceRun: &db.GetPatchRunByIDRow{RebootAfterPatch: false}, want: true},
		{name: "explicit false overrides enabled source", override: rebootResolutionBoolPtr(false), sourceRun: &db.GetPatchRunByIDRow{RebootAfterPatch: true}, want: false},
		{name: "explicit false wins without source", override: rebootResolutionBoolPtr(false), want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveApprovalRebootAfterPatch(tc.override, tc.sourceRun); got != tc.want {
				t.Fatalf("resolveApprovalRebootAfterPatch() = %t, want %t", got, tc.want)
			}
		})
	}
}

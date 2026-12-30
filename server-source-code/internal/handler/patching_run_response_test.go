package handler

import (
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

func TestPatchRunResponseSeparatesRebootChoiceFromRequirement(t *testing.T) {
	required := true
	row := &db.GetPatchRunByIDRow{
		RebootAfterPatch: false,
		RebootRequired:   &required,
	}
	response := patchRunToResponse(row)
	if response["reboot_after_patch"] != false {
		t.Errorf("reboot_after_patch = %v, want false", response["reboot_after_patch"])
	}
	gotRequired, ok := response["reboot_required"].(*bool)
	if !ok || gotRequired == nil || !*gotRequired {
		t.Errorf("reboot_required = %v, want true", response["reboot_required"])
	}
}

func TestPatchRunListResponsesIncludeSavedRebootChoice(t *testing.T) {
	recent := patchRunsToResponse([]db.ListRecentPatchRunsRow{{RebootAfterPatch: true}})
	if recent[0]["reboot_after_patch"] != true {
		t.Errorf("recent reboot_after_patch = %v, want true", recent[0]["reboot_after_patch"])
	}
	active := patchRunsActiveToResponse([]db.ListActivePatchRunsRow{{RebootAfterPatch: true}})
	if active[0]["reboot_after_patch"] != true {
		t.Errorf("active reboot_after_patch = %v, want true", active[0]["reboot_after_patch"])
	}
	list := patchRunsListToResponse([]db.ListPatchRunsRow{{RebootAfterPatch: true}})
	if list[0]["reboot_after_patch"] != true {
		t.Errorf("list reboot_after_patch = %v, want true", list[0]["reboot_after_patch"])
	}
}

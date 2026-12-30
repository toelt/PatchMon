package handler

import (
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

// MinRebootAfterPatchAgentVersion is the oldest agent that understands the
// reboot_after_patch dispatch field and can safely execute the request.
const MinRebootAfterPatchAgentVersion = "2.2.0"

// Allow pre-release builds of the minimum version, matching the other agent gates.
const minRebootAfterPatchAgentFloor = MinRebootAfterPatchAgentVersion + "-0"

// rebootAfterPatchEligibilityError rejects opted-in real runs before any run is
// created or dispatched. Explicit opt-out and dry runs never require reboot support.
func rebootAfterPatchEligibilityError(host *models.Host, requested, dryRun bool) *runRequestError {
	if !requested || dryRun {
		return nil
	}
	if !isUbuntuAPTHost(host) {
		return badRunRequest("Reboot after patching is only supported on Ubuntu hosts using APT")
	}
	version := ""
	if host.AgentVersion != nil {
		version = *host.AgentVersion
	}
	if version == "" || util.CompareVersions(version, minRebootAfterPatchAgentFloor) < 0 {
		return badRunRequest("Update the PatchMon agent on this host to v" + MinRebootAfterPatchAgentVersion + " or later to reboot after patching")
	}
	return nil
}

func isUbuntuAPTHost(host *models.Host) bool {
	if host == nil || host.PackageManager == nil {
		return false
	}
	osType := strings.ToLower(strings.TrimSpace(host.OSType))
	isUbuntu := osType == "ubuntu" || strings.HasPrefix(osType, "ubuntu ")
	return isUbuntu && strings.EqualFold(strings.TrimSpace(*host.PackageManager), "apt")
}

package handler

import (
	"slices"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

// MinRebootAfterPatchAgentVersion is the oldest agent that understands the
// reboot_after_patch dispatch field and can safely execute the request.
const MinRebootAfterPatchAgentVersion = "2.2.0"

const MinRebootAfterPatchAllLinuxAgentVersion = "2.3.0"

// Allow pre-release builds of the minimum version, matching the other agent gates.
const preReleaseFloorSuffix = "-0"

const msgRebootAfterPatchUnsupportedOS = "Reboot after patching is not supported on this operating system"

var rebootAfterPatchPackageManagers = []string{"apt", "dnf", "yum", "zypper", "apk", "pacman"}

// hostSupportsRebootAfterPatch reports whether a real run may request a reboot.
func hostSupportsRebootAfterPatch(host *models.Host) bool {
	return rebootAfterPatchEligibilityError(host, true, false) == nil
}

// rebootAfterPatchEligibilityError rejects an explicit reboot request on a real
// run when the host cannot honour it. Inherited policy defaults are resolved
// to false for those hosts instead of returning this error.
func rebootAfterPatchEligibilityError(host *models.Host, requested, dryRun bool) *runRequestError {
	if !requested || dryRun {
		return nil
	}
	packageManager := hostPackageManager(host)
	if !slices.Contains(rebootAfterPatchPackageManagers, packageManager) {
		return badRunRequest(msgRebootAfterPatchUnsupportedOS)
	}
	minVersion := MinRebootAfterPatchAllLinuxAgentVersion
	if packageManager == "apt" && isUbuntu(host.OSType) {
		minVersion = MinRebootAfterPatchAgentVersion
	}
	version := ""
	if host.AgentVersion != nil {
		version = *host.AgentVersion
	}
	if version == "" || util.CompareVersions(version, minVersion+preReleaseFloorSuffix) < 0 {
		return badRunRequest("Update the PatchMon agent on this host to v" + minVersion + " or later to reboot after patching")
	}
	return nil
}

func hostPackageManager(host *models.Host) string {
	if host == nil || host.PackageManager == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(*host.PackageManager))
}

func isUbuntu(osType string) bool {
	osType = strings.ToLower(strings.TrimSpace(osType))
	return osType == "ubuntu" || strings.HasPrefix(osType, "ubuntu ")
}

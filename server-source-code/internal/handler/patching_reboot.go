package handler

import (
	"slices"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

// MinRebootAfterPatchAgentVersion is the oldest agent that understands the
// reboot_after_patch dispatch field and can safely execute the request.
const MinRebootAfterPatchAgentVersion = "2.2.0"

const MinRebootAfterPatchAllLinuxAgentVersion = "2.3.0"

const MinRebootAfterPatchWindowsAgentVersion = "2.4.0"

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
	minVersion := minRebootAfterPatchAgentVersion(host)
	if minVersion == "" {
		return badRunRequest(msgRebootAfterPatchUnsupportedOS)
	}
	if !agentVersionAtLeast(host, minVersion) {
		return badRunRequest("Update the PatchMon agent on this host to v" + minVersion + " or later to reboot after patching")
	}
	return nil
}

func minRebootAfterPatchAgentVersion(host *models.Host) string {
	packageManager := hostPackageManager(host)
	switch {
	case host != nil && store.IsWindowsOSType(host.OSType):
		return MinRebootAfterPatchWindowsAgentVersion
	case !slices.Contains(rebootAfterPatchPackageManagers, packageManager):
		return ""
	case packageManager == "apt" && isUbuntu(host.OSType):
		return MinRebootAfterPatchAgentVersion
	}
	return MinRebootAfterPatchAllLinuxAgentVersion
}

func agentVersionAtLeast(host *models.Host, minVersion string) bool {
	return host.AgentVersion != nil && *host.AgentVersion != "" &&
		util.CompareVersions(*host.AgentVersion, minVersion+preReleaseFloorSuffix) >= 0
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

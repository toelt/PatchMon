# PatchMon - reboot after patching fork

A fork of [PatchMon](https://github.com/PatchMon/PatchMon), a Linux patch and server management platform by the PatchMon team.

The fork is based on upstream commit `256ef52e` (2026-11-09). The upstream images and install scripts do not include the changes listed
here. Version numbers from 2.2.0 onwards are the fork's own.

## What was added

### Reboot after patching

- An opt-in reboot after every successful real patch run, set as a patch policy default or chosen per host in the patch wizard. Dry
  runs, failed runs and stopped runs never reboot.
- Works on Linux hosts patched with `apt`, `dnf`, `yum`, `zypper`, `apk` or `pacman`, with systemd or OpenRC, and on Windows hosts.
- Needs agent 2.2.0 or later on Ubuntu, 2.3.0 or later on other Linux distributions and 2.4.0 or later on Windows.
- On Windows, logged-in users get a 60-second warning before the restart.
- The agent waits for the package manager to finish before it reboots. After five minutes of waiting, a host that needs the restart
  raises **Reboot Required**.
- A reboot waits for other patch runs on the host, and is cancelled if one of them fails or is stopped. New runs are refused once the
  reboot is decided.
- A failing reboot command is tried three times.
- Available in the UI and the API.

> **Upgrading to 2.3.0:** a policy with **Reboot after patching** enabled used to skip the reboot on hosts other than Ubuntu. Those
> hosts do reboot once their agent is 2.3.0 or later.
>
> **Upgrading to 2.4.0:** the same applies to Windows hosts once their agent is 2.4.0 or later.

Details are in the [Admin Guide](docs/patchmon-admin-guide.md), section "Reboot after patching".

### Reboot button

- A **Reboot** button on the host page reboots one Linux or Windows host without a patch run. It needs agent 2.4.0 or later and the
  permission to manage patching.
- It is refused, with the reason, while a patch run or the package manager is active.
- Who rebooted which host is written to the `audit_logs` table and the server log. There is no page for it.

### Alerts and reboot detection

- `host_down` is raised only after a host has been down for the alert delay, 120 seconds by default, so a normal reboot raises no alert.
- Hosts that need a restart after a patch run without a reboot raise **Reboot Required**.
- Reboot detection on RPM systems no longer treats every `needs-restarting` error as "reboot needed", and falls back to
  `dnf needs-restarting` when the command is missing.

### Maintenance

- Updated `golang.org/x/net` and `golang.org/x/crypto` for CVE-2026-97044, CVE-2026-97047 and GO-2026-5932.
- Moved the frontend to `react-router-dom` 7.

## Tested on

A patch run followed by a real reboot, on virtual machines:

| Distribution | Package manager |
|---|---|
| Ubuntu 22.04, 24.04, 26.04 | `apt` |
| Debian 13 | `apt` |
| Rocky Linux 9 | `dnf` |
| openSUSE Leap 16.0 | `zypper` |
| Alpine 3.25 | `apk` |
| Arch Linux | `pacman` |
| Windows Server 2025 | Windows Update, `winget` |

The reboot button has rebooted hosts on all of these systems. It was refused as intended while the package manager was busy, and on
Windows also during a patch run.

Not tested on a real host:

- `yum` (RHEL 7, CentOS 7): only in a container, without a reboot.
- Reboot after patching on Windows while another installer or Windows' own automatic updates are running.

## Known limitations

- FreeBSD hosts cannot reboot after patching or with the reboot button.
- On Windows, an installer started in the last moment before the reboot is not blocked.
- PatchMon has no recurring schedule: someone still starts each patch run. A policy only decides when that run fires.
- A **Reboot Required** alert stays open after the host has rebooted.
- The reboot is lost if the agent restarts while waiting for the package manager, and is skipped if the server does not confirm the
  completed run.
- `pacman` started in the last moment before a reboot is not blocked. A `db.lck` left by a crash holds the reboot until it is removed.
- `dnf` or `zypper` started just before a reboot can fail with a lock error.

## Planned

- Patching several hosts selected in the host list.

## Building

```bash
./docker/build.sh --version 2.4.2 --tag 2.4.2
```

The build needs Docker, Go, Node.js, npm and make. The Dockerfile base image comes from `dhi.io`, which needs a Docker Hub account.
Agents update themselves only when the server carries a higher version, so raise the version when the agent code changes.

For installing and running PatchMon in general, see the guides in [docs](docs/) and the [upstream documentation](https://patchmon.net/docs).

## Licence and credits

PatchMon is developed by the PatchMon team and licensed under the [GNU AGPL v3](LICENSE). This fork keeps the same licence.

The fork's changes were developed with AI assistance. [AI-DECLARATION.md](AI-DECLARATION.md) is the upstream project's declaration.

Problems with the changes listed here are ours: please do not report them to the upstream project.

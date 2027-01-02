import { useMutation, useQuery } from "@tanstack/react-query";
import { Power } from "lucide-react";
import { useAuth } from "../../contexts/AuthContext";
import { useConfirm } from "../../contexts/ConfirmContext";
import { useToast } from "../../contexts/ToastContext";
import { hostIsWindows } from "../../utils/hostPlatform";
import { patchingAPI } from "../../utils/patchingApi";

const RESULT_TOAST_MS = 15000;

const rebootUnavailableReason = ({ connected, preview, failed }) => {
	if (!connected) return "Agent must be connected to reboot";
	if (failed) return "Could not check whether this host can be rebooted";
	if (!preview) return "Checking whether this host can be rebooted";
	if (preview.reboot_now_supported) return "";
	return (
		preview.reboot_now_reason || "This host cannot be rebooted from PatchMon"
	);
};

const RebootHostButton = ({ host, connected }) => {
	const { canManagePatching, hasModule } = useAuth();
	const confirm = useConfirm();
	const toast = useToast();
	const allowed = canManagePatching() && hasModule("patching");

	const { data: preview, isError } = useQuery({
		queryKey: ["patching-preview-run", host.id, host.agent_version],
		queryFn: () => patchingAPI.getPreviewRun(host.id),
		staleTime: 30 * 1000,
		enabled: allowed && connected,
	});

	const name = host.friendly_name || host.hostname || host.id;
	const rebootMutation = useMutation({
		mutationFn: () => patchingAPI.rebootHost(host.id),
		onSuccess: (result) => {
			const text = `${name}: ${result.message}`;
			if (result.status === "started") {
				toast.success(text, RESULT_TOAST_MS);
			} else {
				toast.warning(text, RESULT_TOAST_MS);
			}
		},
		onError: (err) => {
			const reason = err.response?.data?.error;
			if (reason) {
				toast.error(`${name}: ${reason}`, RESULT_TOAST_MS);
			} else {
				toast.warning(
					`${name}: no answer from the PatchMon server. The host may still reboot.`,
					RESULT_TOAST_MS,
				);
			}
		},
	});

	if (!allowed) return null;

	const unavailable = rebootUnavailableReason({
		connected,
		preview,
		failed: isError,
	});

	const handleClick = async () => {
		const confirmed = await confirm({
			title: "Reboot host",
			subtitle: name,
			message: `Reboot ${name} now? Everything running on it is interrupted. If a patch run or the package manager is active, the reboot is refused.`,
			warning: hostIsWindows(host)
				? "Logged-in users get a 60-second warning, then open applications are closed and unsaved work is lost."
				: undefined,
			confirmLabel: "Reboot",
		});
		if (confirmed) rebootMutation.mutate();
	};

	return (
		<button
			type="button"
			onClick={handleClick}
			disabled={Boolean(unavailable) || rebootMutation.isPending}
			className="btn-outline flex items-center gap-2 text-sm whitespace-nowrap"
			title={unavailable || "Reboot this host now"}
		>
			<Power
				className={`h-4 w-4 ${rebootMutation.isPending ? "animate-pulse" : ""}`}
			/>
			{rebootMutation.isPending ? "Rebooting..." : "Reboot"}
		</button>
	);
};

export default RebootHostButton;

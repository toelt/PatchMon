import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import RebootHostButton from "../../components/host/RebootHostButton";
import { ConfirmProvider } from "../../contexts/ConfirmContext";
import { patchingAPI } from "../../utils/patchingApi";

const toast = { success: vi.fn(), warning: vi.fn(), error: vi.fn() };
const auth = { canManagePatching: vi.fn(), hasModule: vi.fn() };

vi.mock("../../contexts/ToastContext", () => ({ useToast: () => toast }));
vi.mock("../../contexts/AuthContext", () => ({ useAuth: () => auth }));
vi.mock("../../utils/patchingApi", () => ({
	patchingAPI: { getPreviewRun: vi.fn(), rebootHost: vi.fn() },
}));

const linuxHost = {
	id: "host-1",
	friendly_name: "web-01",
	os_type: "rocky",
	agent_version: "2.4.0",
};
const windowsHost = { ...linuxHost, os_type: "Windows Server 2025" };

const renderButton = ({ host = linuxHost, connected = true } = {}) =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>
				<ConfirmProvider>
					<RebootHostButton host={host} connected={connected} />
				</ConfirmProvider>
			</MemoryRouter>
		</QueryClientProvider>,
	);

const openDialog = async () => {
	const button = screen.getByRole("button", { name: "Reboot" });
	await waitFor(() => expect(button).toBeEnabled());
	fireEvent.click(button);
	return screen.findByRole("dialog");
};

const confirmReboot = async () => {
	await openDialog();
	const buttons = screen.getAllByRole("button", { name: "Reboot" });
	fireEvent.click(buttons[buttons.length - 1]);
};

describe("RebootHostButton", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		auth.canManagePatching.mockReturnValue(true);
		auth.hasModule.mockReturnValue(true);
		patchingAPI.getPreviewRun.mockResolvedValue({ reboot_now_supported: true });
		patchingAPI.rebootHost.mockResolvedValue({
			status: "started",
			message: "The host is rebooting",
		});
	});

	it("is hidden from users who cannot patch", () => {
		auth.canManagePatching.mockReturnValue(false);
		renderButton();
		expect(screen.queryByRole("button")).not.toBeInTheDocument();
		expect(patchingAPI.getPreviewRun).not.toHaveBeenCalled();
	});

	it("is disabled while the agent is not connected", () => {
		renderButton({ connected: false });
		const button = screen.getByRole("button", { name: "Reboot" });
		expect(button).toBeDisabled();
		expect(button).toHaveAttribute(
			"title",
			"Agent must be connected to reboot",
		);
	});

	it("is disabled with the server's reason on an unsupported host", async () => {
		patchingAPI.getPreviewRun.mockResolvedValue({
			reboot_now_supported: false,
			reboot_now_reason: "Update the PatchMon agent",
		});
		renderButton();
		const button = screen.getByRole("button", { name: "Reboot" });
		await waitFor(() =>
			expect(button).toHaveAttribute("title", "Update the PatchMon agent"),
		);
		expect(button).toBeDisabled();
	});

	it("stays disabled when the check fails", async () => {
		patchingAPI.getPreviewRun.mockRejectedValue(new Error("offline"));
		renderButton();
		const button = screen.getByRole("button", { name: "Reboot" });
		await waitFor(() =>
			expect(button).toHaveAttribute(
				"title",
				"Could not check whether this host can be rebooted",
			),
		);
		expect(button).toBeDisabled();
	});

	it("names the host and does nothing when cancelled", async () => {
		renderButton();
		const dialog = await openDialog();
		expect(dialog).toHaveTextContent("Reboot web-01 now?");
		expect(dialog).not.toHaveTextContent("60-second warning");
		fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
		await waitFor(() =>
			expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
		);
		expect(patchingAPI.rebootHost).not.toHaveBeenCalled();
	});

	it("warns about open applications on Windows", async () => {
		renderButton({ host: windowsHost });
		expect(await openDialog()).toHaveTextContent(
			/60-second warning, then open applications are closed/,
		);
	});

	it("reports a started reboot", async () => {
		renderButton();
		await confirmReboot();
		await waitFor(() =>
			expect(toast.success).toHaveBeenCalledWith(
				"web-01: The host is rebooting",
				expect.any(Number),
			),
		);
		expect(patchingAPI.rebootHost).toHaveBeenCalledWith("host-1");
	});

	it("does not call an unanswered request a success", async () => {
		patchingAPI.rebootHost.mockResolvedValue({
			status: "unknown",
			message: "The host may still reboot.",
		});
		renderButton();
		await confirmReboot();
		await waitFor(() =>
			expect(toast.warning).toHaveBeenCalledWith(
				"web-01: The host may still reboot.",
				expect.any(Number),
			),
		);
		expect(toast.success).not.toHaveBeenCalled();
	});

	it("shows why the reboot was refused", async () => {
		patchingAPI.rebootHost.mockRejectedValue({
			response: { data: { error: "A patch run is active" } },
		});
		renderButton();
		await confirmReboot();
		await waitFor(() =>
			expect(toast.error).toHaveBeenCalledWith(
				"web-01: A patch run is active",
				expect.any(Number),
			),
		);
	});

	it("says the host may still reboot when the server does not answer", async () => {
		patchingAPI.rebootHost.mockRejectedValue(new Error("timeout"));
		renderButton();
		await confirmReboot();
		await waitFor(() =>
			expect(toast.warning).toHaveBeenCalledWith(
				expect.stringContaining("may still reboot"),
				expect.any(Number),
			),
		);
	});
});

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import {
	approvalRebootOpts,
	RebootChoiceSummary,
} from "../../pages/patching/RunDetail";

vi.mock("react-router-dom", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		useParams: () => ({ id: "run-1" }),
		useNavigate: () => vi.fn(),
		Link: ({ children, to }) => <a href={to}>{children}</a>,
	};
});

vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));

vi.mock("../../utils/patchingApi", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		patchingAPI: {
			...actual.patchingAPI,
			getRunById: vi.fn(),
			getPreviewRun: vi.fn(),
			approveRun: vi.fn(),
			retryValidation: vi.fn(),
			stopRun: vi.fn(),
		},
		buildRunStreamURL: () => "ws://localhost/stream",
	};
});

import RunDetail from "../../pages/patching/RunDetail";
import { patchingAPI } from "../../utils/patchingApi";

describe("RebootChoiceSummary", () => {
	it("shows an enabled request without claiming completion", () => {
		const { rerender } = render(
			<RebootChoiceSummary
				run={{
					reboot_after_patch: true,
					dry_run: false,
					reboot_required: false,
				}}
			/>,
		);
		expect(screen.getByText("Enabled", { exact: true })).toBeInTheDocument();
		expect(
			screen.getByText(/Request only; completion is not confirmed/),
		).toBeInTheDocument();

		// reboot_required is independent and must not rewrite the saved choice.
		rerender(
			<RebootChoiceSummary
				run={{
					reboot_after_patch: true,
					dry_run: false,
					reboot_required: true,
				}}
			/>,
		);
		expect(screen.getByText("Enabled", { exact: true })).toBeInTheDocument();
		expect(
			screen.getByText(/Request only; completion is not confirmed/),
		).toBeInTheDocument();
	});

	it("keeps a disabled choice independent from reboot_required", () => {
		render(
			<RebootChoiceSummary
				run={{
					reboot_after_patch: false,
					dry_run: false,
					reboot_required: true,
				}}
			/>,
		);
		expect(screen.getByText("Disabled", { exact: true })).toBeInTheDocument();
		expect(
			screen.getByText(/No automatic reboot was requested/),
		).toBeInTheDocument();
	});

	it("never claims a dry run will reboot", () => {
		render(
			<RebootChoiceSummary
				run={{
					reboot_after_patch: true,
					dry_run: true,
					reboot_required: false,
				}}
			/>,
		);
		expect(screen.getByText("Enabled", { exact: true })).toBeInTheDocument();
		expect(screen.getByText(/Dry runs never reboot/)).toBeInTheDocument();
		expect(screen.queryByText(/Request only/)).not.toBeInTheDocument();
	});

	it("labels missing legacy data as not recorded", () => {
		render(<RebootChoiceSummary run={{ dry_run: false }} />);
		expect(
			screen.getByText("Not recorded", { exact: true }),
		).toBeInTheDocument();
		expect(
			screen.getByText(/No reboot choice was recorded/),
		).toBeInTheDocument();
	});
});

describe("approvalRebootOpts", () => {
	it("omits the field when reboot was not requested", () => {
		expect(approvalRebootOpts({ reboot_after_patch: false }, {})).toEqual({});
		expect(
			approvalRebootOpts(
				{ reboot_after_patch: true },
				{ reboot_after_patch_supported: true },
			),
		).toEqual({});
	});

	it("opts out when the host cannot honour the saved reboot choice", () => {
		expect(
			approvalRebootOpts(
				{ reboot_after_patch: true },
				{ reboot_after_patch_supported: false },
			),
		).toEqual({ reboot_after_patch: false });
	});

	it("leaves the server authoritative when preview is missing", () => {
		expect(approvalRebootOpts({ reboot_after_patch: true })).toEqual({});
		expect(approvalRebootOpts({ reboot_after_patch: true }, null)).toEqual({});
	});
});

const pendingRun = {
	id: "run-1",
	host_id: "host-1",
	status: "pending_approval",
	reboot_after_patch: true,
	dry_run: false,
	hosts: { friendly_name: "alpha", hostname: "alpha.local" },
};

const renderRunDetail = () => {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	return render(
		<QueryClientProvider client={queryClient}>
			<RunDetail />
		</QueryClientProvider>,
	);
};

describe("Run Detail approve reboot override", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		patchingAPI.getRunById.mockResolvedValue(pendingRun);
		patchingAPI.approveRun.mockResolvedValue({
			patch_run_id: "exec-1",
			run_at: new Date(Date.now() + 60_000).toISOString(),
		});
	});

	it("sends reboot_after_patch false for an unsupported host", async () => {
		patchingAPI.getPreviewRun.mockResolvedValue({
			reboot_after_patch_supported: false,
		});
		renderRunDetail();
		fireEvent.click(
			await screen.findByRole("button", { name: "Approve & Patch" }),
		);
		await waitFor(() => expect(patchingAPI.approveRun).toHaveBeenCalled());
		expect(patchingAPI.getPreviewRun).toHaveBeenCalledWith("host-1");
		expect(patchingAPI.approveRun).toHaveBeenCalledWith("run-1", {
			reboot_after_patch: false,
		});
	});

	it("inherits the saved choice for an eligible Ubuntu host", async () => {
		patchingAPI.getPreviewRun.mockResolvedValue({
			reboot_after_patch_supported: true,
		});
		renderRunDetail();
		fireEvent.click(
			await screen.findByRole("button", { name: "Approve & Patch" }),
		);
		await waitFor(() => expect(patchingAPI.approveRun).toHaveBeenCalled());
		expect(patchingAPI.approveRun).toHaveBeenCalledWith("run-1", {});
	});
});

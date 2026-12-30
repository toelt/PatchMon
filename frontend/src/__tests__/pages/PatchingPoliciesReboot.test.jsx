import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const { getPolicies, createPolicy, updatePolicy } = vi.hoisted(() => ({
	getPolicies: vi.fn(),
	createPolicy: vi.fn(),
	updatePolicy: vi.fn(),
}));

vi.mock("../../utils/patchingApi", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		patchingAPI: {
			...actual.patchingAPI,
			getPolicies,
			createPolicy,
			updatePolicy,
		},
	};
});

vi.mock("../../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		adminHostsAPI: {
			...actual.adminHostsAPI,
			list: vi.fn(() => Promise.resolve({ data: { data: [] } })),
		},
		hostGroupsAPI: {
			...actual.hostGroupsAPI,
			list: vi.fn(() => Promise.resolve({ data: [] })),
		},
	};
});

vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));

vi.mock("../../contexts/ConfirmContext", () => ({
	useConfirm: () => vi.fn(),
}));

vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: { timezone: "UTC" } }),
}));

import { PoliciesTab } from "../../pages/Patching";

const policy = (id, name, reboot) => ({
	id,
	name,
	description: "",
	patch_delay_type: "immediate",
	reboot_after_patch: reboot,
	_count: { assignments: 0, exclusions: 0 },
});

const renderPolicies = (policies) => {
	getPolicies.mockResolvedValue(policies);
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
	});
	return render(
		<QueryClientProvider client={queryClient}>
			<PoliciesTab />
		</QueryClientProvider>,
	);
};

const openCreate = () => {
	fireEvent.click(screen.getByRole("button", { name: "Create policy" }));
};

const rebootCheckbox = () =>
	screen.getByRole("checkbox", { name: "Reboot after patching" });

const enterName = (name) => {
	fireEvent.change(screen.getAllByRole("textbox")[0], {
		target: { value: name },
	});
};

describe("PoliciesTab reboot after patching", () => {
	beforeEach(() => {
		getPolicies.mockReset();
		createPolicy.mockReset();
		updatePolicy.mockReset();
	});

	it("defaults create to unchecked and sends false", async () => {
		createPolicy.mockResolvedValue({});
		renderPolicies([]);
		await screen.findByText(/No policies yet/);
		openCreate();
		expect(rebootCheckbox()).not.toBeChecked();
		enterName("Default off");
		fireEvent.click(
			screen.getByRole("button", { name: "Create", exact: true }),
		);
		await waitFor(() =>
			expect(createPolicy).toHaveBeenCalledWith(
				expect.objectContaining({
					name: "Default off",
					reboot_after_patch: false,
				}),
			),
		);
	});

	it("resets an enabled checkbox after creation", async () => {
		createPolicy.mockResolvedValue({});
		renderPolicies([]);
		await screen.findByText(/No policies yet/);
		openCreate();
		fireEvent.click(rebootCheckbox());
		enterName("Enabled once");
		fireEvent.click(
			screen.getByRole("button", { name: "Create", exact: true }),
		);
		await waitFor(() =>
			expect(createPolicy).toHaveBeenCalledWith(
				expect.objectContaining({ reboot_after_patch: true }),
			),
		);
		await waitFor(() =>
			expect(
				screen.queryByRole("checkbox", { name: "Reboot after patching" }),
			).not.toBeInTheDocument(),
		);
		openCreate();
		expect(rebootCheckbox()).not.toBeChecked();
	});

	it("initializes edit from the policy and sends explicit false", async () => {
		updatePolicy.mockResolvedValue({});
		const existing = policy("policy-1", "Enabled policy", true);
		renderPolicies([existing]);
		await screen.findByText("Enabled policy");
		fireEvent.click(screen.getByTitle("Edit"));
		expect(rebootCheckbox()).toBeChecked();
		fireEvent.click(rebootCheckbox());
		expect(rebootCheckbox()).not.toBeChecked();
		fireEvent.click(screen.getByRole("button", { name: "Update" }));
		await waitFor(() =>
			expect(updatePolicy).toHaveBeenCalledWith(
				"policy-1",
				expect.objectContaining({ reboot_after_patch: false }),
			),
		);
	});

	it("shows enabled and disabled indicators in the policy list", async () => {
		renderPolicies([
			policy("policy-1", "Enabled policy", true),
			policy("policy-2", "Disabled policy", false),
		]);
		const enabledRow = (await screen.findByText("Enabled policy")).closest(
			"tr",
		);
		const disabledRow = screen.getByText("Disabled policy").closest("tr");
		expect(within(enabledRow).getByText("Enabled")).toBeInTheDocument();
		expect(within(disabledRow).getByText("Disabled")).toBeInTheDocument();
	});
});

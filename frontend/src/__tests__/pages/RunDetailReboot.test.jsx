import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { RebootChoiceSummary } from "../../pages/patching/RunDetail";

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

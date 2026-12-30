import { beforeEach, describe, expect, it, vi } from "vitest";

const { post } = vi.hoisted(() => ({ post: vi.fn() }));

vi.mock("../../utils/api", () => ({
	default: { post },
}));

import { patchingAPI } from "../../utils/patchingApi";

const methods = [
	{
		name: "trigger",
		path: "/patching/trigger",
		invoke: (opts) =>
			patchingAPI.trigger("host-1", "patch_all", null, null, opts),
	},
	{
		name: "approval",
		path: "/patching/runs/run-1/approve",
		invoke: (opts) => patchingAPI.approveRun("run-1", opts),
	},
];

describe.each(methods)(
	"$name reboot_after_patch serialization",
	({ path, invoke }) => {
		beforeEach(() => {
			post.mockReset();
			post.mockResolvedValue({ data: {} });
		});

		it("omits the field when no choice was made", async () => {
			await invoke({});
			expect(post).toHaveBeenCalledWith(path, expect.any(Object));
			expect(post.mock.calls[0][1]).not.toHaveProperty("reboot_after_patch");
		});

		it("sends explicit false", async () => {
			await invoke({ reboot_after_patch: false });
			expect(post.mock.calls[0][1].reboot_after_patch).toBe(false);
		});

		it("sends explicit true", async () => {
			await invoke({ reboot_after_patch: true });
			expect(post.mock.calls[0][1].reboot_after_patch).toBe(true);
		});
	},
);

// @vitest-environment node
import { describe, expect, it, vi } from "vitest";
import { makeKunIssueActions } from "./kun-issue-actions";

describe("kun issue actions API", () => {
  it("defaults a missing or malformed capability to disabled", async () => {
    for (const body of [{}, { enabled: "yes" }, null]) {
      const client = makeKunIssueActions(vi.fn().mockResolvedValue(body));
      expect(await client.config()).toEqual({ enabled: false });
    }
  });
  it("rejects malformed suggestion responses", async () => {
    const client = makeKunIssueActions(vi.fn().mockResolvedValue({ candidates: [{ id: "bad", score: 2 }] }));
    expect(await client.similar("project-1", "pay retry")).toEqual({ candidates: [] });
  });
  it("encodes input and forwards request cancellation", async () => {
    const request = vi.fn().mockResolvedValue({ candidates: [] });
    const controller = new AbortController();
    await makeKunIssueActions(request).similar("project-1", "支付 & retry", controller.signal);
    const [path, init] = request.mock.calls[0]!;
    expect(new URL(path, "https://example.invalid").searchParams.get("title")).toBe("支付 & retry");
    expect(init.signal).toBe(controller.signal);
  });
});

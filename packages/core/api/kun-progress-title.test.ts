import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiClient } from "./client";

const line = { text: "API ready", tone: "waiting", source: "agent", author_type: "member", author_id: "user-1", updated_at: "2026-11-13T18:00:00Z" };
function reply(body: unknown) {
  return new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });
}
afterEach(() => vi.unstubAllGlobals());

describe("Kun progress title API", () => {
  it("uses a config URL forwarded by the web API proxy and defaults off on error", async () => {
    const fetch = vi.fn().mockResolvedValueOnce(reply({ enabled: true })).mockRejectedValueOnce(new Error("offline"));
    vi.stubGlobal("fetch", fetch);
    const client = new ApiClient("https://example.test");
    expect(await client.kunProgressTitle.enabled()).toBe(true);
    expect(fetch.mock.calls[0]?.[0]).toBe("https://example.test/api/kun/progress/config");
    expect(await client.kunProgressTitle.enabled()).toBe(false);
  });

  it("defaults safely when the server returns malformed progress or configuration", async () => {
    const fetch = vi.fn()
      .mockResolvedValueOnce(reply({ enabled: "yes" }))
      .mockResolvedValueOnce(reply({ current: { text: 42 }, progress: null }))
      .mockResolvedValueOnce(reply({ current: { text: "Still readable" } }));
    vi.stubGlobal("fetch", fetch);
    const client = new ApiClient("https://example.test");
    expect(await client.kunProgressTitle.enabled()).toBe(false);
    expect(await client.kunProgressTitle.read({ kind: "issue", id: "one" })).toEqual({ current: null, progress: [] });
    expect((await client.kunProgressTitle.read({ kind: "issue", id: "one" })).current).toMatchObject({ text: "Still readable", tone: "working" });
  });

  it.each(["issue", "chat"] as const)("round trips %s progress through the actual API client", async (kind) => {
    const fetch = vi.fn().mockImplementation(() => Promise.resolve(reply({ current: line, progress: [line] })));
    vi.stubGlobal("fetch", fetch);
    const client = new ApiClient("https://example.test");
    const target = { kind, id: "id/with space" };
    const path = kind === "issue" ? "/api/issues/" : "/api/chat/sessions/";
    const result = await client.kunProgressTitle.write(target, "API ready", "waiting");
    expect(fetch.mock.calls[0]?.[0]).toBe(`https://example.test${path}id%2Fwith%20space/progress`);
    expect(fetch.mock.calls[0]?.[1]).toMatchObject({ method: "POST", body: JSON.stringify({ text: "API ready", tone: "waiting" }) });
    expect(result.current).toMatchObject({ text: "API ready", authorType: "member", authorId: "user-1" });
    await client.kunProgressTitle.read(target, true);
    expect(fetch.mock.calls[1]?.[0]).toBe(`https://example.test${path}id%2Fwith%20space/progress?limit=100`);
  });
});

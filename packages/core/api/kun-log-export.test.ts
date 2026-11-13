// @vitest-environment node
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiClient } from "./client";

afterEach(() => vi.unstubAllGlobals());

const bundle = {
  format: "multica.log-export", version: 1, generated_at: "2026-11-13T00:00:00Z",
  task_id: "run-1", scope: "run", entry_count: 0, run_count: 1, truncated: false,
  redaction: { pattern_rules: true, known_environment_values: true }, runs: [{}], entries: [],
};

function respond(body: unknown) {
  const fetch = vi.fn().mockResolvedValue(new Response(JSON.stringify(body), { status: 200 }));
  vi.stubGlobal("fetch", fetch);
  return fetch;
}

describe("redacted log download", () => {
  it("uses the authenticated workspace client and encodes the requested scope", async () => {
    const fetch = respond({ ...bundle, scope: "hours" });
    const api = new ApiClient("https://api.example.test");
    api.setToken("synthetic-test-session");
    await expect(api.kunLogExport.bundle("run/1", "hours", 24)).resolves.toMatchObject({ scope: "hours" });
    const [url, options] = fetch.mock.calls[0]!;
    expect(new URL(url).pathname).toBe("/api/tasks/run%2F1/logs/export");
    expect(new URL(url).searchParams.get("hours")).toBe("24");
    expect(options.headers.Authorization).toBe("Bearer synthetic-test-session");
  });

  it.each([
    {}, { ...bundle, redaction: { pattern_rules: false, known_environment_values: true } },
    { ...bundle, entries: "raw transcript" }, { ...bundle, entry_count: -1 },
  ])("rejects malformed or unredacted download responses", async (body) => {
    respond(body);
    await expect(new ApiClient("https://api.example.test").kunLogExport.bundle("run-1"))
      .rejects.toThrow("Invalid log export response");
  });

  it("keeps the button disabled when configuration is malformed", async () => {
    respond({ enabled: "yes" });
    await expect(new ApiClient("https://api.example.test").kunLogExport.config()).resolves.toEqual({ enabled: false });
  });
});

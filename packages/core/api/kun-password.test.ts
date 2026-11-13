// @vitest-environment node
import { afterEach, describe, expect, it, vi } from "vitest";
import { createKunPasswordAPI } from "./kun-password";
import { ApiClient } from "./client";
import { setSchemaLogger } from "./schema";
import { noopLogger } from "../logger";

const passwordAPI = createKunPasswordAPI(() => "https://selfhost.example");
function reply(body: unknown, status = 200) {
  const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify(body), { status }));
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}
afterEach(() => { vi.unstubAllGlobals(); setSchemaLogger(noopLogger); });

describe("kun password response boundary", () => {
  it("defaults missing optional capability flags to off", async () => {
    reply({ password_auth: true });
    expect(await passwordAPI.config()).toEqual({ password_auth: true, signup_totp_required: false, password_reset: false });
  });
  it("does not enable password auth for malformed flags", async () => {
    reply({ password_auth: "false" });
    expect((await passwordAPI.config()).password_auth).toBe(false);
  });
  it.each([{ token: "", user: { id: "u1" } }, { token: "synthetic-token" }, { token: "synthetic-token", user: { id: 4 } }])("rejects a malformed session without logging its token", async (data) => {
    const warn = vi.fn();
    setSchemaLogger({ ...noopLogger, warn });
    reply(data);
    await expect(passwordAPI.login("alice", "test-password")).rejects.toThrow("Invalid sign-in response");
    expect(warn).not.toHaveBeenCalled();
  });
  it("uses official defaults for an older user response", async () => {
    reply({ token: "synthetic-token", user: { id: "u1" } });
    const response = await passwordAPI.login("alice", "test-password");
    expect(response.user).toMatchObject({ id: "u1", name: "", email: "", avatar_url: null });
  });
  it("handles a non-string error body without exposing it", async () => {
    reply({ error: { password: "synthetic-password" } }, 401);
    await expect(passwordAPI.login("alice", "test-password")).rejects.toThrow("Sign-in request failed (401)");
  });
  it("uses the current desktop token for member reset", async () => {
    const fetchMock = reply({ user_id: "u1", username: "alice", temporary_password: "temporary-test" });
    const client = new ApiClient("https://selfhost.example", { getToken: () => "current-test-token" });
    expect(await client.kunResetMemberPassword("w1", "m1")).toMatchObject({ username: "alice" });
    expect(fetchMock).toHaveBeenCalledWith("https://selfhost.example/api/workspaces/w1/members/m1/reset-password", expect.objectContaining({
      method: "POST", credentials: "include", headers: expect.objectContaining({ Authorization: "Bearer current-test-token" }),
    }));
  });
  it("rejects malformed reset responses without logging the temporary password", async () => {
    const warn = vi.fn();
    setSchemaLogger({ ...noopLogger, warn });
    reply({ temporary_password: "temporary-test" });
    const client = new ApiClient("https://selfhost.example");
    await expect(client.kunResetMemberPassword("w1", "m1")).rejects.toThrow("Invalid sign-in response");
    expect(warn).not.toHaveBeenCalled();
  });
});

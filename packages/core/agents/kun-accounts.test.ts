// @vitest-environment node
import { describe, expect, it, vi } from "vitest";
import { kunAccounts, kunAccountSwitchEnabled } from "./kun-accounts";

const row = { cli: "claude", account: 2, home: "/synthetic/.claude-account2" };

describe("Kun account metadata", () => {
  it("defaults optional discovery fields without trusting missing feature flags", () => {
    expect(kunAccounts({ agent_accounts: [row] })).toEqual([]);
    expect(kunAccounts({ kun_account_switch: true, agent_accounts: [row] })).toEqual([
      { ...row, signed_in: false, exhausted_at: 0, quota_reset_at: 0 },
    ]);
  });
  it.each([null, {}, [{ ...row, account: 33 }], [{ ...row, cli: "codex" }], [{ ...row, signed_in: "yes" }]])("discards malformed reports: %j", (agent_accounts) => {
    expect(kunAccounts({ kun_account_switch: true, agent_accounts })).toEqual([]);
  });
  it("checks the current server flag and defaults off for old or malformed servers", async () => {
    const request = vi.fn()
      .mockResolvedValueOnce({ enabled: true })
      .mockResolvedValueOnce({ enabled: "true" })
      .mockRejectedValueOnce(new Error("404"));
    expect(await kunAccountSwitchEnabled(request)).toBe(true);
    expect(request).toHaveBeenCalledWith("/api/kun/accounts/config");
    expect(await kunAccountSwitchEnabled(request)).toBe(false);
    expect(await kunAccountSwitchEnabled(request)).toBe(false);
  });
});

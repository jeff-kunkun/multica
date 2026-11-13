import { beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { I18nProvider } from "@multica/core/i18n/react";
import enPassword from "../../locales/en/kun-password.json";
import type { MemberWithUser } from "@multica/core/types";

const mocks = vi.hoisted(() => ({ reset: vi.fn(), enabled: true }));
vi.mock("@multica/core/api", () => ({ api: { kunResetMemberPassword: mocks.reset } }));
vi.mock("../../auth/kun-password-form", () => ({ useKunPasswordConfig: () => ({ password_auth: mocks.enabled }) }));
import { KunMemberPasswordReset } from "./kun-member-password-reset";

const actor = { id: "m-owner", user_id: "owner", role: "owner", name: "Owner", email: "owner@example.com" } as MemberWithUser;
const target = { id: "m-alice", user_id: "alice", role: "member", name: "Alice", email: "alice@example.com" } as MemberWithUser;
function mount(current = actor) {
  return render(<I18nProvider locale="en" resources={{ en: { "kun-password": enPassword } }}>
    <KunMemberPasswordReset workspaceID="w1" members={[actor, target]} actor={current} />
  </I18nProvider>);
}
async function selectMember() {
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "Reset member password" }));
  await user.click(screen.getByRole("combobox", { name: "Member" }));
  await user.click(await screen.findByRole("option", { name: "Alice (alice@example.com)" }));
  return user;
}
beforeEach(() => { vi.clearAllMocks(); mocks.enabled = true; });

describe("kun member password reset", () => {
  it("requires explicit confirmation and displays the returned password only until dismissed", async () => {
    mocks.reset.mockResolvedValue({ user_id: "alice", username: "alice", temporary_password: "temporary-test" });
    mount();
    const user = await selectMember();
    expect(mocks.reset).not.toHaveBeenCalled();
    expect(screen.getByText(/across all workspaces/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Reset password" }));
    expect(await screen.findByRole("textbox", { name: "Temporary password" })).toHaveValue("temporary-test");
    expect(mocks.reset).toHaveBeenCalledExactlyOnceWith("w1", "m-alice");
    await user.click(screen.getByRole("button", { name: "Done" }));
    await user.click(screen.getByRole("button", { name: "Reset member password" }));
    expect(screen.queryByDisplayValue("temporary-test")).not.toBeInTheDocument();
  });
  it("keeps the dialog available when server permissions reject a reset", async () => {
    mocks.reset.mockRejectedValue(new Error("Only the owner of that workspace can reset this account"));
    mount();
    const user = await selectMember();
    await user.click(screen.getByRole("button", { name: "Reset password" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Only the owner");
    await waitFor(() => expect(screen.getByRole("button", { name: "Reset password" })).toBeEnabled());
  });
  it("hides recovery from a plain member", () => {
    mount(target);
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });
  it("hides recovery when the server switch is off", () => {
    mocks.enabled = false;
    mount();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });
});

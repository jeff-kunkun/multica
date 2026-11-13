import { beforeEach, afterEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { I18nProvider } from "@multica/core/i18n/react";
import enCommon from "../locales/en/common.json";
import enAuth from "../locales/en/auth.json";
import enPassword from "../locales/en/kun-password.json";
import enSettings from "../locales/en/settings.json";

const mocks = vi.hoisted(() => ({
  accept: vi.fn(), setToken: vi.fn(), setQueryData: vi.fn(), listWorkspaces: vi.fn(),
  getMe: vi.fn(), issueCliToken: vi.fn(), allowSignup: true,
}));
vi.mock("@multica/core/api", () => ({ api: {
  getBaseUrl: () => "https://selfhost.example", setToken: mocks.setToken,
  getMe: mocks.getMe, issueCliToken: mocks.issueCliToken, listWorkspaces: mocks.listWorkspaces,
} }));
vi.mock("@multica/core/auth", () => ({ useAuthStore: Object.assign(
  (selector: (s: unknown) => unknown) => selector({ expired: false }),
  { getState: () => ({ acceptKunPasswordSession: mocks.accept }) },
) }));
vi.mock("@multica/core/config", () => ({ useConfigStore: (selector: (s: unknown) => unknown) => selector({ allowSignup: mocks.allowSignup }) }));
vi.mock("@tanstack/react-query", async () => ({
  ...await vi.importActual<typeof import("@tanstack/react-query")>("@tanstack/react-query"),
  useQueryClient: () => ({ setQueryData: mocks.setQueryData }),
}));

import { LoginPage } from "./login-page";
import { kunPasswordAPI } from "./kun-password-api";

const config = { password_auth: true, signup_totp_required: true, password_reset: true };
const response = { token: "test-token", user: { id: "u1", name: "Alice", email: "alice@signup.invalid" } };
const fetchMock = vi.fn();
function mount(props: Partial<React.ComponentProps<typeof LoginPage>> = {}) {
  const onSuccess = vi.fn();
  const onTokenObtained = vi.fn();
  render(<I18nProvider locale="en" resources={{ en: { common: enCommon, auth: enAuth, settings: enSettings, "kun-password": enPassword } }}>
    <LoginPage onSuccess={onSuccess} onTokenObtained={onTokenObtained} {...props} />
  </I18nProvider>);
  return { onSuccess, onTokenObtained };
}
async function fillPassword(password = "correct-horse") {
  const user = userEvent.setup();
  await user.type(await screen.findByLabelText("Username"), "Alice");
  await user.type(screen.getByLabelText("Password"), password);
  return user;
}
function sent(path: string) {
  return fetchMock.mock.calls.find(([url]) => String(url).endsWith(path))?.[1];
}

beforeEach(() => {
  vi.clearAllMocks();
  mocks.allowSignup = true;
  mocks.listWorkspaces.mockResolvedValue([{ id: "w1", slug: "existing" }]);
  mocks.getMe.mockRejectedValue(new Error("unauthorized"));
  fetchMock.mockImplementation(async (url: string) => new Response(JSON.stringify(
    url.endsWith("password-config") ? config : response,
  ), { status: 200, headers: { "Content-Type": "application/json" } }));
  vi.stubGlobal("fetch", fetchMock);
  localStorage.clear();
  Object.defineProperty(window, "location", { writable: true, value: { href: "http://localhost:3000" } });
});
afterEach(() => vi.unstubAllGlobals());

describe("kun password shared login entry", () => {
  it("completes login through the shell's session adapter and seeds workspaces", async () => {
    const { onSuccess, onTokenObtained } = mount();
    const user = await fillPassword();
    await user.click(screen.getByRole("button", { name: "Sign in with password" }));
    await waitFor(() => expect(onSuccess).toHaveBeenCalledOnce());
    expect(mocks.accept).toHaveBeenCalledWith({ token: response.token, user: expect.objectContaining(response.user) });
    expect(mocks.setQueryData).toHaveBeenCalledWith(expect.anything(), [{ id: "w1", slug: "existing" }]);
    expect(onTokenObtained).toHaveBeenCalledOnce();
    expect(sent("/auth/login")).toMatchObject({ credentials: "include", body: JSON.stringify({ username: "Alice", password: "correct-horse" }) });
    expect(localStorage.getItem("multica_token")).toBeNull();
  });

  it("hands a new password session to the official CLI localhost callback with state", async () => {
    const { onSuccess, onTokenObtained } = mount({ cliCallback: { url: "http://localhost:49152/callback", state: "state & proof" } });
    const user = await fillPassword();
    await user.click(screen.getByRole("button", { name: "Sign in with password" }));
    await waitFor(() => expect(window.location.href).toContain("token=test-token&state=state%20%26%20proof"));
    expect(onTokenObtained).toHaveBeenCalledOnce();
    expect(localStorage.getItem("multica_token")).toBe("test-token");
    expect(mocks.setToken).toHaveBeenLastCalledWith("test-token");
    expect(mocks.accept).not.toHaveBeenCalled();
    expect(onSuccess).not.toHaveBeenCalled();
  });

  it("retains official CLI confirmation for an existing cookie session", async () => {
    mocks.getMe.mockResolvedValue(response.user);
    mocks.issueCliToken.mockResolvedValue({ token: "cookie-cli-token" });
    mount({ cliCallback: { url: "http://127.0.0.1:49152/callback", state: "proof" } });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: /authorize/i }));
    await waitFor(() => expect(window.location.href).toContain("token=cookie-cli-token&state=proof"));
    expect(sent("/auth/login")).toBeUndefined();
  });

  it("registers with optional email and the team one-time code", async () => {
    const { onSuccess } = mount();
    await screen.findByLabelText("Username");
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Create account" }));
    await user.type(screen.getByLabelText("Username"), "newuser");
    await user.type(screen.getByLabelText("Password"), "correct-horse");
    await user.type(screen.getByLabelText("Confirm password"), "correct-horse");
    await user.type(screen.getByLabelText("Team 2FA code"), "287082");
    await user.click(screen.getByRole("button", { name: "Create account" }));
    await waitFor(() => expect(onSuccess).toHaveBeenCalledOnce());
    expect(JSON.parse(sent("/auth/signup").body)).toEqual({ username: "newuser", password: "correct-horse", email: "", totp: "287082" });
  });

  it("resets a password then returns to login without issuing a session", async () => {
    fetchMock.mockImplementation(async (url: string) => url.endsWith("reset-password")
      ? new Response(null, { status: 204 }) : new Response(JSON.stringify(config)));
    mount();
    await screen.findByLabelText("Username");
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Forgot password?" }));
    await user.type(screen.getByLabelText("Username"), "Alice");
    await user.type(screen.getByLabelText("New password"), "replacement-password");
    await user.type(screen.getByLabelText("Confirm password"), "replacement-password");
    await user.type(screen.getByLabelText("Team 2FA code"), "287082");
    await user.click(screen.getByRole("button", { name: "Reset password" }));
    expect(await screen.findByText(/Password reset. Sign in/)).toBeInTheDocument();
    expect(JSON.parse(sent("/auth/reset-password").body)).toEqual({ username: "Alice", new_password: "replacement-password", totp: "287082" });
    expect(mocks.accept).not.toHaveBeenCalled();
  });

  it("shows credential errors without completing login", async () => {
    fetchMock.mockImplementation(async (url: string) => url.endsWith("password-config")
      ? new Response(JSON.stringify(config)) : new Response(JSON.stringify({ error: "invalid username or password" }), { status: 401 }));
    const { onSuccess } = mount();
    const user = await fillPassword();
    await user.click(screen.getByRole("button", { name: "Sign in with password" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("invalid username or password");
    expect(mocks.accept).not.toHaveBeenCalled();
    expect(onSuccess).not.toHaveBeenCalled();
  });

  it("hides signup and reset actions when unavailable", async () => {
    mocks.allowSignup = false;
    fetchMock.mockResolvedValue(new Response(JSON.stringify({ ...config, password_reset: false })));
    mount();
    await screen.findByLabelText("Username");
    expect(screen.queryByRole("button", { name: "Create account" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Forgot password?" })).not.toBeInTheDocument();
  });

  it("keeps the Desktop external browser hook reachable", async () => {
    const openExternal = vi.fn();
    mount({ onGoogleLogin: openExternal });
    await screen.findByLabelText("Username");
    await userEvent.setup().click(screen.getByRole("button", { name: "Continue with Google" }));
    expect(openExternal).toHaveBeenCalledOnce();
  });

  it("leaves official email login when password auth is off", async () => {
    fetchMock.mockResolvedValue(new Response(JSON.stringify({ ...config, password_auth: false })));
    mount();
    await waitFor(() => expect(fetchMock).toHaveBeenCalled());
    expect(screen.getByLabelText(/email/i)).toBeInTheDocument();
    expect(screen.queryByLabelText("Username")).not.toBeInTheDocument();
  });

  it("treats an unpatched server's config 404 as off", async () => {
    fetchMock.mockResolvedValue(new Response(null, { status: 404 }));
    expect((await kunPasswordAPI.config()).password_auth).toBe(false);
  });
});

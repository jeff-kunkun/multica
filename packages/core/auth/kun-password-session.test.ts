// @vitest-environment node
import { describe, expect, it, vi } from "vitest";
import { createAuthStore } from "./store";
import type { ApiClient, LoginResponse } from "../api/client";

vi.mock("../analytics", () => ({ identify: vi.fn(), resetAnalytics: vi.fn() }));

const response = { token: "local-test-token", user: { id: "u1", name: "Alice", email: "alice@signup.invalid" } } as LoginResponse;

describe("kun password session", () => {
  it.each([true, false])("uses cookieAuth=%s and invokes the official login lifecycle", (cookieAuth) => {
    const setToken = vi.fn();
    const storage = { getItem: vi.fn(), setItem: vi.fn(), removeItem: vi.fn() };
    const onLogin = vi.fn();
    const store = createAuthStore({ api: { setToken } as unknown as ApiClient, storage, cookieAuth, onLogin });
    store.getState().acceptKunPasswordSession(response);
    expect(store.getState()).toMatchObject({ user: response.user, status: "authenticated", isLoading: false, expired: false });
    expect(onLogin).toHaveBeenCalledOnce();
    if (cookieAuth) {
      expect(setToken).not.toHaveBeenCalled();
      expect(storage.setItem).not.toHaveBeenCalled();
    } else {
      expect(setToken).toHaveBeenCalledWith(response.token);
      expect(storage.setItem).toHaveBeenCalledWith("multica_token", response.token);
    }
  });
});

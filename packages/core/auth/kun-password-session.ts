import type { AuthState, AuthStoreOptions } from "./store";
import type { LoginResponse } from "../api/client";
import { identify } from "../analytics";

/** Patch 01: use the shell's existing storage and login lifecycle. */
export interface KunPasswordSession {
  acceptKunPasswordSession: (response: LoginResponse) => void;
}

export function kunPasswordSession(
  { api, storage, onLogin, cookieAuth }: AuthStoreOptions,
  set: (state: Partial<AuthState>) => void,
): KunPasswordSession {
  return {
    acceptKunPasswordSession: ({ token, user }) => {
      if (!cookieAuth) {
        storage.setItem("multica_token", token);
        api.setToken(token);
      }
      onLogin?.();
      identify(user.id, { email: user.email, name: user.name });
      set({ user, isLoading: false, status: "authenticated", expired: false });
    },
  };
}

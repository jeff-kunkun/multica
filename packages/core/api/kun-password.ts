import { z, type ZodType } from "zod";
import type { LoginResponse } from "./client";
import { parseWithFallback } from "./schema";
import { UserSchema } from "./schemas";

const ConfigSchema = z.object({
  password_auth: z.boolean().default(false),
  signup_totp_required: z.boolean().default(false),
  password_reset: z.boolean().default(false),
});
export type KunPasswordConfig = z.infer<typeof ConfigSchema>;
const disabled: KunPasswordConfig = {
  password_auth: false, signup_totp_required: false, password_reset: false,
};
const SessionSchema = z.object({ token: z.string().min(1), user: UserSchema.extend({ id: z.string().min(1) }) });
const ResetSchema = z.object({
  user_id: z.string().min(1), username: z.string().min(1), temporary_password: z.string().min(1),
});
export type KunMemberPasswordReset = z.infer<typeof ResetSchema>;

// Authentication responses can contain tokens and temporary passwords. Validate
// first so the shared fallback logger never receives those response bodies.
function parsePrivate<T>(data: unknown, schema: ZodType, endpoint: string): T {
  if (!schema.safeParse(data).success) throw new Error("Invalid sign-in response");
  const parsed = parseWithFallback<T | null>(data, schema, null, { endpoint });
  if (!parsed) throw new Error("Invalid sign-in response");
  return parsed;
}

// Public credential requests bypass authenticated request recording and its
// 401/session-expired path. Wrong credentials must not expire another session.
async function request(baseURL: string, path: string, body?: Record<string, string>): Promise<unknown> {
  const res = await fetch(`${baseURL}${path}`, {
    method: body ? "POST" : "GET", credentials: "include", cache: "no-store",
    headers: { "Content-Type": "application/json" },
    ...(body ? { body: JSON.stringify(body) } : {}),
  });
  if (!res.ok) {
    if (path === "/auth/password-config" && res.status === 404) return disabled;
    const data: unknown = await res.json().catch(() => null);
    const error = z.object({ error: z.string() }).safeParse(data);
    throw new Error(error.success ? error.data.error : `Sign-in request failed (${res.status})`);
  }
  return res.status === 204 ? undefined : res.json();
}

export function createKunPasswordAPI(baseURL: () => string) {
  const session = async (path: string, body: Record<string, string>) =>
    parsePrivate<LoginResponse>(await request(baseURL(), path, body), SessionSchema, path);
  return {
    config: async () => parseWithFallback(await request(baseURL(), "/auth/password-config"), ConfigSchema, disabled, { endpoint: "/auth/password-config" }),
    login: (username: string, password: string) => session("/auth/login", { username, password }),
    signup: (username: string, password: string, email: string, totp: string) =>
      session("/auth/signup", { username, password, email, totp }),
    reset: async (username: string, new_password: string, totp: string) => {
      await request(baseURL(), "/auth/reset-password", { username, new_password, totp });
    },
  };
}

export async function kunResetMemberPassword(
  send: (path: string, init: RequestInit) => Promise<Response>, workspaceID: string, memberID: string,
): Promise<KunMemberPasswordReset> {
  const path = `/api/workspaces/${encodeURIComponent(workspaceID)}/members/${encodeURIComponent(memberID)}/reset-password`;
  const res = await send(path, { method: "POST" });
  return parsePrivate<KunMemberPasswordReset>(await res.json(), ResetSchema, path);
}

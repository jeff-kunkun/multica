import { z } from "zod";
import { parseWithFallback } from "../api/schema";

const accountSchema = z.object({
  cli: z.enum(["claude", "dsh"]),
  account: z.number().int().min(1).max(32),
  home: z.string(),
  signed_in: z.boolean().default(false),
  exhausted_at: z.number().nonnegative().default(0),
  quota_reset_at: z.number().nonnegative().default(0),
});
export async function kunAccountSwitchEnabled(request: (path: string) => Promise<unknown>): Promise<boolean> {
  const endpoint = "/api/kun/accounts/config";
  try {
    return parseWithFallback(await request(endpoint), z.object({ enabled: z.boolean().default(false) }), { enabled: false }, { endpoint }).enabled;
  } catch { return false; }
}

export type KunAccount = z.infer<typeof accountSchema>;
export function kunAccounts(metadata: Record<string, unknown>): KunAccount[] {
  if (metadata.kun_account_switch !== true) return [];
  return parseWithFallback<KunAccount[]>(metadata.agent_accounts, z.array(accountSchema).max(64), [], { endpoint: "runtime.metadata.agent_accounts" });
}

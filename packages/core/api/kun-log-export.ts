import { z } from "zod";
import { parseWithFallback } from "./schema";

const configSchema = z.object({ enabled: z.boolean().default(false) });
export const KunLogBundleSchema = z.object({
  format: z.literal("multica.log-export"), version: z.literal(1),
  generated_at: z.string(), task_id: z.string(), scope: z.enum(["run", "task", "hours"]),
  entry_count: z.number().int().nonnegative(), run_count: z.number().int().nonnegative(),
  truncated: z.boolean(),
  redaction: z.object({ pattern_rules: z.literal(true), known_environment_values: z.literal(true) }),
  runs: z.array(z.record(z.string(), z.unknown())),
  entries: z.array(z.record(z.string(), z.unknown())),
}).passthrough();

export function makeKunLogExport(request: (path: string) => Promise<unknown>) {
  return {
    async config() {
      return parseWithFallback<z.infer<typeof configSchema>>(await request("/api/kun/log-export/config"), configSchema, { enabled: false }, { endpoint: "kun/log-export/config" });
    },
    async bundle(taskId: string, scope: "run" | "task" | "hours" = "run", hours?: number) {
      const params = new URLSearchParams({ scope });
      if (hours !== undefined) params.set("hours", String(hours));
      const raw = await request(`/api/tasks/${encodeURIComponent(taskId)}/logs/export?${params}`);
      const bundle = parseWithFallback<z.infer<typeof KunLogBundleSchema> | null>(raw, KunLogBundleSchema, null, { endpoint: "logs/export" });
      if (!bundle) throw new Error("Invalid log export response");
      return bundle;
    },
  };
}

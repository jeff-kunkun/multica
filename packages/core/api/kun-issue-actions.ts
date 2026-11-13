import { z } from "zod";
import { parseWithFallback } from "./schema";

export const KunIssueActionsConfigSchema = z.object({ enabled: z.boolean().default(false) });
export const KunSimilarIssuesSchema = z.object({
  candidates: z.array(z.object({
    id: z.string().uuid(), identifier: z.string(), title: z.string(),
    score: z.number().min(0).max(1),
  })).default([]),
});

export function makeKunIssueActions(request: (path: string, init?: RequestInit) => Promise<unknown>) {
  return {
    async config() {
      const raw = await request("/api/kun/issue-actions/config");
      return parseWithFallback<z.infer<typeof KunIssueActionsConfigSchema>>(raw, KunIssueActionsConfigSchema, { enabled: false }, { endpoint: "kun/issue-actions/config" });
    },
    async similar(projectId: string, title: string, signal?: AbortSignal) {
      const params = new URLSearchParams({ project_id: projectId, title });
      const raw = await request(`/api/kun/issue-actions/similar?${params}`, { signal });
      return parseWithFallback<z.infer<typeof KunSimilarIssuesSchema>>(raw, KunSimilarIssuesSchema, { candidates: [] }, { endpoint: "kun/issue-actions/similar" });
    },
  };
}

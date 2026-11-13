import { z } from "zod";
import { parseWithFallback } from "./schema";

const lineSchema = z.object({
  text: z.string(),
  source: z.string().default(""),
  tone: z.string().default("working"),
  author_type: z.string().default(""),
  author_id: z.string().default(""),
  updated_at: z.string().default(""),
}).transform((line) => ({ text: line.text, source: line.source, tone: line.tone, authorType: line.author_type, authorId: line.author_id, updatedAt: line.updated_at }));
const responseSchema = z.object({ current: lineSchema.nullable().default(null), progress: z.array(lineSchema).default([]) });
const configSchema = z.object({ enabled: z.boolean().default(false) });

export type KunProgressLine = z.infer<typeof lineSchema>;
export type KunProgressTarget = { kind: "issue" | "chat"; id: string };
export type KunProgressResult = z.infer<typeof responseSchema>;

export function kunProgressTitleApi(request: (path: string, init?: RequestInit) => Promise<unknown>) {
  const endpoint = (target: KunProgressTarget) => target.kind === "issue"
    ? `/api/issues/${encodeURIComponent(target.id)}/progress`
    : `/api/chat/sessions/${encodeURIComponent(target.id)}/progress`;
  return {
    async enabled() {
      try {
        return parseWithFallback(await request("/api/kun/progress/config"), configSchema, { enabled: false }, { endpoint: "/api/kun/progress/config" }).enabled;
      } catch { return false; }
    },
    async read(target: KunProgressTarget, history = false): Promise<KunProgressResult> {
      const path = `${endpoint(target)}?limit=${history ? 100 : 1}`;
      return parseWithFallback(await request(path), responseSchema, { current: null, progress: [] }, { endpoint: path });
    },
    async write(target: KunProgressTarget, text: string, tone: string): Promise<KunProgressResult> {
      const path = endpoint(target);
      return parseWithFallback(await request(path, { method: "POST", body: JSON.stringify({ text, tone }) }), responseSchema, { current: null, progress: [] }, { endpoint: path });
    },
  };
}

"use client";

import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { api } from "@multica/core/api";
import { useWorkspaceId } from "@multica/core/hooks";
import type { ChatSession } from "@multica/core/types";
import { useLocale } from "../../i18n";

export function KunChatRunHistory({ session }: { session: ChatSession }) {
  const [expanded, setExpanded] = useState(false);
  const wsId = useWorkspaceId();
  const zh = useLocale().startsWith("zh");
  const { data: runs = [], isLoading, isError } = useQuery({
    queryKey: ["kun-chat-runs", wsId, session.id],
    queryFn: () => api.listChatRuns(session.id),
    enabled: expanded,
    staleTime: 5000,
    refetchInterval: expanded ? 10000 : false,
  });
  return <details className="max-h-64 overflow-auto px-4 py-2 text-caption" onToggle={(e) => setExpanded(e.currentTarget.open)}>
    <summary className="cursor-pointer text-muted-foreground">{zh ? "执行记录" : "Execution history"}</summary>
    {isLoading && <span>{zh ? "加载中" : "Loading"}</span>}
    {isError && <span role="alert">{zh ? "无法读取执行记录" : "Could not load execution history"}</span>}
    {runs.map((run) => <details key={run.id} className="py-1">
      <summary className="cursor-pointer">{run.created_at} · {run.status}</summary>
      {run.result != null && <pre className="whitespace-pre-wrap break-words">{typeof run.result === "string" ? run.result : JSON.stringify(run.result, null, 2)}</pre>}
      {run.error && <p className="whitespace-pre-wrap break-words">{run.error}</p>}
    </details>)}
  </details>;
}

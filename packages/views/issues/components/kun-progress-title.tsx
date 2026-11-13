"use client";

import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "@multica/core/api";
import { useWorkspaceId } from "@multica/core/hooks";
import { Button } from "@multica/ui/components/ui/button";
import { Input } from "@multica/ui/components/ui/input";
import { useLocale } from "../../i18n";

type Target = { kind: "issue" | "chat"; id: string };
const tones: Record<string, string> = {
  working: "bg-blue-500", waiting: "bg-yellow-500", stuck: "bg-red-500", done: "bg-green-500",
};

export function KunProgressTitle(props: Target & { compact?: boolean }) {
  const wsId = useWorkspaceId();
  const baseUrl = api.getBaseUrl();
  return <KunProgressTitleContent key={`${baseUrl}:${wsId}:${props.kind}:${props.id}`} {...props} wsId={wsId} baseUrl={baseUrl} />;
}

function KunProgressTitleContent({ kind, id, compact = false, wsId, baseUrl }: Target & { compact?: boolean; wsId: string; baseUrl: string }) {
  const zh = useLocale().startsWith("zh");
  const qc = useQueryClient();
  const [expanded, setExpanded] = useState(false);
  const [draft, setDraft] = useState("");
  const [tone, setTone] = useState("");
  const target = { kind, id };
  const key = ["kun-progress", baseUrl, wsId, kind, id];
  const client = api.kunProgressTitle;
  const config = useQuery({
    queryKey: ["kun-progress-config", baseUrl],
    queryFn: () => client.enabled(),
    staleTime: 60_000,
    retry: false,
  });
  const latest = useQuery({
    queryKey: [...key, "latest"], queryFn: () => client.read(target), enabled: config.data === true && !!id,
    staleTime: 10_000, refetchInterval: 30_000, retry: false,
  });
  const history = useQuery({
    queryKey: [...key, "history"], queryFn: () => client.read(target, true),
    enabled: config.data === true && expanded && !compact, staleTime: 10_000, retry: false,
  });
  const write = useMutation({
    mutationFn: () => client.write(target, draft, tone),
    onSuccess: async (result) => {
      qc.setQueryData([...key, "latest"], result);
      setDraft("");
      await qc.invalidateQueries({ queryKey: key });
    },
  });
  if (!config.data) return null;
  const current = latest.data?.current;
  const line = current && <span className="inline-flex min-w-0 items-center gap-1.5" title={current.text}>
    <span aria-hidden className={`size-1.5 shrink-0 rounded-full ${tones[current.tone] ?? "bg-muted-foreground"}`} />
    <span className="truncate">{current.text}</span>
  </span>;
  if (compact) return line ? <span className="inline-flex min-w-0 max-w-[40%] text-caption text-muted-foreground">{line}</span> : null;
  return <details className="my-2 text-body" onToggle={(event) => setExpanded(event.currentTarget.open)}>
    <summary className="cursor-pointer text-muted-foreground">{line ?? (zh ? "填写进度" : "Report progress")}</summary>
    <div className="space-y-3 py-3">
      <form className="flex flex-wrap items-center gap-2" onSubmit={(event) => { event.preventDefault(); write.mutate(); }}>
        <label className="min-w-40 flex-1">
          <span className="sr-only">{zh ? "进度标题" : "Progress title"}</span>
          <Input value={draft} onChange={(event) => setDraft(event.target.value)} maxLength={500} placeholder={current?.text || (zh ? "现在做到哪一步了" : "What has changed?")} />
        </label>
        <label>
          <span className="sr-only">{zh ? "进度状态" : "Progress tone"}</span>
          <select className="rounded-md border bg-background p-2" value={tone} onChange={(event) => setTone(event.target.value)}>
            <option value="">{zh ? "跟随任务状态" : "Follow status"}</option>
            <option value="working">{zh ? "进行中" : "Working"}</option>
            <option value="waiting">{zh ? "等待中" : "Waiting"}</option>
            <option value="stuck">{zh ? "有阻塞" : "Stuck"}</option>
            <option value="done">{zh ? "已完成" : "Done"}</option>
          </select>
        </label>
        <Button size="sm" type="submit" disabled={!draft.trim() || write.isPending}>{zh ? "更新进度" : "Update progress"}</Button>
      </form>
      {(write.error || latest.error || history.error) && <p role="alert" className="text-destructive">{(write.error || latest.error || history.error)?.message}</p>}
      {(history.data?.progress.length ?? 0) > 0 && <ol className="space-y-1 text-caption text-muted-foreground">
        {history.data!.progress.map((item, index) => <li key={`${item.updatedAt}-${index}`} className="break-words">
          <time dateTime={item.updatedAt}>{item.updatedAt ? new Date(item.updatedAt).toLocaleString() : ""}</time>{" · "}{item.text}
        </li>)}
      </ol>}
    </div>
  </details>;
}

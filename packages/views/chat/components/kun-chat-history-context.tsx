"use client";

import type { ChatSession, Project } from "@multica/core/types";
import { useLocale } from "../../i18n";
import { KunChatRunHistory } from "./kun-chat-run-history";

// Historical associations are displayed without restoring the multi-project editor.
export function KunChatHistoryContext({ session, projects }: {
  session: ChatSession | null | undefined;
  projects: Project[];
}) {
  const zh = useLocale().startsWith("zh");
  if (!session || (!session.read_only && !session.project_ids?.length)) return null;
  return <><div className="flex flex-wrap gap-2 px-4 py-2 text-caption text-muted-foreground">
    {session.read_only && <span role="status">{zh ? "工作区聊天 · 只读" : "Workspace chat · Read only"}</span>}
    {session.project_ids?.map((id) => <span key={id} title={id}>
      {projects.find((project) => project.id === id)?.title ?? id}
    </span>)}
  </div>
    {session.read_only && <KunChatRunHistory key={session.id} session={session} />}
  </>;
}

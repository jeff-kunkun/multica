"use client";

import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { api } from "@multica/core/api";
import { useWorkspaceId } from "@multica/core/hooks";
import { useWorkspacePaths, issueRouteRef } from "@multica/core/paths";
import { useCreateProject } from "@multica/core/projects/mutations";
import { Button } from "@multica/ui/components/ui/button";
import type { Issue } from "@multica/core/types";
import { AppLink } from "../navigation";
import { useLocale } from "../i18n";

const labels = {
  en: { similar: "Similar issues", create: "Create project", name: "Project name", cancel: "Cancel", blocked: "Blocked", failed: "Project could not be created" },
  "zh-Hans": { similar: "相似任务", create: "新建项目", name: "项目名称", cancel: "取消", blocked: "已阻塞", failed: "项目创建失败" },
  "zh-Hant": { similar: "相似任務", create: "新增專案", name: "專案名稱", cancel: "取消", blocked: "已受阻", failed: "專案建立失敗" },
  ja: { similar: "類似タスク", create: "プロジェクトを作成", name: "プロジェクト名", cancel: "キャンセル", blocked: "ブロック中", failed: "プロジェクトを作成できませんでした" },
  ko: { similar: "유사 태스크", create: "프로젝트 만들기", name: "프로젝트 이름", cancel: "취소", blocked: "차단됨", failed: "프로젝트를 만들 수 없습니다" },
  fr: { similar: "Tâches similaires", create: "Créer un projet", name: "Nom du projet", cancel: "Annuler", blocked: "Bloquées", failed: "Impossible de créer le projet" },
  es: { similar: "Tareas similares", create: "Crear proyecto", name: "Nombre del proyecto", cancel: "Cancelar", blocked: "Bloqueadas", failed: "No se pudo crear el proyecto" },
  ru: { similar: "Похожие задачи", create: "Создать проект", name: "Название проекта", cancel: "Отмена", blocked: "Заблокировано", failed: "Не удалось создать проект" },
};

function useLabels() {
  const locale = useLocale();
  return labels[locale as keyof typeof labels] ?? labels.en;
}

export function useKunIssueActions() {
  const wsId = useWorkspaceId();
  const result = useQuery({
    queryKey: ["kun-issue-actions", wsId, "config"],
    queryFn: () => api.kunIssueActions.config(),
    enabled: !!wsId,
    retry: false,
    staleTime: 60_000,
  });
  return result.data?.enabled === true;
}

export function KunSimilarIssues({ title, projectId }: { title: string; projectId?: string }) {
  const wsId = useWorkspaceId();
  const enabled = useKunIssueActions();
  const paths = useWorkspacePaths();
  const text = useLabels();
  const [query, setQuery] = useState({ title, projectId });
  useEffect(() => {
    const timer = setTimeout(() => setQuery({ title, projectId }), 450);
    return () => clearTimeout(timer);
  }, [title, projectId]);
  const { data } = useQuery({
    queryKey: ["kun-issue-actions", wsId, "similar", query],
    queryFn: ({ signal }) => api.kunIssueActions.similar(query.projectId!, query.title, signal),
    enabled: enabled && !!query.projectId && query.title.trim().length >= 3 && query.title.length <= 500,
    retry: false,
  });
  if (!enabled || query.title !== title || query.projectId !== projectId || !data?.candidates.length) return null;
  return <aside aria-label={text.similar} className="mx-5 mb-2 max-h-32 shrink-0 overflow-y-auto rounded-md border p-2 text-body">
    <p className="font-medium">{text.similar}</p>
    {data.candidates.map((issue) => <AppLink key={issue.id} href={paths.issueDetail(issueRouteRef({ id: issue.id, identifier: issue.identifier }))} className="block truncate rounded-md px-2 py-1 hover:bg-accent">
      {issue.identifier} · {issue.title}
    </AppLink>)}
  </aside>;
}

export function KunProjectCreate({ initialName, onCreated, onCancel }: { initialName: string; onCreated: (id: string) => void; onCancel: () => void }) {
  const text = useLabels();
  const [name, setName] = useState(initialName);
  const [error, setError] = useState(false);
  const create = useCreateProject();
  const submit = async () => {
    if (!name.trim() || create.isPending) return;
    setError(false);
    try {
      const project = await create.mutateAsync({ title: name.trim(), status: "planned" });
      onCreated(project.id);
    } catch { setError(true); }
  };
  return <div className="space-y-2 p-2" onKeyDown={(event) => {
    if (event.key === "Enter") { event.preventDefault(); event.stopPropagation(); void submit(); }
  }}>
    <input autoFocus aria-label={text.name} value={name} onChange={(event) => setName(event.target.value)} disabled={create.isPending} className="w-full rounded-md border bg-background px-2 py-1 text-body" />
    {error && <p role="alert" className="text-caption text-destructive">{text.failed}</p>}
    <div className="flex gap-2">
      <Button type="button" size="sm" disabled={!name.trim() || create.isPending} aria-busy={create.isPending} onClick={() => void submit()}>{text.create}</Button>
      <Button type="button" size="sm" variant="ghost" disabled={create.isPending} onClick={onCancel}>{text.cancel}</Button>
    </div>
  </div>;
}

export function KunCreateProjectLabel() { return <>{useLabels().create}</>; }

export function KunChildSummary({ children }: { children: Issue[] }) {
  const enabled = useKunIssueActions();
  const text = useLabels();
  const blocked = children.filter((child) => (child.status_category ?? child.status) === "blocked").length;
  return enabled && blocked > 0 ? <span className="text-caption text-destructive">{text.blocked}: {blocked}</span> : null;
}

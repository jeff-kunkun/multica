"use client";
import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { api } from "@multica/core/api";
import { useWorkspaceId } from "@multica/core/hooks";
import { Button } from "@multica/ui/components/ui/button";
import { useLocale } from "../../i18n";

const copy = {
  en: ["Export redacted logs", "Export failed"],
  "zh-Hans": ["导出脱敏日志", "导出失败"],
  "zh-Hant": ["匯出脫敏日誌", "匯出失敗"],
  ja: ["マスク済みログを出力", "出力に失敗しました"],
  ko: ["민감 정보 제거 로그 내보내기", "내보내기 실패"],
  fr: ["Exporter les journaux expurgés", "Échec de l’export"],
  es: ["Exportar registros censurados", "Error de exportación"],
  ru: ["Экспорт обезличенных журналов", "Ошибка экспорта"],
};
export function KunLogExportButton({ taskId }: { taskId: string }) {
  const wsId = useWorkspaceId();
  const locale = useLocale();
  const [label, failed] = copy[locale as keyof typeof copy] ?? copy.en;
  const [pending, setPending] = useState(false);
  const [error, setError] = useState(false);
  const { data } = useQuery({
    queryKey: ["kun-log-export", wsId, "config"], queryFn: () => api.kunLogExport.config(),
    enabled: !!wsId, retry: false, staleTime: 60_000,
  });
  const download = async () => {
    if (pending) return;
    setPending(true); setError(false);
    try {
      const bundle = await api.kunLogExport.bundle(taskId);
      const url = URL.createObjectURL(new Blob([JSON.stringify(bundle, null, 2) + "\n"], { type: "application/json" }));
      const anchor = document.createElement("a");
      anchor.href = url;
      anchor.download = `log-export-${taskId.replace(/[^a-zA-Z0-9-]/g, "")}.json`;
      document.body.appendChild(anchor); anchor.click(); anchor.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1_000);
    } catch { setError(true); }
    finally { setPending(false); }
  };
  if (data?.enabled !== true) return null;
  return <div className="flex items-center gap-2">
    <Button type="button" size="sm" variant="ghost" disabled={pending} aria-busy={pending} onClick={() => void download()}>{label}</Button>
    {error && <span role="alert" className="text-caption text-destructive">{failed}</span>}
  </div>;
}

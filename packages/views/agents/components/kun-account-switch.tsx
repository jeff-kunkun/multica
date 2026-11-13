"use client";

import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { api } from "@multica/core/api";
import { kunAccounts } from "@multica/core/agents";
import type { Agent, AgentRuntime } from "@multica/core/types";
import { useLocale } from "../../i18n";

const copy: Record<string, { account: string; next: string; exhausted: string; failed: string }> = {
  en: { account: "CLI account", next: "Applies to the next run.", exhausted: "Quota exhausted", failed: "Account could not be saved" },
  "zh-Hans": { account: "CLI 账号", next: "下次运行生效。", exhausted: "额度用尽", failed: "账号保存失败" },
  "zh-Hant": { account: "CLI 帳號", next: "下次執行生效。", exhausted: "額度用盡", failed: "帳號儲存失敗" },
  ja: { account: "CLI アカウント", next: "次回の実行に適用されます。", exhausted: "利用枠を消費", failed: "アカウントを保存できませんでした" },
  ko: { account: "CLI 계정", next: "다음 실행에 적용됩니다.", exhausted: "할당량 소진", failed: "계정을 저장하지 못했습니다" },
  fr: { account: "Compte CLI", next: "Appliqué à la prochaine exécution.", exhausted: "Quota épuisé", failed: "Échec de l’enregistrement du compte" },
  es: { account: "Cuenta CLI", next: "Se aplica a la próxima ejecución.", exhausted: "Cuota agotada", failed: "No se pudo guardar la cuenta" },
  ru: { account: "Аккаунт CLI", next: "Применяется к следующему запуску.", exhausted: "Квота исчерпана", failed: "Не удалось сохранить аккаунт" },
};

export function KunAccountSwitch({ agent, runtime, canEdit, onUpdate }: {
  agent: Agent; runtime: AgentRuntime | null; canEdit: boolean;
  onUpdate: (id: string, data: Record<string, unknown>) => Promise<void>;
}) {
  const locale = useLocale();
  const text = copy[locale] ?? copy.en!;
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const provider = runtime?.provider;
  const accounts = runtime ? kunAccounts(runtime.metadata).filter((row) => row.cli === provider) : [];
  const config = useQuery({
    queryKey: ["kun-account-config", api.getBaseUrl()],
    queryFn: () => api.kunAccountSwitchEnabled(),
    staleTime: 30_000, refetchInterval: 30_000, retry: false,
    enabled: canEdit && accounts.length > 0,
  });
  if (config.data !== true || !canEdit || !accounts.length || (provider !== "claude" && provider !== "dsh")) return null;
  const key = `${provider}_slots`;
  const raw = agent.runtime_config?.[key];
  const slots = typeof raw === "object" && raw !== null && !Array.isArray(raw) ? raw : {};
  const active = "active_account" in slots && typeof slots.active_account === "number" ? slots.active_account : 0;
  const autoSwitch = "auto_switch" in slots && slots.auto_switch === true;
  const extra = locale.startsWith("zh") ? {
    auto: "额度用尽后，下次运行自动使用其他已登录账号",
    hint: "先在运行这名智能体的机器上，用各账号独立目录登录 CLI。此处只选择已有账号；登录状态仅表示发现了凭据文件。",
    unsigned: "未发现登录文件", inherit: "沿用现有环境", missing: "目录不可用",
  } : {
    auto: "After quota exhaustion, use another signed-in account on the next run",
    hint: "Log in to the CLI on this agent’s host using a separate directory for each account. Select existing accounts here; login detection only checks for a credential file.",
    unsigned: "No login file found", inherit: "Use existing environment", missing: "Directory unavailable",
  };
  const save = async (updates: Record<string, unknown>) => {
    setPending(true); setError("");
    try {
      await onUpdate(agent.id, { runtime_config: { ...agent.runtime_config, [key]: { ...slots, accounts: accounts.map((row) => row.account), ...updates } } });
    } catch { setError(text.failed); }
    finally { setPending(false); }
  };
  return (
    <div className="mb-6 space-y-2">
      <label className="flex flex-col gap-2 text-sm">
        {text.account}
        <select aria-label={text.account} value={active} disabled={pending} className="rounded-md border bg-background p-2" onChange={(event) => void save({ active_account: Number(event.target.value) })}>
          <option value={0}>{extra.inherit}</option>
          {active > 0 && !accounts.some((row) => row.account === active) && <option value={active}>#{active} · {extra.missing}</option>}
          {accounts.map((row) => <option key={row.account} value={row.account}>{provider} #{row.account}{!row.signed_in ? ` · ${extra.unsigned}` : ""}{row.quota_reset_at > Date.now() / 1000 ? ` · ${text.exhausted}` : ""}</option>)}
        </select>
      </label>
      <label className="flex gap-2 text-sm">
        <input type="checkbox" checked={autoSwitch} disabled={pending || active === 0} onChange={(event) => void save({ auto_switch: event.target.checked })} />
        {extra.auto}
      </label>
      <p className="text-sm text-muted-foreground">{text.next}</p>
      <p className="text-sm text-muted-foreground">{extra.hint}</p>
      {error && <p role="alert">{error}</p>}
    </div>
  );
}

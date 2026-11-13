import { useEffect, useState } from "react";
import { Button } from "@multica/ui/components/ui/button";
import { Input } from "@multica/ui/components/ui/input";
import { useLocale } from "@multica/views/i18n";
import { Server } from "@multica/ui/icons";
import type { KunDesktopAPI, KunServerInfo } from "../../../shared/kun-server-config";

function KunSettingsForm() {
  const api = window.kunDesktopAPI!;
  const zh = useLocale().startsWith("zh");
  const [info, setInfo] = useState<KunServerInfo>();
  const [url, setUrl] = useState("");
  const [target, setTarget] = useState<"builtin" | "official" | "url">("url");
  const [disk, setDisk] = useState<Awaited<ReturnType<KunDesktopAPI["disk"]>>>();
  const [error, setError] = useState("");
  const [confirmed, setConfirmed] = useState(false);
  const [busy, setBusy] = useState(false);
  const refreshDisk = () => api.disk().then(setDisk).catch((e: Error) => setError(e.message));
  useEffect(() => {
    api.info().then((value) => { setInfo(value); setUrl(value.current?.apiUrl ?? ""); }).catch((e: Error) => setError(e.message));
    void refreshDisk();
  }, [api]);

  const save = async () => {
    setBusy(true);
    setError("");
    try {
      // Stop must succeed before replacing endpoints or discarding credentials.
      const stopped = await window.daemonAPI.stop();
      if (!stopped.success) throw new Error(stopped.error || "Could not stop the local daemon");
      const result = await api.save(target === "url" ? { type: "url", url } : { type: target });
      if (!result.ok) throw new Error(result.error);
      await api.restart();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setBusy(false);
    }
  };

  return <div className="space-y-4 p-4 text-body">
    <p className="break-all">{zh ? "当前服务器：" : "Current server: "}{info?.current?.apiUrl ?? "—"}</p>
    <label className="block space-y-2">
      <span>{zh ? "切换到" : "Switch to"}</span>
      <select className="block w-full rounded-md border bg-background p-2" value={target} onChange={(e) => setTarget(e.target.value as typeof target)}>
        <option value="url">{zh ? "自定义服务器" : "Custom server"}</option>
        <option value="builtin">{zh ? "内置自建站" : "Built-in self-hosted server"}</option>
        <option value="official">Multica Cloud</option>
      </select>
    </label>
    {target === "url" ? <label className="block space-y-2">
      <span>{zh ? "服务器地址" : "Server URL"}</span>
      <Input type="url" value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://multica.example.com" />
    </label> : <p className="break-all text-muted-foreground">{target === "official" ? info?.official.apiUrl : info?.builtinDefault?.apiUrl}</p>}
    <label className="flex items-start gap-2">
      <input type="checkbox" checked={confirmed} onChange={(e) => setConfirmed(e.target.checked)} />
      <span>{zh ? "切换会停止本机守护进程、退出登录并清除本机缓存和草稿，然后重启。" : "Switching stops the local daemon, signs out, clears local caches and drafts, and restarts the app."}</span>
    </label>
    {info?.isDev && <p>{zh ? "开发模式使用 VITE_API_URL，请在打包的应用中切换。" : "Development uses VITE_API_URL. Switch servers in a packaged app."}</p>}
    <Button disabled={!info || info.isDev || !confirmed || busy || (target === "url" && !url.trim())} onClick={save}>
      {zh ? "保存并重启" : "Save and restart"}
    </Button>
    {window.desktopAPI.appInfo.os === "macos" && <div className="space-y-3 border-t pt-4">
      <h3 className="font-medium">{zh ? "完全磁盘访问权限" : "Full Disk Access"}</h3>
      <p>{disk?.status === "granted" ? (zh ? "已检测到权限。" : "Access detected.") : (zh ? `在系统设置 → 隐私与安全性 → 完全磁盘访问权限中，点 + 添加 ${disk?.appName ?? "Multica"} 并开启。退出并重新打开应用后，再检查权限。` : `In System Settings → Privacy & Security → Full Disk Access, use + to add ${disk?.appName ?? "Multica"} and enable it. Quit and reopen the app, then check again.`)}</p>
      <p className="text-muted-foreground">{zh ? "此检查只反映桌面应用；独立启动的终端或守护进程需要各自获得权限。" : "This check covers the desktop app. Independently launched terminals or daemons need their own permission."}</p>
      <div className="flex gap-2">
        <Button variant="outline" onClick={() => api.openDisk().catch((e: Error) => setError(e.message))}>{zh ? "打开系统设置" : "Open System Settings"}</Button>
        <Button variant="outline" onClick={refreshDisk}>{zh ? "重新检查" : "Check again"}</Button>
      </div>
    </div>}
    {error && <p role="alert" className="text-destructive">{error}</p>}
  </div>;
}

export function KunDesktopSettings({ compact = false }: { compact?: boolean }) {
  const locale = useLocale();
  if (!window.kunDesktopAPI?.enabled) return null;
  if (!compact) return <KunSettingsForm />;
  return <details className="mx-auto w-full max-w-md overflow-auto px-4 pb-4 text-body">
    <summary className="cursor-pointer">{locale.startsWith("zh") ? "服务器与磁盘权限" : "Server and disk access"}</summary>
    <KunSettingsForm />
  </details>;
}

export function kunDesktopSettingsTabs() {
  return window.kunDesktopAPI?.enabled ? [{
    value: "kun-server", label: "Server / 服务器", icon: Server, content: <KunDesktopSettings />,
  }] : [];
}

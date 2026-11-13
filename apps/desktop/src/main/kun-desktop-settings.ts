import { app, BrowserWindow, ipcMain, session, shell } from "electron";
import { access, mkdir, open, rename, writeFile } from "fs/promises";
import { dirname } from "path";
import { desktopConfigPath } from "./runtime-config-loader";
import { DEFAULT_RUNTIME_CONFIG, type RuntimeConfigResult } from "../shared/runtime-config";
import {
  kunDefaultRuntimeConfigResult,
  kunRuntimeConfigFromServerUrl,
  type KunServerTarget,
} from "../shared/kun-server-config";

const buildEnv = import.meta.env as ImportMetaEnv & {
  VITE_KUN_DESKTOP_SERVER?: string;
  VITE_KUN_DEFAULT_SERVER_URL?: string;
};
export function kunDesktopEnabled(): boolean {
  return process.env.MULTICA_KUN_DESKTOP_SERVER === "1" || buildEnv.VITE_KUN_DESKTOP_SERVER === "1";
}

export function kunDesktopDefault(): RuntimeConfigResult {
  return kunDefaultRuntimeConfigResult(
    process.env.MULTICA_KUN_DEFAULT_SERVER_URL || buildEnv.VITE_KUN_DEFAULT_SERVER_URL || "https://ai.ferryway.cc",
  );
}

export async function kunWriteServer(configPath: string, target: unknown): Promise<RuntimeConfigResult> {
  if (!target || typeof target !== "object" || !("type" in target)) throw new Error("Invalid server target");
  const input = target as KunServerTarget;
  const result = input.type === "builtin" ? kunDesktopDefault()
    : input.type === "official" ? { ok: true as const, config: { ...DEFAULT_RUNTIME_CONFIG } }
    : input.type === "url" && typeof input.url === "string"
      ? { ok: true as const, config: kunRuntimeConfigFromServerUrl(input.url) }
      : null;
  if (!result) throw new Error("Invalid server target");
  if (!result.ok) throw new Error(result.error.message);
  await mkdir(dirname(configPath), { recursive: true });
  const temporary = `${configPath}.kun-tmp`;
  await writeFile(temporary, `${JSON.stringify(result.config, null, 2)}\n`, { mode: 0o600 });
  await rename(temporary, configPath);
  return result;
}

export async function kunProbeFullDiskAccess(
  platform: string = process.platform,
  home = app.getPath("home"),
  openFile: (path: string) => Promise<{ close(): Promise<void> }> = (path) => open(path, "r"),
): Promise<"granted" | "missing" | "unknown" | "unsupported"> {
  if (platform !== "darwin") return "unsupported";
  try {
    // Open and close only; never read the protected database's contents.
    const handle = await openFile(`${home}/Library/Application Support/com.apple.TCC/TCC.db`);
    await handle.close();
    return "granted";
  } catch (error) {
    const code = (error as NodeJS.ErrnoException).code;
    return code === "EPERM" || code === "EACCES" ? "missing" : "unknown";
  }
}

export function kunSetupDesktopSettings(current: RuntimeConfigResult, isDev: boolean): void {
  ipcMain.on("kun27:enabled", (event) => { event.returnValue = kunDesktopEnabled(); });
  if (!kunDesktopEnabled()) return;
  ipcMain.handle("kun27:info", async () => {
    const configPath = desktopConfigPath();
    const builtin = kunDesktopDefault();
    return {
      current: current.ok ? current.config : null,
      builtinDefault: builtin.ok ? builtin.config : null,
      official: DEFAULT_RUNTIME_CONFIG,
      configPath,
      configFileExists: await access(configPath).then(() => true, () => false),
      isDev,
    };
  });
  ipcMain.handle("kun27:save", async (_event, target: unknown) => {
    if (isDev) return { ok: false, error: "Development uses VITE_API_URL. Switch in a packaged app." };
    try { return await kunWriteServer(desktopConfigPath(), target); }
    catch (error) { return { ok: false, error: error instanceof Error ? error.message : String(error) }; }
  });
  ipcMain.handle("kun27:restart", async () => {
    // Daemon stop is awaited by the caller before this point. Tear down every
    // renderer before clearing storage so another window cannot re-persist it.
    for (const window of BrowserWindow.getAllWindows()) window.destroy();
    await session.defaultSession.clearStorageData();
    app.relaunch();
    app.exit(0);
  });
  ipcMain.handle("kun27:disk", async () => ({ status: await kunProbeFullDiskAccess(), appName: app.getName() }));
  ipcMain.handle("kun27:open-disk", async () => {
    if (process.platform !== "darwin") return;
    // eslint-disable-next-line no-restricted-syntax -- fixed OS settings destination
    await shell.openExternal("x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles");
  });
}

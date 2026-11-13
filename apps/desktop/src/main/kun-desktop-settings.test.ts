// @vitest-environment node
import { afterEach, describe, expect, it, vi } from "vitest";
import { mkdtemp, readFile, rm, writeFile } from "fs/promises";
import { tmpdir } from "os";
import { join } from "path";
vi.mock("electron", () => ({ app: { getPath: () => "/unused" }, ipcMain: {}, BrowserWindow: {}, session: {}, shell: {} }));
import { loadRuntimeConfig } from "./runtime-config-loader";
import { kunDesktopDefault, kunProbeFullDiskAccess, kunWriteServer } from "./kun-desktop-settings";
import { DEFAULT_RUNTIME_CONFIG, parseRuntimeConfig } from "../shared/runtime-config";
import { kunRuntimeConfigFromServerUrl } from "../shared/kun-server-config";

describe("kunpatch 27", () => {
  const dirs: string[] = [];
  afterEach(async () => { vi.unstubAllEnvs(); await Promise.all(dirs.splice(0).map((dir) => rm(dir, { recursive: true, force: true }))); });
  async function path() { const dir = await mkdtemp(join(tmpdir(), "kun27-")); dirs.push(dir); return join(dir, "desktop.json"); }

  it("keeps official fallback off, self-hosted on, and honors an explicit file", async () => {
    const configPath = await path();
    vi.stubEnv("MULTICA_KUN_DESKTOP_SERVER", "0");
    expect(await loadRuntimeConfig({ configPath, isDev: false, env: {} })).toEqual({ ok: true, config: DEFAULT_RUNTIME_CONFIG });
    vi.stubEnv("MULTICA_KUN_DESKTOP_SERVER", "1");
    expect(await loadRuntimeConfig({ configPath, isDev: false, env: {} })).toEqual(kunDesktopDefault());
    await kunWriteServer(configPath, { type: "official" });
    expect(await loadRuntimeConfig({ configPath, isDev: false, env: {} })).toEqual({ ok: true, config: DEFAULT_RUNTIME_CONFIG });
  });
  it("writes selected endpoints atomically and preserves a valid config on rejected input", async () => {
    const configPath = await path();
    await kunWriteServer(configPath, { type: "url", url: "https://user:pass@api.example.com/path?q=secret#fragment" });
    const config = parseRuntimeConfig(await readFile(configPath, "utf8"));
    expect(config).toEqual({ schemaVersion: 1, apiUrl: "https://api.example.com", wsUrl: "wss://api.example.com/ws", appUrl: "https://example.com" });
    await expect(kunWriteServer(configPath, { type: "url", url: "file:///etc/passwd" })).rejects.toThrow(/http/);
    expect(parseRuntimeConfig(await readFile(configPath, "utf8"))).toEqual(config);
    await kunWriteServer(configPath, { type: "builtin" });
    expect(await loadRuntimeConfig({ configPath, isDev: false, env: {} })).toEqual(kunDesktopDefault());
  });
  it("blocks invalid default and malformed files, and preserves dev endpoint behavior", async () => {
    vi.stubEnv("MULTICA_KUN_DESKTOP_SERVER", "1");
    vi.stubEnv("MULTICA_KUN_DEFAULT_SERVER_URL", "not-a-url");
    const configPath = await path();
    expect((await loadRuntimeConfig({ configPath, isDev: false, env: {} })).ok).toBe(false);
    await writeFile(configPath, "bad json");
    expect((await loadRuntimeConfig({ configPath, isDev: false, env: {} })).ok).toBe(false);
    const dev = await loadRuntimeConfig({ configPath, isDev: true, env: { apiUrl: "http://localhost:8080" } });
    expect(dev.ok && dev.config.apiUrl).toBe("http://localhost:8080");
    expect(kunRuntimeConfigFromServerUrl("https://multica.ai")).toEqual(DEFAULT_RUNTIME_CONFIG);
  });
  it("only probes on macOS, closes handles, and reports missing/unknown accurately", async () => {
    const close = vi.fn(async () => {});
    const open = vi.fn(async () => ({ close }));
    expect(await kunProbeFullDiskAccess("linux", "/test", open)).toBe("unsupported");
    expect(open).not.toHaveBeenCalled();
    expect(await kunProbeFullDiskAccess("darwin", "/test", open)).toBe("granted");
    expect(close).toHaveBeenCalledOnce();
    for (const code of ["EPERM", "EACCES", "ENOENT"]) {
      const failed = async () => { throw Object.assign(new Error("probe"), { code }); };
      expect(await kunProbeFullDiskAccess("darwin", "/test", failed)).toBe(code === "ENOENT" ? "unknown" : "missing");
    }
  });
});

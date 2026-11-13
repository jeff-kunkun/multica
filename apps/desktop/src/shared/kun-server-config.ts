// kunpatch 27: desktop default server + server switcher (pure helpers).
//
// The desktop already reads ~/.multica/desktop.json (official runtime config).
// This patch only adds:
//   - a build-time default used when that file is absent
//     (VITE_KUN_DEFAULT_SERVER_URL; unset = official behaviour), and
//   - helpers the settings tab / main process use to write that file.
import {
  DEFAULT_RUNTIME_CONFIG,
  deriveAppUrl,
  deriveWsUrl,
  type RuntimeConfig,
  type RuntimeConfigResult,
} from "./runtime-config";

const OFFICIAL_CLOUD_HOSTS = new Set([
  "api.multica.ai",
  "multica.ai",
  "www.multica.ai",
]);

/**
 * Build a runtime config from a user-entered server URL.
 *
 * Official cloud hosts resolve to DEFAULT_RUNTIME_CONFIG. Any other http(s)
 * origin becomes apiUrl; wsUrl/appUrl are derived the same way the official
 * desktop.json parser derives them. Credentials, path, query and hash are
 * dropped so desktop.json never stores secrets.
 */
export function kunRuntimeConfigFromServerUrl(raw: string): RuntimeConfig {
  const trimmed = raw.trim();
  if (!trimmed) throw new Error("Server URL is required");

  let url: URL;
  try {
    url = new URL(trimmed);
  } catch {
    throw new Error("Server URL must be a valid http or https URL");
  }
  if (url.protocol !== "http:" && url.protocol !== "https:") {
    throw new Error("Server URL must use http or https");
  }
  if (!url.hostname) throw new Error("Server URL must include a host");

  const host = url.hostname.replace(/\.$/, "").toLowerCase();
  if (OFFICIAL_CLOUD_HOSTS.has(host)) return { ...DEFAULT_RUNTIME_CONFIG };

  const apiUrl = `${url.protocol}//${url.host}`;
  return {
    schemaVersion: 1,
    apiUrl,
    wsUrl: deriveWsUrl(apiUrl),
    appUrl: deriveAppUrl(apiUrl),
  };
}

/**
 * Config used when ~/.multica/desktop.json does not exist.
 * `raw` is the build-time VITE_KUN_DEFAULT_SERVER_URL; empty/unset keeps the
 * official default (official cloud). An invalid build value is reported as a
 * blocking config error instead of silently connecting to the official cloud.
 */
export function kunDefaultRuntimeConfigResult(
  raw: string | undefined,
): RuntimeConfigResult {
  const value = raw?.trim();
  if (!value) return { ok: true, config: { ...DEFAULT_RUNTIME_CONFIG } };
  try {
    return { ok: true, config: kunRuntimeConfigFromServerUrl(value) };
  } catch (err) {
    return {
      ok: false,
      error: {
        message: `Invalid build-time VITE_KUN_DEFAULT_SERVER_URL: ${
          err instanceof Error ? err.message : String(err)
        }`,
      },
    };
  }
}

export function kunIsOfficialCloud(config: RuntimeConfig): boolean {
  return config.apiUrl === DEFAULT_RUNTIME_CONFIG.apiUrl;
}

export function kunSameServer(a: RuntimeConfig, b: RuntimeConfig): boolean {
  return a.apiUrl === b.apiUrl && a.wsUrl === b.wsUrl && a.appUrl === b.appUrl;
}

/** What the settings tab can switch to. */
export type KunServerTarget =
  | { type: "builtin" }
  | { type: "official" }
  | { type: "url"; url: string };

export interface KunServerInfo {
  /** Config the running session booted with (null if boot config failed). */
  current: RuntimeConfig | null;
  /** Build-time default (null when the build did not set one). */
  builtinDefault: RuntimeConfig | null;
  official: RuntimeConfig;
  /** Path of desktop.json. */
  configPath: string;
  /** Whether desktop.json exists right now. */
  configFileExists: boolean;
  /** Dev builds read VITE_API_URL instead of desktop.json. */
  isDev: boolean;
}

export type KunServerSwitchResult =
  | { ok: true; config: RuntimeConfig }
  | { ok: false; error: string };

export interface KunDesktopAPI {
  enabled: boolean;
  info(): Promise<KunServerInfo>;
  save(target: KunServerTarget): Promise<KunServerSwitchResult>;
  restart(): Promise<void>;
  disk(): Promise<{ status: "granted" | "missing" | "unknown" | "unsupported"; appName: string }>;
  openDisk(): Promise<void>;
}

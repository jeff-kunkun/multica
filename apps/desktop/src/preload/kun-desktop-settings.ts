import { contextBridge, ipcRenderer } from "electron";
import type { KunDesktopAPI } from "../shared/kun-server-config";

export function kunExposeDesktopSettings(): void {
  const api: KunDesktopAPI = {
    enabled: ipcRenderer.sendSync("kun27:enabled") === true,
    info: () => ipcRenderer.invoke("kun27:info"),
    save: (target) => ipcRenderer.invoke("kun27:save", target),
    restart: () => ipcRenderer.invoke("kun27:restart"),
    disk: () => ipcRenderer.invoke("kun27:disk"),
    openDisk: () => ipcRenderer.invoke("kun27:open-disk"),
  };
  if (process.contextIsolated) contextBridge.exposeInMainWorld("kunDesktopAPI", api);
  else Object.assign(window, { kunDesktopAPI: api });
}

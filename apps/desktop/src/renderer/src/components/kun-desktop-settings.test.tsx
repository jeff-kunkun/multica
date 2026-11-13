import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { KunDesktopSettings } from "./kun-desktop-settings";
vi.mock("@multica/views/i18n", () => ({ useLocale: () => "en" }));
const config = { schemaVersion: 1 as const, apiUrl: "https://old.example", wsUrl: "wss://old.example/ws", appUrl: "https://old.example" };
beforeEach(() => {
  Object.assign(window, {
    desktopAPI: { appInfo: { os: "macos" } },
    daemonAPI: { stop: vi.fn(async () => ({ success: true })) },
    kunDesktopAPI: {
      enabled: true,
      info: vi.fn(async () => ({ current: config, builtinDefault: config, official: config, isDev: false })),
      disk: vi.fn(async () => ({ status: "missing", appName: "Multica" })),
      openDisk: vi.fn(async () => {}),
      save: vi.fn(async () => ({ ok: true, config })),
      restart: vi.fn(async () => {}),
    },
  });
});
afterEach(cleanup);
it("hides when disabled", () => {
  window.kunDesktopAPI!.enabled = false;
  const { container } = render(<KunDesktopSettings />);
  expect(container).toBeEmptyDOMElement();
});
it("connects the settings form to stop, save and restart, and opens macOS settings", async () => {
  render(<KunDesktopSettings />);
  await screen.findByDisplayValue(config.apiUrl);
  fireEvent.change(screen.getByLabelText("Server URL"), { target: { value: "https://new.example" } });
  expect(screen.getByText("Save and restart")).toBeDisabled();
  fireEvent.click(screen.getByRole("checkbox"));
  fireEvent.click(screen.getByText("Save and restart"));
  await waitFor(() => expect(window.kunDesktopAPI!.restart).toHaveBeenCalledOnce());
  expect(window.kunDesktopAPI!.save).toHaveBeenCalledWith({ type: "url", url: "https://new.example" });
  expect(vi.mocked(window.daemonAPI.stop).mock.invocationCallOrder[0]).toBeLessThan(vi.mocked(window.kunDesktopAPI!.save).mock.invocationCallOrder[0]!);
  fireEvent.click(screen.getByText("Open System Settings"));
  await waitFor(() => expect(window.kunDesktopAPI!.openDisk).toHaveBeenCalledOnce());
});
it("keeps the old config when daemon stop fails and shows the failure", async () => {
  vi.mocked(window.daemonAPI.stop).mockResolvedValue({ success: false, error: "Daemon busy" });
  render(<KunDesktopSettings />);
  await screen.findByDisplayValue(config.apiUrl);
  fireEvent.click(screen.getByRole("checkbox"));
  fireEvent.click(screen.getByText("Save and restart"));
  expect(await screen.findByRole("alert")).toHaveTextContent("Daemon busy");
  expect(window.kunDesktopAPI!.save).not.toHaveBeenCalled();
  expect(window.kunDesktopAPI!.restart).not.toHaveBeenCalled();
});
it("retains form input and reports save failures without restarting", async () => {
  vi.mocked(window.kunDesktopAPI!.save).mockResolvedValue({ ok: false, error: "Config is read-only" });
  render(<KunDesktopSettings />);
  await screen.findByDisplayValue(config.apiUrl);
  fireEvent.click(screen.getByRole("checkbox"));
  fireEvent.click(screen.getByText("Save and restart"));
  expect(await screen.findByRole("alert")).toHaveTextContent("Config is read-only");
  expect(screen.getByDisplayValue(config.apiUrl)).toBeInTheDocument();
  expect(window.kunDesktopAPI!.restart).not.toHaveBeenCalled();
});

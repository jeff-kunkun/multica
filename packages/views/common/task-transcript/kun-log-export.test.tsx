// @vitest-environment jsdom
import { fireEvent, render, screen, waitFor, cleanup } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { api } from "@multica/core/api";
import { KunLogExportButton } from "./kun-log-export";

vi.mock("@multica/core/api", () => ({ api: { kunLogExport: { config: vi.fn(), bundle: vi.fn() } } }));
vi.mock("@multica/core/hooks", () => ({ useWorkspaceId: () => "workspace-1" }));
vi.mock("../../i18n", () => ({ useLocale: () => "en" }));

function show() {
  return render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
    <KunLogExportButton taskId="run-1" />
  </QueryClientProvider>);
}

beforeEach(() => {
  vi.mocked(api.kunLogExport.config).mockResolvedValue({ enabled: true });
});
afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.clearAllMocks(); });

it("hides the action when the server disables export", async () => {
  vi.mocked(api.kunLogExport.config).mockResolvedValue({ enabled: false });
  show();
  await waitFor(() => expect(api.kunLogExport.config).toHaveBeenCalled());
  expect(screen.queryByRole("button")).toBeNull();
});

it("downloads the server's redacted bundle and releases the object URL", async () => {
  const data = { format: "multica.log-export", entries: [] } as unknown as Awaited<ReturnType<typeof api.kunLogExport.bundle>>;
  vi.mocked(api.kunLogExport.bundle).mockResolvedValue(data);
  Object.defineProperty(URL, "createObjectURL", { value: vi.fn(() => "blob:synthetic-download"), configurable: true });
  Object.defineProperty(URL, "revokeObjectURL", { value: vi.fn(), configurable: true });
  const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
  show();
  fireEvent.click(await screen.findByRole("button", { name: "Export redacted logs" }));
  await waitFor(() => expect(click).toHaveBeenCalledOnce());
  expect(api.kunLogExport.bundle).toHaveBeenCalledWith("run-1");
  expect(URL.createObjectURL).toHaveBeenCalledWith(expect.any(Blob));
  expect((click.mock.instances[0] as HTMLAnchorElement | undefined)?.download).toBe("log-export-run-1.json");
  await waitFor(() => expect(URL.revokeObjectURL).toHaveBeenCalledWith("blob:synthetic-download"), { timeout: 2000 });
});

it("reports a failed export without creating a download", async () => {
  vi.mocked(api.kunLogExport.bundle).mockRejectedValue(new Error("access denied"));
  const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
  show();
  fireEvent.click(await screen.findByRole("button", { name: "Export redacted logs" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("Export failed");
  expect(click).not.toHaveBeenCalled();
});

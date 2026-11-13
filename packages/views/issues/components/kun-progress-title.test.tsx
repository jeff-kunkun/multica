import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { KunProgressTitle } from "./kun-progress-title";

const mocks = vi.hoisted(() => ({ enabled: vi.fn(), read: vi.fn(), write: vi.fn() }));
vi.mock("@multica/core/api", () => ({ api: { kunProgressTitle: mocks, getBaseUrl: () => "https://example.test" } }));
vi.mock("@multica/core/hooks", () => ({ useWorkspaceId: () => "workspace-1" }));
vi.mock("../../i18n", () => ({ useLocale: () => "en" }));
const line = { text: "API ready", tone: "working", updatedAt: "2026-11-13T18:00:00Z" };
const clients: QueryClient[] = [];
function setup(kind: "issue" | "chat" = "issue") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  clients.push(client);
  const view = (id: string) => <QueryClientProvider client={client}><KunProgressTitle kind={kind} id={id} /></QueryClientProvider>;
  return { ...render(view("one")), view };
}
beforeEach(() => {
  vi.resetAllMocks();
  mocks.enabled.mockResolvedValue(true);
  mocks.read.mockResolvedValue({ current: line, progress: [line] });
  mocks.write.mockResolvedValue({ current: line, progress: [] });
});
afterEach(() => { cleanup(); clients.splice(0).forEach((client) => client.clear()); });

it("renders nothing and never reads progress when disabled", async () => {
  mocks.enabled.mockResolvedValue(false);
  const { container } = setup();
  await waitFor(() => expect(mocks.enabled).toHaveBeenCalledOnce());
  expect(container).toBeEmptyDOMElement();
  expect(mocks.read).not.toHaveBeenCalled();
});

it.each(["issue", "chat"] as const)("edits %s progress, reads history, and clears drafts on target change", async (kind) => {
  const { container, rerender, view } = setup(kind);
  await screen.findByText("API ready");
  const details = container.querySelector("details")!;
  details.open = true;
  fireEvent(details, new Event("toggle"));
  await waitFor(() => expect(mocks.read).toHaveBeenCalledWith({ kind, id: "one" }, true));
  fireEvent.change(screen.getByLabelText("Progress title"), { target: { value: "Ready for review" } });
  fireEvent.change(screen.getByLabelText("Progress tone"), { target: { value: "waiting" } });
  fireEvent.submit(container.querySelector("form")!);
  await waitFor(() => expect(mocks.write).toHaveBeenCalledWith({ kind, id: "one" }, "Ready for review", "waiting"));
  await waitFor(() => expect(screen.getByLabelText("Progress title")).toHaveValue(""));
  fireEvent.change(screen.getByLabelText("Progress title"), { target: { value: "belongs to old target" } });
  rerender(view("two"));
  expect(screen.getByLabelText("Progress title")).toHaveValue("");
  expect(container.querySelector("details")).not.toHaveAttribute("open");
});

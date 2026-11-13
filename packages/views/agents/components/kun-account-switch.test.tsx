import { afterEach, beforeEach, describe, it, expect, vi } from "vitest";
import { cleanup, fireEvent, render as renderView, screen, waitFor } from "@testing-library/react";
import type { ReactElement } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";

const enabled = vi.hoisted(() => vi.fn());
vi.mock("@multica/core/api", () => ({ api: { getBaseUrl: () => "https://example.test", kunAccountSwitchEnabled: enabled } }));
const clients: QueryClient[] = [];
function render(element: ReactElement) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  clients.push(client);
  const wrap = (child: ReactElement) => <QueryClientProvider client={client}>{child}</QueryClientProvider>;
  const view = renderView(wrap(element));
  return { ...view, rerender: (next: ReactElement) => view.rerender(wrap(next)) };
}
beforeEach(() => enabled.mockResolvedValue(true));
afterEach(() => { cleanup(); clients.splice(0).forEach((client) => client.clear()); vi.clearAllMocks(); });
import type { Agent, AgentRuntime } from "@multica/core/types";
import { KunAccountSwitch } from "./kun-account-switch";

vi.mock("../../i18n", () => ({ useLocale: () => "en" }));

const agent = { id: "agent-kun", runtime_config: { official_key: "keep", claude_slots: { active_account: 1, accounts: [1, 2], auto_switch: false } } } as unknown as Agent;
const runtime = { provider: "claude", metadata: { kun_account_switch: true, agent_accounts: [
  { cli: "claude", account: 1, home: "/synthetic/.claude", signed_in: true },
  { cli: "claude", account: 2, home: "/synthetic/.claude-account2", signed_in: true },
  { cli: "dsh", account: 1, home: "/synthetic/.dsh", signed_in: true },
] } } as unknown as AgentRuntime;

describe("KunAccountSwitch", () => {
  it("saves account settings through the existing update callback and preserves config", async () => {
    const onUpdate = vi.fn().mockResolvedValue(undefined);
    render(<KunAccountSwitch agent={agent} runtime={runtime} canEdit onUpdate={onUpdate} />);
    await screen.findByRole("combobox");
    expect(screen.getAllByRole("option")).toHaveLength(3);
    fireEvent.change(screen.getByRole("combobox"), { target: { value: "2" } });
    await waitFor(() => expect(onUpdate).toHaveBeenCalledWith("agent-kun", { runtime_config: { official_key: "keep", claude_slots: { accounts: [1, 2], active_account: 2, auto_switch: false } } }));
    await waitFor(() => expect(screen.getByRole("checkbox")).not.toBeDisabled());
    fireEvent.click(screen.getByRole("checkbox"));
    await waitFor(() => expect(onUpdate).toHaveBeenLastCalledWith("agent-kun", { runtime_config: { official_key: "keep", claude_slots: { accounts: [1, 2], active_account: 1, auto_switch: true } } }));
  });
  it("hides when the feature, permission or provider is absent", () => {
    const onUpdate = vi.fn();
    const view = render(<KunAccountSwitch agent={agent} runtime={{ ...runtime, metadata: {} }} canEdit onUpdate={onUpdate} />);
    expect(screen.queryByRole("combobox")).toBeNull();
    view.rerender(<KunAccountSwitch agent={agent} runtime={runtime} canEdit={false} onUpdate={onUpdate} />);
    expect(screen.queryByRole("combobox")).toBeNull();
    view.rerender(<KunAccountSwitch agent={agent} runtime={{ ...runtime, provider: "codex" }} canEdit onUpdate={onUpdate} />);
    expect(screen.queryByRole("combobox")).toBeNull();
  });
  it("disables pending writes and shows a failed save", async () => {
    const onUpdate = vi.fn().mockRejectedValue(new Error("synthetic"));
    render(<KunAccountSwitch agent={agent} runtime={runtime} canEdit onUpdate={onUpdate} />);
    await screen.findByRole("combobox");
    fireEvent.change(screen.getByRole("combobox"), { target: { value: "2" } });
    expect(screen.getByRole("combobox")).toBeDisabled();
    expect(await screen.findByRole("alert")).toHaveTextContent("Account could not be saved");
    expect(screen.getByRole("combobox")).not.toBeDisabled();
  });
  it("hides stale account metadata when the server switch is disabled", async () => {
    enabled.mockResolvedValue(false);
    const { container } = render(<KunAccountSwitch agent={agent} runtime={runtime} canEdit onUpdate={vi.fn()} />);
    await waitFor(() => expect(enabled).toHaveBeenCalled());
    expect(container).toBeEmptyDOMElement();
  });
  it("supports DSH and leaves inherited environment selection explicit", async () => {
    const onUpdate = vi.fn().mockResolvedValue(undefined);
    render(<KunAccountSwitch agent={{ ...agent, runtime_config: {} }} runtime={{ ...runtime, provider: "dsh" }} canEdit onUpdate={onUpdate} />);
    await screen.findByRole("combobox");
    expect(screen.getByRole("checkbox")).toBeDisabled();
    fireEvent.change(screen.getByRole("combobox"), { target: { value: "1" } });
    await waitFor(() => expect(onUpdate).toHaveBeenCalledWith("agent-kun", { runtime_config: { dsh_slots: { accounts: [1], active_account: 1 } } }));
  });
});

import { describe, expect, it, vi, beforeEach } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { KunProjectCreate, KunSimilarIssues } from "./kun-issue-actions";

const mocks = vi.hoisted(() => ({
  config: vi.fn(), similar: vi.fn(), create: vi.fn(),
}));
vi.mock("@multica/core/api", () => ({ api: { kunIssueActions: { config: mocks.config, similar: mocks.similar } } }));
vi.mock("@multica/core/hooks", () => ({ useWorkspaceId: () => "workspace-1" }));
vi.mock("@multica/core/paths", () => ({ issueRouteRef: (issue: { id: string }) => issue.id, useWorkspacePaths: () => ({ issueDetail: (id: string) => `/issues/${id}` }) }));
vi.mock("@multica/core/projects/mutations", () => ({ useCreateProject: () => ({ isPending: false, mutateAsync: mocks.create }) }));
vi.mock("../navigation", () => ({ AppLink: ({ href, children }: { href: string; children: React.ReactNode }) => <a href={href}>{children}</a> }));
vi.mock("../i18n", () => ({ useLocale: () => "en" }));
function mount(ui: React.ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  return render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>);
}
beforeEach(() => { vi.clearAllMocks(); mocks.config.mockResolvedValue({ enabled: true }); mocks.similar.mockResolvedValue({ candidates: [] }); });

describe("kun issue actions", () => {
  it("creates a project and selects it only after success", async () => {
    const user = userEvent.setup();
    const created = vi.fn();
    mocks.create.mockResolvedValue({ id: "project-new" });
    mount(<KunProjectCreate initialName="Payment" onCreated={created} onCancel={vi.fn()} />);
    await user.click(screen.getByRole("button", { name: "Create project" }));
    await waitFor(() => expect(created).toHaveBeenCalledWith("project-new"));
    expect(mocks.create).toHaveBeenCalledWith({ title: "Payment", status: "planned" });
  });
  it("retains the draft and surfaces project creation errors", async () => {
    const user = userEvent.setup();
    const created = vi.fn();
    mocks.create.mockRejectedValue(new Error("denied"));
    mount(<KunProjectCreate initialName="Payment" onCreated={created} onCancel={vi.fn()} />);
    await user.click(screen.getByRole("button", { name: "Create project" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Project could not be created");
    expect(created).not.toHaveBeenCalled();
    expect(screen.getByLabelText("Project name")).toHaveValue("Payment");
  });
  it("shows scoped similarity links and drops old project suggestions", async () => {
    mocks.similar.mockResolvedValue({ candidates: [{ id: "issue-1", identifier: "PAY-1", title: "Retry payment", score: 0.9 }] });
    const view = mount(<KunSimilarIssues title="Retry payments" projectId="project-1" />);
    expect(await screen.findByRole("link", { name: "PAY-1 · Retry payment" })).toHaveAttribute("href", "/issues/issue-1");
    view.rerender(<QueryClientProvider client={new QueryClient()}><KunSimilarIssues title="Retry payments" projectId="project-2" /></QueryClientProvider>);
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
  });
  it("makes no similarity request when disabled", async () => {
    mocks.config.mockResolvedValue({ enabled: false });
    mount(<KunSimilarIssues title="Retry payments" projectId="project-1" />);
    await waitFor(() => expect(mocks.config).toHaveBeenCalled());
    expect(mocks.similar).not.toHaveBeenCalled();
    expect(screen.queryByRole("complementary")).not.toBeInTheDocument();
  });
});

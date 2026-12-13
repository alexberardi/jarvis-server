import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { renderPage } from "@/test/renderPage";
import AutonomyPage from "./AutonomyPage";

vi.mock("@/hooks/useAuth", () => ({
  useAuth: () => ({ activeHouseholdId: "h1" }),
}));
const api = vi.hoisted(() => ({
  getAutonomy: vi.fn(),
  putAutonomyRule: vi.fn(),
  deleteAutonomyRule: vi.fn(),
  getAutonomyActivity: vi.fn(),
  listMembers: vi.fn(),
}));
vi.mock("@/api/household", async (orig) => ({
  ...(await orig<typeof import("@/api/household")>()),
  ...api,
}));
vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const rule = {
  id: 4,
  scope: "household",
  scope_id: "",
  tool: "get_weather",
  target: "",
  effect: "allow",
  note: "Harmless",
  updated_by: 6,
  updated_at: "2026-12-13T12:00:00Z",
};
const tools = [
  {
    name: "get_weather",
    description: "The forecast",
    is_risky: false,
    run_without_confirmation: true,
  },
  {
    name: "place_order",
    description: "Buy something",
    is_risky: true,
    run_without_confirmation: false,
  },
];
const event = {
  id: 1,
  user_id: 5,
  source: "errand_step",
  source_id: "p1",
  tool: "place_order",
  effect: "ask",
  outcome: "asked",
  rule_id: null,
  reason: "auto-review: Spends money",
  created_at: "2026-12-13T12:00:00Z",
};

beforeEach(() => {
  vi.clearAllMocks();
  api.getAutonomyActivity.mockResolvedValue({
    events: [event],
    all_members: true,
  });
  api.listMembers.mockResolvedValue([
    {
      user_id: 5,
      username: "sam",
      display_name: "Sam",
      email: "",
      role: "member",
      created_at: "",
    },
  ]);
});

describe("AutonomyPage", () => {
  it("lets an admin add a rule and remove one, and shows who each action was for", async () => {
    api.getAutonomy.mockResolvedValue({ can_edit: true, rules: [rule], tools });
    api.putAutonomyRule.mockResolvedValue({
      ...rule,
      id: 5,
      tool: "place_order",
      effect: "block",
    });
    api.deleteAutonomyRule.mockResolvedValue(undefined);
    renderPage(<AutonomyPage />);
    const rules = await screen.findByRole("list", { name: "Rules" });
    expect(within(rules).getByText("get_weather")).toBeVisible();
    expect(within(rules).getByText("Every use · Harmless")).toBeVisible();
    expect(within(rules).getByText("Runs on its own")).toBeVisible();

    const save = screen.getByRole("button", { name: "Save rule" });
    expect(save).toBeDisabled();
    fireEvent.change(screen.getByLabelText("Tool"), {
      target: { value: "place_order" },
    });
    expect(screen.getByText("Buy something Marked risky.")).toBeVisible();
    fireEvent.change(screen.getByLabelText("Without asking"), {
      target: { value: "block" },
    });
    await act(async () => {
      fireEvent.click(save);
    });
    expect(api.putAutonomyRule).toHaveBeenCalledWith("h1", {
      tool: "place_order",
      effect: "block",
      note: "",
    });

    await act(async () => {
      fireEvent.click(
        screen.getByRole("button", { name: "Remove the rule for get_weather" }),
      );
    });
    expect(api.deleteAutonomyRule).toHaveBeenCalledWith("h1", 4);

    const activity = await screen.findByRole("list", { name: "Activity" });
    await waitFor(() =>
      expect(
        within(activity).getByText(/Sam · auto-review: Spends money/),
      ).toBeVisible(),
    );
    expect(within(activity).getByText("Asked")).toBeVisible();
  });

  it("shows a member the rules and their own activity, without the controls", async () => {
    api.getAutonomy.mockResolvedValue({
      can_edit: false,
      rules: [rule],
      tools,
    });
    api.getAutonomyActivity.mockResolvedValue({
      events: [event],
      all_members: false,
    });
    renderPage(<AutonomyPage />);
    await screen.findByRole("list", { name: "Rules" });
    expect(
      screen.getByText(/Only a household admin can change these/),
    ).toBeVisible();
    expect(screen.queryByRole("button", { name: "Save rule" })).toBeNull();
    expect(
      screen.queryByRole("button", { name: /Remove the rule/ }),
    ).toBeNull();
    expect(
      await screen.findByText("What Jarvis did or asked on its own for you."),
    ).toBeVisible();
    expect(api.listMembers).not.toHaveBeenCalled();
  });

  it("says when there are no rules and nothing happened yet", async () => {
    api.getAutonomy.mockResolvedValue({ can_edit: true, rules: [], tools: [] });
    api.getAutonomyActivity.mockResolvedValue({
      events: [],
      all_members: true,
    });
    renderPage(<AutonomyPage />);
    expect(await screen.findByText("No rules yet")).toBeVisible();
    expect(await screen.findByText("Nothing yet")).toBeVisible();
    expect(
      screen.getByText("No tools found: are your nodes online?"),
    ).toBeVisible();
  });
});

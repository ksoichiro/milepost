import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import type { Task } from "../../api/types";
import { statuses, tasks as fixtureTasks } from "../../test/handlers";
import { StatusDot, TaskRow } from "./TaskRow";

const [base] = fixtureTasks as [Task];

function renderRow(prBadges: Task["pr_badges"]) {
  const onSelect = vi.fn();
  const onOpen = vi.fn();
  render(
    <TaskRow
      task={{ ...base, pr_badges: prBadges }}
      selected={false}
      focusable
      editing={null}
      lookups={{ statuses, types: [], milestones: [] }}
      onSelect={onSelect}
      onOpen={onOpen}
      onEdit={vi.fn()}
      onPick={vi.fn()}
      onRename={vi.fn()}
    />,
  );
  return { onSelect, onOpen };
}

test("rendersPullRequestBadgesWithMarksAndLinks", async () => {
  const user = userEvent.setup();
  const { onSelect, onOpen } = renderRow([
    {
      number: 43,
      url: "https://github.com/o/r/pull/43",
      state: "OPEN",
      is_draft: false,
      checks: "failing",
      mergeable: "MERGEABLE",
      checked_at: new Date().toISOString(),
      watching: true,
    },
    {
      number: 41,
      url: "https://github.com/o/r/pull/41",
      state: "MERGED",
      is_draft: false,
      checks: "passing",
      mergeable: null,
      checked_at: new Date(Date.now() - 2 * 60 * 60 * 1000).toISOString(),
      watching: false,
    },
    {
      number: 12,
      url: "https://github.com/o/r/pull/12",
      state: null,
      is_draft: false,
      checks: null,
      mergeable: null,
      checked_at: null,
      watching: false,
    },
  ]);

  const open = screen.getByRole("link", { name: /#43/ });
  expect(open).toHaveAttribute("href", "https://github.com/o/r/pull/43");
  expect(open).toHaveAttribute("target", "_blank");
  expect(open).toHaveAttribute("title", "#43 Open · Checks failing · Mergeable · checked just now");
  expect(open).toHaveTextContent("#43✗");

  const merged = screen.getByRole("link", { name: /#41/ });
  expect(merged).toHaveTextContent(/^#41$/);
  expect(merged).toHaveAttribute("title", "#41 Merged · checked 2h ago");

  const unchecked = screen.getByRole("link", { name: /#12/ });
  expect(unchecked).toHaveTextContent(/^#12$/);
  expect(unchecked.querySelector("svg")).toBeNull();
  expect(open.querySelector("svg")).not.toBeNull();

  await user.click(open);
  await user.dblClick(open);
  expect(onSelect).not.toHaveBeenCalled();
  expect(onOpen).not.toHaveBeenCalled();
});

function pr(number: number): NonNullable<Task["pr_badges"]>[number] {
  return {
    number,
    url: `https://github.com/o/r/pull/${number}`,
    state: "MERGED",
    is_draft: false,
    checks: null,
    mergeable: null,
    checked_at: null,
    watching: false,
  };
}

test("hidesTheOldestPullRequestsPastTheLimitAndSaysSo", () => {
  renderRow([1, 2, 3, 4, 5, 6].map(pr));

  // The list is oldest first, so the newest three stay.
  expect(screen.getAllByRole("link").map((a) => a.textContent)).toEqual(["#4", "#5", "#6"]);
  const more = screen.getByText("+3");
  expect(more).toHaveAttribute("title", "Hidden pull requests: #1, #2, #3");
});

test("showsEveryPullRequestWithinTheLimit", () => {
  renderRow([1, 2, 3].map(pr));
  expect(screen.getAllByRole("link")).toHaveLength(3);
  expect(screen.queryByText(/^\+\d+$/)).toBeNull();
});

test("rendersNoBadgesWhenTheListOmitsThem", () => {
  renderRow(undefined);
  expect(screen.queryByRole("link")).toBeNull();
});

function renderWith(patch: Partial<Task>) {
  render(
    <TaskRow
      task={{ ...base, ...patch }}
      selected={false}
      focusable
      editing={null}
      lookups={{ statuses, types: [], milestones: [] }}
      onSelect={vi.fn()}
      onOpen={vi.fn()}
      onEdit={vi.fn()}
      onPick={vi.fn()}
      onRename={vi.fn()}
    />,
  );
  return screen.getByRole("option");
}

test.each([
  ["P0", "P0"],
  ["P1", "P1"],
  ["P2", "P2"],
  ["P3", undefined],
  [null, undefined],
] as const)("priority %s shows the stripe %s", (priority, stripe) => {
  const row = renderWith({ priority });
  if (stripe === undefined) expect(row).not.toHaveAttribute("data-stripe");
  else expect(row).toHaveAttribute("data-stripe", stripe);
  // The text stays: color is never the only signal.
  expect(screen.getByRole("button", { name: /^Priority/ })).toHaveTextContent(priority ?? "·");
});

test("theIdIsATagWhoseTextIsThePlainId", () => {
  renderWith({ display_id: "MOD-77" });
  expect(screen.getByTestId("task-id").textContent).toBe("MOD-77");
});

test.each([
  ["done", true],
  ["todo", false],
  ["in_progress", false],
  ["waiting", false],
  ["canceled", false],
] as const)("statusDot %s has a check: %s", (category, check) => {
  render(<StatusDot name="Some" category={category} />);
  const dot = screen.getByLabelText("Some");
  expect(dot.querySelector("svg") !== null).toBe(check);
});

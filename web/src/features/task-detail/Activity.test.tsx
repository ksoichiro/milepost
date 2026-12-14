import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import type { components } from "../../api/schema";
import { setPreferences } from "../../lib/preferences";
import { activity, comments, tasks, writes } from "../../test/handlers";
import { renderWithProviders as render } from "../../test/render";
import { Activity } from "./Activity";
import { setEditorText, typeInEditor } from "../../test/editor";

const base = tasks[0] as components["schemas"]["Task"];
const detail: components["schemas"]["TaskDetail"] = {
  ...base,
  parent: { ...base, id: "", display_id: "" },
  children: [],
  related: [],
  comments: [],
  activity: [],
  refinements: [],
  pull_requests: [],
  branches: [],
  agent_sessions: [],
  images: [],
};

test("interleavesCommentsAndChangesByTime", () => {
  // Handed over in the wrong order on purpose: the component sorts.
  render(
    <Activity
      comments={[...comments]}
      activity={[...activity].reverse()}
      refinements={[]}
      task={detail}
    />,
  );

  const items = within(screen.getByRole("list", { name: "Activity" })).getAllByRole("listitem");

  expect(items).toHaveLength(3);
  expect(items[0]).toHaveTextContent("owner changed status from Todo to In Progress");
  expect(items[1]).toHaveTextContent("claude-code");
  expect(items[1]).toHaveTextContent("Started on the ore config.");
  expect(within(items[1] as HTMLElement).getByText("ore").tagName).toBe("STRONG");
  expect(items[2]).toHaveTextContent("owner changed milestone from none to 0.2.0");
});

test("showsAbsoluteTimeInTitle", () => {
  render(<Activity comments={[...comments]} activity={[]} refinements={[]} task={detail} />);

  const time = screen.getByRole("time");
  expect(time).toHaveAttribute("title", "2026-10-24T10:00:00.000000000Z");
});

test("emptyStateWhenNothingHappened", () => {
  render(<Activity comments={[]} activity={[]} refinements={[]} task={detail} />);
  expect(screen.getByText("No activity yet.")).toBeInTheDocument();
});

test("refineActivityRows", () => {
  const row = (id: string, value: string) => ({
    id,
    task_id: "01TASKMOD1",
    actor: "owner",
    at: id === "a" ? "2026-10-24T11:00:00Z" : "2026-10-24T12:00:00Z",
    field: "refine",
    old_value: null,
    new_value: value,
  });
  render(
    <Activity
      comments={[]}
      activity={[row("a", "started"), row("b", "applied"), row("c", "dismissed")]}
      refinements={[]}
      task={detail}
    />,
  );

  const items = within(screen.getByRole("list", { name: "Activity" })).getAllByRole("listitem");
  expect(items[0]).toHaveTextContent("owner started refine");
  expect(items[1]).toHaveTextContent("owner applied a refine proposal");
  expect(items[2]).toHaveTextContent("owner dismissed a refine proposal");
});

test("bodyChangeWithValuesFoldsDiff", async () => {
  render(
    <Activity
      comments={[]}
      activity={[
        {
          id: "b",
          task_id: "01TASKMOD1",
          actor: "owner",
          at: "2026-10-24T11:00:00Z",
          field: "body",
          old_value: "keep\nold line",
          new_value: "keep\nnew line",
        },
      ]}
      refinements={[]}
      task={detail}
    />,
  );

  const item = within(screen.getByRole("list", { name: "Activity" })).getByRole("listitem");
  expect(item).toHaveTextContent("owner changed description");
  const toggle = within(item).getByRole("button", { name: /show changes/i });
  expect(toggle).toHaveAttribute("aria-expanded", "false");
  expect(within(item).queryByText("new line")).not.toBeInTheDocument();

  await userEvent.click(toggle);
  expect(toggle).toHaveAttribute("aria-expanded", "true");
  expect(within(item).getByText("new line")).toBeInTheDocument();
  expect(within(item).getByText("old line")).toBeInTheDocument();
  expect(within(item).getByText("keep")).toBeInTheDocument();
});

test("bodyChangeOmitsValues", () => {
  // Rows from before the store kept body values have none, so "from none to
  // none" would be wrong and there is nothing to fold.
  render(
    <Activity
      comments={[]}
      activity={[
        {
          id: "b",
          task_id: "01TASKMOD1",
          actor: "owner",
          at: "2026-10-24T11:00:00Z",
          field: "body",
          old_value: null,
          new_value: null,
        },
      ]}
      refinements={[]}
      task={detail}
    />,
  );

  const item = within(screen.getByRole("list", { name: "Activity" })).getByRole("listitem");
  expect(item).toHaveTextContent("owner changed description");
  expect(item).not.toHaveTextContent("none");
});

test("pullRequestActivityRows", () => {
  const url = "https://github.com/o/r/pull/33";
  const row = (id: string, at: string, oldValue: string | null, newValue: string | null) => ({
    id,
    task_id: "01TASKMOD1",
    actor: "claude-code",
    at,
    field: "pull_request",
    old_value: oldValue,
    new_value: newValue,
  });
  render(
    <Activity
      comments={[]}
      activity={[
        row("a", "2026-10-24T11:00:00Z", null, url),
        row("b", "2026-10-24T12:00:00Z", url, null),
      ]}
      refinements={[]}
      task={detail}
    />,
  );

  const items = within(screen.getByRole("list", { name: "Activity" })).getAllByRole("listitem");
  expect(items[0]).toHaveTextContent("claude-code linked PR #33");
  expect(items[1]).toHaveTextContent("claude-code unlinked PR #33");
  expect(within(items[0] as HTMLElement).getByRole("link", { name: "PR #33" })).toHaveAttribute(
    "href",
    "https://github.com/o/r/pull/33",
  );
});

test("autoStartActivityRow", () => {
  render(
    <Activity
      comments={[]}
      activity={[
        {
          id: "s",
          task_id: "01TASKMOD1",
          actor: "milepost-auto-start",
          at: "2026-10-24T11:00:00Z",
          field: "agent_auto_start",
          old_value: null,
          new_value: "01X",
        },
      ]}
      refinements={[]}
      task={detail}
    />,
  );

  const item = within(screen.getByRole("list", { name: "Activity" })).getByRole("listitem");
  expect(item).toHaveTextContent("milepost-auto-start auto-started an agent session");
});

test("refineReviewedRow", () => {
  render(
    <Activity
      comments={[]}
      activity={[
        {
          id: "r",
          task_id: "01TASKMOD1",
          actor: "owner",
          at: "2026-10-24T12:00:00Z",
          field: "refine",
          old_value: null,
          new_value: "reviewed",
        },
      ]}
      refinements={[]}
      task={detail}
    />,
  );

  const items = within(screen.getByRole("list", { name: "Activity" })).getAllByRole("listitem");
  expect(items[0]).toHaveTextContent("owner reviewed a refine proposal");
});

test("offersEditAndDeleteOnlyOnOwnComments", () => {
  setPreferences({ actor: "someone-else" });
  const { unmount } = render(
    <Activity comments={[...comments]} activity={[]} refinements={[]} task={detail} />,
  );
  expect(screen.queryByRole("button", { name: "Edit" })).not.toBeInTheDocument();
  unmount();

  setPreferences({ actor: "claude-code" });
  render(<Activity comments={[...comments]} activity={[]} refinements={[]} task={detail} />);
  expect(screen.getByRole("button", { name: "Edit" })).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Delete" })).toBeInTheDocument();
});

test("marksEditedComments", () => {
  setPreferences({ actor: "someone-else" });
  const edited = [
    { ...comments[0], updated_at: "2026-10-24T10:05:00.000000000Z" },
  ] as components["schemas"]["Comment"][];
  render(<Activity comments={edited} activity={[]} refinements={[]} task={detail} />);
  expect(screen.getByText("(edited)")).toBeInTheDocument();
});

test("noEditedMarkOnUntouchedComments", () => {
  render(<Activity comments={[...comments]} activity={[]} refinements={[]} task={detail} />);
  expect(screen.queryByText("(edited)")).not.toBeInTheDocument();
});

test("refineResultCommentsCannotBeEdited", () => {
  setPreferences({ actor: "claude-code" });
  const run = {
    id: "01RUN1",
    task_id: detail.id,
    state: "applied",
    comment_id: comments[0]?.id,
  } as components["schemas"]["Refinement"];
  render(<Activity comments={[...comments]} activity={[]} refinements={[run]} task={detail} />);
  expect(screen.queryByRole("button", { name: "Edit" })).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Delete" })).not.toBeInTheDocument();
});

test("editsACommentInPlace", async () => {
  setPreferences({ actor: "claude-code" });
  const user = userEvent.setup();
  render(<Activity comments={[...comments]} activity={[]} refinements={[]} task={detail} />);

  await user.click(screen.getByRole("button", { name: "Edit" }));
  const box = screen.getByRole("textbox", { name: "Edit comment" });
  setEditorText(box, "Fixed text");
  await user.click(screen.getByRole("button", { name: "Save" }));

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "01CMT1",
      body: { body: "Fixed text" },
    }),
  );
  await waitFor(() =>
    expect(screen.queryByRole("textbox", { name: "Edit comment" })).not.toBeInTheDocument(),
  );
});

test("cancelLeavesTheCommentUntouched", async () => {
  setPreferences({ actor: "claude-code" });
  const user = userEvent.setup();
  render(<Activity comments={[...comments]} activity={[]} refinements={[]} task={detail} />);

  await user.click(screen.getByRole("button", { name: "Edit" }));
  typeInEditor(screen.getByRole("textbox", { name: "Edit comment" }), " more");
  await user.click(screen.getByRole("button", { name: "Cancel" }));

  expect(writes).toHaveLength(0);
  expect(screen.getByText("ore")).toBeInTheDocument();
});

test("deletesACommentAfterConfirmation", async () => {
  setPreferences({ actor: "claude-code" });
  const user = userEvent.setup();
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
  render(<Activity comments={[...comments]} activity={[]} refinements={[]} task={detail} />);

  await user.click(screen.getByRole("button", { name: "Delete" }));

  expect(confirm).toHaveBeenCalled();
  await waitFor(() =>
    expect(writes).toContainEqual({ method: "DELETE", id: "01CMT1", body: null }),
  );
  confirm.mockRestore();
});

test("declinedDeleteSendsNothing", async () => {
  setPreferences({ actor: "claude-code" });
  const user = userEvent.setup();
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
  render(<Activity comments={[...comments]} activity={[]} refinements={[]} task={detail} />);

  await user.click(screen.getByRole("button", { name: "Delete" }));

  expect(writes).toHaveLength(0);
  confirm.mockRestore();
});

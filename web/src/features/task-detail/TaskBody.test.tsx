import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { TaskDetail } from "../../api/types";
import { tasks } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { refinement } from "../refine/fixtures";
import openQuestionsStyles from "./OpenQuestions.module.css";
import { TaskBody } from "./TaskBody";

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

const noImages = vi.fn().mockResolvedValue(undefined);

function detail(body: string | null): TaskDetail {
  const base = tasks[0];
  if (!base) throw new Error("no fixture");
  return {
    ...base,
    body,
    parent: base,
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
}

// A description opens as a preview, so this opens the editor first when it
// is not open yet.
function textarea() {
  const edit = screen.queryByRole("button", { name: "Edit" });
  if (edit) fireEvent.click(edit);
  return screen.getByRole("textbox", { name: "Body" });
}

async function advance(ms: number) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
}

test("typingShowsEditedThenSaved", async () => {
  const onSave = vi.fn().mockResolvedValue(undefined);
  renderWithProviders(<TaskBody task={detail("old")} onSave={onSave} onSaveImages={noImages} />);
  expect(textarea()).toHaveValue("old");

  fireEvent.change(textarea(), { target: { value: "new text" } });
  expect(screen.getByText("Unsaved changes")).toBeInTheDocument();
  expect(onSave).not.toHaveBeenCalled();

  await advance(800);

  expect(onSave).toHaveBeenCalledWith("new text");
  expect(screen.getByText("Saved")).toBeInTheDocument();
});

test("backgroundRefreshDoesNotClobberDirtyText", async () => {
  const onSave = vi.fn().mockResolvedValue(undefined);
  const { rerender } = renderWithProviders(
    <TaskBody task={detail("old")} onSave={onSave} onSaveImages={noImages} />,
  );
  fireEvent.change(textarea(), { target: { value: "my edit" } });

  rerender(<TaskBody task={detail("agent wrote this")} onSave={onSave} onSaveImages={noImages} />);

  expect(textarea()).toHaveValue("my edit");
});

test("backgroundRefreshUpdatesCleanTextWithoutSaving", async () => {
  const onSave = vi.fn().mockResolvedValue(undefined);
  const { rerender } = renderWithProviders(
    <TaskBody task={detail("old")} onSave={onSave} onSaveImages={noImages} />,
  );

  rerender(<TaskBody task={detail("agent wrote this")} onSave={onSave} onSaveImages={noImages} />);
  await advance(2000);

  expect(textarea()).toHaveValue("agent wrote this");
  expect(onSave).not.toHaveBeenCalled();
});

test("failedSaveShowsRetryAndKeepsText", async () => {
  const onSave = vi.fn().mockRejectedValueOnce(new Error("boom")).mockResolvedValue(undefined);
  renderWithProviders(<TaskBody task={detail("old")} onSave={onSave} onSaveImages={noImages} />);
  fireEvent.change(textarea(), { target: { value: "precious" } });

  await advance(800);

  expect(screen.getByText("Save failed")).toBeInTheDocument();
  expect(textarea()).toHaveValue("precious");

  fireEvent.click(screen.getByRole("button", { name: "Retry" }));
  await advance(0);

  expect(onSave).toHaveBeenCalledTimes(2);
  expect(onSave).toHaveBeenLastCalledWith("precious");
  expect(screen.getByText("Saved")).toBeInTheDocument();
});

test("previewRendersMarkdown", () => {
  renderWithProviders(
    <TaskBody task={detail("- one\n- **two**")} onSave={vi.fn()} onSaveImages={noImages} />,
  );

  expect(screen.queryByRole("textbox", { name: "Body" })).toBeNull();
  expect(screen.getAllByRole("listitem")).toHaveLength(2);
  expect(screen.getByText("two").tagName).toBe("STRONG");

  fireEvent.click(screen.getByRole("button", { name: "Edit" }));
  expect(textarea()).toHaveValue("- one\n- **two**");
});

test("anEmptyDescriptionOpensInTheEditor", () => {
  renderWithProviders(<TaskBody task={detail("")} onSave={vi.fn()} onSaveImages={noImages} />);

  expect(screen.getByRole("textbox", { name: "Body" })).toHaveValue("");
  expect(screen.getByRole("button", { name: "Preview" })).toBeInTheDocument();
});

test("doubleClickingThePreviewOpensAndFocusesTheEditor", () => {
  renderWithProviders(
    <TaskBody task={detail("- one\n- **two**")} onSave={vi.fn()} onSaveImages={noImages} />,
  );

  fireEvent.doubleClick(screen.getByText("two"));

  const field = screen.getByRole("textbox", { name: "Body" });
  expect(field).toHaveFocus();
  expect(field).toHaveValue("- one\n- **two**");
});

test("editButtonFocusesTheEditorToo", () => {
  renderWithProviders(
    <TaskBody task={detail("some text")} onSave={vi.fn()} onSaveImages={noImages} />,
  );

  fireEvent.click(screen.getByRole("button", { name: "Edit" }));

  expect(screen.getByRole("textbox", { name: "Body" })).toHaveFocus();
});

test("escapeReturnsToThePreviewAndKeepsTheEdit", async () => {
  const onSave = vi.fn().mockResolvedValue(undefined);
  renderWithProviders(<TaskBody task={detail("old")} onSave={onSave} onSaveImages={noImages} />);
  fireEvent.change(textarea(), { target: { value: "**new**" } });

  fireEvent.keyDown(textarea(), { key: "Escape" });

  expect(screen.queryByRole("textbox", { name: "Body" })).toBeNull();
  expect(screen.getByText("new").tagName).toBe("STRONG");
  await advance(800);
  expect(onSave).toHaveBeenCalledWith("**new**");
});

test("noOpenQuestionsBoxWithoutBlanks", () => {
  renderWithProviders(
    <TaskBody task={detail("**Goal**: ship it")} onSave={vi.fn()} onSaveImages={noImages} />,
  );

  expect(screen.queryByRole("region", { name: /Open questions/ })).toBeNull();
});

test("openQuestionsListTheBlanks", () => {
  renderWithProviders(
    <TaskBody
      task={detail("- **[TBD: version]**\n- **[要確認: 対象]**")}
      onSave={vi.fn()}
      onSaveImages={noImages}
    />,
  );

  const box = screen.getByRole("region", { name: "Open questions (2)" });
  expect(box).toHaveTextContent("Answer these before starting work.");
  expect(screen.getByRole("textbox", { name: "Answer version" })).toBeInTheDocument();
  expect(screen.getByRole("textbox", { name: "Answer 対象" })).toBeInTheDocument();
});

test("openQuestionsShowInlineCodeAsCode", () => {
  renderWithProviders(
    <TaskBody
      task={detail("**[TBD: use `--ok` or not]**")}
      onSave={vi.fn()}
      onSaveImages={noImages}
    />,
  );

  const box = screen.getByRole("region", { name: "Open questions (1)" });
  expect(box).toHaveTextContent("use --ok or not");
  expect(within(box).getByText("--ok").tagName).toBe("CODE");
  const input = screen.getByRole("textbox", { name: "Answer use --ok or not" });

  fireEvent.change(input, { target: { value: "yes" } });
  fireEvent.keyDown(input, { key: "Enter" });

  expect(textarea()).toHaveValue("**use `--ok` or not:** yes");
});

test("answeringReplacesTheMarkerAndAutosaves", async () => {
  const onSave = vi.fn().mockResolvedValue(undefined);
  renderWithProviders(
    <TaskBody
      task={detail("V: **[TBD: version]**\nB: **[TBD: biome]**")}
      onSave={onSave}
      onSaveImages={noImages}
    />,
  );
  const answer = screen.getByRole("button", { name: "Answer", description: "version" });
  expect(answer).toBeDisabled();

  fireEvent.change(screen.getByRole("textbox", { name: "Answer version" }), {
    target: { value: "1.21" },
  });
  fireEvent.click(answer);

  expect(textarea()).toHaveValue("V: **version:** 1.21\nB: **[TBD: biome]**");
  expect(screen.getByRole("region", { name: "Open questions (1)" })).toBeInTheDocument();
  await advance(800);
  expect(onSave).toHaveBeenCalledWith("V: **version:** 1.21\nB: **[TBD: biome]**");
});

test("enterSubmitsAnAnswer", () => {
  renderWithProviders(
    <TaskBody task={detail("**[TBD: version]**")} onSave={vi.fn()} onSaveImages={noImages} />,
  );
  const input = screen.getByRole("textbox", { name: "Answer version" });

  fireEvent.change(input, { target: { value: "1.21" } });
  fireEvent.keyDown(input, { key: "Enter" });

  expect(textarea()).toHaveValue("**version:** 1.21");
});

test("answeringTheLastBlankSaysAllAnswered", () => {
  renderWithProviders(
    <TaskBody task={detail("**[TBD: version]**")} onSave={vi.fn()} onSaveImages={noImages} />,
  );

  fireEvent.change(screen.getByRole("textbox", { name: "Answer version" }), {
    target: { value: "1.21" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Answer" }));

  expect(screen.getByRole("region", { name: "Open questions" })).toHaveTextContent(
    "All open questions are answered.",
  );
});

test("allAnsweredBoxUsesTheSuccessColor", () => {
  renderWithProviders(
    <TaskBody task={detail("**[TBD: version]**")} onSave={vi.fn()} onSaveImages={noImages} />,
  );
  expect(screen.getByRole("region", { name: "Open questions (1)" })).not.toHaveClass(
    openQuestionsStyles.answered!,
  );

  fireEvent.change(screen.getByRole("textbox", { name: "Answer version" }), {
    target: { value: "1.21" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Answer" }));

  expect(screen.getByRole("region", { name: "Open questions" })).toHaveClass(
    openQuestionsStyles.answered!,
  );
});

test("markReviewedPostsToTheReviewEndpoint", async () => {
  vi.useRealTimers();
  const posted: string[] = [];
  server.use(
    http.post("*/api/v1/tasks/MOD-1/refinements/:rid/review", ({ params }) => {
      posted.push(String(params.rid));
      return HttpResponse.json(tasks[0]);
    }),
  );
  const task = {
    ...detail("Make veins configurable."),
    refinements: [
      refinement({
        id: "01REFAUTO",
        auto_applied: true,
        applied_at: "2026-10-25T10:00:00.000000000Z",
      }),
    ],
  };
  renderWithProviders(
    <TaskBody task={task} onSave={vi.fn().mockResolvedValue(undefined)} onSaveImages={noImages} />,
  );

  await userEvent.click(screen.getByRole("button", { name: "Mark reviewed" }));

  await waitFor(() => expect(posted).toEqual(["01REFAUTO"]));
});

test("reviewPendingFlipKeepsHalfTypedAnswers", () => {
  const onSave = vi.fn().mockResolvedValue(undefined);
  const body = "Make veins configurable.\n\n**[TBD: version]**";
  const { rerender } = renderWithProviders(
    <TaskBody task={detail(body)} onSave={onSave} onSaveImages={noImages} />,
  );
  const answer = screen.getByRole("textbox", { name: /Answer/ });
  fireEvent.change(answer, { target: { value: "1.2" } });

  const pending = {
    ...detail(body),
    refinements: [
      refinement({
        id: "01REFAUTO",
        auto_applied: true,
        applied_at: "2026-10-25T10:00:00.000000000Z",
      }),
    ],
  };
  rerender(<TaskBody task={pending} onSave={onSave} onSaveImages={noImages} />);

  expect(screen.getByRole("textbox", { name: /Answer/ })).toHaveValue("1.2");
  expect(screen.getByRole("button", { name: "Mark reviewed" })).toBeDisabled();
});

import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { expect, test, vi } from "vitest";
import type { TaskDetail } from "../../api/types";
import { tasks } from "../../test/handlers";
import { refinement } from "../refine/fixtures";
import { OpenQuestions } from "./OpenQuestions";
import { reviewPendingRefinement } from "./reviewPending";

const blank = "Make veins configurable.\n\n**[TBD: version]**";
const clean = "Make veins configurable.";

function review(overrides: Partial<{ saved: boolean; busy: boolean }> = {}) {
  return { onReview: vi.fn(), saved: true, busy: false, ...overrides };
}

function button() {
  return screen.getByRole("button", { name: "Mark reviewed" });
}

test("rendersNothingWithoutReviewAndBlanks", () => {
  const { container } = render(<OpenQuestions text={clean} onChange={() => {}} />);
  expect(container).toBeEmptyDOMElement();
});

test("blanksDisableMarkReviewed", () => {
  render(<OpenQuestions text={blank} onChange={() => {}} review={review()} />);
  expect(screen.getByRole("heading", { name: "Open questions (1)" })).toBeInTheDocument();
  expect(button()).toBeDisabled();
});

test("blanksHintWhenMarkReviewedBecomesAvailable", () => {
  const hint = "Mark reviewed becomes available once every question is answered.";
  const { rerender } = render(<OpenQuestions text={blank} onChange={() => {}} review={review()} />);
  expect(screen.getByText(hint)).toBeInTheDocument();
  rerender(<OpenQuestions text={blank} onChange={() => {}} />);
  expect(screen.queryByText(hint)).not.toBeInTheDocument();
});

test("noBlanksEnablesMarkReviewed", async () => {
  const props = review();
  render(<OpenQuestions text={clean} onChange={() => {}} review={props} />);
  expect(screen.getByRole("heading", { name: "Refine applied" })).toBeInTheDocument();
  expect(
    screen.getByText("Read the refined description, then mark it reviewed."),
  ).toBeInTheDocument();
  expect(button()).toBeEnabled();
  await userEvent.click(button());
  expect(props.onReview).toHaveBeenCalledTimes(1);
});

test("answeringLastBlankWaitsForSave", async () => {
  function Harness({ saved }: { saved: boolean }) {
    return <OpenQuestions text={textState.text} onChange={onChange} review={review({ saved })} />;
  }
  const textState = { text: blank };
  const onChange = vi.fn((next: string) => {
    textState.text = next;
  });
  const { rerender } = render(<Harness saved />);
  await userEvent.type(screen.getByRole("textbox", { name: /Answer/ }), "1.21");
  await userEvent.click(screen.getByRole("button", { name: "Answer" }));
  rerender(<Harness saved={false} />);
  expect(screen.getByText("All open questions are answered.")).toBeInTheDocument();
  expect(button()).toBeDisabled();
  rerender(<Harness saved />);
  expect(button()).toBeEnabled();
});

test("boxGoesAwayAfterMarkReviewedFollowsAnsweredBlank", async () => {
  const textState = { text: blank };
  const onChange = vi.fn((next: string) => {
    textState.text = next;
  });
  const ui = (withReview: boolean) => (
    <OpenQuestions
      text={textState.text}
      onChange={onChange}
      review={withReview ? review() : undefined}
    />
  );
  const { rerender, container } = render(ui(true));
  await userEvent.type(screen.getByRole("textbox", { name: /Answer/ }), "1.21");
  await userEvent.click(screen.getByRole("button", { name: "Answer" }));
  rerender(ui(true));
  await userEvent.click(button());
  rerender(ui(false));
  expect(container).toBeEmptyDOMElement();
});

test("answeringLastBlankWithoutReviewKeepsConfirmation", async () => {
  const textState = { text: blank };
  const onChange = vi.fn((next: string) => {
    textState.text = next;
  });
  const ui = () => <OpenQuestions text={textState.text} onChange={onChange} />;
  const { rerender } = render(ui());
  await userEvent.type(screen.getByRole("textbox", { name: /Answer/ }), "1.21");
  await userEvent.click(screen.getByRole("button", { name: "Answer" }));
  rerender(ui());
  expect(screen.getByText("All open questions are answered.")).toBeInTheDocument();
});

test("unsavedOrBusyDisablesMarkReviewed", () => {
  const { rerender } = render(
    <OpenQuestions text={clean} onChange={() => {}} review={review({ saved: false })} />,
  );
  expect(button()).toBeDisabled();
  rerender(<OpenQuestions text={clean} onChange={() => {}} review={review({ busy: true })} />);
  expect(button()).toBeDisabled();
});

function detail(refinements: TaskDetail["refinements"]): TaskDetail {
  const base = tasks[0];
  if (!base) throw new Error("no fixture");
  return {
    ...base,
    parent: base,
    children: [],
    related: [],
    comments: [],
    activity: [],
    refinements,
    pull_requests: [],
    branches: [],
    agent_sessions: [],
    images: [],
  };
}

test("reviewPendingReturnsNewestAutoAppliedUnreviewed", () => {
  const older = refinement({ id: "01REF1", applied_at: "2026-10-25T10:00:00.000000000Z" });
  const newer = refinement({
    id: "01REF2",
    applied_at: "2026-10-25T10:00:00.000000000Z",
    started_at: "2026-10-25T11:00:00.000000000Z",
  });
  expect(reviewPendingRefinement(detail([older, newer]))?.id).toBe("01REF2");
});

test("reviewPendingIncludesManuallyAppliedUnreviewed", () => {
  const manual = refinement({
    id: "01REF1",
    auto_applied: false,
    applied_at: "2026-10-25T10:00:00.000000000Z",
  });
  expect(reviewPendingRefinement(detail([manual]))?.id).toBe("01REF1");
});

test("reviewPendingIgnoresUnapplied", () => {
  expect(reviewPendingRefinement(detail([refinement({ id: "01REF1" })]))).toBeUndefined();
});

test("reviewPendingIgnoresOlderWhenNewerReviewed", () => {
  const older = refinement({ id: "01REF1", applied_at: "2026-10-25T10:00:00.000000000Z" });
  const newer = refinement({
    id: "01REF2",
    applied_at: "2026-10-25T10:00:00.000000000Z",
    reviewed_at: "2026-10-25T12:00:00.000000000Z",
    started_at: "2026-10-25T11:00:00.000000000Z",
  });
  expect(reviewPendingRefinement(detail([older, newer]))).toBeUndefined();
});

test("reviewPendingIgnoresReviewedManualApply", () => {
  const manual = refinement({
    applied_at: "2026-10-24T11:02:00.000000000Z",
    reviewed_at: "2026-10-24T11:03:00.000000000Z",
  });
  expect(reviewPendingRefinement(detail([manual]))).toBeUndefined();
});

test("askButtonPassesThePlainQuestionText", async () => {
  const onAsk = vi.fn();
  render(
    <OpenQuestions
      text={"Intro.\n\n**[TBD: which `version`?]**"}
      onChange={() => {}}
      onAsk={onAsk}
    />,
  );
  await userEvent.click(screen.getByRole("button", { name: "Ask about which version?" }));
  expect(onAsk).toHaveBeenCalledWith("which version?");
});

test("noAskButtonWithoutOnAsk", () => {
  render(<OpenQuestions text={blank} onChange={() => {}} />);
  expect(screen.queryByRole("button", { name: /^Ask about/ })).not.toBeInTheDocument();
});

test("acceptButtonOnlyForRecommendedLabels", () => {
  const text = "**[TBD: version]**\n\n**[TBD: store in SQLite (recommended) or JSON]**";
  render(<OpenQuestions text={text} onChange={() => {}} />);
  expect(screen.getAllByRole("button", { name: "Accept" })).toHaveLength(1);
});

test.each([
  [
    "**[要確認: 保存先は SQLite（推奨）か JSON か]**",
    "**保存先は SQLite（推奨）か JSON か:** 推奨案で",
  ],
  [
    "**[TBD: store in SQLite (recommended) or JSON]**",
    "**store in SQLite (recommended) or JSON:** As recommended",
  ],
  [
    "**[要確認: 保存先は SQLite（推奨。移行が不要）か JSON か]**",
    "**保存先は SQLite（推奨。移行が不要）か JSON か:** 推奨案で",
  ],
  [
    "**[TBD: store in SQLite (recommended, no migration) or JSON]**",
    "**store in SQLite (recommended, no migration) or JSON:** As recommended",
  ],
])("acceptWritesFixedAnswer %#", async (marker, expected) => {
  const onChange = vi.fn();
  render(<OpenQuestions text={marker} onChange={onChange} />);
  await userEvent.click(screen.getByRole("button", { name: "Accept" }));
  expect(onChange).toHaveBeenCalledWith(expected);
});

// Modelled on a real task whose only blank could be answered from screenshots
// of the running implementation.
const during =
  "**[実行中に確認: 利用量ボタンに出す値を、スクリーンショットを見て、案 A の先頭の Runner の値（推奨）と案 B の最も高い値のどちらにするか]**";

test("questionsForTheWorkDoNotBlockMarkReviewed", async () => {
  const props = review();
  render(<OpenQuestions text={during} onChange={() => {}} review={props} />);
  expect(screen.getByRole("heading", { name: "Ask during work (1)" })).toBeInTheDocument();
  expect(screen.getByRole("heading", { name: "Refine applied" })).toBeInTheDocument();
  expect(screen.queryByRole("heading", { name: /^Open questions/ })).not.toBeInTheDocument();
  await userEvent.click(button());
  expect(props.onReview).toHaveBeenCalledTimes(1);
});

test("openQuestionsStillBlockMarkReviewedNextToQuestionsForTheWork", () => {
  render(<OpenQuestions text={`${blank}\n\n${during}`} onChange={() => {}} review={review()} />);
  expect(screen.getByRole("heading", { name: "Open questions (1)" })).toBeInTheDocument();
  expect(screen.getByRole("heading", { name: "Ask during work (1)" })).toBeInTheDocument();
  expect(button()).toBeDisabled();
});

test("aQuestionForTheWorkCanBeAnsweredEarly", async () => {
  function Harness() {
    const [text, setText] = useState(during);
    return (
      <>
        <OpenQuestions text={text} onChange={setText} />
        <pre>{text}</pre>
      </>
    );
  }
  render(<Harness />);
  await userEvent.click(screen.getByRole("button", { name: "Accept" }));
  expect(screen.getByText(/どちらにするか:\*\* 推奨案で$/)).toBeInTheDocument();
  expect(screen.getByText("All of these are answered.")).toBeInTheDocument();
  expect(screen.queryByText("All open questions are answered.")).not.toBeInTheDocument();
});

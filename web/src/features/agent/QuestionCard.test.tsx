import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { expect, test } from "vitest";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { QuestionCard } from "./QuestionCard";
import type { TimelineItem } from "./timeline";

function card(multiSelect: boolean): Extract<TimelineItem, { kind: "card" }> {
  return {
    kind: "card",
    key: "card-r1",
    seq: 1,
    requestId: "r1",
    toolName: "AskUserQuestion",
    input: {
      questions: [
        {
          question: "Which colors?",
          header: "Color",
          options: [
            { label: "Red", description: "" },
            { label: "Blue", description: "" },
          ],
          multiSelect,
        },
      ],
    },
    pending: true,
  };
}

function capture() {
  const sent: unknown[] = [];
  server.use(
    http.post("*/api/v1/agent-sessions/s1/answers", async ({ request }) => {
      sent.push(await request.json());
      return new HttpResponse(null, { status: 204 });
    }),
  );
  return sent;
}

test("questionSendsAnswers", async () => {
  const sent = capture();
  const item = card(false);
  renderWithProviders(<QuestionCard sessionId="s1" item={item} />);
  expect(screen.getByRole("button", { name: "Submit" })).toBeDisabled();
  await userEvent.click(screen.getByRole("button", { name: "Blue" }));
  await userEvent.click(screen.getByRole("button", { name: "Submit" }));
  await waitFor(() =>
    expect(sent).toEqual([
      {
        request_id: "r1",
        behavior: "allow",
        updated_input: { ...(item.input as object), answers: { "Which colors?": "Blue" } },
      },
    ]),
  );
});

test("multiSelectJoinsLabels", async () => {
  const sent = capture();
  renderWithProviders(<QuestionCard sessionId="s1" item={card(true)} />);
  await userEvent.click(screen.getByRole("checkbox", { name: "Red" }));
  await userEvent.click(screen.getByRole("checkbox", { name: "Blue" }));
  await userEvent.click(screen.getByRole("button", { name: "Submit" }));
  await waitFor(() =>
    expect(sent).toMatchObject([{ updated_input: { answers: { "Which colors?": "Red, Blue" } } }]),
  );
});

test("submitStaysDisabledAfterSuccess", async () => {
  const sent = capture();
  renderWithProviders(<QuestionCard sessionId="s1" item={card(false)} />);
  await userEvent.click(screen.getByRole("button", { name: "Blue" }));
  await userEvent.click(screen.getByRole("button", { name: "Submit" }));
  await waitFor(() => expect(sent).toHaveLength(1));
  await waitFor(() => expect(screen.getByRole("button", { name: "Submit" })).toBeDisabled());
  await userEvent.click(screen.getByRole("button", { name: "Submit" }));
  expect(sent).toHaveLength(1);
});

test("singleSelectTypingOtherClearsTheChoice", async () => {
  const sent = capture();
  renderWithProviders(<QuestionCard sessionId="s1" item={card(false)} />);
  await userEvent.click(screen.getByRole("button", { name: "Red" }));
  await userEvent.type(screen.getByRole("textbox", { name: /Other/ }), "Green");
  expect(screen.getByRole("button", { name: "Red" })).toHaveAttribute("aria-pressed", "false");
  await userEvent.click(screen.getByRole("button", { name: "Submit" }));
  await waitFor(() =>
    expect(sent).toMatchObject([{ updated_input: { answers: { "Which colors?": "Green" } } }]),
  );
});

test("singleSelectPickingAnOptionClearsOther", async () => {
  const sent = capture();
  renderWithProviders(<QuestionCard sessionId="s1" item={card(false)} />);
  await userEvent.type(screen.getByRole("textbox", { name: /Other/ }), "Green");
  await userEvent.click(screen.getByRole("button", { name: "Red" }));
  expect(screen.getByRole("textbox", { name: /Other/ })).toHaveValue("");
  await userEvent.click(screen.getByRole("button", { name: "Submit" }));
  await waitFor(() =>
    expect(sent).toMatchObject([{ updated_input: { answers: { "Which colors?": "Red" } } }]),
  );
});

test("multiSelectAppendsOtherToCheckedLabels", async () => {
  const sent = capture();
  renderWithProviders(<QuestionCard sessionId="s1" item={card(true)} />);
  await userEvent.click(screen.getByRole("checkbox", { name: "Red" }));
  await userEvent.click(screen.getByRole("checkbox", { name: "Blue" }));
  await userEvent.type(screen.getByRole("textbox", { name: /Other/ }), "Green");
  expect(screen.getByRole("checkbox", { name: "Red" })).toBeChecked();
  await userEvent.click(screen.getByRole("button", { name: "Submit" }));
  await waitFor(() =>
    expect(sent).toMatchObject([
      { updated_input: { answers: { "Which colors?": "Red, Blue, Green" } } },
    ]),
  );
});

test("malformedItemsDoNotThrow", () => {
  const item = card(false);
  item.input = {
    questions: [
      null,
      "text",
      {
        question: "Which colors?",
        header: "Color",
        options: [null, 3, { label: 4 }, { label: "Red" }],
      },
    ],
  };
  renderWithProviders(<QuestionCard sessionId="s1" item={item} />);
  expect(screen.getByRole("button", { name: "Red" })).toBeInTheDocument();
  expect(screen.getAllByRole("textbox")).toHaveLength(1);
});

test.each([
  ["emptyQuestions", { questions: [] }],
  ["noParsableQuestion", { questions: [null, "x"] }],
  ["notAnArray", { questions: "x" }],
])("%sShowsInputAndDisablesSubmit", (_, input) => {
  const item = card(false);
  item.input = input;
  renderWithProviders(<QuestionCard sessionId="s1" item={item} />);
  expect(screen.getByLabelText("Question data")).toHaveTextContent('"questions"');
  expect(screen.getByRole("button", { name: "Submit" })).toBeDisabled();
});

test("otherSendsTypedText", async () => {
  const sent = capture();
  renderWithProviders(<QuestionCard sessionId="s1" item={card(false)} />);
  await userEvent.type(screen.getByRole("textbox", { name: /Other/ }), "Green");
  await userEvent.click(screen.getByRole("button", { name: "Submit" }));
  await waitFor(() =>
    expect(sent).toMatchObject([{ updated_input: { answers: { "Which colors?": "Green" } } }]),
  );
});

// Without the descriptions the owner saw bare labels and could not choose.
test.each([
  ["single", false, "button"],
  ["multi", true, "checkbox"],
] as const)("%sSelectShowsOptionDescriptions", async (_, multi, role) => {
  const sent = capture();
  const item = card(multi);
  item.input = {
    questions: [
      {
        question: "Which colors?",
        header: "Color",
        options: [
          { label: "Red", description: "Warm and loud." },
          { label: "Blue", description: "" },
          { label: "Green", description: 5 },
        ],
        multiSelect: multi,
      },
    ],
  };
  renderWithProviders(<QuestionCard sessionId="s1" item={item} />);
  // The name stays the label so the answer is the label alone.
  const red = screen.getByRole(role, { name: "Red" });
  expect(red).toHaveAccessibleDescription("Warm and loud.");
  expect(screen.getByText("Warm and loud.")).toBeVisible();
  expect(screen.getByRole(role, { name: "Blue" })).not.toHaveAccessibleDescription();
  expect(screen.getByRole(role, { name: "Green" })).not.toHaveAccessibleDescription();
  await userEvent.click(red);
  await userEvent.click(screen.getByRole("button", { name: "Submit" }));
  await waitFor(() =>
    expect(sent).toMatchObject([{ updated_input: { answers: { "Which colors?": "Red" } } }]),
  );
});

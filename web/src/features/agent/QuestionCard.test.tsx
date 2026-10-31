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

test("otherSendsTypedText", async () => {
  const sent = capture();
  renderWithProviders(<QuestionCard sessionId="s1" item={card(false)} />);
  await userEvent.type(screen.getByRole("textbox", { name: /Other/ }), "Green");
  await userEvent.click(screen.getByRole("button", { name: "Submit" }));
  await waitFor(() =>
    expect(sent).toMatchObject([{ updated_input: { answers: { "Which colors?": "Green" } } }]),
  );
});

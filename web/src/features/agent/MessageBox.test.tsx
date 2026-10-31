import { fireEvent, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { expect, test } from "vitest";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { MessageBox } from "./MessageBox";

function capture(status = 204, body?: object) {
  const sent: unknown[] = [];
  server.use(
    http.post("*/api/v1/agent-sessions/s1/messages", async ({ request }) => {
      sent.push(await request.json());
      return status === 204
        ? new HttpResponse(null, { status })
        : HttpResponse.json(body, {
            status,
            headers: { "Content-Type": "application/problem+json" },
          });
    }),
  );
  return sent;
}

test("sendsWithCmdEnter", async () => {
  const sent = capture();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  const box = screen.getByRole("textbox", { name: "Message to the agent" });
  await userEvent.type(box, "hello");
  fireEvent.keyDown(box, { key: "Enter", metaKey: true });
  await waitFor(() => expect(sent).toEqual([{ text: "hello" }]));
  await waitFor(() => expect(box).toHaveValue(""));
});

test("sendIgnoresComposingEnter", async () => {
  const sent = capture();
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  const box = screen.getByRole("textbox", { name: "Message to the agent" });
  await userEvent.type(box, "こんにちは");
  fireEvent.keyDown(box, { key: "Enter", metaKey: true, isComposing: true });
  fireEvent.keyDown(box, { key: "Enter", ctrlKey: true, keyCode: 229 });
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(sent).toEqual([]);
  expect(box).toHaveValue("こんにちは");
});

test("keepsTextOnFailure", async () => {
  capture(503, { title: "Service Unavailable", status: 503, detail: "The agent is not reachable" });
  renderWithProviders(<MessageBox sessionId="s1" finished={false} />);
  const box = screen.getByRole("textbox", { name: "Message to the agent" });
  await userEvent.type(box, "hello");
  await userEvent.click(screen.getByRole("button", { name: "Send" }));
  expect(await screen.findByText("The agent is not reachable")).toBeInTheDocument();
  expect(box).toHaveValue("hello");
});

test("continueWhenFinished", () => {
  renderWithProviders(<MessageBox sessionId="s1" finished />);
  expect(screen.getByRole("button", { name: "Continue" })).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Send" })).not.toBeInTheDocument();
});

test("hiddenWithReasonWhenUnavailable", () => {
  renderWithProviders(
    <MessageBox sessionId="s1" finished={false} unavailable="claude not found" />,
  );
  expect(screen.queryByRole("textbox", { name: "Message to the agent" })).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Send" })).not.toBeInTheDocument();
  expect(screen.getByText("claude not found")).toBeInTheDocument();
});

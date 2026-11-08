import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { expect, test } from "vitest";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { PermissionCard } from "./PermissionCard";
import type { TimelineItem } from "./timeline";

function card(toolName: string, input: unknown): Extract<TimelineItem, { kind: "card" }> {
  return { kind: "card", key: "card-r1", seq: 1, requestId: "r1", toolName, input, pending: true };
}

function capture(status = 204) {
  const sent: unknown[] = [];
  server.use(
    http.post("*/api/v1/agent-sessions/s1/answers", async ({ request }) => {
      sent.push(await request.json());
      return status === 204
        ? new HttpResponse(null, { status })
        : HttpResponse.json(
            { title: "Conflict", status, detail: "Already answered" },
            { status, headers: { "Content-Type": "application/problem+json" } },
          );
    }),
  );
  return sent;
}

test("allowSendsUpdatedInput", async () => {
  const sent = capture();
  const input = { command: "go test ./..." };
  renderWithProviders(<PermissionCard sessionId="s1" item={card("Bash", input)} />);
  expect(screen.getByText("go test ./...").tagName).toBe("PRE");
  await userEvent.click(screen.getByRole("button", { name: "Allow" }));
  await waitFor(() =>
    expect(sent).toEqual([{ request_id: "r1", behavior: "allow", updated_input: input }]),
  );
});

test("buttonsStayDisabledAfterSuccess", async () => {
  const sent = capture();
  renderWithProviders(<PermissionCard sessionId="s1" item={card("Bash", { command: "ls" })} />);
  await userEvent.click(screen.getByRole("button", { name: "Allow" }));
  await waitFor(() => expect(sent).toHaveLength(1));
  await waitFor(() => expect(screen.getByRole("button", { name: "Allow" })).toBeDisabled());
  expect(screen.getByRole("button", { name: "Deny" })).toBeDisabled();
});

test("denySendsMessage", async () => {
  const sent = capture();
  renderWithProviders(
    <PermissionCard sessionId="s1" item={card("Bash", { command: "rm -rf /" })} />,
  );
  await userEvent.type(screen.getByRole("textbox", { name: "Reason for denying" }), "too risky");
  await userEvent.click(screen.getByRole("button", { name: "Deny" }));
  await waitFor(() =>
    expect(sent).toEqual([{ request_id: "r1", behavior: "deny", message: "too risky" }]),
  );
});

test("denyWithoutReasonSendsADefaultMessage", async () => {
  const sent = capture();
  renderWithProviders(
    <PermissionCard sessionId="s1" item={card("Bash", { command: "rm -rf /" })} />,
  );
  await userEvent.click(screen.getByRole("button", { name: "Deny" }));
  await waitFor(() =>
    expect(sent).toEqual([
      { request_id: "r1", behavior: "deny", message: "The user denied this request." },
    ]),
  );
});

test("editShowsDiff", () => {
  renderWithProviders(
    <PermissionCard
      sessionId="s1"
      item={card("Edit", { file_path: "a.go", old_string: "keep\nold", new_string: "keep\nnew" })}
    />,
  );
  const diff = screen.getByLabelText("Diff");
  expect(diff).toHaveTextContent("keep-old+new");
  expect(screen.getByText("-old")).toBeInTheDocument();
  expect(screen.getByText("+new")).toBeInTheDocument();
  expect(screen.getByText("a.go")).toBeInTheDocument();
});

test("writeShowsPathAndContentAsCode", () => {
  renderWithProviders(
    <PermissionCard
      sessionId="s1"
      item={card("Write", { file_path: "a/b.txt", content: "line one\nline two" })}
    />,
  );
  expect(screen.getByText("a/b.txt")).toBeInTheDocument();
  const code = screen.getByLabelText("Content");
  expect(code.tagName).toBe("PRE");
  expect(code).toHaveTextContent("line one");
  expect(code).toHaveTextContent("line two");
  expect(screen.queryByText(/"file_path"/)).not.toBeInTheDocument();
});

test("planRendersAsMarkdown", () => {
  renderWithProviders(
    <PermissionCard sessionId="s1" item={card("ExitPlanMode", { plan: "Do **this** first" })} />,
  );
  expect(screen.getByText("this").tagName).toBe("STRONG");
});

test("conflictShowsAlreadyAnswered", async () => {
  capture(409);
  renderWithProviders(<PermissionCard sessionId="s1" item={card("Bash", { command: "ls" })} />);
  await userEvent.click(screen.getByRole("button", { name: "Allow" }));
  expect(await screen.findByText("Already answered")).toBeInTheDocument();
});

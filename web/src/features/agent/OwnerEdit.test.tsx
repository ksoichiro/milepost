import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { expect, test } from "vitest";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { OwnerEdit } from "./OwnerEdit";

test("resendsTheEditedTextWithTheFileChoice", async () => {
  const sent: unknown[] = [];
  server.use(
    http.post("*/api/v1/agent-sessions/s1/rewind", async ({ request }) => {
      sent.push(await request.json());
      return new HttpResponse(null, { status: 204 });
    }),
  );
  renderWithProviders(<OwnerEdit sessionId="s1" text="old" />);
  await userEvent.click(screen.getByRole("button", { name: "Edit" }));
  const box = screen.getByRole("textbox", { name: "Edit message" });
  expect(box).toHaveValue("old");
  await userEvent.clear(box);
  await userEvent.type(box, "new");
  await userEvent.click(screen.getByRole("checkbox"));
  await userEvent.click(screen.getByRole("button", { name: "Resend" }));
  await waitFor(() => expect(sent).toEqual([{ text: "new", restore_files: true }]));
  await waitFor(() => expect(screen.queryByRole("textbox")).toBeNull());
});

test("keepsTheFormAndShowsTheRefusal", async () => {
  server.use(
    http.post("*/api/v1/agent-sessions/s1/rewind", () =>
      HttpResponse.json(
        { title: "Conflict", status: 409, detail: "only an idle session can be rewound" },
        { status: 409, headers: { "Content-Type": "application/problem+json" } },
      ),
    ),
  );
  renderWithProviders(<OwnerEdit sessionId="s1" text="old" />);
  await userEvent.click(screen.getByRole("button", { name: "Edit" }));
  await userEvent.click(screen.getByRole("button", { name: "Resend" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(/idle session/);
  expect(screen.getByRole("textbox", { name: "Edit message" })).toHaveValue("old");
});

test("cancelClosesTheForm", async () => {
  renderWithProviders(<OwnerEdit sessionId="s1" text="old" />);
  await userEvent.click(screen.getByRole("button", { name: "Edit" }));
  await userEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(screen.getByRole("button", { name: "Edit" })).toBeInTheDocument();
});

test("chatHasNoFileRestore", async () => {
  const sent: unknown[] = [];
  server.use(
    http.post("*/api/v1/agent-sessions/s1/rewind", async ({ request }) => {
      sent.push(await request.json());
      return new HttpResponse(null, { status: 204 });
    }),
  );
  renderWithProviders(<OwnerEdit sessionId="s1" text="old" chat />);
  await userEvent.click(screen.getByRole("button", { name: "Edit" }));
  expect(screen.queryByRole("checkbox")).toBeNull();
  expect(screen.queryByText(/File restore covers/)).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "Resend" }));
  await waitFor(() => expect(sent).toEqual([{ text: "old", restore_files: false }]));
});

test("staleFormKeepsTheDraftAndCannotResend", async () => {
  const { rerender } = renderWithProviders(<OwnerEdit sessionId="s1" text="old" />);
  await userEvent.click(screen.getByRole("button", { name: "Edit" }));
  const box = screen.getByRole("textbox", { name: "Edit message" });
  await userEvent.clear(box);
  await userEvent.type(box, "my draft");
  rerender(<OwnerEdit sessionId="s1" text="old" stale />);
  expect(screen.getByRole("status")).toHaveTextContent(/can no longer be edited/);
  expect(screen.getByRole("textbox", { name: "Edit message" })).toHaveValue("my draft");
  expect(screen.getByRole("button", { name: "Resend" })).toBeDisabled();
});

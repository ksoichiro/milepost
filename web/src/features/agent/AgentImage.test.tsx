import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { AgentImage } from "./AgentImage";

beforeEach(() => {
  // jsdom has no object URLs.
  URL.createObjectURL = vi.fn(() => "blob:fuda-test");
  URL.revokeObjectURL = vi.fn();
});

afterEach(() => {
  vi.restoreAllMocks();
});

test("shows a thumbnail from a blob and opens the dialog", async () => {
  server.use(
    http.get("*/api/v1/agent-sessions/s1/images/shown1", () =>
      HttpResponse.arrayBuffer(new Uint8Array([137, 80, 78, 71]).buffer, {
        headers: { "Content-Type": "image/png" },
      }),
    ),
  );
  renderWithProviders(<AgentImage sessionId="s1" id="shown1" mediaType="image/png" size="reply" />);
  const thumb = await screen.findByRole("img", { name: "Attached image" });
  expect(thumb).toHaveAttribute("src", "blob:fuda-test");

  await userEvent.click(screen.getByRole("button", { name: "Open image" }));
  const dialog = await screen.findByRole("dialog");
  expect(dialog.querySelector("img")).toHaveAttribute("src", "blob:fuda-test");
});

test("opens the dialog with Enter", async () => {
  server.use(
    http.get("*/api/v1/agent-sessions/s1/images/enter1", () =>
      HttpResponse.arrayBuffer(new Uint8Array([1]).buffer, {
        headers: { "Content-Type": "image/png" },
      }),
    ),
  );
  renderWithProviders(
    <AgentImage sessionId="s1" id="enter1" mediaType="image/png" size="message" />,
  );
  await screen.findByRole("img", { name: "Attached image" });
  screen.getByRole("button", { name: "Open image" }).focus();
  await userEvent.keyboard("{Enter}");
  expect(await screen.findByRole("dialog")).toBeInTheDocument();
});

test("shows an error state on 404", async () => {
  server.use(
    http.get("*/api/v1/agent-sessions/s1/images/gone1", () =>
      HttpResponse.json({ title: "Not Found", status: 404 }, { status: 404 }),
    ),
  );
  renderWithProviders(<AgentImage sessionId="s1" id="gone1" mediaType="image/png" size="reply" />);
  expect(await screen.findByText("Image unavailable")).toBeInTheDocument();
  expect(screen.queryByRole("img")).not.toBeInTheDocument();
});

test("the Close button closes the dialog", async () => {
  server.use(
    http.get("*/api/v1/agent-sessions/s1/images/close1", () =>
      HttpResponse.arrayBuffer(new Uint8Array([1]).buffer, {
        headers: { "Content-Type": "image/png" },
      }),
    ),
  );
  renderWithProviders(
    <AgentImage sessionId="s1" id="close1" mediaType="image/png" size="message" />,
  );
  await userEvent.click(await screen.findByRole("button", { name: "Open image" }));
  await screen.findByRole("dialog");
  await userEvent.click(screen.getByRole("button", { name: "Close" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
});

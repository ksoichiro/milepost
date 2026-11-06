import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { AgentImage } from "./AgentImage";
import { clearImageCache } from "./useAgentImage";

const originalCreate = URL.createObjectURL;
const originalRevoke = URL.revokeObjectURL;

beforeEach(() => {
  // jsdom has no object URLs.
  URL.createObjectURL = vi.fn(() => "blob:fuda-test");
  URL.revokeObjectURL = vi.fn();
});

afterEach(() => {
  // The URL cache is module state: empty it, then put the globals back.
  clearImageCache();
  URL.createObjectURL = originalCreate;
  URL.revokeObjectURL = originalRevoke;
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

const png = () =>
  HttpResponse.arrayBuffer(new Uint8Array([1]).buffer, {
    headers: { "Content-Type": "image/png" },
  });

test("shows a thumbnail from a blob and opens the dialog", async () => {
  server.use(
    http.get("*/api/v1/agent-sessions/s1/images/shown1", () =>
      HttpResponse.arrayBuffer(new Uint8Array([137, 80, 78, 71]).buffer, {
        headers: { "Content-Type": "image/png" },
      }),
    ),
  );
  renderWithProviders(<AgentImage sessionId="s1" id="shown1" size="reply" />);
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
  renderWithProviders(<AgentImage sessionId="s1" id="enter1" size="message" />);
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
  renderWithProviders(<AgentImage sessionId="s1" id="gone1" size="reply" />);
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
  renderWithProviders(<AgentImage sessionId="s1" id="close1" size="message" />);
  await userEvent.click(await screen.findByRole("button", { name: "Open image" }));
  await screen.findByRole("dialog");
  await userEvent.click(screen.getByRole("button", { name: "Close" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
});

test("two mounts of the same id make one request", async () => {
  let requests = 0;
  server.use(
    http.get("*/api/v1/agent-sessions/s1/images/twice1", () => {
      requests++;
      return png();
    }),
  );
  renderWithProviders(
    <>
      <AgentImage sessionId="s1" id="twice1" size="message" />
      <AgentImage sessionId="s1" id="twice1" size="reply" />
    </>,
  );
  expect(await screen.findAllByRole("img", { name: "Attached image" })).toHaveLength(2);
  expect(requests).toBe(1);
  expect(URL.createObjectURL).toHaveBeenCalledTimes(1);
});

test("waits for the row to come near the viewport before fetching", async () => {
  let callback: IntersectionObserverCallback = () => {};
  const observe = vi.fn();
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      constructor(cb: IntersectionObserverCallback) {
        callback = cb;
      }
      observe = observe;
      disconnect = vi.fn();
    },
  );
  let requests = 0;
  server.use(
    http.get("*/api/v1/agent-sessions/s1/images/lazy1", () => {
      requests++;
      return png();
    }),
  );
  renderWithProviders(<AgentImage sessionId="s1" id="lazy1" size="reply" />);
  expect(await screen.findByText("Loading image…")).toBeInTheDocument();
  expect(observe).toHaveBeenCalled();
  expect(requests).toBe(0);

  act(() => {
    callback([{ isIntersecting: false } as IntersectionObserverEntry], {} as IntersectionObserver);
  });
  expect(requests).toBe(0);

  act(() => {
    callback([{ isIntersecting: true } as IntersectionObserverEntry], {} as IntersectionObserver);
  });
  expect(await screen.findByRole("img", { name: "Attached image" })).toBeInTheDocument();
  expect(requests).toBe(1);
});

test("returns focus to the thumbnail when the dialog closes", async () => {
  server.use(http.get("*/api/v1/agent-sessions/s1/images/focus1", png));
  renderWithProviders(<AgentImage sessionId="s1" id="focus1" size="message" />);
  const thumb = await screen.findByRole("button", { name: "Open image" });
  await userEvent.click(thumb);
  await screen.findByRole("dialog");
  await userEvent.keyboard("{Escape}");
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  expect(thumb).toHaveFocus();
});

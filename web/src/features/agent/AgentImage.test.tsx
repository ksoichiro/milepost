import { act, fireEvent, screen, waitFor } from "@testing-library/react";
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

test("zooms with controls and resets to fit", async () => {
  server.use(http.get("*/api/v1/agent-sessions/s1/images/zoom1", png));
  renderWithProviders(<AgentImage sessionId="s1" id="zoom1" size="reply" />);
  await userEvent.click(await screen.findByRole("button", { name: "Open image" }));
  const image = (await screen.findByRole("dialog")).querySelector("img")!;
  await userEvent.click(screen.getByRole("button", { name: "Zoom in" }));
  expect(image.style.transform).toContain("scale(1.5)");
  await userEvent.click(screen.getByRole("button", { name: "Reset zoom" }));
  expect(image.style.transform).toContain("scale(1)");
});

test("wheel zoom is limited and double click returns to fit", async () => {
  server.use(http.get("*/api/v1/agent-sessions/s1/images/wheel1", png));
  renderWithProviders(<AgentImage sessionId="s1" id="wheel1" size="reply" />);
  await userEvent.click(await screen.findByRole("button", { name: "Open image" }));
  const image = (await screen.findByRole("dialog")).querySelector("img")!;
  const viewport = image.parentElement!;
  fireEvent.wheel(viewport, { deltaY: -10000 });
  expect(image.style.transform).toContain("scale(8)");
  fireEvent.doubleClick(viewport);
  expect(image.style.transform).toContain("scale(1)");
});

test("pinches and drags the image within its bounds", async () => {
  class TestPointerEvent extends MouseEvent {
    pointerId: number;
    pointerType: string;
    constructor(type: string, init: PointerEventInit) {
      super(type, init);
      this.pointerId = init.pointerId ?? 0;
      this.pointerType = init.pointerType ?? "touch";
    }
  }
  vi.stubGlobal("PointerEvent", TestPointerEvent);
  server.use(http.get("*/api/v1/agent-sessions/s1/images/pinch1", png));
  renderWithProviders(<AgentImage sessionId="s1" id="pinch1" size="reply" />);
  await userEvent.click(await screen.findByRole("button", { name: "Open image" }));
  const image = (await screen.findByRole("dialog")).querySelector("img")!;
  const viewport = image.parentElement!;
  viewport.setPointerCapture = vi.fn();
  vi.spyOn(viewport, "getBoundingClientRect").mockReturnValue({
    width: 200,
    height: 200,
    left: 0,
    top: 0,
  } as DOMRect);
  Object.defineProperties(image, { offsetWidth: { value: 200 }, offsetHeight: { value: 200 } });
  fireEvent.pointerDown(viewport, {
    pointerId: 1,
    pointerType: "touch",
    clientX: 50,
    clientY: 100,
  });
  fireEvent.pointerDown(viewport, {
    pointerId: 2,
    pointerType: "touch",
    clientX: 150,
    clientY: 100,
  });
  fireEvent.pointerMove(viewport, {
    pointerId: 2,
    pointerType: "touch",
    clientX: 250,
    clientY: 100,
  });
  expect(image.style.transform).toContain("scale(2)");
  fireEvent.pointerUp(viewport, { pointerId: 2, pointerType: "touch" });
  fireEvent.pointerMove(viewport, {
    pointerId: 1,
    pointerType: "touch",
    clientX: 1000,
    clientY: 100,
  });
  expect(image.style.transform).toContain("translate(100px)");
  fireEvent.pointerUp(viewport, { pointerId: 1, pointerType: "touch" });
  await userEvent.click(screen.getByRole("button", { name: "Zoom out" }));
  expect(image.style.transform).toContain("scale(1.33333)");
});

test("double tap toggles zoom without a synthetic double click undoing it", async () => {
  class TestPointerEvent extends MouseEvent {
    pointerId = 1;
    pointerType = "touch";
  }
  vi.stubGlobal("PointerEvent", TestPointerEvent);
  server.use(http.get("*/api/v1/agent-sessions/s1/images/tap1", png));
  renderWithProviders(<AgentImage sessionId="s1" id="tap1" size="reply" />);
  await userEvent.click(await screen.findByRole("button", { name: "Open image" }));
  const image = (await screen.findByRole("dialog")).querySelector("img")!;
  const viewport = image.parentElement!;
  viewport.setPointerCapture = vi.fn();
  for (let i = 0; i < 2; i++) {
    fireEvent.pointerDown(viewport);
    fireEvent.pointerUp(viewport);
  }
  fireEvent.doubleClick(viewport);
  expect(image.style.transform).toContain("scale(2)");
});

test("the page cannot be pinch zoomed while the dialog is open", async () => {
  const meta = document.createElement("meta");
  meta.name = "viewport";
  meta.content = "width=device-width";
  document.head.append(meta);
  try {
    server.use(http.get("*/api/v1/agent-sessions/s1/images/lock1", png));
    renderWithProviders(<AgentImage sessionId="s1" id="lock1" size="reply" />);
    await userEvent.click(await screen.findByRole("button", { name: "Open image" }));
    await screen.findByRole("dialog");
    expect(meta.content).toContain("user-scalable=no");
    await userEvent.click(screen.getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(meta.content).toBe("width=device-width");
  } finally {
    meta.remove();
  }
});

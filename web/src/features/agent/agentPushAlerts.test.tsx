import { act } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { setPreferences } from "../../lib/preferences";
import { renderWithProviders } from "../../test/render";
import { useAgentPushAlerts } from "./agentPushAlerts";

const { syncPush } = vi.hoisted(() => ({ syncPush: vi.fn(async () => {}) }));
vi.mock("../../lib/push", () => ({ syncPush }));

function Harness() {
  useAgentPushAlerts();
  return null;
}

type Fake = {
  tag: string;
  data: { displayId?: string; kind?: string; sessionId?: string };
  close: ReturnType<typeof vi.fn>;
};

let listeners: Array<(event: MessageEvent) => void> = [];
let shown: Fake[] = [];

function fakeNotification(displayId: string, tag: string): Fake {
  return { tag, data: { displayId }, close: vi.fn() };
}

function fakeChatNotification(sessionId: string, tag: string): Fake {
  return { tag, data: { kind: "chat", sessionId }, close: vi.fn() };
}

function installWorker() {
  listeners = [];
  const registration = {
    getNotifications: async (filter?: { tag?: string }) =>
      shown.filter((n) => filter?.tag === undefined || n.tag === filter.tag),
  };
  Object.defineProperty(navigator, "serviceWorker", {
    configurable: true,
    value: {
      getRegistration: async () => registration,
      addEventListener: (_: string, fn: (event: MessageEvent) => void) => listeners.push(fn),
      removeEventListener: (_: string, fn: (event: MessageEvent) => void) => {
        listeners = listeners.filter((l) => l !== fn);
      },
    },
  });
}

function post(data: unknown) {
  return act(async () => {
    for (const fn of listeners) fn({ data } as MessageEvent);
  });
}

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  syncPush.mockClear();
  shown = [];
  installWorker();
});

afterEach(() => {
  vi.useRealTimers();
  Reflect.deleteProperty(navigator, "serviceWorker");
});

test("closes the notification 10 seconds after a push for the open task", async () => {
  const n = fakeNotification("MOD-1", "t1");
  renderWithProviders(<Harness />, { route: "/p/MOD/tasks/mod-1" });
  // Shown by the worker after the task was already open.
  await act(() => vi.advanceTimersByTimeAsync(0));
  shown = [n];
  await post({ type: "agent-push", displayId: "MOD-1", tag: "t1" });
  await act(() => vi.advanceTimersByTimeAsync(9000));
  expect(n.close).not.toHaveBeenCalled();
  await act(() => vi.advanceTimersByTimeAsync(1500));
  expect(n.close).toHaveBeenCalledTimes(1);
});

test("closes a refine push for the open task after 10 seconds too", async () => {
  const n = fakeNotification("MOD-1", "r1");
  renderWithProviders(<Harness />, { route: "/p/MOD/tasks/MOD-1" });
  await act(() => vi.advanceTimersByTimeAsync(0));
  shown = [n];
  await post({ type: "refine-push", displayId: "MOD-1", tag: "r1" });
  await act(() => vi.advanceTimersByTimeAsync(10500));
  expect(n.close).toHaveBeenCalledTimes(1);
});

test("leaves other tasks alone", async () => {
  const n = fakeNotification("MOD-2", "t2");
  shown = [n];
  renderWithProviders(<Harness />, { route: "/p/MOD/tasks/MOD-1" });
  await post({ type: "agent-push", displayId: "MOD-2", tag: "t2" });
  await post({ type: "milepost-network" });
  await act(() => vi.advanceTimersByTimeAsync(20000));
  expect(n.close).not.toHaveBeenCalled();
});

test("closes matching notifications when the task is opened", async () => {
  const mine = fakeNotification("MOD-1", "t1");
  const other = fakeNotification("MOD-2", "t2");
  shown = [mine, other];
  const rendered = renderWithProviders(<Harness />, { route: "/p/MOD" });
  if (!("router" in rendered)) throw new Error("expected a router");
  await act(() =>
    rendered.router.navigate({
      to: "/p/$prefix/tasks/$id",
      params: { prefix: "MOD", id: "MOD-1" },
    }),
  );
  await act(() => vi.advanceTimersByTimeAsync(0));
  expect(mine.close).toHaveBeenCalledTimes(1);
  expect(other.close).not.toHaveBeenCalled();
});

test("closes a chat push 10 seconds after it came while that chat is open", async () => {
  const n = fakeChatNotification("s-1", "c1");
  renderWithProviders(<Harness />, { route: "/p/MOD/ask/s-1" });
  await act(() => vi.advanceTimersByTimeAsync(0));
  shown = [n];
  await post({ type: "agent-push", kind: "chat", sessionId: "s-1", displayId: "", tag: "c1" });
  await act(() => vi.advanceTimersByTimeAsync(9000));
  expect(n.close).not.toHaveBeenCalled();
  await act(() => vi.advanceTimersByTimeAsync(1500));
  expect(n.close).toHaveBeenCalledTimes(1);
});

test("leaves a chat push alone while another chat or a task is open", async () => {
  const n = fakeChatNotification("s-2", "c2");
  shown = [n];
  renderWithProviders(<Harness />, { route: "/p/MOD/ask/s-1" });
  await post({ type: "agent-push", kind: "chat", sessionId: "s-2", displayId: "", tag: "c2" });
  await act(() => vi.advanceTimersByTimeAsync(20000));
  expect(n.close).not.toHaveBeenCalled();
});

test("session ids match exactly", async () => {
  const n = fakeChatNotification("S-1", "c1");
  shown = [n];
  renderWithProviders(<Harness />, { route: "/p/MOD/ask/s-1" });
  await post({ type: "agent-push", kind: "chat", sessionId: "S-1", displayId: "", tag: "c1" });
  await act(() => vi.advanceTimersByTimeAsync(20000));
  expect(n.close).not.toHaveBeenCalled();
});

test("closes a chat's notifications when that chat is opened", async () => {
  const mine = fakeChatNotification("s-1", "c1");
  const other = fakeChatNotification("s-2", "c2");
  const task = fakeNotification("MOD-1", "t1");
  shown = [mine, other, task];
  const rendered = renderWithProviders(<Harness />, { route: "/p/MOD/ask" });
  if (!("router" in rendered)) throw new Error("expected a router");
  await act(() => vi.advanceTimersByTimeAsync(0));
  expect(mine.close).not.toHaveBeenCalled();
  await act(() =>
    rendered.router.navigate({
      to: "/p/$prefix/ask/$sessionId",
      params: { prefix: "MOD", sessionId: "s-1" },
    }),
  );
  await act(() => vi.advanceTimersByTimeAsync(0));
  expect(mine.close).toHaveBeenCalledTimes(1);
  expect(other.close).not.toHaveBeenCalled();
  expect(task.close).not.toHaveBeenCalled();
});

test("opening a task leaves chat notifications alone", async () => {
  const chat = fakeChatNotification("MOD-1", "c1");
  shown = [chat];
  renderWithProviders(<Harness />, { route: "/p/MOD/tasks/MOD-1" });
  await act(() => vi.advanceTimersByTimeAsync(0));
  expect(chat.close).not.toHaveBeenCalled();
});

test("syncs once on mount", async () => {
  setPreferences({ pushQuietStart: "22:00", pushQuietEnd: "07:00" });
  renderWithProviders(<Harness />, { route: "/p/MOD" });
  await act(() => vi.advanceTimersByTimeAsync(0));
  expect(syncPush).toHaveBeenCalledTimes(1);
  expect(syncPush).toHaveBeenCalledWith({ start: "22:00", end: "07:00" });
});

test("does nothing without a service worker", async () => {
  Reflect.deleteProperty(navigator, "serviceWorker");
  expect(() => renderWithProviders(<Harness />, { route: "/p/MOD/tasks/MOD-1" })).not.toThrow();
  await act(() => vi.advanceTimersByTimeAsync(0));
});

test("a failing notification lookup is not an unhandled rejection", async () => {
  const unhandled = vi.fn();
  process.on("unhandledRejection", unhandled);
  try {
    installWorker();
    const registration = await navigator.serviceWorker.getRegistration();
    vi.spyOn(registration!, "getNotifications").mockRejectedValue(new Error("boom"));
    renderWithProviders(<Harness />, { route: "/p/MOD/tasks/MOD-1" });
    await act(() => vi.advanceTimersByTimeAsync(0));
    // Let Node report any rejection that nobody handled.
    await new Promise((resolve) => setImmediate(resolve));
    expect(unhandled).not.toHaveBeenCalled();
  } finally {
    process.off("unhandledRejection", unhandled);
  }
});

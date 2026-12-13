import { readFileSync } from "node:fs";
import { expect, test, vi } from "vitest";

// push-sw.js is plain JavaScript loaded into the generated Workbox worker, so
// it cannot be imported. The tests evaluate its source against a fake worker
// scope and drive the listeners it registers.
const source = readFileSync("public/push-sw.js", "utf8");

type Listener = (event: unknown) => void;

function fire(listeners: Record<string, Listener>, type: string, event: unknown) {
  const fn = listeners[type];
  if (!fn) throw new Error(`no ${type} listener`);
  fn(event);
}

function load(scope = "https://h.example/") {
  const listeners: Record<string, Listener> = {};
  const postMessage = vi.fn();
  const focus = vi.fn(async () => undefined);
  const navigate = vi.fn(async () => undefined);
  const client = { postMessage, focus, navigate };
  const state = { windows: [client] as unknown[] };
  const navigator = {
    setAppBadge: vi.fn<(count: number) => Promise<void>>(async () => undefined),
    clearAppBadge: vi.fn(async () => undefined),
  };
  const self = {
    navigator,
    addEventListener: (type: string, fn: Listener) => {
      listeners[type] = fn;
    },
    registration: {
      scope,
      showNotification: vi.fn<(title: string, options: Record<string, unknown>) => Promise<void>>(
        async () => undefined,
      ),
    },
    clients: {
      matchAll: vi.fn(async () => state.windows),
      openWindow: vi.fn(async () => undefined),
    },
  };
  new Function("self", source)(self);
  return { listeners, self, client, state };
}

function pushEvent(data: unknown) {
  const waits: Promise<unknown>[] = [];
  return {
    waits,
    event: {
      data: data === undefined ? null : { text: () => data, json: () => JSON.parse(String(data)) },
      waitUntil: (p: Promise<unknown>) => waits.push(p),
    },
  };
}

const payload = {
  title: "FUDA-100 needs you",
  body: "Approve a command",
  tag: "agent-1",
  silent: false,
  display_id: "FUDA-100",
  project_prefix: "FUDA",
};

test("shows title, body, tag, silent and data", async () => {
  const { listeners, self } = load();
  const { event, waits } = pushEvent(JSON.stringify(payload));
  fire(listeners, "push", event);
  await Promise.all(waits);
  expect(self.registration.showNotification).toHaveBeenCalledWith(
    "FUDA-100 needs you",
    expect.objectContaining({
      body: "Approve a command",
      tag: "agent-1",
      silent: false,
      data: {
        displayId: "FUDA-100",
        projectPrefix: "FUDA",
        tab: "agent",
        kind: "agent",
        sessionId: "",
      },
    }),
  );
});

const chatPayload = {
  title: "Question: How does the cache work?",
  body: "How does the cache work?",
  tag: "agent-01CHAT-needs_you",
  silent: false,
  display_id: "",
  project_prefix: "FUDA",
  kind: "chat",
  session_id: "01CHAT",
};

test("a chat payload puts kind and sessionId in the notification data", async () => {
  const { listeners, self } = load();
  const { event, waits } = pushEvent(JSON.stringify(chatPayload));
  fire(listeners, "push", event);
  await Promise.all(waits);
  expect(self.registration.showNotification).toHaveBeenCalledWith(
    "Question: How does the cache work?",
    expect.objectContaining({
      data: {
        displayId: "",
        projectPrefix: "FUDA",
        tab: "agent",
        kind: "chat",
        sessionId: "01CHAT",
      },
    }),
  );
});

test("a chat payload is posted to window clients with kind and sessionId", async () => {
  const { listeners, client } = load();
  const { event, waits } = pushEvent(JSON.stringify(chatPayload));
  fire(listeners, "push", event);
  await Promise.all(waits);
  expect(client.postMessage).toHaveBeenCalledWith({
    type: "agent-push",
    displayId: "",
    tag: "agent-01CHAT-needs_you",
    kind: "chat",
    sessionId: "01CHAT",
  });
});

test("click on a chat notification opens the chat page", async () => {
  const { listeners, self, state } = load("https://h.example/fuda/");
  state.windows = [];
  const { event, waits } = clickEvent({
    displayId: "",
    projectPrefix: "A/B",
    kind: "chat",
    sessionId: "01CHAT",
  });
  fire(listeners, "notificationclick", event);
  await Promise.all(waits);
  expect(self.clients.openWindow).toHaveBeenCalledWith("https://h.example/fuda/p/A%2FB/ask/01CHAT");
});

test("click on a help chat notification opens the help chat", async () => {
  const { listeners, self, state } = load("https://h.example/fuda/");
  state.windows = [];
  const { event, waits } = clickEvent({
    displayId: "",
    projectPrefix: "",
    kind: "chat",
    sessionId: "01HELP",
  });
  fire(listeners, "notificationclick", event);
  await Promise.all(waits);
  expect(self.clients.openWindow).toHaveBeenCalledWith("https://h.example/fuda/help/01HELP");
});

test("click on a chat notification without a session falls back to the scope root", async () => {
  const { listeners, self, state } = load();
  state.windows = [];
  const { event, waits } = clickEvent({ projectPrefix: "FUDA", kind: "chat" });
  fire(listeners, "notificationclick", event);
  await Promise.all(waits);
  expect(self.clients.openWindow).toHaveBeenCalledWith("https://h.example/");
});

test("silent true is passed through", async () => {
  const { listeners, self } = load();
  const { event, waits } = pushEvent(JSON.stringify({ ...payload, silent: true }));
  fire(listeners, "push", event);
  await Promise.all(waits);
  const options = self.registration.showNotification.mock.calls[0]?.[1];
  expect(options?.silent).toBe(true);
});

test("always shows something for unparsable data", async () => {
  for (const data of ["not json", undefined]) {
    const { listeners, self } = load();
    const { event, waits } = pushEvent(data);
    fire(listeners, "push", event);
    await Promise.all(waits);
    expect(self.registration.showNotification).toHaveBeenCalledTimes(1);
    expect(self.registration.showNotification.mock.calls[0]?.[0]).toBe("milepost");
  }
});

test("posts agent-push to window clients", async () => {
  const { listeners, client } = load();
  const { event, waits } = pushEvent(JSON.stringify(payload));
  fire(listeners, "push", event);
  await Promise.all(waits);
  expect(client.postMessage).toHaveBeenCalledWith({
    type: "agent-push",
    displayId: "FUDA-100",
    tag: "agent-1",
    kind: "agent",
    sessionId: "",
  });
});

function clickEvent(data: unknown) {
  const waits: Promise<unknown>[] = [];
  const close = vi.fn();
  return {
    waits,
    close,
    event: {
      notification: { close, data },
      waitUntil: (p: Promise<unknown>) => waits.push(p),
    },
  };
}

test("click closes the notification and focuses an open window and navigates it", async () => {
  const { listeners, client } = load();
  const { event, waits, close } = clickEvent({ displayId: "FUDA-100", projectPrefix: "FUDA" });
  fire(listeners, "notificationclick", event);
  await Promise.all(waits);
  expect(close).toHaveBeenCalled();
  expect(client.focus).toHaveBeenCalled();
  expect(client.navigate).toHaveBeenCalledWith("https://h.example/p/FUDA/tasks/FUDA-100?tab=agent");
});

test("click opens a window when none is open", async () => {
  const { listeners, self, state } = load();
  state.windows = [];
  const { event, waits } = clickEvent({ displayId: "FUDA-100", projectPrefix: "FUDA" });
  fire(listeners, "notificationclick", event);
  await Promise.all(waits);
  expect(self.clients.openWindow).toHaveBeenCalledWith(
    "https://h.example/p/FUDA/tasks/FUDA-100?tab=agent",
  );
});

test("click URL stays under the scope", async () => {
  const { listeners, self, state } = load("https://h.example/fuda/");
  state.windows = [];
  const { event, waits } = clickEvent({ displayId: "FUDA-100", projectPrefix: "FUDA" });
  fire(listeners, "notificationclick", event);
  await Promise.all(waits);
  expect(self.clients.openWindow).toHaveBeenCalledWith(
    "https://h.example/fuda/p/FUDA/tasks/FUDA-100?tab=agent",
  );
});

test("push and click both hand their work to waitUntil", async () => {
  // Slow fakes: waitUntil's promise must cover them, or the worker could be
  // stopped before they finish.
  const done: string[] = [];
  const { listeners, self, client } = load();
  self.registration.showNotification.mockImplementation(async () => {
    await new Promise((r) => setTimeout(r, 5));
    done.push("show");
  });
  client.postMessage.mockImplementation(() => done.push("message"));
  const push = pushEvent(JSON.stringify(payload));
  fire(listeners, "push", push.event);
  expect(push.waits).toHaveLength(1);
  await push.waits[0];
  expect(done.sort()).toEqual(["message", "show"]);

  client.navigate.mockImplementation(async () => {
    await new Promise((r) => setTimeout(r, 5));
    done.push("navigate");
  });
  const click = clickEvent({ displayId: "FUDA-100", projectPrefix: "FUDA" });
  fire(listeners, "notificationclick", click.event);
  expect(click.waits).toHaveLength(1);
  await click.waits[0];
  expect(done).toContain("navigate");
});

test("click opens a window when navigate is unavailable", async () => {
  const { listeners, self, client } = load();
  (client as { navigate?: unknown }).navigate = undefined;
  const { event, waits } = clickEvent({ displayId: "FUDA-100", projectPrefix: "FUDA" });
  fire(listeners, "notificationclick", event);
  await Promise.all(waits);
  expect(self.clients.openWindow).toHaveBeenCalledWith(
    "https://h.example/p/FUDA/tasks/FUDA-100?tab=agent",
  );
});

test("click opens a window when navigate or focus rejects", async () => {
  for (const method of ["navigate", "focus"] as const) {
    const { listeners, self, client } = load();
    client[method].mockRejectedValue(new Error("nope"));
    const { event, waits } = clickEvent({ displayId: "FUDA-100", projectPrefix: "FUDA" });
    fire(listeners, "notificationclick", event);
    await Promise.all(waits);
    expect(self.clients.openWindow).toHaveBeenCalledWith(
      "https://h.example/p/FUDA/tasks/FUDA-100?tab=agent",
    );
  }
});

test("click URL encodes path segments", async () => {
  const { listeners, self, state } = load();
  state.windows = [];
  const { event, waits } = clickEvent({ displayId: "A?B-1", projectPrefix: "A/B" });
  fire(listeners, "notificationclick", event);
  await Promise.all(waits);
  expect(self.clients.openWindow).toHaveBeenCalledWith(
    "https://h.example/p/A%2FB/tasks/A%3FB-1?tab=agent",
  );
});

test("click prefers a visible window inside the scope", async () => {
  const { listeners, self, client, state } = load("https://h.example/fuda/");
  const outside = {
    url: "https://h.example/other/",
    focus: vi.fn(async () => undefined),
    navigate: vi.fn(async () => undefined),
  };
  const hidden = { ...client, url: "https://h.example/fuda/a", visibilityState: "hidden" };
  const visible = { ...client, url: "https://h.example/fuda/b", visibilityState: "visible" };
  state.windows = [outside, hidden, visible];
  const { event, waits } = clickEvent({ displayId: "FUDA-100", projectPrefix: "FUDA" });
  fire(listeners, "notificationclick", event);
  await Promise.all(waits);
  expect(outside.focus).not.toHaveBeenCalled();
  expect(outside.navigate).not.toHaveBeenCalled();
  expect(self.clients.openWindow).not.toHaveBeenCalled();
  expect(client.navigate).toHaveBeenCalledTimes(1);
  expect(client.navigate).toHaveBeenCalledWith(
    "https://h.example/fuda/p/FUDA/tasks/FUDA-100?tab=agent",
  );
});

test("click opens a window when every open window is outside the scope", async () => {
  const { listeners, self, state } = load("https://h.example/fuda/");
  state.windows = [{ url: "https://h.example/other/", focus: vi.fn(), navigate: vi.fn() }];
  const { event, waits } = clickEvent({ displayId: "FUDA-100", projectPrefix: "FUDA" });
  fire(listeners, "notificationclick", event);
  await Promise.all(waits);
  expect(self.clients.openWindow).toHaveBeenCalledTimes(1);
});

test("push data that is empty or not an object still shows the generic notification", async () => {
  for (const data of ["{}", "5", "null", '"text"']) {
    const { listeners, self } = load();
    const { event, waits } = pushEvent(data);
    fire(listeners, "push", event);
    await Promise.all(waits);
    expect(self.registration.showNotification).toHaveBeenCalledTimes(1);
    expect(self.registration.showNotification.mock.calls[0]?.[0]).toBe("milepost");
  }
});

test("click with missing or empty data falls back to the scope root", async () => {
  for (const data of [undefined, null, {}, { displayId: "FUDA-1" }]) {
    const { listeners, self, state } = load("https://h.example/fuda/");
    state.windows = [];
    const { event, waits } = clickEvent(data);
    fire(listeners, "notificationclick", event);
    await Promise.all(waits);
    expect(self.clients.openWindow).toHaveBeenCalledWith("https://h.example/fuda/");
  }
});

test("a refine push posts refine-push and keeps its tab in the data", async () => {
  const { listeners, self, client } = load();
  const refine = {
    ...payload,
    title: "FUDA-121 refined",
    tag: "r1",
    kind: "refine",
    tab: "detail",
  };
  const { event, waits } = pushEvent(JSON.stringify(refine));
  fire(listeners, "push", event);
  await Promise.all(waits);
  expect(self.registration.showNotification.mock.calls[0]?.[1]).toEqual(
    expect.objectContaining({
      data: {
        displayId: "FUDA-100",
        projectPrefix: "FUDA",
        tab: "detail",
        kind: "refine",
        sessionId: "",
      },
    }),
  );
  expect(client.postMessage).toHaveBeenCalledWith({
    type: "refine-push",
    displayId: "FUDA-100",
    tag: "r1",
    kind: "refine",
    sessionId: "",
  });
});

test("a push without kind or tab is an agent push", async () => {
  const { listeners, self, client } = load();
  const { event, waits } = pushEvent(JSON.stringify(payload));
  fire(listeners, "push", event);
  await Promise.all(waits);
  expect(self.registration.showNotification.mock.calls[0]?.[1]).toEqual(
    expect.objectContaining({ data: expect.objectContaining({ tab: "agent" }) }),
  );
  expect(client.postMessage).toHaveBeenCalledWith(expect.objectContaining({ type: "agent-push" }));
});

test("click opens the tab named in the data", async () => {
  const { listeners, client } = load();
  const { event, waits } = clickEvent({
    displayId: "FUDA-121",
    projectPrefix: "FUDA",
    tab: "detail",
  });
  fire(listeners, "notificationclick", event);
  await Promise.all(waits);
  expect(client.navigate).toHaveBeenCalledWith(
    "https://h.example/p/FUDA/tasks/FUDA-121?tab=detail",
  );
});

test("click falls back to the agent tab for an unknown tab", async () => {
  const { listeners, client } = load();
  const { event, waits } = clickEvent({
    displayId: "FUDA-121",
    projectPrefix: "FUDA",
    tab: "x/../",
  });
  fire(listeners, "notificationclick", event);
  await Promise.all(waits);
  expect(client.navigate).toHaveBeenCalledWith("https://h.example/p/FUDA/tasks/FUDA-121?tab=agent");
});

const analysisPayload = {
  title: "Refine analysis finished",
  body: "FUDA",
  tag: "analysis-01A",
  display_id: "",
  project_prefix: "FUDA",
  kind: "analysis",
  tab: "",
};

test("an analysis push keeps its kind and carries no task", async () => {
  const { listeners, self } = load();
  const { event, waits } = pushEvent(JSON.stringify(analysisPayload));
  fire(listeners, "push", event);
  await Promise.all(waits);
  expect(self.registration.showNotification.mock.calls[0]?.[1]).toEqual(
    expect.objectContaining({
      tag: "analysis-01A",
      data: expect.objectContaining({ kind: "analysis", projectPrefix: "FUDA", displayId: "" }),
    }),
  );
});

test("click on an analysis notification opens the project's Refine page", async () => {
  const { listeners, self, state } = load("https://h.example/fuda/");
  state.windows = [];
  const { event, waits } = clickEvent({ displayId: "", projectPrefix: "A/B", kind: "analysis" });
  fire(listeners, "notificationclick", event);
  await Promise.all(waits);
  expect(self.clients.openWindow).toHaveBeenCalledWith("https://h.example/fuda/p/A%2FB/refine");
});

test("click on an analysis notification without a project falls back to the scope root", async () => {
  const { listeners, self, state } = load();
  state.windows = [];
  const { event, waits } = clickEvent({ kind: "analysis" });
  fire(listeners, "notificationclick", event);
  await Promise.all(waits);
  expect(self.clients.openWindow).toHaveBeenCalledWith("https://h.example/");
});

test("a push with a count sets the app badge", async () => {
  const { listeners, self } = load();
  const { event, waits } = pushEvent(JSON.stringify({ ...payload, needs_you: 3 }));
  fire(listeners, "push", event);
  await Promise.all(waits);
  expect(self.navigator.setAppBadge).toHaveBeenCalledWith(3);
  expect(self.navigator.clearAppBadge).not.toHaveBeenCalled();
});

test("a push with a count of zero clears the app badge", async () => {
  const { listeners, self } = load();
  const { event, waits } = pushEvent(JSON.stringify({ ...payload, needs_you: 0 }));
  fire(listeners, "push", event);
  await Promise.all(waits);
  expect(self.navigator.clearAppBadge).toHaveBeenCalled();
  expect(self.navigator.setAppBadge).not.toHaveBeenCalled();
});

test("a push without a count leaves the app badge alone", async () => {
  const { listeners, self } = load();
  const { event, waits } = pushEvent(JSON.stringify(payload));
  fire(listeners, "push", event);
  await Promise.all(waits);
  expect(self.navigator.setAppBadge).not.toHaveBeenCalled();
  expect(self.navigator.clearAppBadge).not.toHaveBeenCalled();
});

test("a rejected badge update still shows the notification", async () => {
  const { listeners, self } = load();
  self.navigator.setAppBadge.mockRejectedValue(new Error("denied"));
  const { event, waits } = pushEvent(JSON.stringify({ ...payload, needs_you: 2 }));
  fire(listeners, "push", event);
  await Promise.all(waits);
  expect(self.registration.showNotification).toHaveBeenCalled();
});

test("a worker without the Badging API ignores the count", async () => {
  const { listeners, self } = load();
  delete (self as { navigator?: unknown }).navigator;
  const { event, waits } = pushEvent(JSON.stringify({ ...payload, needs_you: 2 }));
  fire(listeners, "push", event);
  await Promise.all(waits);
  expect(self.registration.showNotification).toHaveBeenCalled();
});

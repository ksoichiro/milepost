import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { Terminal } from "../../api/types";
import { renderApp, renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { fromBase64 } from "./input";
import type { TerminalHandlers } from "./stream";
import { TerminalPanel } from "./TerminalPanel";
import { hideTerminals, openTerminal, useTerminalState } from "./terminalState";

// jsdom has no layout to draw a terminal in. This one keeps what it is given.
const screens = vi.hoisted(
  () => [] as { text: string; type(data: string): void; resets: number }[],
);
vi.mock("@xterm/xterm", () => ({
  Terminal: class {
    text = "";
    resets = 0;
    cols = 90;
    rows = 20;
    options = {};
    modes = { applicationCursorKeysMode: false };
    type: (data: string) => void = () => {};
    constructor() {
      screens.push(this);
    }
    loadAddon() {}
    open() {}
    focus() {}
    dispose() {}
    onBinary() {}
    onResize() {}
    onData(listener: (data: string) => void) {
      this.type = listener;
    }
    write(data: Uint8Array, done?: () => void) {
      const text = new TextDecoder().decode(data);
      this.text += text;
      // A program asks the terminal what it is, and the terminal answers.
      if (text.includes("\x1b[c")) this.type("\x1b[?1;2c");
      done?.();
    }
    reset() {
      this.text = "";
      this.resets += 1;
    }
  },
}));
vi.mock("@xterm/addon-fit", () => ({
  FitAddon: class {
    fit() {}
  },
}));

// stream.test.ts covers the connection itself.
const streams = vi.hoisted(() => ({
  onOpen: (() => {}) as (id: string, handlers: TerminalHandlers) => void,
}));
vi.mock("./stream", () => ({
  followTerminal: (id: string, handlers: TerminalHandlers) => {
    streams.onOpen(id, handlers);
    return Promise.resolve();
  },
}));

const phone = vi.hoisted(() => ({ on: false }));
vi.mock("../../lib/useViewport", () => ({
  useViewport: () => (phone.on ? "phone" : "desktop"),
}));

function terminal(over: Partial<Terminal> = {}): Terminal {
  return {
    id: "t1",
    project: "MOD",
    project_id: "p1",
    runner: "local",
    runner_id: "r1",
    dir: "/repo/mod",
    state: "running",
    silent: false,
    created_at: "2027-01-02T00:00:00Z",
    ...over,
  };
}

type Stream = {
  output(text: string, old?: boolean): void;
  terminal(terminal: Terminal): void;
  connected(connected: boolean): void;
};

// A server that keeps terminals. Streams stay open until the test ends them.
function serve(terminals: Terminal[] = []) {
  const log = {
    opened: [] as unknown[],
    typed: [] as string[],
    sizes: [] as string[],
    ended: [] as string[],
    streams: new Map<string, Stream>(),
  };
  server.use(
    http.get("*/api/v1/terminals", () => HttpResponse.json({ available: true, terminals })),
    http.post("*/api/v1/terminals", async ({ request }) => {
      const body = (await request.json()) as { session_id?: string; project?: string };
      log.opened.push(body);
      const made = terminal({
        id: `new${log.opened.length}`,
        ...(body.session_id !== undefined && { session_id: body.session_id, task_id: "MOD-1" }),
      });
      terminals.push(made);
      return HttpResponse.json(made, { status: 201 });
    }),
    http.post("*/api/v1/terminals/:id/input", async ({ request }) => {
      const body = (await request.json()) as { data?: string; cols?: number; rows?: number };
      if (body.data !== undefined) log.typed.push(new TextDecoder().decode(fromBase64(body.data)));
      else log.sizes.push(`${body.cols}x${body.rows}`);
      return new HttpResponse(null, { status: 204 });
    }),
    http.delete("*/api/v1/terminals/:id", ({ params }) => {
      log.ended.push(String(params.id));
      return new HttpResponse(null, { status: 204 });
    }),
  );
  streams.onOpen = (id, handlers) => {
    handlers.connected(true);
    // The state comes first, as from the real server.
    const now = terminals.find((t) => t.id === id);
    if (now !== undefined) handlers.terminal(now);
    log.streams.set(id, {
      output: (text, old = false) =>
        act(() => handlers.output(new TextEncoder().encode(text), old)),
      terminal: (t) => act(() => handlers.terminal(t)),
      connected: (connected) => act(() => handlers.connected(connected)),
    });
  };
  return log;
}

function Shell() {
  return useTerminalState().open ? <TerminalPanel /> : null;
}

async function stream(log: ReturnType<typeof serve>, id: string): Promise<Stream> {
  return waitFor(() => {
    const found = log.streams.get(id);
    if (found === undefined) throw new Error(`no stream of ${id}`);
    return found;
  });
}

beforeEach(() => {
  screens.length = 0;
  phone.on = false;
});
afterEach(() => act(() => hideTerminals()));

test("opensAShellInTheProjectAndSendsWhatIsTyped", async () => {
  const log = serve();
  renderWithProviders(<Shell />);
  act(() => openTerminal({ project: "MOD" }));

  expect(await screen.findByText("local: /repo/mod")).toBeInTheDocument();
  expect(log.opened).toEqual([{ project: "MOD" }]);
  const s = await stream(log, "new1");
  await waitFor(() => expect(log.sizes).toEqual(["90x20"]));
  s.output("$ ");
  await waitFor(() => expect(screens.at(-1)?.text).toBe("$ "));
  screens.at(-1)?.type("ls\r");
  await waitFor(() => expect(log.typed).toEqual(["ls\r"]));
});

test("showsTheOpenTerminalOfThePlaceInsteadOfAnother", async () => {
  const log = serve([terminal(), terminal({ id: "t2", session_id: "s1", task_id: "MOD-1" })]);
  renderWithProviders(<Shell />);
  act(() => openTerminal({ sessionId: "s1" }));

  expect(await screen.findByRole("button", { name: "MOD-1", current: true })).toBeInTheDocument();
  await stream(log, "t2");
  expect(log.opened).toEqual([]);

  // The same button puts it away, and brings it back.
  act(() => openTerminal({ sessionId: "s1" }));
  expect(screen.queryByRole("region", { name: "Terminal" })).not.toBeInTheDocument();
  act(() => openTerminal({ sessionId: "s1" }));
  expect(await screen.findByRole("button", { name: "MOD-1", current: true })).toBeInTheDocument();
  expect(log.opened).toEqual([]);
});

test("newStartsOneMoreAndTabsSwitch", async () => {
  const user = userEvent.setup();
  const log = serve([terminal()]);
  renderWithProviders(<Shell />);
  act(() => openTerminal({ project: "MOD" }));
  await user.click(await screen.findByRole("button", { name: "New" }));
  expect(await screen.findByRole("button", { name: "MOD (2)", current: true })).toBeInTheDocument();
  expect(log.opened).toEqual([{ project: "MOD" }]);
  await user.click(screen.getByRole("button", { name: "MOD" }));
  expect(screen.getByRole("button", { name: "MOD", current: true })).toBeInTheDocument();
});

test("endStopsTheShellAndSaysHowItEnded", async () => {
  const user = userEvent.setup();
  const log = serve([terminal()]);
  renderWithProviders(<Shell />);
  act(() => openTerminal({ project: "MOD" }));
  const s = await stream(log, "t1");
  await user.click(screen.getByRole("button", { name: "End" }));
  await waitFor(() => expect(log.ended).toEqual(["t1"]));
  s.terminal(terminal({ state: "ended", end_reason: "The worktree was removed" }));
  s.connected(false);
  expect(await screen.findByText(/Ended: The worktree was removed/)).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "End" })).not.toBeInTheDocument();
  expect(screen.queryByText(/Reconnecting/)).not.toBeInTheDocument();
});

test("aRefusalShowsTheReasonAndTryAgain", async () => {
  const user = userEvent.setup();
  const log = serve();
  server.use(
    http.post(
      "*/api/v1/terminals",
      () => HttpResponse.json({ title: "x", detail: "studio is offline" }, { status: 503 }),
      { once: true },
    ),
  );
  renderWithProviders(<Shell />);
  act(() => openTerminal({ project: "MOD" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("studio is offline");
  await user.click(screen.getByRole("button", { name: "Try again" }));
  expect(await screen.findByText("local: /repo/mod")).toBeInTheDocument();
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  expect(log.opened).toHaveLength(1);
});

test("saysThatTheMachineDoesNotAnswer", async () => {
  const log = serve([terminal({ runner: "studio" })]);
  renderWithProviders(<Shell />);
  act(() => openTerminal({ project: "MOD" }));
  (await stream(log, "t1")).terminal(terminal({ runner: "studio", silent: true }));
  expect(await screen.findByText(/studio does not answer/)).toBeInTheDocument();
});

test("oldOutputDrawnAgainIsNotAnswered", async () => {
  const log = serve([terminal()]);
  renderWithProviders(<Shell />);
  act(() => openTerminal({ project: "MOD" }));
  const s = await stream(log, "t1");
  s.output("\x1b[c", true);
  await waitFor(() => expect(screens.at(-1)?.text).toBe("\x1b[c"));
  s.output("\x1b[c");
  await waitFor(() => expect(log.typed).toEqual(["\x1b[?1;2c"]));
});

test("phoneHasKeysTheKeyboardLacks", async () => {
  phone.on = true;
  const user = userEvent.setup();
  const log = serve([terminal()]);
  renderWithProviders(<Shell />);
  act(() => openTerminal({ project: "MOD" }));
  const keys = await screen.findByRole("toolbar", { name: "Terminal keys" });
  await waitFor(() => expect(log.sizes).toHaveLength(1));
  const typed = async (want: string) => {
    await waitFor(() => expect(log.typed.join("")).toBe(want));
    log.typed.length = 0;
  };
  await user.click(within(keys).getByRole("button", { name: "Esc" }));
  await typed("\x1b");
  await user.click(within(keys).getByRole("button", { name: "Up" }));
  await typed("\x1b[A");
  await user.click(within(keys).getByRole("button", { name: "Ctrl-C" }));
  await typed("\x03");
  const ctrl = within(keys).getByRole("button", { name: "Ctrl" });
  await user.click(ctrl);
  expect(ctrl).toHaveAttribute("aria-pressed", "true");
  act(() => screens.at(-1)?.type("r"));
  await typed("\x12");
  expect(ctrl).toHaveAttribute("aria-pressed", "false");
});

test("theRailOpensTheTerminalAndItStaysOnAnotherPage", async () => {
  const user = userEvent.setup();
  const log = serve();
  const { router } = renderApp("/p/MOD");
  await user.click(await screen.findByRole("button", { name: "Terminal" }));
  expect(await screen.findByRole("region", { name: "Terminal" })).toBeInTheDocument();
  await stream(log, "new1");
  await act(() => router.navigate({ to: "/preferences" }));
  expect(screen.getByText("local: /repo/mod")).toBeInTheDocument();
  expect(screens).toHaveLength(1);
});

test("thereIsNoButtonWithoutAServerToken", async () => {
  renderApp("/p/MOD");
  await screen.findByRole("link", { name: "Milestones" });
  expect(screen.queryByRole("button", { name: "Terminal" })).not.toBeInTheDocument();
});

test("aNewTerminalIsAnsweredOnlyTheFirstTime", async () => {
  const user = userEvent.setup();
  const log = serve([terminal({ id: "t2", session_id: "s1", task_id: "MOD-1" })]);
  renderWithProviders(<Shell />);
  act(() => openTerminal({ project: "MOD" }));
  (await stream(log, "new1")).output("\x1b[c", true);
  await waitFor(() => expect(log.typed).toEqual(["\x1b[?1;2c"]));

  await user.click(screen.getByRole("button", { name: "MOD-1" }));
  log.streams.delete("new1");
  await user.click(screen.getByRole("button", { name: "MOD" }));
  const back = await stream(log, "new1");
  back.output("\x1b[c", true);
  act(() => screens.at(-1)?.type("x"));
  await waitFor(() => expect(log.typed.at(-1)).toBe("x"));
  expect(log.typed).toHaveLength(2);
});

test("aRefusedNewKeepsTheTerminalOnTheScreen", async () => {
  const user = userEvent.setup();
  serve([terminal()]);
  server.use(
    http.post("*/api/v1/terminals", () =>
      HttpResponse.json({ title: "x", detail: "10 terminals are open" }, { status: 409 }),
    ),
  );
  renderWithProviders(<Shell />);
  act(() => openTerminal({ project: "MOD" }));
  await user.click(await screen.findByRole("button", { name: "New" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("10 terminals are open");
  expect(screen.getByTestId("terminal-screen")).toBeInTheDocument();
});

import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { setFontStatus } from "../../lib/fontStatus";
import { getPreferences, setPreferences } from "../../lib/preferences";
import * as push from "../../lib/push";
import { catalogApiUrl, resetSchemeCatalog } from "../../lib/schemeCatalog";
import { selectOption } from "../../test/select";
import { pickTime } from "../../test/time";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";
import { hasUnsavedServerChanges } from "./unsaved";

// The real module needs a service worker; the screen only needs its answers.
function stubPush(state: push.PushState) {
  vi.spyOn(push, "getPushState").mockResolvedValue(state);
  return {
    enable: vi.spyOn(push, "enablePush").mockResolvedValue("on"),
    disable: vi.spyOn(push, "disablePush").mockResolvedValue(undefined),
    sync: vi.spyOn(push, "syncPush").mockResolvedValue(undefined),
  };
}

beforeEach(() => {
  stubPush("off");
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  resetSchemeCatalog();
});

test("askAboutMilepostIsAButtonThatOpensANewHelpChat", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/preferences");

  // A button (not a link) so it takes the same hover and press styles as the other buttons.
  await user.click(await screen.findByRole("button", { name: "Ask about milepost" }));
  await waitFor(() => expect(router.state.location.pathname).toBe("/help"));
  expect(router.state.location.search).toMatchObject({ new: true });
});

test("jumpListHasEverySectionAndMovesToItsHeading", async () => {
  const user = userEvent.setup();
  const scroll = vi.fn();
  Element.prototype.scrollIntoView = scroll;
  const { router } = renderApp("/preferences");

  const nav = await screen.findByRole("navigation", { name: "Sections" });
  const labels = within(nav)
    .getAllByRole("link")
    .map((link) => link.textContent);
  expect(labels).toEqual([
    "Help",
    "This browser",
    "Server",
    "Work kinds",
    "Runners",
    "Claude Code and Codex",
  ]);
  for (const label of labels) {
    const heading = await screen.findByRole("heading", { level: 2, name: label ?? "" });
    expect(heading.closest("section")?.id).not.toBe("");
  }

  await user.click(within(nav).getByRole("link", { name: "Server" }));
  await waitFor(() => expect(router.state.location.hash).toBe("server"));
  await waitFor(() => expect(scroll).toHaveBeenCalled());
  expect(scroll.mock.contexts.at(-1)).toBe(document.getElementById("server"));
});

test("openingWithAHashScrollsToThatSection", async () => {
  const scroll = vi.fn();
  Element.prototype.scrollIntoView = scroll;
  renderApp("/preferences#binaries");

  await screen.findByRole("heading", { level: 2, name: "Claude Code and Codex" });
  await waitFor(() =>
    expect(scroll.mock.contexts.at(-1)).toBe(document.getElementById("binaries")),
  );
});

// jsdom has no layout, so the page height and the observer that reports it are driven by hand.
async function openWithHashAndGrowingPage(route: string) {
  const scroll = vi.fn();
  Element.prototype.scrollIntoView = scroll;
  let height = 1000;
  vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockImplementation(() => height);
  const reports = new Set<() => void>();
  vi.stubGlobal(
    "ResizeObserver",
    class {
      private readonly report: () => void;
      constructor(callback: () => void) {
        this.report = callback;
      }
      observe() {
        reports.add(this.report);
      }
      unobserve() {}
      disconnect() {
        reports.delete(this.report);
      }
    },
  );
  const { router } = renderApp(route);
  await waitFor(() => expect(scroll).toHaveBeenCalled());
  scroll.mockClear();
  return {
    router,
    scroll,
    resizeTo(next: number) {
      height = next;
      act(() => {
        for (const report of [...reports]) report();
      });
    },
  };
}

test("aSectionOpenedByHashIsAlignedAgainWhenThePageGrows", async () => {
  const { scroll, resizeTo } = await openWithHashAndGrowingPage("/preferences#runners");

  // The first report of an observer comes without a change of size.
  resizeTo(1000);
  expect(scroll).not.toHaveBeenCalled();

  resizeTo(1800);
  expect(scroll.mock.contexts).toEqual([document.getElementById("runners")]);
  resizeTo(2400);
  expect(scroll).toHaveBeenCalledTimes(2);
});

test.each([
  new Event("wheel"),
  new Event("pointerdown"),
  new KeyboardEvent("keydown", { key: "PageDown" }),
])("aSectionOpenedByHashStaysPutAfterTheUserActs($type)", async (event) => {
  const { scroll, resizeTo } = await openWithHashAndGrowingPage("/preferences#runners");

  window.dispatchEvent(event);
  resizeTo(1800);

  expect(scroll).not.toHaveBeenCalled();
});

test("aSectionOpenedByHashStaysPutOnceThePageHadTimeToLoad", async () => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"], shouldAdvanceTime: true });
  try {
    const { scroll, resizeTo } = await openWithHashAndGrowingPage("/preferences#runners");

    vi.advanceTimersByTime(10_000);
    resizeTo(1800);

    expect(scroll).not.toHaveBeenCalled();
  } finally {
    vi.useRealTimers();
  }
});

test("goingBackToASectionLeavesTheRestoredPositionAlone", async () => {
  const { router, scroll, resizeTo } = await openWithHashAndGrowingPage("/preferences#runners");
  await act(() => router.navigate({ to: "/disk" }));
  await waitFor(() => expect(document.getElementById("runners")).toBeNull());
  act(() => router.history.back());
  await waitFor(() => expect(document.getElementById("runners")).not.toBeNull());
  await waitFor(() => expect(scroll).toHaveBeenCalled());
  scroll.mockClear();

  resizeTo(1800);

  expect(scroll).not.toHaveBeenCalled();
});

test("jumpingBetweenSectionsDoesNotAskAboutUnsavedChanges", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/preferences");
  const nav = await screen.findByRole("navigation", { name: "Sections" });
  const field = await screen.findByLabelText("Claude Code refine model");
  await waitFor(() => expect(field).toBeEnabled());
  await user.type(field, "opus");
  expect(hasUnsavedServerChanges()).toBe(true);

  await user.click(within(nav).getByRole("link", { name: "Work kinds" }));

  await waitFor(() => expect(router.state.location.hash).toBe("work-kinds"));
  expect(screen.getByLabelText("Claude Code refine model")).toHaveValue("opus");
  expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
});

test("phoneBarPositionPersists", async () => {
  const user = userEvent.setup();
  renderApp("/preferences");

  await user.click(await screen.findByRole("radio", { name: "Bottom" }));
  expect(getPreferences().topbarBottom).toBe(true);
  await user.click(screen.getByRole("radio", { name: "Top" }));
  expect(getPreferences().topbarBottom).toBe(false);
});

// Each notification option has its own hint next to it.
function hintOf(toggle: HTMLElement) {
  const field = toggle.closest("div");
  if (field === null) throw new Error("toggle outside a field");
  return within(field);
}

test("editsPersistToPreferences", async () => {
  const user = userEvent.setup();
  renderApp("/preferences");

  const actor = await screen.findByLabelText("Actor name");
  await user.clear(actor);
  await user.type(actor, "soichiro");
  expect(getPreferences().actor).toBe("soichiro");

  await user.click(screen.getByRole("radio", { name: "Dark" }));
  expect(getPreferences().theme).toBe("dark");
});

test("paletteChoicePersistsAndAppliesToThePage", async () => {
  const user = userEvent.setup();
  renderApp("/preferences");

  await user.click(await screen.findByRole("radio", { name: "Dark" }));
  const palette = screen.getByLabelText("Palette");
  await user.click(palette);
  expect(
    within(screen.getByRole("listbox")).getByRole("option", { name: "Nord (dark only)" }),
  ).toBeInTheDocument();
  await user.keyboard("{Escape}");

  await selectOption(user, palette, "catppuccin");
  expect(getPreferences().palette).toBe("catppuccin");
  await waitFor(() =>
    expect(document.documentElement).toHaveAttribute("data-palette", "catppuccin"),
  );
  expect(document.documentElement.style.getPropertyValue("--bg")).toBe("#1e1e2e");

  await selectOption(user, palette, "default");
  expect(getPreferences().palette).toBe("default");
  await waitFor(() => expect(document.documentElement).not.toHaveAttribute("data-palette"));
});

const schemeUrl = "https://example.test/schemes/ocean.yaml";
const scheme = `name: "Ocean"
variant: "dark"
palette:
${[
  "2b303b",
  "343d46",
  "4f5b66",
  "65737e",
  "a7adba",
  "c0c5ce",
  "dfe1e8",
  "eff1f5",
  "bf616a",
  "d08770",
  "ebcb8b",
  "a3be8c",
  "96b5b4",
  "8fa1b3",
  "b48ead",
  "ab7967",
]
  .map((hex, index) => `  base0${index.toString(16).toUpperCase()}: "#${hex}"`)
  .join("\n")}
`;

function serveScheme(body: string, status = 200) {
  server.use(http.get(schemeUrl, () => new HttpResponse(body, { status })));
}

test("importedPaletteIsAddedSelectedAndRemovable", async () => {
  serveScheme(scheme);
  const user = userEvent.setup();
  setPreferences({ theme: "dark" });
  renderApp("/preferences");

  await user.type(await screen.findByLabelText("base16 scheme URL"), schemeUrl);
  await user.click(screen.getByRole("button", { name: "Import" }));

  const id = `imported:${schemeUrl}`;
  await waitFor(() => expect(getPreferences().palette).toBe(id));
  expect(getPreferences().importedPalettes).toHaveLength(1);
  await waitFor(() =>
    expect(document.documentElement.style.getPropertyValue("--bg")).toBe("#2b303b"),
  );
  expect(screen.getByLabelText("base16 scheme URL")).toHaveValue("");

  const select = screen.getByLabelText("Palette");
  expect(select).toHaveAttribute("data-value", id);
  await user.click(select);
  const paletteList = screen.getByRole("listbox");
  expect(
    within(paletteList).getByRole("option", { name: /Ocean \(dark only\)/ }),
  ).toHaveTextContent("Imported base16 scheme");
  expect(within(paletteList).getByRole("option", { name: /^Nord/ })).toBeInTheDocument();
  await user.keyboard("{Escape}");

  // Importing the same URL again replaces the entry instead of adding one.
  await user.type(screen.getByLabelText("base16 scheme URL"), schemeUrl);
  await user.click(screen.getByRole("button", { name: "Import" }));
  await waitFor(() => expect(screen.getByLabelText("base16 scheme URL")).toHaveValue(""));
  expect(getPreferences().importedPalettes).toHaveLength(1);

  // Folded by default, so a long list does not stretch the screen.
  const list = screen.getByRole("list", { name: "Imported palettes" });
  expect(list).not.toBeVisible();
  await user.click(screen.getByText("Imported palettes (1)"));
  expect(list).toBeVisible();
  expect(within(list).getByText("Ocean", { exact: false })).toBeInTheDocument();
  await user.click(within(list).getByRole("button", { name: "Remove Ocean" }));
  expect(getPreferences().importedPalettes).toEqual([]);
  expect(getPreferences().palette).toBe("default");
  await waitFor(() => expect(document.documentElement).not.toHaveAttribute("data-palette"));
  expect(screen.queryByRole("list", { name: "Imported palettes" })).not.toBeInTheDocument();
});

test("paletteImportErrorsKeepTheSettingsAndRetry", async () => {
  const user = userEvent.setup();
  setPreferences({ palette: "nord" });
  renderApp("/preferences");
  const input = await screen.findByLabelText("base16 scheme URL");

  await user.type(input, "http://example.test/a.yaml");
  await user.click(screen.getByRole("button", { name: "Import" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("Enter an https:// URL");

  await user.clear(input);
  await user.type(input, schemeUrl);
  serveScheme("<html>nope</html>");
  await user.click(screen.getByRole("button", { name: "Import" }));
  expect(await screen.findByText(/Not a base16 scheme/)).toBeInTheDocument();

  serveScheme("", 404);
  await user.click(screen.getByRole("button", { name: "Retry" }));
  expect(await screen.findByText("The server answered 404.")).toBeInTheDocument();
  expect(getPreferences()).toMatchObject({ palette: "nord", importedPalettes: [] });

  serveScheme(scheme);
  await user.click(screen.getByRole("button", { name: "Retry" }));
  await waitFor(() => expect(getPreferences().palette).toBe(`imported:${schemeUrl}`));
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

const rawBase = "https://raw.githubusercontent.com/tinted-theming/schemes/spec-0.11";

function serveCatalog(base16: HttpResponse<string> | string[]) {
  let calls = 0;
  const listing = (dir: string, names: string[]) =>
    HttpResponse.json(names.map((name) => ({ name: `${name}.yaml`, type: "file", path: dir })));
  server.use(
    http.get(catalogApiUrl("base16").split("?")[0] ?? "", () => {
      calls += 1;
      return Array.isArray(base16) ? listing("base16", base16) : base16;
    }),
    http.get(catalogApiUrl("base24").split("?")[0] ?? "", () => listing("base24", ["ocean-24"])),
    // jsdom has no IntersectionObserver, so every swatch loads its file.
    http.get(`${rawBase}/*`, () => new HttpResponse(scheme)),
  );
  return { calls: () => calls };
}

test("schemeListIsSearchedAndPickedToImport", async () => {
  const catalog = serveCatalog(["nord", "ocean", "ocean-light"]);
  const user = userEvent.setup();
  setPreferences({ theme: "dark" });
  renderApp("/preferences");

  await user.click(await screen.findByRole("button", { name: "Browse tinted-theming schemes" }));
  const search = await screen.findByLabelText("Search schemes");
  const list = await screen.findByRole("list", { name: "Schemes" });
  expect(within(list).getAllByRole("button")).toHaveLength(4);
  // Each entry shows a few of its colors once its file is read.
  const nord = within(list).getByRole("button", { name: "nord" });
  await waitFor(() =>
    expect(nord.querySelector("[data-swatch] span")).toHaveStyle({ background: "#2b303b" }),
  );

  await user.type(search, "OCEAN");
  expect(
    within(list)
      .getAllByRole("button")
      .map((b) => b.textContent),
  ).toEqual(["ocean", "ocean-24 base24", "ocean-light"]);
  await user.click(within(list).getByRole("button", { name: "ocean" }));

  const id = `imported:${rawBase}/base16/ocean.yaml`;
  await waitFor(() => expect(getPreferences().palette).toBe(id));
  expect(getPreferences().importedPalettes).toMatchObject([{ label: "Ocean" }]);

  // Closing and opening again reuses the list instead of asking GitHub.
  await user.click(screen.getByRole("button", { name: "Hide scheme list" }));
  await user.click(screen.getByRole("button", { name: "Browse tinted-theming schemes" }));
  expect(await screen.findByRole("list", { name: "Schemes" })).toBeInTheDocument();
  expect(catalog.calls()).toBe(1);
});

test("schemeListEnterImportsTheFirstMatch", async () => {
  serveCatalog(["nord", "ocean"]);
  const user = userEvent.setup();
  renderApp("/preferences");

  await user.click(await screen.findByRole("button", { name: "Browse tinted-theming schemes" }));
  await screen.findByRole("list", { name: "Schemes" });
  await user.type(screen.getByLabelText("Search schemes"), "oce{Enter}");
  await waitFor(() =>
    expect(getPreferences().palette).toBe(`imported:${rawBase}/base16/ocean.yaml`),
  );
});

test("schemeListShowsEveryMatch", async () => {
  const names = Array.from({ length: 120 }, (_, index) => `s${String(index).padStart(3, "0")}`);
  serveCatalog(names);
  const user = userEvent.setup();
  renderApp("/preferences");

  await user.click(await screen.findByRole("button", { name: "Browse tinted-theming schemes" }));
  const list = await screen.findByRole("list", { name: "Schemes" });
  expect(within(list).getAllByRole("button")).toHaveLength(121);
  expect(screen.getByText(/^121 schemes\./)).toBeInTheDocument();
});

test("schemeListFailureShowsRetryAndKeepsTheUrlField", async () => {
  serveCatalog(new HttpResponse("", { status: 403 }));
  const user = userEvent.setup();
  renderApp("/preferences");

  await user.click(await screen.findByRole("button", { name: "Browse tinted-theming schemes" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(/GitHub answered 403/);
  expect(screen.getByLabelText("base16 scheme URL")).toBeEnabled();

  serveCatalog(["ocean"]);
  await user.click(screen.getByRole("button", { name: "Retry" }));
  const list = await screen.findByRole("list", { name: "Schemes" });
  expect(within(list).getByRole("button", { name: "ocean" })).toBeInTheDocument();
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

test("splitsBrowserAndServerSettingsIntoNamedSections", async () => {
  renderApp("/preferences");

  const browser = await screen.findByRole("region", { name: "This browser" });
  expect(within(browser).getByText(/kept in this browser only/i)).toBeInTheDocument();
  expect(within(browser).getByLabelText("Actor name")).toBeInTheDocument();
  expect(within(browser).queryByLabelText("Claude Code refine model")).toBeNull();

  const server = await screen.findByRole("region", { name: "Server" });
  expect(within(server).getByText(/shared by every device/i)).toBeInTheDocument();
  expect(within(server).getByLabelText("Claude Code refine model")).toBeInTheDocument();
  expect(within(server).queryByLabelText("Actor name")).toBeNull();
  // The server-wide launch template renders only after the settings fetch,
  // so wait for it before asserting where it lives.
  expect(await within(server).findByLabelText("Launch template")).toBeInTheDocument();
  expect(within(browser).queryByLabelText("Launch template")).toBeNull();
  for (const group of ["Refine", "Agent", "Pull requests"]) {
    expect(within(server).getByRole("heading", { level: 3, name: group })).toBeInTheDocument();
  }
  // The browser section comes first.
  expect(browser.compareDocumentPosition(server) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
});

test("forgetTokenClearsIt", async () => {
  const user = userEvent.setup();
  setPreferences({ token: "secret" });
  renderApp("/preferences");

  await user.click(await screen.findByRole("button", { name: "Forget token" }));

  expect(getPreferences().token).toBeNull();
  expect(screen.queryByRole("button", { name: "Forget token" })).toBeNull();
});

test("forgetTokenIsHiddenWithoutAToken", async () => {
  renderApp("/preferences");

  await screen.findByLabelText("Actor name");
  expect(screen.queryByRole("button", { name: "Forget token" })).toBeNull();
});

// The refine switch is gone: the push switch covers refine as well.
test("hasNoSeparateRefineNotificationSwitch", async () => {
  renderApp("/preferences");

  await screen.findByLabelText("Actor name");
  expect(screen.queryByRole("checkbox", { name: "Notify when a refine finishes" })).toBeNull();
});

const pushLabel = "Notify when an agent needs you or a refine finishes";

test("pushSwitchReflectsTheSubscription", async () => {
  stubPush("on");
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: pushLabel });
  await waitFor(() => expect(toggle).toBeChecked());
});

test("turningPushOnSubscribesWithTheStoredQuietHours", async () => {
  const user = userEvent.setup();
  const calls = stubPush("off");
  setPreferences({ pushQuietStart: "22:00", pushQuietEnd: "07:00" });
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: pushLabel });
  await waitFor(() => expect(toggle).toBeEnabled());
  await user.click(toggle);

  expect(calls.enable).toHaveBeenCalledWith({ start: "22:00", end: "07:00" });
  await waitFor(() => expect(toggle).toBeChecked());

  await user.click(toggle);
  expect(calls.disable).toHaveBeenCalledOnce();
  await waitFor(() => expect(toggle).not.toBeChecked());
});

test("quietHoursShowTheStoredValues", async () => {
  setPreferences({ pushQuietStart: "22:00", pushQuietEnd: "07:00" });
  renderApp("/preferences");

  expect(await screen.findByLabelText("Quiet hours from")).toHaveTextContent("22:00");
  expect(screen.getByLabelText("Quiet hours to")).toHaveTextContent("07:00");
});

test("changingAQuietTimeStoresItAndSyncsWhenPushIsOn", async () => {
  const user = userEvent.setup();
  const calls = stubPush("on");
  setPreferences({ pushQuietStart: "22:00", pushQuietEnd: "07:00" });
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: pushLabel });
  await waitFor(() => expect(toggle).toBeChecked());
  await pickTime(user, screen.getByLabelText("Quiet hours to"), "08:30");

  expect(getPreferences().pushQuietEnd).toBe("08:30");
  await waitFor(() => expect(calls.sync).toHaveBeenCalledWith({ start: "22:00", end: "08:30" }));
});

test("changingAQuietTimeWhilePushIsOffOnlyStoresIt", async () => {
  const user = userEvent.setup();
  const calls = stubPush("off");
  renderApp("/preferences");

  const from = await screen.findByLabelText("Quiet hours from");
  // The app shell syncs once on load, which is not the edit under test.
  calls.sync.mockClear();
  await pickTime(user, from, "21:00");
  await pickTime(user, screen.getByLabelText("Quiet hours to"), "06:00");

  expect(getPreferences().pushQuietStart).toBe("21:00");
  expect(calls.sync).not.toHaveBeenCalled();
});

test("clearingOneQuietTimeRemovesTheWindow", async () => {
  const user = userEvent.setup();
  setPreferences({ pushQuietStart: "22:00", pushQuietEnd: "07:00" });
  renderApp("/preferences");

  await pickTime(user, await screen.findByLabelText("Quiet hours to"), "");

  expect(getPreferences().pushQuietStart).toBe("");
  expect(getPreferences().pushQuietEnd).toBe("");
});

test("pushUnsupportedShowsAHintAndDisablesTheSwitch", async () => {
  stubPush("unsupported");
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: pushLabel });
  await waitFor(() => expect(toggle).toBeDisabled());
  expect(hintOf(toggle).getByText(/needs https or localhost/i)).toBeInTheDocument();
});

test("pushBlockedShowsAHintAndDisablesTheSwitch", async () => {
  stubPush("blocked");
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: pushLabel });
  await waitFor(() => expect(toggle).toBeDisabled());
  expect(hintOf(toggle).getByText(/blocked for this site/i)).toBeInTheDocument();
});

test("aHalfSetWindowIsStoredButNotSynced", async () => {
  const user = userEvent.setup();
  const calls = stubPush("on");
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: pushLabel });
  await waitFor(() => expect(toggle).toBeChecked());
  // The app shell syncs once on load, which is not the edit under test.
  calls.sync.mockClear();
  await pickTime(user, screen.getByLabelText("Quiet hours from"), "22:00");
  expect(getPreferences().pushQuietStart).toBe("22:00");
  expect(calls.sync).not.toHaveBeenCalled();

  await pickTime(user, screen.getByLabelText("Quiet hours to"), "07:00");
  await waitFor(() => expect(calls.sync).toHaveBeenCalledWith({ start: "22:00", end: "07:00" }));
});

test("syncsRunInOrder", async () => {
  const user = userEvent.setup();
  const calls = stubPush("on");
  const order: string[] = [];
  let release: () => void = () => {};
  calls.sync.mockImplementation(async (quiet) => {
    // The app shell syncs once on load with the stored 06:00, which is not an edit.
    if (quiet.end === "06:00") return;
    order.push(`start ${quiet.end}`);
    if (quiet.end === "07:00") await new Promise<void>((resolve) => (release = resolve));
    order.push(`end ${quiet.end}`);
  });
  setPreferences({ pushQuietStart: "22:00", pushQuietEnd: "06:00" });
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: pushLabel });
  await waitFor(() => expect(toggle).toBeChecked());
  await pickTime(user, screen.getByLabelText("Quiet hours to"), "07:00");
  await pickTime(user, screen.getByLabelText("Quiet hours to"), "08:00");
  await waitFor(() => expect(order).toEqual(["start 07:00"]));
  release();
  await waitFor(() =>
    expect(order).toEqual(["start 07:00", "end 07:00", "start 08:00", "end 08:00"]),
  );
});

test("aRejectedEnableShowsAnErrorAndLeavesTheSwitchOff", async () => {
  const user = userEvent.setup();
  const calls = stubPush("off");
  calls.enable.mockRejectedValue(new Error("The server did not accept the subscription."));
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: pushLabel });
  await waitFor(() => expect(toggle).toBeEnabled());
  await user.click(toggle);

  expect(await screen.findByRole("alert")).toHaveTextContent("did not accept");
  expect(toggle).not.toBeChecked();
  expect(toggle).toBeEnabled();
});

test("aRejectedDisableShowsAnErrorAndLeavesTheSwitchOn", async () => {
  const user = userEvent.setup();
  const calls = stubPush("on");
  calls.disable.mockRejectedValue(new Error("The server did not remove the subscription."));
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: pushLabel });
  await waitFor(() => expect(toggle).toBeChecked());
  await user.click(toggle);

  expect(await screen.findByRole("alert")).toHaveTextContent("did not remove");
  expect(toggle).toBeChecked();
});

test("aFailingPushStateCheckDoesNotLeaveTheSwitchDisabledForever", async () => {
  vi.spyOn(push, "getPushState").mockRejectedValue(new Error("boom"));
  renderApp("/preferences");

  const toggle = await screen.findByRole("checkbox", { name: pushLabel });
  await waitFor(() =>
    expect(hintOf(toggle).getByText(/needs https or localhost/i)).toBeInTheDocument(),
  );
});

test("fontEditsPersistAndApplyToRoot", async () => {
  const user = userEvent.setup();
  renderApp("/preferences");
  const style = document.documentElement.style;

  await user.type(await screen.findByLabelText("Text font"), "Inter");
  expect(getPreferences().fontSans).toBe("Inter");
  expect(style.getPropertyValue("--font-sans")).toBe('"Inter", var(--font-sans-default)');

  await user.type(screen.getByLabelText("Monospace font"), "Fira Code");
  expect(getPreferences().fontMono).toBe("Fira Code");

  const size = screen.getByLabelText("Base font size (px)");
  await user.clear(size);
  await user.type(size, "16");
  expect(getPreferences().fontSize).toBe(16);
  expect(style.getPropertyValue("--font-scale")).toBe(String(16 / 14));

  // A value outside the range is not stored, so the page keeps the last good size.
  await user.clear(size);
  await user.type(size, "99");
  expect(getPreferences().fontSize).toBe(16);
});

test("fontStylesheetUrlsPersist", async () => {
  const user = userEvent.setup();
  renderApp("/preferences");

  await user.type(
    await screen.findByLabelText("Text font stylesheet URL"),
    "https://fonts.test/sans.css",
  );
  expect(getPreferences().fontSansUrl).toBe("https://fonts.test/sans.css");

  await user.type(
    screen.getByLabelText("Monospace font stylesheet URL"),
    "https://fonts.test/mono.css",
  );
  expect(getPreferences().fontMonoUrl).toBe("https://fonts.test/mono.css");
});

test("anUnusableStylesheetUrlShowsTheFormatMessage", async () => {
  const user = userEvent.setup();
  renderApp("/preferences");

  const input = await screen.findByLabelText("Text font stylesheet URL");
  await user.type(input, "http://x.test/a.css");
  expect(screen.getByText("Enter an https:// URL")).toBeInTheDocument();

  await user.clear(input);
  await user.type(input, "https://x.test/a.css");
  expect(screen.queryByText("Enter an https:// URL")).not.toBeInTheDocument();
});

test("aFailedStylesheetShowsTheErrorUntilTheUrlIsCleared", async () => {
  const user = userEvent.setup();
  renderApp("/preferences");
  const message = "Could not load this stylesheet. The system font is used.";

  const input = await screen.findByLabelText("Text font stylesheet URL");
  await user.type(input, "https://x.test/a.css");
  act(() => {
    setFontStatus("sans", "error");
  });
  expect(screen.getByText(message)).toBeInTheDocument();

  await user.clear(input);
  // The layout applies the empty URL after its debounce, which resets the status.
  await waitFor(() => expect(screen.queryByText(message)).not.toBeInTheDocument(), {
    timeout: 2000,
  });
});

test("retryReloadsAStylesheetThatFailedAndClearsTheError", async () => {
  const user = userEvent.setup();
  renderApp("/preferences");
  const message = "Could not load this stylesheet. The system font is used.";

  await user.type(await screen.findByLabelText("Text font stylesheet URL"), "https://x.test/a.css");
  await waitFor(() =>
    expect(document.querySelector('link[data-milepost-font="sans"]')).not.toBeNull(),
  );
  const failed = document.querySelector('link[data-milepost-font="sans"]');
  act(() => {
    failed?.dispatchEvent(new Event("error"));
  });
  expect(screen.getByText(message)).toBeInTheDocument();

  await user.click(screen.getByRole("button", { name: "Retry" }));
  const retried = document.querySelector('link[data-milepost-font="sans"]');
  expect(retried).not.toBe(failed);
  act(() => {
    retried?.dispatchEvent(new Event("load"));
  });
  expect(screen.queryByText(message)).not.toBeInTheDocument();
});

test("leavingWithUnsavedServerChangesAsksAndStayKeepsTheEdit", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/preferences");

  const field = await screen.findByLabelText("Claude Code refine model");
  await waitFor(() => expect(field).toBeEnabled());
  await user.type(field, "opus");
  void router.navigate({ to: "/" });

  const dialog = await screen.findByRole("alertdialog", { name: /unsaved changes/i });
  await user.click(within(dialog).getByRole("button", { name: "Stay" }));
  expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  expect(router.state.location.pathname).toBe("/preferences");
  expect(screen.getByLabelText("Claude Code refine model")).toHaveValue("opus");
});

test("leavingWithUnsavedServerChangesProceedsOnLeave", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/preferences");

  const field = await screen.findByLabelText("Claude Code refine model");
  await waitFor(() => expect(field).toBeEnabled());
  await user.type(field, "opus");
  void router.navigate({ to: "/" });

  const dialog = await screen.findByRole("alertdialog");
  await user.click(within(dialog).getByRole("button", { name: "Leave" }));
  await waitFor(() => expect(router.state.location.pathname).not.toBe("/preferences"));
});

test("leavingWithoutUnsavedServerChangesDoesNotAsk", async () => {
  const { router } = renderApp("/preferences");

  await screen.findByLabelText("Claude Code refine model");
  await router.navigate({ to: "/" });
  expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  expect(router.state.location.pathname).not.toBe("/preferences");
});

// The tab-close prompt itself is the router's (browser history only, so a
// memory history cannot show it). What this screen owes it is the answer.
test("unsavedServerChangesAreReportedUntilTheScreenIsLeft", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/preferences");

  const field = await screen.findByLabelText("Claude Code refine model");
  // The field stays disabled until the settings load, and typing into it does nothing.
  await waitFor(() => expect(field).toBeEnabled());
  expect(hasUnsavedServerChanges()).toBe(false);
  await user.type(field, "opus");
  expect(hasUnsavedServerChanges()).toBe(true);

  void router.navigate({ to: "/" });
  await user.click(await screen.findByRole("button", { name: "Leave" }));
  await waitFor(() => expect(hasUnsavedServerChanges()).toBe(false));
});

function settingsFile(preferences: Record<string, unknown>, name = "settings.json") {
  const content = { format: "milepost.preferences", version: 1, preferences };
  return new File([JSON.stringify(content)], name, { type: "application/json" });
}

test("exportSavesTheSettingsWithoutTheToken", async () => {
  const user = userEvent.setup();
  setPreferences({ actor: "soichiro", token: "secret" });
  let blob: Blob | undefined;
  // jsdom has neither of these.
  URL.createObjectURL = vi.fn((saved: Blob) => {
    blob = saved;
    return "blob:settings";
  });
  URL.revokeObjectURL = vi.fn();
  let name = "";
  vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (
    this: HTMLAnchorElement,
  ) {
    name = this.download;
  });
  renderApp("/preferences");

  await user.click(await screen.findByRole("button", { name: "Export settings" }));

  expect(name).toMatch(/^milepost-preferences-\d{4}-\d{2}-\d{2}\.json$/);
  const text = (await blob?.text()) ?? "";
  expect(JSON.parse(text).preferences).toMatchObject({ actor: "soichiro" });
  expect(text).not.toContain("secret");
});

test("importReplacesTheSettingsAtOnceAndSyncsTheQuietHours", async () => {
  const user = userEvent.setup();
  const calls = stubPush("on");
  setPreferences({ actor: "before", topbarBottom: true, token: "mine" });
  renderApp("/preferences");
  await waitFor(async () =>
    expect(await screen.findByRole("checkbox", { name: pushLabel })).toBeChecked(),
  );

  await user.upload(
    screen.getByLabelText("Settings file"),
    settingsFile({
      actor: "after",
      theme: "dark",
      pushQuietStart: "22:00",
      pushQuietEnd: "07:00",
    }),
  );

  const status = await screen.findByText(/Settings imported from settings\.json\./);
  expect(status).not.toHaveTextContent("Notifications are off");
  expect(screen.getByLabelText("Actor name")).toHaveValue("after");
  expect(screen.getByRole("radio", { name: "Top" })).toBeChecked();
  await waitFor(() => expect(document.documentElement).toHaveAttribute("data-theme", "dark"));
  expect(getPreferences().token).toBe("mine");
  await waitFor(() => expect(calls.sync).toHaveBeenCalledWith({ start: "22:00", end: "07:00" }));
});

test("importSaysToTurnNotificationsOnWhenTheyAreOff", async () => {
  const user = userEvent.setup();
  renderApp("/preferences");

  await user.upload(await screen.findByLabelText("Settings file"), settingsFile({}));

  expect(await screen.findByText(/Notifications are off in this browser/)).toBeInTheDocument();
});

test("aBadImportFileShowsAnErrorAndChangesNothing", async () => {
  const user = userEvent.setup();
  setPreferences({ actor: "before" });
  renderApp("/preferences");
  const input = await screen.findByLabelText("Settings file");

  await user.upload(input, new File(["{oops"], "bad.json"));
  expect(await screen.findByText(/could not be read as JSON/)).toHaveTextContent(
    "Nothing was changed.",
  );
  expect(getPreferences().actor).toBe("before");

  await user.upload(input, settingsFile({ actor: "after" }));
  expect(await screen.findByText(/Settings imported/)).toBeInTheDocument();
  expect(screen.queryByText(/could not be read as JSON/)).not.toBeInTheDocument();
});

import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { delay, http, HttpResponse } from "msw";
import { afterEach, expect, test } from "vitest";
import { tasks } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";
import { closePalette } from "./paletteState";

// The open flag is module state, so a test that ends with the palette open
// would start the next one with it open.
afterEach(closePalette);

async function waitForRows() {
  const list = await screen.findByRole("listbox", { name: "Tasks" });
  await within(list).findAllByRole("option");
}

async function openPalette(user: ReturnType<typeof userEvent.setup>) {
  await user.keyboard("{Control>}k{/Control}");
  return screen.findByRole("dialog", { name: "Command palette" });
}

test("modKOpensAndEscapeCloses", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();

  const dialog = await openPalette(user);
  expect(within(dialog).getByRole("combobox")).toHaveFocus();

  await user.keyboard("{Escape}");
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
});

test("typingSearchesAfterDebounce", async () => {
  const user = userEvent.setup();
  const queries: string[] = [];
  server.use(
    http.get("*/api/v1/search", ({ request }) => {
      queries.push(new URL(request.url).searchParams.get("q") ?? "");
      const task = tasks[0];
      return HttpResponse.json({
        hits: [{ task, snippet: "Add the \u0002ore\u0003 generation config" }],
      });
    }),
  );
  renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);

  await user.type(within(dialog).getByRole("combobox"), "ore");
  // Typing is faster than the pause, so nothing has been asked yet.
  expect(queries).toEqual([]);

  const option = await within(dialog).findByRole("option", { name: /MOD-1/ });
  expect(queries).toEqual(["ore"]);
  expect(option).toHaveTextContent("MOD");
  expect(option).toHaveTextContent("In Progress");
  const marks = option.querySelectorAll("mark");
  expect(Array.from(marks).map((mark) => mark.textContent)).toEqual(["ore"]);
});

test("enterOpensTheHitAndModEnterOpensItsList", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/FUDA");
  await screen.findByRole("heading", { name: "Tasks" });
  let dialog = await openPalette(user);

  await user.type(within(dialog).getByRole("combobox"), "hammer");
  await within(dialog).findByRole("option", { name: /MOD-2/ });
  await user.keyboard("{Enter}");
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-2"));
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());

  await router.navigate({ to: "/p/$prefix", params: { prefix: "FUDA" } });
  dialog = await openPalette(user);
  await user.type(within(dialog).getByRole("combobox"), "hammer");
  await within(dialog).findByRole("option", { name: /MOD-2/ });
  await user.keyboard("{Control>}{Enter}{/Control}");
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD"));
});

test("displayIdEnterNavigatesDirectly", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);

  await user.type(within(dialog).getByRole("combobox"), "mod-3{Enter}");

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-3"));
});

test("commandSwitchProjectNavigates", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);

  await user.click(within(dialog).getByRole("option", { name: "Switch project…" }));
  // The list is replaced in place by one entry per project.
  await user.click(await within(dialog).findByRole("option", { name: /FUDA/ }));

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/FUDA"));
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
});

test("projectCommandsNeedAProjectInTheUrl", async () => {
  const user = userEvent.setup();
  renderApp("/preferences");
  await screen.findByRole("heading", { name: "Preferences" });
  const dialog = await openPalette(user);

  expect(within(dialog).queryByRole("option", { name: "New task" })).not.toBeInTheDocument();
  expect(within(dialog).queryByRole("option", { name: "Milestones" })).not.toBeInTheDocument();
  expect(within(dialog).getByRole("option", { name: "Preferences" })).toBeInTheDocument();
});

test("newTaskCommandStartsTheCreateRow", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/milestones");
  await screen.findByRole("heading", { name: /Milestones/ });
  const dialog = await openPalette(user);

  await user.click(within(dialog).getByRole("option", { name: "New task" }));

  expect(await screen.findByPlaceholderText("New task title")).toBeInTheDocument();
});

test("toggleThemeCyclesThePreference", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);

  await user.click(within(dialog).getByRole("option", { name: "Toggle theme" }));

  expect(JSON.parse(localStorage.getItem("fuda.preferences.v1") ?? "{}").theme).toBe("light");
});

test("listShortcutsDoNotFireWhileTheInputHasFocus", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);
  const input = within(dialog).getByRole("combobox");

  await user.type(input, "j");

  expect(input).toHaveValue("j");
  const selected = screen
    .getAllByRole("option", { hidden: true })
    .filter(
      (candidate) =>
        candidate.getAttribute("aria-selected") === "true" && !dialog.contains(candidate),
    );
  expect(selected).toEqual([]);
});

test("enterDuringDebounceDoesNotActivateStaleHit", async () => {
  const user = userEvent.setup();
  server.use(
    http.get("*/api/v1/search", async ({ request }) => {
      const q = new URL(request.url).searchParams.get("q") ?? "";
      if (q === "foo") {
        await delay(100);
        return HttpResponse.json({ hits: [{ task: tasks[1], snippet: "foo" }] });
      }
      return HttpResponse.json({ hits: [{ task: tasks[0], snippet: "fo" }] });
    }),
  );
  const { router } = renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);
  const input = within(dialog).getByRole("combobox");

  await user.type(input, "fo");
  await within(dialog).findByRole("option", { name: /MOD-1/ });
  await user.type(input, "o{Enter}");

  // The hit of "fo" is stale now and Enter must not open it.
  expect(router.state.location.pathname).toBe("/p/MOD");
  expect(screen.getByRole("dialog")).toBeInTheDocument();

  await within(dialog).findByRole("option", { name: /MOD-2/ });
  await user.keyboard("{Enter}");
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-2"));
});

test("enterBeforeDebounceDoesNotRunACommand", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);

  await user.type(within(dialog).getByRole("combobox"), "m{Enter}");

  expect(screen.getByRole("dialog")).toBeInTheDocument();
  expect(router.state.location.pathname).toBe("/p/MOD");
  expect(localStorage.getItem("fuda.preferences.v1")).toBeNull();
});

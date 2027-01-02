import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { beforeEach, expect, it, vi } from "vitest";
import type { AgentChange } from "../../api/types";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { FilesScreen } from "./FilesScreen";

const context = (from: number, count: number) =>
  Array.from({ length: count }, (_, i) => ` line${from + i}`);

const goDiff = [
  "--- a/internal/a.go",
  "+++ b/internal/a.go",
  "@@ -1,21 +1,21 @@",
  ...context(1, 10),
  "-left side",
  "+right side",
  ...context(12, 10),
  "",
].join("\n");

const changes: AgentChange[] = [
  { path: "README.md", status: "M", additions: 1, deletions: 1, digest: "r1" },
  { path: "internal/a.go", status: "M", additions: 1, deletions: 1, digest: "a1" },
  { path: "internal/gone.go", status: "D", additions: 0, deletions: 2, digest: "g1" },
  {
    path: "internal/new.go",
    old_path: "internal/was.go",
    status: "R",
    additions: 0,
    deletions: 0,
    digest: "n1",
  },
  { path: "pnpm-lock.yaml", status: "M", additions: 900, deletions: 3, digest: "l1" },
];

const text = { kind: "text", size: 10, media_type: "" };
const bodies: Record<string, object> = {
  "README.md": {
    ...text,
    content: "# Hello\n",
    change: "M",
    diff: "--- a/README.md\n+++ b/README.md\n@@ -1 +1 @@\n-# Hi\n+# Hello\n",
  },
  "internal/a.go": { ...text, content: "x\n", change: "M", diff: goDiff },
  "internal/gone.go": {
    ...text,
    content: "",
    change: "D",
    diff: "--- a/internal/gone.go\n+++ /dev/null\n@@ -1,2 +0,0 @@\n-one\n-two\n",
  },
  "internal/new.go": {
    ...text,
    content: "same\n",
    change: "R",
    diff: "similarity index 100%\nrename from internal/was.go\nrename to internal/new.go\n",
  },
  "pnpm-lock.yaml": { ...text, content: "a\n", change: "M", diff: "@@ -1 +1 @@\n-b\n+a\n" },
  "docs/other.md": { ...text, content: "# Other\n", change: "", diff: "" },
};

let listed: AgentChange[];
let all: { files: string[]; truncated?: boolean };
let read: string[];

beforeEach(() => {
  localStorage.clear();
  listed = changes;
  // README.md is changed, internal/gone.go is not in the worktree any more.
  all = {
    files: [
      "README.md",
      "docs/deep/one.md",
      "docs/other.md",
      "internal/a.go",
      "internal/new.go",
      "pnpm-lock.yaml",
    ],
  };
  read = [];
  server.use(
    http.get("*/api/v1/agent-sessions/s1", () =>
      HttpResponse.json({ id: "s1", kind: "task", state: "idle", branch: "b" }),
    ),
    http.get("*/api/v1/agent-sessions/s1/changes", () => HttpResponse.json({ changes: listed })),
    http.get("*/api/v1/agent-sessions/s1/files", () => HttpResponse.json(all)),
    http.get("*/api/v1/agent-sessions/s1/file", ({ request }) => {
      const path = new URL(request.url).searchParams.get("path") ?? "";
      read.push(path);
      const body = bodies[path];
      return body === undefined
        ? HttpResponse.json({ status: 404, title: "x" }, { status: 404 })
        : HttpResponse.json({ path, ...body });
    }),
  );
});

const show = (file?: string, list?: "all") =>
  renderWithProviders(
    <FilesScreen prefix="ABC" sessionId="s1" taskId={undefined} file={file} list={list} />,
    {
      route: `/p/ABC/files/s1?${new URLSearchParams({ ...(file && { file }), ...(list && { list }) })}`,
    },
  );
const search = (shown: ReturnType<typeof show>) =>
  "router" in shown && shown.router.state.location.search;
const card = (path: string) => screen.findByRole("region", { name: path });
const tree = () => screen.findByRole("navigation", { name: "Files" });

it("showsEveryDiffInTheOrderOfTheTree", async () => {
  show();
  await card("README.md");
  const names = screen.getAllByRole("region").map((el) => el.getAttribute("aria-label"));
  expect(names).toEqual([
    "Files changed",
    "internal/a.go",
    "internal/gone.go",
    "internal/new.go",
    "README.md",
    "pnpm-lock.yaml",
  ]);
  expect(screen.getByText("5 files")).toBeInTheDocument();
  expect(screen.getByRole("img", { name: "902 lines added, 7 deleted" })).toBeInTheDocument();
  const go = within(await card("internal/a.go"));
  expect(go.getByRole("img", { name: "1 lines added, 1 deleted" })).toBeInTheDocument();
  expect(await go.findByText("right side")).toBeInTheDocument();
  const renamed = await card("internal/new.go");
  expect(renamed).toHaveTextContent("internal/was.go → internal/new.go");
  expect(await within(renamed).findByText("Renamed without changes.")).toBeInTheDocument();
});

it("numbersBothSidesAndOpensTheLinesLeftOut", async () => {
  show();
  const go = await card("internal/a.go");
  const table = await within(go).findByRole("table");
  const row = (content: string) => within(table).getByText(content).closest('[role="row"]');
  const numbers = (content: string) =>
    [...(row(content)?.querySelectorAll("[aria-hidden=true]") ?? [])].map((el) => el.textContent);
  expect(numbers("left side")).toEqual(["11", ""]);
  expect(numbers("right side")).toEqual(["", "11"]);
  expect(numbers("line8")).toEqual(["8", "8"]);
  expect(within(table).queryByText("line7")).toBeNull();

  await userEvent.click(
    within(table).getAllByRole("button", { name: "Show 7 unchanged lines" })[0]!,
  );
  expect(numbers("line7")).toEqual(["7", "7"]);
  expect(within(table).getAllByRole("button", { name: /unchanged lines/ })).toHaveLength(1);
});

it("showsTheSidesNextToEachOtherAndRemembersIt", async () => {
  const first = show();
  const go = await card("internal/a.go");
  await within(go).findByText("left side");
  await userEvent.click(screen.getByRole("button", { name: "Split" }));
  const row = within(go).getByText("left side").closest('[role="row"]');
  expect(row).toHaveTextContent("right side");
  first.unmount();

  show();
  await card("internal/a.go");
  expect(screen.getByRole("button", { name: "Split" })).toHaveAttribute("aria-pressed", "true");
});

it("collapsesAViewedFileUntilItChanges", async () => {
  show();
  const go = await card("internal/a.go");
  await within(go).findByText("right side");
  await userEvent.click(within(go).getByRole("checkbox", { name: "Viewed" }));
  expect(within(go).queryByText("right side")).toBeNull();
  expect(screen.getByText("1/5 viewed")).toBeInTheDocument();
  expect(within(await tree()).getByLabelText("Viewed")).toBeInTheDocument();

  // Opening it again to look does not take the mark away.
  await userEvent.click(within(go).getByRole("button", { name: "Expand internal/a.go" }));
  expect(await within(go).findByText("right side")).toBeInTheDocument();
  expect(within(go).getByRole("checkbox")).toBeChecked();

  // Only the file that changed is read again.
  await within(await card("README.md")).findByText("# Hi");
  const before = read.length;
  listed = changes.map((c) => (c.path === "internal/a.go" ? { ...c, digest: "a2" } : c));
  await userEvent.click(screen.getByRole("button", { name: "Refresh" }));
  await waitFor(() => expect(within(go).getByRole("checkbox")).not.toBeChecked());
  expect(screen.getByText("0/5 viewed")).toBeInTheDocument();
  await waitFor(() => expect(read.slice(before)).toEqual(["internal/a.go"]));
});

it("readsAGeneratedOrDeletedFileOnlyWhenAsked", async () => {
  show();
  const lock = await card("pnpm-lock.yaml");
  const gone = await card("internal/gone.go");
  expect(lock).toHaveTextContent("This file is generated.");
  expect(gone).toHaveTextContent("This file was deleted.");
  await within(await card("internal/a.go")).findByText("right side");
  expect(read).not.toContain("pnpm-lock.yaml");
  expect(read).not.toContain("internal/gone.go");

  await userEvent.click(within(gone).getByRole("button", { name: "Show" }));
  expect(await within(gone).findByText("one")).toBeInTheDocument();
  expect(read).not.toContain("pnpm-lock.yaml");
});

it("switchesAMarkdownFileBetweenDiffAndDocument", async () => {
  show();
  const readme = await card("README.md");
  expect(await within(readme).findByText("# Hi")).toBeInTheDocument();
  await userEvent.click(within(readme).getByRole("button", { name: "Rendered" }));
  expect(within(readme).getByRole("heading", { name: "Hello" })).toBeInTheDocument();
  expect(within(readme).queryByText("# Hi")).toBeNull();
  await userEvent.click(within(readme).getByRole("button", { name: "Diff" }));
  expect(within(readme).getByText("# Hi")).toBeInTheDocument();
});

it("opensAndNamesTheFilePickedInTheTree", async () => {
  const scroll = vi.fn();
  Element.prototype.scrollIntoView = function (this: Element) {
    scroll(this.getAttribute("aria-label"));
  };
  try {
    const shown = show();
    const files = await tree();
    await userEvent.type(within(files).getByRole("searchbox"), "lock");
    expect(within(files).queryByRole("button", { name: /a\.go/ })).toBeNull();
    const button = within(files).getByRole("button", { name: /pnpm-lock/ });
    await userEvent.click(button);
    expect(await within(await card("pnpm-lock.yaml")).findByRole("table")).toBeInTheDocument();
    expect(scroll).toHaveBeenLastCalledWith("pnpm-lock.yaml");
    expect(button).toHaveAttribute("aria-current", "true");
    expect("router" in shown && shown.router.state.location.search).toEqual({
      file: "pnpm-lock.yaml",
    });
  } finally {
    // jsdom has none, and other tests rely on that.
    delete (Element.prototype as Partial<Element>).scrollIntoView;
  }
});

it("opensTheFileOfTheUrlEvenWhenItStartsCollapsed", async () => {
  show("internal/gone.go");
  expect(await within(await card("internal/gone.go")).findByText("one")).toBeInTheDocument();
});

// The URL can name any file of the worktree, so the screen can grow to show
// files that did not change.
it("showsAFileThatDidNotChangeWhole", async () => {
  show("docs/other.md");
  const other = await card("docs/other.md");
  expect(await within(other).findByRole("heading", { name: "Other" })).toBeInTheDocument();
  expect(within(other).getByText("Not changed")).toBeInTheDocument();
  expect(within(other).queryByRole("checkbox")).toBeNull();
});

it("leavesOutCountsAnOlderRunnerDoesNotSend", async () => {
  listed = [{ path: "internal/a.go", status: "M" }];
  show();
  await card("internal/a.go");
  expect(screen.queryByRole("img", { name: /lines added/ })).toBeNull();
  expect(screen.getByText("1 file")).toBeInTheDocument();
});

it("saysWhenThereIsNothingToShow", async () => {
  listed = [];
  show();
  expect(await screen.findByText("No changes yet.")).toBeInTheDocument();
});

it("saysWhenTheWorktreeIsGone", async () => {
  server.use(
    http.get("*/api/v1/agent-sessions/s1", () =>
      HttpResponse.json({ id: "s1", kind: "task", state: "finished" }),
    ),
  );
  show();
  expect(await screen.findByText(/its worktree is gone/)).toBeInTheDocument();
});

it("offersToTryAgainWhenTheListFails", async () => {
  server.use(
    http.get(
      "*/api/v1/agent-sessions/s1/changes",
      () => HttpResponse.json({ status: 409, title: "x" }, { status: 409 }),
      { once: true },
    ),
  );
  show();
  await userEvent.click(await screen.findByRole("button", { name: "Retry" }));
  expect(await card("internal/a.go")).toBeInTheDocument();
});

it("opensTheTreeFromAButtonWithoutRoomForAColumn", async () => {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: query.includes("max-width"),
    addEventListener: () => {},
    removeEventListener: () => {},
  }));
  try {
    show();
    await card("internal/a.go");
    expect(screen.queryByRole("navigation", { name: "Files" })).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Files" }));
    await userEvent.click(within(await tree()).getByRole("button", { name: /gone\.go/ }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(await within(await card("internal/gone.go")).findByText("one")).toBeInTheDocument();
  } finally {
    vi.unstubAllGlobals();
  }
});

it("listsEveryFileAndShowsOnlyTheOnePicked", async () => {
  const shown = show(undefined, "all");
  const files = within(await tree());
  expect(screen.getByText("Pick a file to read it.")).toBeInTheDocument();
  expect(screen.getByText("6 files")).toBeInTheDocument();
  expect(screen.queryByText(/viewed$/)).toBeNull();
  expect(screen.queryByRole("group", { name: "Diff layout" })).toBeNull();
  expect(screen.getByRole("button", { name: "All files" })).toHaveAttribute("aria-pressed", "true");

  // Closed at first, and only what changed has a mark.
  expect(files.queryByRole("button", { name: /other\.md/ })).toBeNull();
  expect(files.getByRole("button", { name: /README\.md/ })).toHaveAccessibleName(/^Modified/);
  await userEvent.click(files.getByRole("button", { name: "docs" }));
  await userEvent.click(files.getByRole("button", { name: "other.md" }));

  const other = within(await card("docs/other.md"));
  expect(await other.findByRole("heading", { name: "Other" })).toBeInTheDocument();
  expect(other.getByText("Not changed")).toBeInTheDocument();
  expect(search(shown)).toEqual({ file: "docs/other.md", list: "all" });
  expect(read).toEqual(["docs/other.md"]);

  // A changed file is the card of the changes, and takes the place of the other.
  await userEvent.click(files.getByRole("button", { name: /README\.md/ }));
  const readme = within(await card("README.md"));
  expect(await readme.findByText("# Hi")).toBeInTheDocument();
  expect(readme.getByRole("checkbox", { name: "Viewed" })).toBeInTheDocument();
  expect(screen.getByRole("group", { name: "Diff layout" })).toBeInTheDocument();
  expect(screen.queryByRole("region", { name: "docs/other.md" })).toBeNull();
});

it("opensTheDirectoriesAboveTheFileOfTheUrl", async () => {
  show("docs/other.md", "all");
  const files = within(await tree());
  expect(files.getByRole("button", { name: "other.md" })).toHaveAttribute("aria-current", "true");
  expect(files.getByRole("button", { name: "internal" })).toHaveAttribute("aria-expanded", "false");
  await userEvent.click(files.getByRole("button", { name: "docs" }));
  expect(files.queryByRole("button", { name: "other.md" })).toBeNull();
});

it("drawsNotMoreThan300MatchesOfAFilter", async () => {
  all = { files: Array.from({ length: 320 }, (_, i) => `src/f${i}.ts`), truncated: true };
  show(undefined, "all");
  const files = within(await tree());
  expect(screen.getByText(/more files than this list/)).toBeInTheDocument();
  await userEvent.type(files.getByRole("searchbox"), "s");
  expect(files.getAllByRole("button", { name: /\.ts$/ })).toHaveLength(300);
  expect(files.getByText("20 more files match.")).toBeInTheDocument();
});

it("goesBetweenTheListsAndKeepsOnlyAChangedFile", async () => {
  const fromChanges = show("README.md");
  await card("README.md");
  await userEvent.click(screen.getByRole("button", { name: "All files" }));
  await waitFor(() => expect(search(fromChanges)).toEqual({ file: "README.md", list: "all" }));
  fromChanges.unmount();

  const changed = show("README.md", "all");
  await card("README.md");
  await userEvent.click(screen.getByRole("button", { name: "Changes" }));
  await waitFor(() => expect(search(changed)).toEqual({ file: "README.md" }));
  changed.unmount();

  const other = show("docs/other.md", "all");
  await card("docs/other.md");
  await userEvent.click(screen.getByRole("button", { name: "Changes" }));
  await waitFor(() => expect(search(other)).toEqual({}));
});

it("saysWhyAnOlderRunnerCannotListItsFiles", async () => {
  const detail = "runner studio needs a newer milepost for this";
  server.use(
    http.get(
      "*/api/v1/agent-sessions/s1/files",
      () => HttpResponse.json({ status: 503, title: "x", detail }, { status: 503 }),
      { once: true },
    ),
  );
  show(undefined, "all");
  expect(await screen.findByRole("alert")).toHaveTextContent(detail);
  expect(screen.getByRole("button", { name: "Changes" })).toBeEnabled();
  await userEvent.click(screen.getByRole("button", { name: "Retry" }));
  expect(await tree()).toBeInTheDocument();
});

it("readsTheListAndTheFileAgainOnRefresh", async () => {
  show("docs/other.md", "all");
  await within(await card("docs/other.md")).findByRole("heading", { name: "Other" });
  all = { files: [...all.files, "zebra.txt"] };
  await userEvent.click(screen.getByRole("button", { name: "Refresh" }));
  expect(await within(await tree()).findByRole("button", { name: "zebra.txt" })).toBeVisible();
  await waitFor(() => expect(read).toEqual(["docs/other.md", "docs/other.md"]));
});

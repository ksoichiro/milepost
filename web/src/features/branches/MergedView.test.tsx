import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { expect, test, vi } from "vitest";
import { projects } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

test("opens the merged view and displays merge information", async () => {
  server.use(
    http.get("*/api/v1/projects/:prefix/merged", () =>
      HttpResponse.json({
        repo_path: "/repo",
        from: "2026-11-22",
        to: "2026-11-22",
        items: [
          {
            sha: "abc",
            merged_at: "2026-11-22T10:00:00+02:00",
            branch: "feature",
            tasks: [],
            pull_requests: [],
            diff: { files: 12, additions: 340, deletions: 58 },
            kinds: ["instruction", "go"],
            review: null,
          },
        ],
      }),
    ),
  );
  renderApp("/p/MOD/branches?view=merged");
  expect(await screen.findByText("12 files +340 -58")).toBeInTheDocument();
  expect(screen.getByText("No task")).toBeInTheDocument();
  expect(screen.getByText("instruction")).toBeInTheDocument();
  expect(screen.getByText("10:00")).toBeInTheDocument();
  expect(screen.getByRole("checkbox", { name: "Hide reviewed" })).toBeChecked();
});

test("says so when hiding reviewed rows leaves nothing to do", async () => {
  serveReviews([mergedItem("aaa", "first", { verdict: "ok", note: "", actor: "owner" })]);
  renderApp("/p/MOD/branches?view=merged");
  expect(await screen.findByText("No changes left to review.")).toBeInTheDocument();
});

test("owner-merged rows are hidden and not counted until the switch is on", async () => {
  const user = userEvent.setup();
  const owner = { ...mergedItem("own", "mine"), owner_merged: true, review_reasons: [] };
  const other = {
    ...mergedItem("oth", "theirs"),
    review_reasons: ["auto_merged", "no_task", "instruction"],
    instruction_files: ["AGENTS.md"],
  };
  serveReviews([owner, other]);
  renderApp("/p/MOD/branches?view=merged");

  expect(await screen.findByText("theirs")).toBeInTheDocument();
  expect(screen.queryByText("mine")).not.toBeInTheDocument();
  expect(screen.getByText("Unreviewed 1")).toBeInTheDocument();
  expect(
    screen.getByText(
      "Check: auto-merged, no review before the merge, no task, changes agent instructions (AGENTS.md)",
    ),
  ).toBeInTheDocument();

  await user.click(screen.getByRole("checkbox", { name: "Show owner-merged" }));
  expect(await screen.findByText("mine")).toBeInTheDocument();
  expect(screen.getByText("owner-merged")).toBeInTheDocument();
  expect(screen.getByText("Unreviewed 1")).toBeInTheDocument();
});

test("explains what to do in the merged view", async () => {
  renderApp("/p/MOD/branches?view=merged");

  expect(await screen.findByText(/Mark each one OK, or Problem/)).toBeInTheDocument();
  expect(screen.getByTitle(/Hide the changes you already marked/)).toBeInTheDocument();
});

test("changes dates and hides reviewed items using URL state", async () => {
  const user = userEvent.setup();
  const requests: string[] = [];
  server.use(
    http.get("*/api/v1/projects/:prefix/merged", ({ request }) => {
      const url = new URL(request.url);
      requests.push(url.search);
      return HttpResponse.json({
        repo_path: "/repo",
        from: url.searchParams.get("from") ?? "2026-11-21",
        to: url.searchParams.get("to") ?? "2026-11-22",
        items: [
          {
            sha: "a",
            merged_at: "2026-11-22T10:00:00Z",
            branch: "first",
            tasks: [],
            pull_requests: [],
            diff: { files: 1, additions: 2, deletions: 3 },
            kinds: ["docs"],
            review: { verdict: "ok" },
          },
          {
            sha: "b",
            merged_at: "2026-11-21T10:00:00Z",
            branch: "second",
            tasks: [{ record_id: "r", display_id: "MOD-1", title: "A task" }],
            pull_requests: [],
            diff: { files: 2, additions: 4, deletions: 6 },
            kinds: ["web"],
            review: null,
          },
        ],
      });
    }),
  );
  const { router } = renderApp("/p/MOD/branches?view=merged&branch=feature");
  // Reviewed rows are hidden until the box is unchecked.
  expect(await screen.findByText("second")).toBeInTheDocument();
  expect(screen.queryByText("first")).not.toBeInTheDocument();
  expect(screen.getByRole("link", { name: "MOD-1" })).toHaveAttribute("href", "/p/MOD/tasks/MOD-1");
  await user.click(screen.getByRole("checkbox", { name: "Hide reviewed" }));
  expect(screen.getByText("first")).toBeInTheDocument();
  expect(screen.getByRole("heading", { name: "2026-11-22" })).toBeInTheDocument();
  expect(screen.getByRole("heading", { name: "2026-11-21" })).toBeInTheDocument();
  expect(router.state.location.searchStr).toContain("hide_reviewed=0");
  await user.click(screen.getByRole("checkbox", { name: "Hide reviewed" }));
  expect(screen.queryByText("first")).not.toBeInTheDocument();
  expect(router.state.location.searchStr).not.toContain("hide_reviewed");
  // A range opens the calendar on its last day.
  await user.click(screen.getByRole("button", { name: "Pick date" }));
  await user.click(screen.getByRole("button", { name: "Friday, November 20, 2026" }));
  await waitFor(() =>
    expect(
      requests.some(
        (request) => request.includes("from=2026-11-20") && request.includes("to=2026-11-20"),
      ),
    ).toBe(true),
  );
  expect(screen.getByRole("link", { name: "Graph" })).toHaveAttribute(
    "href",
    expect.stringContaining("branch=feature"),
  );
});

test("shortcuts use the server's default range end and preserve the selected branch", async () => {
  const user = userEvent.setup();
  // The default range is the last 7 days, so it ends today.
  let today = "2026-11-23";
  server.use(
    http.get("*/api/v1/projects/:prefix/merged", ({ request }) => {
      const url = new URL(request.url);
      return HttpResponse.json({
        repo_path: "/repo",
        from: url.searchParams.get("from") ?? "2026-11-17",
        to: url.searchParams.get("to") ?? today,
        items: [],
      });
    }),
  );
  const { router } = renderApp("/p/MOD/branches?view=merged&branch=feature");
  await screen.findByText("No merged changes.");
  await user.click(screen.getByRole("button", { name: "Today" }));
  await waitFor(() =>
    expect(router.state.location.search).toMatchObject({
      from: "2026-11-23",
      to: "2026-11-23",
      branch: "feature",
    }),
  );
  await user.click(screen.getByRole("button", { name: "Last 7 days" }));
  await waitFor(() =>
    expect(router.state.location.search).toMatchObject({ from: "2026-11-17", to: "2026-11-23" }),
  );
  await user.click(screen.getByRole("button", { name: "Yesterday" }));
  await waitFor(() =>
    expect(router.state.location.search).toMatchObject({ from: "2026-11-22", to: "2026-11-22" }),
  );
  today = "2026-11-24";
  await user.click(screen.getByRole("button", { name: "Today" }));
  await waitFor(() =>
    expect(router.state.location.search).toMatchObject({ from: "2026-11-24", to: "2026-11-24" }),
  );
});

test("rail opens the merged view", async () => {
  server.use(
    http.get("*/api/v1/projects/:prefix/merged", () =>
      HttpResponse.json({ repo_path: "/repo", from: "2026-11-22", to: "2026-11-22", items: [] }),
    ),
  );
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  const nav = await screen.findByRole("navigation", { name: "Project sections" });
  await user.click(within(nav).getByRole("link", { name: "Merged" }));
  expect(await screen.findByText("No merged changes.")).toBeInTheDocument();
  expect(router.state.location.search).toMatchObject({ view: "merged" });
  expect(within(nav).getByRole("link", { name: "Merged" })).toHaveAttribute("aria-current", "page");
  expect(within(nav).getByRole("link", { name: "Branches" })).not.toHaveAttribute("aria-current");
});

function mergedItem(sha: string, branch: string, review: unknown = null, autoMerged = false) {
  return {
    sha,
    subject: `Merge branch '${branch}'`,
    merged_at: "2026-11-22T10:00:00Z",
    branch,
    tasks: [],
    pull_requests: [],
    diff: { files: 1, additions: 1, deletions: 0 },
    kinds: ["go"],
    risk: { instruction: false, no_task: true, changes: 1, not_docs_only: true },
    review,
    auto_merged: autoMerged,
    revert_command: `git revert -m 1 ${sha}`,
  };
}

type ReviewCall = { method: string; sha: string; body?: { verdict: string; note?: string } };

function serveReviews(items: ReturnType<typeof mergedItem>[]) {
  const calls: ReviewCall[] = [];
  let listed = 0;
  server.use(
    http.get("*/api/v1/projects/:prefix/merged", () => {
      listed++;
      return HttpResponse.json({ repo_path: "/repo", from: "2026-11-22", to: "2026-11-22", items });
    }),
    http.put("*/api/v1/projects/:prefix/merged/:sha/review", async ({ params, request }) => {
      const body = (await request.json()) as { verdict: string; note?: string };
      calls.push({ method: "PUT", sha: String(params.sha), body });
      return HttpResponse.json({
        verdict: body.verdict,
        note: body.note ?? "",
        actor: "owner",
        created_at: "2026-11-23T00:00:00Z",
        updated_at: "2026-11-23T00:00:00Z",
      });
    }),
    http.delete("*/api/v1/projects/:prefix/merged/:sha/review", ({ params }) => {
      calls.push({ method: "DELETE", sha: String(params.sha) });
      return new HttpResponse(null, { status: 204 });
    }),
  );
  return { calls, listed: () => listed };
}

test("marks a merge OK and removes the mark", async () => {
  const user = userEvent.setup();
  const { calls, listed } = serveReviews([mergedItem("aaa", "first")]);
  renderApp("/p/MOD/branches?view=merged&hide_reviewed=0");
  const row = (await screen.findByText("first")).closest("li")!;
  const ok = within(row).getByRole("button", { name: "OK" });
  expect(ok).toHaveAttribute("aria-pressed", "false");
  expect(within(row).queryByRole("button", { name: "Clear mark" })).not.toBeInTheDocument();

  await user.click(ok);
  await waitFor(() => expect(ok).toHaveAttribute("aria-pressed", "true"));
  expect(calls).toEqual([{ method: "PUT", sha: "aaa", body: { verdict: "ok", note: "" } }]);
  expect(row).toHaveAttribute("data-reviewed", "true");
  // The mark is applied in place: no second git listing.
  expect(listed()).toBe(1);

  await user.click(within(row).getByRole("button", { name: "Clear mark" }));
  await waitFor(() => expect(ok).toHaveAttribute("aria-pressed", "false"));
  expect(calls[1]).toEqual({ method: "DELETE", sha: "aaa" });
  expect(row).not.toHaveAttribute("data-reviewed");
});

test("Problem saves the mark and opens a note panel", async () => {
  const user = userEvent.setup();
  const { calls } = serveReviews([mergedItem("aaa", "first")]);
  renderApp("/p/MOD/branches?view=merged&hide_reviewed=0");
  const row = (await screen.findByText("first")).closest("li")!;

  await user.click(within(row).getByRole("button", { name: "Problem" }));
  const note = await within(row).findByRole("textbox", { name: "Note" });
  expect(calls).toEqual([{ method: "PUT", sha: "aaa", body: { verdict: "problem", note: "" } }]);
  expect(note).toHaveFocus();
  await user.type(note, "tests were skipped");
  await user.click(within(row).getByRole("button", { name: "Mark only" }));

  await waitFor(() =>
    expect(within(row).queryByRole("textbox", { name: "Note" })).not.toBeInTheDocument(),
  );
  expect(calls[1]).toEqual({
    method: "PUT",
    sha: "aaa",
    body: { verdict: "problem", note: "tests were skipped" },
  });
  expect(within(row).getByText("tests were skipped")).toBeInTheDocument();
  expect(within(row).getByRole("button", { name: "Problem" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
});

test("Problem on a marked problem opens its note without saving again", async () => {
  const user = userEvent.setup();
  const { calls } = serveReviews([
    mergedItem("aaa", "first", { verdict: "problem", note: "old note", actor: "owner" }),
  ]);
  renderApp("/p/MOD/branches?view=merged&hide_reviewed=0");
  const row = (await screen.findByText("first")).closest("li")!;
  await user.click(within(row).getByRole("button", { name: "Problem" }));
  expect(await within(row).findByRole("textbox", { name: "Note" })).toHaveValue("old note");
  await user.keyboard("{Escape}");
  expect(within(row).queryByRole("textbox", { name: "Note" })).not.toBeInTheDocument();
  expect(calls).toEqual([]);
});

test("marks auto-merged changes and shows only them on request", async () => {
  const user = userEvent.setup();
  serveReviews([mergedItem("aaa", "manual"), mergedItem("bbb", "robot", null, true)]);
  const { router } = renderApp("/p/MOD/branches?view=merged&hide_reviewed=0");
  const manual = (await screen.findByText("manual")).closest("li")!;
  const robot = screen.getByText("robot").closest("li")!;
  expect(within(robot).getByText("auto-merged")).toBeInTheDocument();
  expect(within(manual).queryByText("auto-merged")).not.toBeInTheDocument();

  await user.click(screen.getByRole("checkbox", { name: "Auto-merged only" }));
  expect(screen.queryByText("manual")).not.toBeInTheDocument();
  expect(screen.getByText("robot")).toBeInTheDocument();
  expect(router.state.location.searchStr).toContain("auto_merged=1");

  // Both filters apply together.
  await user.click(
    within(screen.getByText("robot").closest("li")!).getByRole("button", { name: "OK" }),
  );
  await user.click(screen.getByRole("checkbox", { name: "Hide reviewed" }));
  await waitFor(() => expect(screen.queryByText("robot")).not.toBeInTheDocument());
});

test("auto_merged in the URL starts with the filter on", async () => {
  serveReviews([mergedItem("aaa", "manual"), mergedItem("bbb", "robot", null, true)]);
  renderApp("/p/MOD/branches?view=merged&auto_merged=1");
  expect(await screen.findByText("robot")).toBeInTheDocument();
  expect(screen.queryByText("manual")).not.toBeInTheDocument();
  expect(screen.getByRole("checkbox", { name: "Auto-merged only" })).toBeChecked();
});

test("hide reviewed keeps the row whose note panel is open", async () => {
  const user = userEvent.setup();
  serveReviews([mergedItem("aaa", "first"), mergedItem("bbb", "second")]);
  renderApp("/p/MOD/branches?view=merged");
  const first = (await screen.findByText("first")).closest("li")!;
  const second = screen.getByText("second").closest("li")!;

  await user.click(within(second).getByRole("button", { name: "OK" }));
  await waitFor(() => expect(screen.queryByText("second")).not.toBeInTheDocument());

  await user.click(within(first).getByRole("button", { name: "Problem" }));
  await within(first).findByRole("textbox", { name: "Note" });
  expect(screen.getByText("first")).toBeInTheDocument();
  await user.click(within(first).getByRole("button", { name: "Mark only" }));
  await waitFor(() => expect(screen.queryByText("first")).not.toBeInTheDocument());
});

test("Copy revert command copies the command of the row", async () => {
  const user = userEvent.setup();
  serveReviews([mergedItem("aaa", "first")]);
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
  renderApp("/p/MOD/branches?view=merged");
  const row = (await screen.findByText("first")).closest("li")!;
  await user.click(within(row).getByRole("button", { name: "Problem" }));
  await user.click(await within(row).findByRole("button", { name: "Copy revert command" }));
  expect(writeText).toHaveBeenCalledWith("git revert -m 1 aaa");
  expect(await screen.findByText("Copied")).toBeInTheDocument();
});

test("a row shows the short sha and subject, and the sha copies the full sha", async () => {
  const user = userEvent.setup();
  const sha = "0123456789abcdef0123456789abcdef01234567";
  const item = { ...mergedItem(sha, ""), subject: "Merge remote-tracking branch 'origin/odd'" };
  serveReviews([item, mergedItem("fedcba9876543210fedcba9876543210fedcba98", "other")]);
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
  renderApp("/p/MOD/branches?view=merged");
  expect(await screen.findByText("Merge remote-tracking branch 'origin/odd'")).toBeInTheDocument();
  // Rows with a task or branch show them too.
  expect(screen.getByText("fedcba9")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Copy commit hash 0123456" }));
  expect(writeText).toHaveBeenCalledWith(sha);
});

test("Create prevention task opens the draft and saves it only on Save", async () => {
  const user = userEvent.setup();
  const { calls } = serveReviews([mergedItem("aaa", "first")]);
  const drafts: string[] = [];
  const created: unknown[] = [];
  server.use(
    http.get("*/api/v1/projects/:prefix/merged/:sha/prevention-draft", ({ params, request }) => {
      drafts.push(`${String(params.sha)} ${new URL(request.url).searchParams.get("note")}`);
      return HttpResponse.json({
        title: "Prevent: A task",
        body: "## Merge\n\n- Merge commit: `aaa`\n",
        related_to: ["MOD-1"],
      });
    }),
    http.post("*/api/v1/projects/:prefix/tasks", async ({ request }) => {
      created.push(await request.json());
      return HttpResponse.json({ id: "t", display_id: "MOD-9", title: "x" }, { status: 201 });
    }),
  );
  renderApp("/p/MOD/branches?view=merged");
  const row = (await screen.findByText("first")).closest("li")!;
  await user.click(within(row).getByRole("button", { name: "Problem" }));
  await user.type(await within(row).findByRole("textbox", { name: "Note" }), "flaky");
  await user.click(within(row).getByRole("button", { name: "Create prevention task" }));

  const dialog = await screen.findByRole("dialog", { name: "Create prevention task" });
  const title = await within(dialog).findByRole("textbox", { name: "Title" });
  expect(title).toHaveValue("Prevent: A task");
  expect(within(dialog).getByText("Related: MOD-1")).toBeInTheDocument();
  expect(drafts).toEqual(["aaa flaky"]);
  // The note is kept on the mark too, and nothing is created yet.
  await waitFor(() =>
    expect(calls.at(-1)).toEqual({
      method: "PUT",
      sha: "aaa",
      body: { verdict: "problem", note: "flaky" },
    }),
  );
  expect(created).toEqual([]);

  await user.clear(title);
  await user.type(title, "Prevent: skipped tests");
  await user.click(within(dialog).getByRole("button", { name: "Save" }));
  await waitFor(() => expect(created).toHaveLength(1));
  expect(created[0]).toEqual({
    title: "Prevent: skipped tests",
    body: "## Merge\n\n- Merge commit: `aaa`\n",
    related_to: ["MOD-1"],
  });
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  expect(within(row).queryByRole("textbox", { name: "Note" })).not.toBeInTheDocument();
  expect(await screen.findByText("Created MOD-9")).toBeInTheDocument();
});

test("Cancel closes the draft without creating a task", async () => {
  const user = userEvent.setup();
  serveReviews([mergedItem("aaa", "first")]);
  let created = 0;
  server.use(
    http.get("*/api/v1/projects/:prefix/merged/:sha/prevention-draft", () =>
      HttpResponse.json({ title: "Prevent: Merge branch 'first'", body: "b\n", related_to: [] }),
    ),
    http.post("*/api/v1/projects/:prefix/tasks", () => {
      created++;
      return HttpResponse.json({}, { status: 201 });
    }),
  );
  renderApp("/p/MOD/branches?view=merged");
  const row = (await screen.findByText("first")).closest("li")!;
  await user.click(within(row).getByRole("button", { name: "Problem" }));
  await user.click(await within(row).findByRole("button", { name: "Create prevention task" }));
  const dialog = await screen.findByRole("dialog", { name: "Create prevention task" });
  expect(await within(dialog).findByText(/Related: none/)).toBeInTheDocument();
  await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  expect(created).toBe(0);
  // The panel stays, so the owner can still copy the revert command or mark only.
  expect(within(row).getByRole("textbox", { name: "Note" })).toBeInTheDocument();
});

test("a draft that cannot be built says so", async () => {
  const user = userEvent.setup();
  serveReviews([mergedItem("aaa", "first")]);
  server.use(
    http.get("*/api/v1/projects/:prefix/merged/:sha/prevention-draft", () =>
      HttpResponse.json({ title: "Not Found", status: 404 }, { status: 404 }),
    ),
  );
  renderApp("/p/MOD/branches?view=merged");
  const row = (await screen.findByText("first")).closest("li")!;
  await user.click(within(row).getByRole("button", { name: "Problem" }));
  await user.click(await within(row).findByRole("button", { name: "Create prevention task" }));
  expect(await screen.findByText("Could not build the draft.")).toBeInTheDocument();
});

test("marking a merge refreshes the unreviewed badge on the Merged item", async () => {
  const user = userEvent.setup();
  let unreviewed = 1;
  serveReviews([mergedItem("aaa", "first")]);
  server.use(
    http.get("*/api/v1/projects", () =>
      HttpResponse.json(
        projects.map((p) => ({
          ...p,
          unreviewed_merged_count: p.prefix === "MOD" ? unreviewed : 0,
        })),
      ),
    ),
    http.put("*/api/v1/projects/:prefix/merged/:sha/review", () => {
      unreviewed = 0;
      return HttpResponse.json({
        verdict: "ok",
        note: "",
        actor: "me",
        created_at: "2026-11-22T10:00:00Z",
        updated_at: "2026-11-22T10:00:00Z",
      });
    }),
  );
  renderApp("/p/MOD/branches?view=merged");
  const row = (await screen.findByText("first")).closest("li")!;
  const rail = await screen.findByRole("navigation", { name: "Project sections" });
  expect(await within(rail).findByLabelText("Unreviewed merges: 1")).toBeInTheDocument();

  await user.click(within(row).getByRole("button", { name: "OK" }));

  await waitFor(() => expect(within(rail).queryByLabelText(/^Unreviewed merges/)).toBeNull());
});

test("shows how many listed merges are unreviewed and starts on the first of them", async () => {
  serveReviews([
    mergedItem("aaa", "first", { verdict: "ok" }),
    mergedItem("bbb", "second"),
    mergedItem("ccc", "third"),
  ]);
  renderApp("/p/MOD/branches?view=merged");
  expect(await screen.findByText("Unreviewed 2")).toBeInTheDocument();
  expect(selectedBranch()).toBe("second");
});

function selectedBranch() {
  return screen.getByRole("option", { selected: true }).querySelector("span:last-of-type")
    ?.textContent;
}

test("j and k move the selected row and the keys mark it OK", async () => {
  const user = userEvent.setup();
  const { calls } = serveReviews([
    mergedItem("aaa", "first"),
    mergedItem("bbb", "second"),
    mergedItem("ccc", "third"),
  ]);
  renderApp("/p/MOD/branches?view=merged");
  await screen.findByText("first");
  expect(screen.getByRole("listbox", { name: "Merged changes" })).toBeInTheDocument();
  expect(screen.getAllByRole("option", { selected: true })).toHaveLength(1);
  expect(selectedBranch()).toBe("first");

  await user.keyboard("j");
  expect(selectedBranch()).toBe("second");
  await user.keyboard("{ArrowDown}");
  expect(selectedBranch()).toBe("third");
  await user.keyboard("{ArrowDown}");
  expect(selectedBranch()).toBe("third");
  await user.keyboard("k");
  expect(selectedBranch()).toBe("second");
  await user.keyboard("{ArrowUp}");
  expect(selectedBranch()).toBe("first");

  // OK on the first row moves to the next unreviewed one.
  await user.keyboard("o");
  await waitFor(() => expect(selectedBranch()).toBe("second"));
  expect(calls).toEqual([{ method: "PUT", sha: "aaa", body: { verdict: "ok", note: "" } }]);
});

test("OK skips rows that are already marked and wraps to the ones above", async () => {
  const user = userEvent.setup();
  serveReviews([
    mergedItem("aaa", "first"),
    mergedItem("bbb", "second", { verdict: "ok", note: "", actor: "owner" }),
    mergedItem("ccc", "third"),
  ]);
  renderApp("/p/MOD/branches?view=merged&hide_reviewed=0");
  await screen.findByText("first");
  await user.keyboard("jjo");
  // Nothing unreviewed below, so the first unreviewed row above takes over.
  await waitFor(() => expect(selectedBranch()).toBe("first"));
  await user.keyboard("o");
  // Everything is marked: the row stays.
  await waitFor(() =>
    expect(screen.getByText("first").closest("li")).toHaveAttribute("data-reviewed"),
  );
  expect(selectedBranch()).toBe("first");
});

test("the OK button moves on like the key", async () => {
  const user = userEvent.setup();
  serveReviews([mergedItem("aaa", "first"), mergedItem("bbb", "second")]);
  renderApp("/p/MOD/branches?view=merged");
  const row = (await screen.findByText("first")).closest("li")!;
  await user.click(within(row).getByRole("button", { name: "OK" }));
  await waitFor(() => expect(selectedBranch()).toBe("second"));
});

test("p marks Problem, Escape closes the note and moves on", async () => {
  const user = userEvent.setup();
  const { calls } = serveReviews([mergedItem("aaa", "first"), mergedItem("bbb", "second")]);
  renderApp("/p/MOD/branches?view=merged");
  await screen.findByText("first");
  await user.keyboard("p");
  const note = await screen.findByRole("textbox", { name: "Note" });
  expect(note).toHaveFocus();
  expect(calls).toEqual([{ method: "PUT", sha: "aaa", body: { verdict: "problem", note: "" } }]);
  // Typing in the note does not trigger the row keys.
  await user.keyboard("jko");
  expect(note).toHaveValue("jko");
  expect(selectedBranch()).toBe("first");
  await user.keyboard("{Escape}");
  await waitFor(() => expect(selectedBranch()).toBe("second"));
  expect(screen.queryByRole("textbox", { name: "Note" })).not.toBeInTheDocument();
});

test("Enter opens and closes the note of a Problem", async () => {
  const user = userEvent.setup();
  serveReviews([
    mergedItem("aaa", "first", { verdict: "problem", note: "old", actor: "owner" }),
    mergedItem("bbb", "second"),
  ]);
  renderApp("/p/MOD/branches?view=merged&hide_reviewed=0");
  await screen.findByText("first");
  // The view starts on the first unreviewed row, so go back up to the Problem.
  await user.keyboard("k{Enter}");
  expect(await screen.findByRole("textbox", { name: "Note" })).toHaveValue("old");
});

test("with hide reviewed, OK selects the row that takes its place", async () => {
  const user = userEvent.setup();
  serveReviews([
    mergedItem("aaa", "first"),
    mergedItem("bbb", "second"),
    mergedItem("ccc", "third"),
  ]);
  renderApp("/p/MOD/branches?view=merged");
  await screen.findByText("first");
  await user.keyboard("jo");
  await waitFor(() => expect(screen.queryByText("second")).not.toBeInTheDocument());
  expect(selectedBranch()).toBe("third");
});

test("a sha in the URL keeps its reviewed row listed and selected under Hide reviewed", async () => {
  const requests: string[] = [];
  server.use(
    http.get("*/api/v1/projects/:prefix/merged", ({ request }) => {
      requests.push(new URL(request.url).search);
      return HttpResponse.json({
        repo_path: "/repo",
        from: "2026-11-20",
        to: "2026-11-20",
        items: [
          {
            sha: "aaa",
            merged_at: "2026-11-20T09:00:00Z",
            branch: "other",
            tasks: [],
            pull_requests: [],
            diff: { files: 1, additions: 1, deletions: 1 },
            kinds: ["docs"],
            review: { verdict: "ok" },
          },
          {
            sha: "bbb",
            merged_at: "2026-11-20T10:00:00Z",
            branch: "wanted",
            tasks: [],
            pull_requests: [],
            diff: { files: 1, additions: 1, deletions: 1 },
            kinds: ["docs"],
            review: { verdict: "problem", note: "bad" },
          },
        ],
      });
    }),
  );
  renderApp("/p/MOD/branches?view=merged&sha=bbb");

  expect(await screen.findByText("wanted")).toBeInTheDocument();
  // Another reviewed row is still hidden.
  expect(screen.queryByText("other")).not.toBeInTheDocument();
  const row = screen.getByRole("option", { selected: true });
  expect(within(row).getByText("wanted")).toBeInTheDocument();
  expect(within(row).getByRole("button", { name: "Clear mark" })).toBeInTheDocument();
  // The server picks the day, so no range is sent.
  expect(requests[0]).toContain("sha=bbb");
  expect(requests[0]).not.toContain("from=");
});

test("a project with Merged review off has no Merged entry points", async () => {
  server.use(
    http.get("*/api/v1/projects", () =>
      HttpResponse.json(projects.map((p) => ({ ...p, merged_review_enabled: p.prefix !== "MOD" }))),
    ),
  );
  // A ?view=merged URL falls back to the list, and Branches stays current.
  renderApp("/p/MOD/branches?view=merged");
  const rail = await screen.findByRole("navigation", { name: "Project sections" });
  expect(await within(rail).findByRole("link", { name: /^Branches/ })).toHaveAttribute(
    "aria-current",
    "page",
  );
  expect(within(rail).queryByRole("link", { name: /^Merged/ })).toBeNull();
  expect(screen.queryByRole("link", { name: "Merged" })).toBeNull();
});

test("showsGitErrorsWithoutClaimingThereAreNoMergedChanges", async () => {
  server.use(
    http.get("*/api/v1/projects/:prefix/merged", () =>
      HttpResponse.json({ repo_path: "/repo", items: [], error: "Runner studio is offline" }),
    ),
  );
  renderApp("/p/MOD/branches?view=merged");

  expect(await screen.findByText("Runner studio is offline")).toBeInTheDocument();
  expect(screen.queryByText("No merged changes.")).not.toBeInTheDocument();
  expect(screen.queryByText("No changes left to review.")).not.toBeInTheDocument();
});

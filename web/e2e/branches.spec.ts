import { expect, test } from "./fixtures";

// MOD points at the scratch repository the setup created, so the graph reads
// a real git log through the real server.
test("switchesTheBranchesScreenToTheCommitGraph", async ({ page }) => {
  await page.goto("/p/MOD/branches");
  await page.getByRole("link", { name: "Graph" }).click();
  await expect(page).toHaveURL(/view=graph/);

  const graph = page.getByRole("list", { name: "Commit graph" });
  await expect(graph).toBeVisible();
  await expect(graph.getByText("Initial commit")).toBeVisible();
  await expect(graph.getByLabel("Branch main")).toBeVisible();

  await page.getByRole("link", { name: "List" }).click();
  await expect(page).not.toHaveURL(/view=graph/);
  await expect(graph).toBeHidden();
});

test("opensMergedView", async ({ page }) => {
  await page.goto("/p/MOD/branches");
  await page.getByRole("group", { name: "View" }).getByRole("link", { name: "Merged" }).click();
  await expect(page).toHaveURL(/view=merged/);
  await expect(page.getByRole("checkbox", { name: "Hide reviewed" })).toBeVisible();
  await expect(page.getByText("No merged changes.")).toBeVisible();
});

// The scratch repository has no merge commits, so the merged list and the
// review writes are served by the test. What is checked is the keyboard flow
// of the page, not git.
test("marksMergedChangesOkFromTheKeyboardAndMovesOn", async ({ page }) => {
  const marked: string[] = [];
  const reviewed = new Set<string>();
  const item = (sha: string, branch: string) => ({
    sha,
    subject: `Merge branch '${branch}'`,
    merged_at: "2026-11-22T10:00:00Z",
    branch,
    tasks: [],
    pull_requests: [],
    diff: { files: 1, additions: 1, deletions: 0 },
    kinds: ["go"],
    risk: { instruction: false, no_task: true, changes: 1, not_docs_only: true },
    review: reviewed.has(sha) ? { verdict: "ok", note: "" } : null,
    revert_command: `git revert -m 1 ${sha}`,
  });
  await page.route(/\/api\/v1\/projects\/MOD\/merged(\?.*)?$/, (route) =>
    route.fulfill({
      json: {
        repo_path: "/repo",
        from: "2026-11-22",
        to: "2026-11-22",
        items: [item("aaa", "first"), item("bbb", "second"), item("ccc", "third")],
      },
    }),
  );
  await page.route("**/api/v1/projects/MOD/merged/*/review", async (route) => {
    const sha = route.request().url().split("/merged/")[1]!.split("/")[0]!;
    marked.push(sha);
    reviewed.add(sha);
    await route.fulfill({
      json: {
        verdict: "ok",
        note: "",
        actor: "owner",
        created_at: "2026-11-23T00:00:00Z",
        updated_at: "2026-11-23T00:00:00Z",
      },
    });
  });

  await page.goto("/p/MOD/branches?view=merged");
  const selected = page.getByRole("option", { selected: true });
  await expect(selected).toContainText("first");

  await page.keyboard.press("o");
  await expect(selected).toContainText("second");
  await page.keyboard.press("o");
  await expect(selected).toContainText("third");
  expect(marked).toEqual(["aaa", "bbb"]);
});

// The scratch repository has no merge commits, so the list is served by the
// test: what is checked is the badge and the filter of the page.
test("showsAutoMergedBadgeAndFiltersToIt", async ({ page }) => {
  const item = (sha: string, branch: string, autoMerged: boolean) => ({
    sha,
    subject: `Merge branch '${branch}'`,
    merged_at: "2026-11-22T10:00:00Z",
    branch,
    tasks: [],
    pull_requests: [],
    diff: { files: 1, additions: 1, deletions: 0 },
    kinds: ["go"],
    risk: { instruction: false, no_task: true, changes: 1, not_docs_only: true },
    review: null,
    auto_merged: autoMerged,
    revert_command: `git revert -m 1 ${sha}`,
  });
  await page.route(/\/api\/v1\/projects\/MOD\/merged(\?.*)?$/, (route) =>
    route.fulfill({
      json: {
        repo_path: "/repo",
        from: "2026-11-22",
        to: "2026-11-22",
        items: [item("aaa", "manual", false), item("bbb", "robot", true)],
      },
    }),
  );

  await page.goto("/p/MOD/branches?view=merged");
  await expect(page.getByText("manual", { exact: true })).toBeVisible();
  await expect(page.getByText("auto-merged", { exact: true })).toHaveCount(1);

  await page.getByRole("checkbox", { name: "Auto-merged only" }).check();
  await expect(page).toHaveURL(/auto_merged=1/);
  await expect(page.getByText("manual", { exact: true })).toBeHidden();
  await expect(page.getByText("robot", { exact: true })).toBeVisible();
});

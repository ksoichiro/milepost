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

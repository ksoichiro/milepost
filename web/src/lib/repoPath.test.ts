import { expect, it } from "vitest";
import { repoPathText } from "./repoPath";

it("names every checkout of a project", () => {
  const studio = { runner: "studio", repo_path: "/there" };
  expect(repoPathText({ repo_path: null })).toBe("");
  expect(repoPathText({ repo_path: "/here", runner_paths: null })).toBe("/here");
  expect(repoPathText({ repo_path: null, runner_paths: [studio] })).toBe("studio: /there");
  expect(repoPathText({ repo_path: "/here", runner_paths: [studio] })).toBe(
    "/here or studio: /there",
  );
});

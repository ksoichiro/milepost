import { render, screen } from "@testing-library/react";
import { describe, expect, test, vi } from "vitest";
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import type { ReactNode } from "react";
import { Markdown } from "./Markdown";
import { RepoUrlContext } from "./repoUrlContext";

test("rendersImagesAsLinksWithoutLoadingThem", () => {
  render(<Markdown>{"![alt](https://example.com/x.png) ![](https://example.com/y.png)"}</Markdown>);
  expect(screen.queryByRole("img")).not.toBeInTheDocument();
  expect(screen.getByRole("link", { name: "alt" })).toHaveAttribute(
    "href",
    "https://example.com/x.png",
  );
  expect(screen.getByRole("link", { name: "https://example.com/y.png" })).toHaveAttribute(
    "rel",
    "noopener noreferrer",
  );
});

const fold = (body: string) =>
  `<details>\n<summary>Original text</summary>\n\n${body}\n\n</details>`;

test("originalTextFoldBecomesDetails", () => {
  const { container } = render(<Markdown>{`New body\n\n${fold("Old body")}`}</Markdown>);

  const details = container.querySelectorAll("details");
  expect(details).toHaveLength(1);
  expect(details[0]?.querySelector("summary")).toHaveTextContent("Original text");
  expect(details[0]).toHaveTextContent("Old body");
  expect(container).not.toHaveTextContent("<details>");
  expect(container.querySelector("p")).toHaveTextContent("New body");
});

test("nestedFoldsKeepTheirOwnContent", () => {
  const { container } = render(
    <Markdown>{`Newest\n\n${fold(`Middle\n\n${fold("Oldest")}`)}`}</Markdown>,
  );

  const outer = container.querySelectorAll("details");
  expect(outer).toHaveLength(2);
  const [first, second] = outer;
  expect(first).toHaveTextContent("Middle");
  expect(first?.contains(second ?? null)).toBe(true);
  expect(second).toHaveTextContent("Oldest");
  expect(second).not.toHaveTextContent("Middle");
  expect(container).not.toHaveTextContent("</details>");
});

test("unclosedOpenerIsLeftAsText", () => {
  const { container } = render(
    <Markdown>{"Body\n\n<details>\n<summary>Original text</summary>\n\nno end"}</Markdown>,
  );

  expect(container.querySelector("details")).toBeNull();
  expect(container).toHaveTextContent("<details>");
});

test("otherRawHtmlStillRendersAsText", () => {
  const { container } = render(
    <Markdown>{"<details>\n<summary>Secret</summary>\n\nx\n\n</details>"}</Markdown>,
  );

  expect(container.querySelector("details")).toBeNull();
  expect(screen.getByText(/Secret/)).toBeInTheDocument();
  expect(container).toHaveTextContent("<details>");
});

test("linksOpenInANewTab", () => {
  render(<Markdown>{"[docs](https://example.com) and https://example.org/x"}</Markdown>);

  const links = screen.getAllByRole("link");
  expect(links).toHaveLength(2);
  for (const link of links) {
    expect(link).toHaveAttribute("target", "_blank");
    expect(link).toHaveAttribute("rel", "noopener noreferrer");
  }
});

// The splat route of renderWithProviders has no prefix param, so this one
// mirrors the task detail route.
function renderAtTask(ui: ReactNode) {
  const root = createRootRoute();
  const task = createRoute({
    getParentRoute: () => root,
    path: "/p/$prefix/tasks/$id",
    component: () => ui,
  });
  const router = createRouter({
    routeTree: root.addChildren([task]),
    history: createMemoryHistory({ initialEntries: ["/p/DEMO/tasks/DEMO-1"] }),
  });
  return render(<RouterProvider router={router} />);
}

describe("taskIdLinks", () => {
  const text = "See DEMO-12, `DEMO-13`, OTHER-4, UTF-8, XDEMO-5 and\n\n```\nDEMO-14\n```";

  test("linksIdsOfTheCurrentProject", async () => {
    renderAtTask(<Markdown>{text}</Markdown>);
    const a = await screen.findByRole("link", { name: "DEMO-12" });
    expect(a).toHaveAttribute("href", "/p/DEMO/tasks/DEMO-12");
    expect(a).not.toHaveAttribute("target");
    expect(screen.getByRole("link", { name: "DEMO-13" })).toHaveAttribute(
      "href",
      "/p/DEMO/tasks/DEMO-13",
    );
    expect(screen.queryByRole("link", { name: "OTHER-4" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "DEMO-14" })).not.toBeInTheDocument();
    expect(screen.getAllByRole("link")).toHaveLength(2);
  });

  test("leavesIdsAloneWithoutAProject", () => {
    render(<Markdown>{text}</Markdown>);
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
  });
});

describe("prLinks", () => {
  const text =
    "See #12, `#13`, a#14, #15a, color #00ff00, [x](https://example.com) and\n\n```\n#16\n```";

  test("linksNumbersToPullRequestsOfTheRepository", () => {
    render(
      <RepoUrlContext.Provider value="https://github.com/o/r">
        <Markdown>{text}</Markdown>
      </RepoUrlContext.Provider>,
    );
    const a = screen.getByRole("link", { name: "#12" });
    expect(a).toHaveAttribute("href", "https://github.com/o/r/pull/12");
    expect(a).toHaveAttribute("target", "_blank");
    expect(screen.getByRole("link", { name: "#13" })).toHaveAttribute(
      "href",
      "https://github.com/o/r/pull/13",
    );
    // The other link is the unrelated [x](...) one.
    expect(screen.getAllByRole("link")).toHaveLength(3);
  });

  test("leavesNumbersAloneWithoutARepositoryUrl", () => {
    render(<Markdown>{text}</Markdown>);
    expect(screen.queryByRole("link", { name: /^#/ })).not.toBeInTheDocument();
  });
});

describe("fenced code", () => {
  test("highlightsABlockOfAKnownLanguage", async () => {
    const { container } = render(<Markdown>{"```go\npackage a\n```"}</Markdown>);
    await vi.waitFor(() => expect(container.querySelector("code .hljs-keyword")).not.toBeNull());
  });

  test("leavesABlockOfAnUnknownLanguagePlain", () => {
    const { container } = render(<Markdown>{"```nope\npackage a\n```"}</Markdown>);
    expect(container.querySelector("code")?.textContent).toBe("package a\n");
    expect(container.querySelector(".hljs-keyword")).toBeNull();
  });
});

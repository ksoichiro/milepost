import { render, screen } from "@testing-library/react";
import { expect, test } from "vitest";
import { Markdown } from "./Markdown";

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

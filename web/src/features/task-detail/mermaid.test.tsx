import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, test, vi } from "vitest";
import { Markdown } from "./Markdown";
import { renderMermaid, svgImageUrl } from "./mermaid";

const mermaid = vi.hoisted(() => ({
  initialize: vi.fn(),
  render: vi.fn<(id: string, source: string) => Promise<{ svg: string }>>(),
}));
vi.mock("mermaid", () => ({ default: mermaid }));

const svg =
  '<svg xmlns="http://www.w3.org/2000/svg" width="100%" viewBox="0 0 120.5 40" style="max-width: 120px;"><text>A</text></svg>';

const fence = (body: string) => "Before\n\n```mermaid\n" + body + "\n```\n\nAfter";

declare global {
  var pwned: boolean | undefined;
}

beforeEach(() => {
  mermaid.initialize.mockReset();
  mermaid.render.mockReset();
  globalThis.pwned = undefined;
});

test("drawsAMermaidFenceAsAnImage", async () => {
  mermaid.render.mockResolvedValue({ svg });
  const { container } = render(<Markdown diagrams>{fence("graph TD; A-->B")}</Markdown>);

  const image = await screen.findByRole("img", { name: "Diagram" });
  expect(image.getAttribute("src")).toMatch(/^data:image\/svg\+xml;charset=utf-8,/);
  expect(mermaid.render).toHaveBeenCalledWith(expect.any(String), "graph TD; A-->B\n");
  expect(mermaid.initialize).toHaveBeenCalledWith(
    expect.objectContaining({ securityLevel: "strict", startOnLoad: false, theme: "default" }),
  );
  // The source stays reachable under the diagram.
  expect(container.querySelector("details summary")).toHaveTextContent("Source");
  expect(container.querySelector("details code")).toHaveTextContent("graph TD; A-->B");
  expect(screen.getByText("Before")).toBeInTheDocument();
  expect(screen.getByText("After")).toBeInTheDocument();
});

test("anSvgWithScriptsNeverReachesTheDocument", async () => {
  mermaid.render.mockResolvedValue({
    svg:
      '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10" onload="globalThis.pwned = true">' +
      "<script>globalThis.pwned = true</script>" +
      '<foreignObject><img xmlns="http://www.w3.org/1999/xhtml" src="x" onerror="globalThis.pwned = true"/></foreignObject>' +
      "</svg>",
  });
  const { container } = render(<Markdown diagrams>{fence("graph TD; A-->B")}</Markdown>);

  await screen.findByRole("img", { name: "Diagram" });
  // Only the image element exists; the SVG markup is inside its URL.
  expect(container.querySelector("svg")).toBeNull();
  expect(container.querySelector("script")).toBeNull();
  expect(container.querySelector("[onload], [onerror]")).toBeNull();
  expect(container.querySelectorAll("img")).toHaveLength(1);
  expect(globalThis.pwned).toBeUndefined();
});

test("aDiagramOpensInTheZoomDialog", async () => {
  mermaid.render.mockResolvedValue({ svg });
  render(<Markdown diagrams>{fence("graph TD; A-->B")}</Markdown>);

  await userEvent.click(await screen.findByRole("button", { name: "Open image" }));
  const dialog = await screen.findByRole("dialog");
  expect(within(dialog).getByRole("img", { name: "Diagram" })).toBeInTheDocument();
  expect(within(dialog).getByRole("button", { name: "Zoom in" })).toBeInTheDocument();
});

test("aDiagramThatDoesNotRenderStaysACodeBlockWithANote", async () => {
  const warn = vi.spyOn(console, "warn").mockImplementation(() => undefined);
  const error = new Error("Parse error on line 1");
  mermaid.render.mockRejectedValue(error);
  const { container } = render(<Markdown diagrams>{fence("graph TD; A--")}</Markdown>);

  expect(await screen.findByText("Could not draw this diagram")).toBeInTheDocument();
  expect(screen.queryByRole("img")).not.toBeInTheDocument();
  expect(container.querySelector("pre code.language-mermaid")).toHaveTextContent("graph TD; A--");
  expect(screen.getByText("After")).toBeInTheDocument();
  // The reason reaches the console; the UI only says that it failed.
  expect(warn).toHaveBeenCalledWith(expect.stringContaining("mermaid"), error);
  warn.mockRestore();
});

test("noNoteWhileTheDiagramLoads", async () => {
  let release: () => void = () => undefined;
  mermaid.render.mockReturnValue(new Promise((resolve) => (release = () => resolve({ svg }))));
  const { container } = render(<Markdown diagrams>{fence("graph TD; A-->B")}</Markdown>);

  await waitFor(() => expect(mermaid.render).toHaveBeenCalled());
  expect(container.querySelector("pre code.language-mermaid")).toBeInTheDocument();
  expect(screen.queryByText("Could not draw this diagram")).not.toBeInTheDocument();
  // Renders run one at a time, so a pending one would hold up the next test.
  release();
  expect(await screen.findByRole("img", { name: "Diagram" })).toBeInTheDocument();
});

test("anSvgThatDoesNotParseGetsTheNote", async () => {
  const warn = vi.spyOn(console, "warn").mockImplementation(() => undefined);
  mermaid.render.mockResolvedValue({ svg: "<div>not svg</div>" });
  render(<Markdown diagrams>{fence("graph TD; A-->B")}</Markdown>);

  expect(await screen.findByText("Could not draw this diagram")).toBeInTheDocument();
  expect(warn).toHaveBeenCalled();
  warn.mockRestore();
});

// A reply an agent wrote in an Ask chat that the owner saw as a code block:
// Japanese labels, <br/> and a labelled dotted link. The real library parses
// it (checked by hand); here it must reach the renderer unchanged.
test("anAskReplyWithJapaneseLabelsReachesTheRenderer", async () => {
  mermaid.render.mockResolvedValue({ svg });
  const source = [
    "flowchart LR",
    "  D[①スケジュール定義<br/>各テーマのリポジトリ内] --> T[②いつ動くか<br/>誰が tick するか]",
    "  O -.実行済みの判断.-> T",
  ].join("\n");
  render(
    <Markdown diagrams taskPrefix="HTDR" onTaskClick={() => undefined}>
      {"HTDR-1 には書かれていません。\n\n```mermaid\n" +
        source +
        "\n```\n\n| a | b |\n|---|---|\n| ① | ② |"}
    </Markdown>,
  );

  expect(await screen.findByRole("img", { name: "Diagram" })).toBeInTheDocument();
  expect(mermaid.render).toHaveBeenCalledWith(expect.any(String), source + "\n");
});

test("withoutDiagramsAMermaidFenceIsCode", async () => {
  const { container } = render(<Markdown>{fence("graph TD; A-->B")}</Markdown>);

  expect(container.querySelector("pre code.language-mermaid")).toHaveTextContent("graph TD; A-->B");
  await Promise.resolve();
  expect(mermaid.render).not.toHaveBeenCalled();
});

test("otherFencesAreLeftAlone", async () => {
  const { container } = render(
    <Markdown diagrams>{"```go\nfunc main() {}\n```\n\n```\nplain\n```"}</Markdown>,
  );

  expect(container.querySelectorAll("pre")).toHaveLength(2);
  await Promise.resolve();
  expect(mermaid.render).not.toHaveBeenCalled();
});

test("rendersOneDiagramAtATime", async () => {
  let release: () => void = () => undefined;
  mermaid.render.mockImplementationOnce(
    () => new Promise((resolve) => (release = () => resolve({ svg }))),
  );
  mermaid.render.mockResolvedValueOnce({ svg });

  const first = renderMermaid("graph TD; A", "light");
  const second = renderMermaid("graph TD; B", "dark");
  await waitFor(() => expect(mermaid.render).toHaveBeenCalledTimes(1));
  release();

  expect(await first).toBe(svg);
  expect(await second).toBe(svg);
  expect(mermaid.initialize).toHaveBeenLastCalledWith(
    expect.objectContaining({ theme: "dark", darkMode: true }),
  );
});

test("svgImageUrlSizesTheRootFromItsViewBox", () => {
  const url = svgImageUrl(svg)!;
  const text = decodeURIComponent(url.slice(url.indexOf(",") + 1));
  const root = new DOMParser().parseFromString(text, "image/svg+xml").documentElement;

  expect(root.getAttribute("width")).toBe("121");
  expect(root.getAttribute("height")).toBe("40");
  expect(root.hasAttribute("style")).toBe(false);
});

// Mermaid 13 keeps its colors, line widths and font in custom properties on the
// root. Without them every shape is black and the lines are gone.
test("svgImageUrlKeepsTheCustomPropertiesOfTheRoot", () => {
  const url = svgImageUrl(
    '<svg xmlns="http://www.w3.org/2000/svg" width="100%" viewBox="0 0 120 40" style="max-width:120px;--_mb:var(--mermaid-mainBkg,#f0f1fe)"><rect fill="var(--_mb)"/></svg>',
  )!;
  const text = decodeURIComponent(url.slice(url.indexOf(",") + 1));
  const root = new DOMParser().parseFromString(text, "image/svg+xml").documentElement;

  expect(root.style.getPropertyValue("--_mb")).toBe("var(--mermaid-mainBkg,#f0f1fe)");
  expect(root.style.maxWidth).toBe("");
});

test("svgImageUrlRejectsWhatIsNotAnSvg", () => {
  expect(svgImageUrl("<div>not svg</div>")).toBeNull();
  expect(svgImageUrl("<svg")).toBeNull();
});

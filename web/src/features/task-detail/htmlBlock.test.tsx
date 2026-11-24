import { act, fireEvent, render, screen } from "@testing-library/react";
import { expect, test } from "vitest";
import { Markdown } from "./Markdown";
import { heightMessage } from "./htmlFrame";

const fence = (body: string) => "Before\n\n```html\n" + body + "\n```\n\nAfter";

function frameOf(container: HTMLElement): HTMLIFrameElement {
  return container.querySelector("iframe")!;
}

function send(frame: HTMLIFrameElement | null, data: unknown, source?: MessageEventSource | null) {
  act(() => {
    fireEvent(
      window,
      new MessageEvent("message", {
        data,
        source: source === undefined ? (frame?.contentWindow ?? null) : source,
      }),
    );
  });
}

test("drawsAnHtmlFenceInASandboxedFrame", async () => {
  const { container } = render(<Markdown diagrams>{fence("<b>hi</b>")}</Markdown>);

  const frame = await screen.findByTitle("HTML");
  // allow-same-origin would give the frame the page's origin and its token.
  expect(frame.getAttribute("sandbox")).toBe("allow-scripts");
  const doc = frame.getAttribute("srcdoc")!;
  expect(doc).toContain("<b>hi</b>");
  // The policy comes before the agent's markup, so it governs all of it.
  expect(doc.indexOf("Content-Security-Policy")).toBeLessThan(doc.indexOf("<b>hi</b>"));
  expect(doc).toContain("default-src 'none'");
  expect(container.querySelector("details summary")).toHaveTextContent("Source");
  expect(container.querySelector("details code")).toHaveTextContent("<b>hi</b>");
  expect(screen.getByText("Before")).toBeInTheDocument();
  expect(screen.getByText("After")).toBeInTheDocument();
  // The markup is inside srcdoc only, never in the page.
  expect(container.querySelector("b")).toBeNull();
});

test("injectsTheThemeAsCssVariables", async () => {
  document.documentElement.style.setProperty("--accent", "#123456");
  const { container } = render(<Markdown diagrams>{fence("<p>x</p>")}</Markdown>);
  await screen.findByTitle("HTML");
  expect(frameOf(container).getAttribute("srcdoc")).toContain("--accent:#123456;");
  document.documentElement.style.removeProperty("--accent");
});

test("rebuildsTheFrameWhenTheThemeChanges", async () => {
  const { container } = render(<Markdown diagrams>{fence("<p>x</p>")}</Markdown>);
  await screen.findByTitle("HTML");
  const before = frameOf(container).getAttribute("srcdoc");
  document.documentElement.style.setProperty("--bg", "#000001");
  // tokens.css is not loaded here, so set what it would resolve to.
  document.documentElement.style.setProperty("color-scheme", "dark");
  act(() => {
    document.documentElement.setAttribute("data-theme", "dark");
  });
  await screen.findByTitle("HTML");
  await act(async () => {});
  const after = frameOf(container).getAttribute("srcdoc")!;
  expect(after).not.toBe(before);
  expect(after).toContain("color-scheme:dark");
  expect(after).toContain("--bg:#000001;");
  document.documentElement.removeAttribute("data-theme");
  document.documentElement.style.removeProperty("--bg");
  document.documentElement.style.removeProperty("color-scheme");
});

test("followsTheHeightTheFramePosts", async () => {
  const { container } = render(<Markdown diagrams>{fence("<p>x</p>")}</Markdown>);
  const frame = await screen.findByTitle("HTML");
  const id = /var id="([^"]+)"|id=("[^"]+")/.exec(frame.getAttribute("srcdoc")!)!;
  const pageId = JSON.parse(id[2] ?? `"${id[1]}"`) as string;

  send(frameOf(container), { type: heightMessage, id: pageId, height: 233.2 });
  expect(frameOf(container).style.height).toBe("234px");
});

test("ignoresAHeightFromAnotherWindow", async () => {
  const { container } = render(
    <>
      <Markdown diagrams>{fence("<p>a</p>")}</Markdown>
      <Markdown diagrams>{fence("<p>b</p>")}</Markdown>
    </>,
  );
  await screen.findAllByTitle("HTML");
  const [first, second] = Array.from(container.querySelectorAll("iframe"));
  const doc = first!.getAttribute("srcdoc")!;
  const pageId = JSON.parse(/id=("[^"]+")/.exec(doc)![1]!) as string;

  // The right ID from the wrong window (the page itself, a sibling frame, none).
  send(null, { type: heightMessage, id: pageId, height: 500 }, window);
  send(null, { type: heightMessage, id: pageId, height: 500 }, second!.contentWindow);
  send(null, { type: heightMessage, id: pageId, height: 500 }, null);
  expect(first!.style.height).toBe("");
  // The right window with a bad payload.
  send(first!, { type: heightMessage, id: "other", height: 500 });
  send(first!, { type: "other", id: pageId, height: 500 });
  send(first!, { type: heightMessage, id: pageId, height: "500" });
  send(first!, { type: heightMessage, id: pageId, height: -1 });
  send(first!, null);
  expect(first!.style.height).toBe("");
});

test("anEmptyHtmlFenceStaysACodeBlock", () => {
  const { container } = render(<Markdown diagrams>{fence("  ")}</Markdown>);

  expect(container.querySelector("iframe")).toBeNull();
  expect(container.querySelector("pre code.language-html")).toBeInTheDocument();
});

test("withoutDiagramsAnHtmlFenceIsCode", () => {
  const { container } = render(<Markdown>{fence("<b>hi</b>")}</Markdown>);

  expect(container.querySelector("iframe")).toBeNull();
  expect(container.querySelector("pre code.language-html")).toHaveTextContent("<b>hi</b>");
});

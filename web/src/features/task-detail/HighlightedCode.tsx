import type { ComponentProps } from "react";
import { languageFor } from "../agent/highlight";
import { useHighlight } from "../agent/useHighlight";

// `code` of Markdown. A fenced block with a known language is highlighted once
// its grammar has loaded (plain until then); inline code and unknown languages
// stay as react-markdown renders them.
export function HighlightedCode({
  className,
  children,
  // react-markdown passes the syntax node; it must not reach the DOM.
  // eslint-disable-next-line @typescript-eslint/no-unused-vars
  node: _node,
  ...rest
}: ComponentProps<"code"> & { node?: unknown }) {
  const lang = /(?:^|\s)language-(\S+)/.exec(className ?? "")?.[1];
  const code = typeof children === "string" ? children.replace(/\n$/, "") : "";
  const grammar = lang !== undefined && code !== "" ? languageFor(lang) : undefined;
  const lines = useHighlight(code, grammar);
  if (!lines) {
    return (
      <code className={className} {...rest}>
        {children}
      </code>
    );
  }
  return (
    <code
      className={`${className ?? ""} hljs`.trim()}
      {...rest}
      dangerouslySetInnerHTML={{ __html: lines.join("\n") }}
    />
  );
}

import { Link as RouterLink, useParams, useRouter } from "@tanstack/react-router";
import { createElement, useContext } from "react";
import ReactMarkdown, { defaultUrlTransform, type Components, type Options } from "react-markdown";
import remarkGfm from "remark-gfm";
import { HighlightedCode } from "./HighlightedCode";
import { MermaidBlock } from "./MermaidBlock";
import styles from "./Markdown.module.css";
import { remarkOriginalFold } from "./remarkOriginalFold";
import { remarkPrLinks } from "./remarkPrLinks";
import { RepoUrlContext } from "./repoUrlContext";
import { remarkTaskLinks, taskIdPattern, taskLinkScheme } from "./remarkTaskLinks";

// A link must not navigate away from the tracker, so it opens in a new tab.
// noopener keeps the opened page from reaching back through window.opener.
const Link: NonNullable<Components["a"]> = ({ href, title, children }) => (
  <a href={href} title={title} target="_blank" rel="noopener noreferrer">
    {children}
  </a>
);

const ImageLink: Components["img"] = ({ src, alt, title }) => (
  <Link href={src} title={title}>
    {alt || src}
  </Link>
);

// A task link stays in the app, so it is a router link (same tab). The agent
// can write a fuda-task: link itself, so only an ID of this project is routed.
function TaskLink({
  href,
  prefix,
  children,
}: {
  href: string;
  prefix: string;
  children: React.ReactNode;
}) {
  const id = href.slice(taskLinkScheme.length);
  if (!new RegExp(`^${taskIdPattern(prefix).source}$`).test(id)) return <>{children}</>;
  return (
    <RouterLink to="/p/$prefix/tasks/$id" params={{ prefix, id }}>
      {children}
    </RouterLink>
  );
}

type HastNode = {
  type: string;
  tagName?: string;
  value?: string;
  children?: HastNode[];
  properties?: { className?: unknown };
};

function textOf(node: HastNode): string {
  if (node.type === "text") return node.value ?? "";
  return (node.children ?? []).map(textOf).join("");
}

// The source of a ```mermaid fence, from the pre element react-markdown passes.
function mermaidSource(node: HastNode | undefined): string | undefined {
  const code = node?.children?.find((child) => child.type === "element");
  if (code?.tagName !== "code") return undefined;
  const classes = code.properties?.className;
  if (!Array.isArray(classes) || !classes.includes("language-mermaid")) return undefined;
  return textOf(code);
}

const DiagramPre: NonNullable<Components["pre"]> = ({ node, ...rest }) => {
  const fallback = <pre {...rest} />;
  const source = mermaidSource(node as HastNode | undefined);
  if (source === undefined || source.trim() === "") return fallback;
  return <MermaidBlock source={source} fallback={fallback} />;
};

// react-markdown does not render raw HTML, so agent-written text cannot inject
// markup. The one block the server writes itself is rebuilt by remarkOriginalFold.
export function Markdown(props: MarkdownProps) {
  // Some tests and previews render Markdown outside a router. Then there is no
  // current project, so task IDs stay plain text.
  const router = useRouter({ warn: false });
  if (!router) return <MarkdownView {...props} prefix={props.taskPrefix} />;
  return <RoutedMarkdown {...props} />;
}

function RoutedMarkdown(props: MarkdownProps) {
  const { prefix } = useParams({ strict: false });
  return <MarkdownView {...props} prefix={prefix} />;
}

type MarkdownProps = {
  children: string;
  components?: Components;
  // Plugins that run after the built-in ones.
  remarkPlugins?: Options["remarkPlugins"];
  urlTransform?: Options["urlTransform"];
  taskPrefix?: string;
  onTaskClick?(id: string): void;
  // Draw ```mermaid fences as diagrams. Off for text anyone edits in place
  // (the task description), where the editor shows the source.
  diagrams?: boolean;
};

function MarkdownView({
  children,
  components,
  remarkPlugins = [],
  urlTransform,
  onTaskClick,
  diagrams = false,
  prefix,
}: MarkdownProps & { prefix?: string }) {
  const repoUrl = useContext(RepoUrlContext);
  const Anchor: Components["a"] = (anchorProps) =>
    prefix !== undefined && anchorProps.href?.startsWith(taskLinkScheme) ? (
      onTaskClick &&
      new RegExp(`^${taskIdPattern(prefix).source}$`).test(
        anchorProps.href.slice(taskLinkScheme.length),
      ) ? (
        <a
          href={`/p/${encodeURIComponent(prefix)}/tasks/${encodeURIComponent(anchorProps.href.slice(taskLinkScheme.length))}`}
          onClick={(event) => {
            if (event.defaultPrevented) return;
            event.preventDefault();
            onTaskClick(anchorProps.href!.slice(taskLinkScheme.length));
          }}
        >
          {anchorProps.children}
        </a>
      ) : (
        <TaskLink href={anchorProps.href} prefix={prefix}>
          {anchorProps.children}
        </TaskLink>
      )
    ) : (
      createElement(components?.a ?? Link, anchorProps)
    );
  return (
    <div className={styles.markdown}>
      <ReactMarkdown
        remarkPlugins={[
          remarkGfm,
          remarkOriginalFold,
          ...(prefix !== undefined
            ? [[remarkTaskLinks, { prefix }] as [typeof remarkTaskLinks, { prefix: string }]]
            : []),
          ...(repoUrl
            ? [[remarkPrLinks, { repoUrl }] as [typeof remarkPrLinks, { repoUrl: string }]]
            : []),
          ...(remarkPlugins ?? []),
        ]}
        urlTransform={(url, key, node) =>
          prefix !== undefined && url.startsWith(taskLinkScheme)
            ? url
            : (urlTransform ?? defaultUrlTransform)(url, key, node)
        }
        components={{
          code: HighlightedCode,
          ...(diagrams ? { pre: DiagramPre } : {}),
          ...components,
          a: Anchor,
          img: ImageLink,
        }}
      >
        {children}
      </ReactMarkdown>
    </div>
  );
}

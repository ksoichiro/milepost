import { defaultUrlTransform, type Components } from "react-markdown";
import { Markdown } from "../task-detail/Markdown";
import styles from "./AgentMarkdown.module.css";
import { worktreeFilePath } from "./filePaths";
import { fileLinkScheme, remarkFileLinks } from "./remarkFileLinks";
import { useOpenFile } from "./openFile";

function FileLink({
  path,
  onOpen,
  children,
}: {
  path: string;
  onOpen: (path: string) => void;
  children: React.ReactNode;
}) {
  return (
    <button
      type="button"
      className={styles.fileLink}
      title={`Open ${path}`}
      onClick={() => onOpen(path)}
    >
      {children}
    </button>
  );
}

// The agent can write a milepost-file: link itself, with an escape that does not
// decode; that must not break the render. The server checks the path anyway.
function decodePath(href: string): string {
  try {
    return decodeURIComponent(href.slice(fileLinkScheme.length));
  } catch {
    return href.slice(fileLinkScheme.length);
  }
}

// Markdown for an agent's reply: a path to a file in the worktree, in plain
// text or in `code`, opens in the File tab. Without a viewer it is Markdown.
export function AgentMarkdown({ children }: { children: string }) {
  const opener = useOpenFile();
  if (opener === undefined) return <Markdown diagrams>{children}</Markdown>;
  const { open, worktree } = opener;
  const components: Components = {
    a: ({ href, title, children: label }) => {
      if (href?.startsWith(fileLinkScheme)) {
        return (
          <FileLink path={decodePath(href)} onOpen={open}>
            {label}
          </FileLink>
        );
      }
      return (
        <a href={href} title={title} target="_blank" rel="noopener noreferrer">
          {label}
        </a>
      );
    },
    code: ({ className, children: text }) => {
      const path =
        className === undefined && typeof text === "string" && !text.includes("\n")
          ? worktreeFilePath(text, worktree)
          : undefined;
      if (path === undefined) return <code className={className}>{text}</code>;
      return (
        <FileLink path={path} onOpen={open}>
          <code>{text}</code>
        </FileLink>
      );
    },
  };
  return (
    <Markdown
      diagrams
      components={components}
      remarkPlugins={[[remarkFileLinks, { worktree }]]}
      urlTransform={(url) => (url.startsWith(fileLinkScheme) ? url : defaultUrlTransform(url))}
    >
      {children}
    </Markdown>
  );
}

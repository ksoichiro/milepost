import ReactMarkdown, { type Components, type Options } from "react-markdown";
import remarkGfm from "remark-gfm";
import styles from "./Markdown.module.css";
import { remarkOriginalFold } from "./remarkOriginalFold";

// A link must not navigate away from the tracker, so it opens in a new tab.
// noopener keeps the opened page from reaching back through window.opener.
const Link: Components["a"] = ({ href, title, children }) => (
  <a href={href} title={title} target="_blank" rel="noopener noreferrer">
    {children}
  </a>
);

const ImageLink: Components["img"] = ({ src, alt, title }) => (
  <Link href={src} title={title}>
    {alt || src}
  </Link>
);

// react-markdown does not render raw HTML, so agent-written text cannot inject
// markup. The one block the server writes itself is rebuilt by remarkOriginalFold.
export function Markdown({
  children,
  components,
  remarkPlugins = [],
  urlTransform,
}: {
  children: string;
  components?: Components;
  // Plugins that run after the built-in ones.
  remarkPlugins?: Options["remarkPlugins"];
  urlTransform?: Options["urlTransform"];
}) {
  return (
    <div className={styles.markdown}>
      <ReactMarkdown
        remarkPlugins={[remarkGfm, remarkOriginalFold, ...(remarkPlugins ?? [])]}
        urlTransform={urlTransform}
        components={{ a: Link, ...components, img: ImageLink }}
      >
        {children}
      </ReactMarkdown>
    </div>
  );
}

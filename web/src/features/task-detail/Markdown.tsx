import ReactMarkdown, { type Components } from "react-markdown";
import remarkGfm from "remark-gfm";
import styles from "./Markdown.module.css";
import { remarkOriginalFold } from "./remarkOriginalFold";

// react-markdown does not render raw HTML, so agent-written text cannot inject
// markup. The one block the server writes itself is rebuilt by remarkOriginalFold.
export function Markdown({ children, components }: { children: string; components?: Components }) {
  return (
    <div className={styles.markdown}>
      <ReactMarkdown remarkPlugins={[remarkGfm, remarkOriginalFold]} components={components}>
        {children}
      </ReactMarkdown>
    </div>
  );
}

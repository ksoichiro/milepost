import { createContext } from "react";

// GitHub URL of the current project's repository. When it is set, "#123" in
// any Markdown becomes a link to its pull request; unset leaves it as text.
export const RepoUrlContext = createContext<string | undefined>(undefined);

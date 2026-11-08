import { createContext, useContext } from "react";

export type FileOpener = {
  // Opens a worktree file (path relative to the worktree) in the File tab.
  open: (path: string) => void;
  worktree: string;
};

// The Agent tab provides it. Outside it there is no viewer, so a path stays
// plain text.
const OpenFileContext = createContext<FileOpener | undefined>(undefined);

export const OpenFileProvider = OpenFileContext.Provider;

export function useOpenFile(): FileOpener | undefined {
  return useContext(OpenFileContext);
}

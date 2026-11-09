import { walk } from "./remarkTaskLinks";

// A number glued to letters or digits (a#1, #1a) is not a pull request. Color
// codes such as #00ff00 end in letters, so they do not match either.
const prPattern = /(?<![A-Za-z0-9])#\d+(?![A-Za-z0-9])/g;

// Turns "#123" into a link to pull request 123 of the project's GitHub
// repository. repoUrl is https://github.com/<owner>/<repo>.
export function remarkPrLinks({ repoUrl }: { repoUrl: string }) {
  const base = repoUrl.replace(/\/+$/, "");
  return (tree: Parameters<typeof walk>[0]) =>
    walk(tree, prPattern, (token) => `${base}/pull/${token.slice(1)}`);
}

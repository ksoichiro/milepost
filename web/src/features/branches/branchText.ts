export const stageLabels: Record<string, string> = {
  branch: "Branch",
  merged: "Merged",
  pushed: "Pushed",
};

export function shortSha(sha: string): string {
  return sha.slice(0, 7);
}

// Lane assignment for the branch graph. Lanes are the vertical lines; each
// one waits for the commit it leads to. The rows come newest first in
// topological order, so a commit always appears after all its children.

export type GraphInput = { sha: string; parents: string[] | null };

// "in" runs from the top of the row on lane `from` into the dot on lane `to`,
// "pass" runs straight through lane `from`, "out" leaves the dot on lane
// `from` for the bottom of the row on lane `to`.
export type GraphEdge = { kind: "in" | "pass" | "out"; from: number; to: number };

export type GraphRow = {
  lane: number;
  edges: GraphEdge[];
  // Lanes the row spans, for its drawing width.
  width: number;
  // Some line leaves the bottom of the row, which matters for the last one.
  open: boolean;
};

// A lane waiting for `sha`. A reserved lane has no line yet: lane 0 waits for
// main's tip from the start so main runs down the left edge, but nothing is
// drawn above that tip.
type Lane = { sha: string; drawn: boolean } | null;

function firstFree(lanes: Lane[]): number {
  const free = lanes.indexOf(null);
  return free === -1 ? lanes.length : free;
}

function trim(lanes: Lane[]): void {
  while (lanes.length > 0 && lanes[lanes.length - 1] === null) lanes.pop();
}

export function layoutGraph(commits: GraphInput[], mainTip?: string): GraphRow[] {
  const lanes: Lane[] = [];
  if (mainTip !== undefined && commits.some((c) => c.sha === mainTip)) {
    lanes.push({ sha: mainTip, drawn: false });
  }
  const rows: GraphRow[] = [];
  for (const commit of commits) {
    const before = lanes.length;
    const waiting = lanes.flatMap((l, i) => (l?.sha === commit.sha ? [i] : []));
    const lane = waiting[0] ?? firstFree(lanes);
    const edges: GraphEdge[] = [];
    lanes.forEach((l, i) => {
      if (l === null || !l.drawn) return;
      edges.push(
        l.sha === commit.sha ? { kind: "in", from: i, to: lane } : { kind: "pass", from: i, to: i },
      );
    });
    // Every lane waiting for this commit ends here.
    for (const i of waiting) lanes[i] = null;
    (commit.parents ?? []).forEach((parent, n) => {
      let target: number;
      if (n === 0) {
        target = lane;
      } else {
        const joined = lanes.findIndex((l) => l?.sha === parent);
        target = joined === -1 ? firstFree(lanes) : joined;
      }
      lanes[target] = { sha: parent, drawn: true };
      edges.push({ kind: "out", from: lane, to: target });
    });
    const width = Math.max(before, lanes.length, lane + 1);
    trim(lanes);
    rows.push({ lane, edges, width, open: lanes.some((l) => l?.drawn === true) });
  }
  return rows;
}

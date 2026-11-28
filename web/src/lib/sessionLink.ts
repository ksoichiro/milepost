type Where = { origin: string; pathname: string };

// The absolute URL that opens a chat or task session again. The task pages
// pick a session with `?tab=…&session=…`; the project Ask screen and the help
// chats have a route of their own. The current path tells which one is on
// screen, so a link copied from the task's Ask tab returns to that task.
export function sessionLink(
  where: Where,
  sessionId: string,
  opts: { prefix?: string; tab: "ask" | "agent" },
): string {
  const id = encodeURIComponent(sessionId);
  if (opts.prefix === undefined) return `${where.origin}/help/${id}`;
  const prefix = encodeURIComponent(opts.prefix);
  // The Agent tab only exists on a task page.
  if (opts.tab === "agent" || where.pathname.includes("/tasks/")) {
    return `${where.origin}${where.pathname}?tab=${opts.tab}&session=${id}`;
  }
  return `${where.origin}/p/${prefix}/ask/${id}`;
}

// Web Push handlers, loaded into the generated Workbox worker through
// workbox.importScripts (see vite.config.ts). Plain script: no imports, so
// it can run as-is in the worker and be evaluated in tests.

self.addEventListener("push", (event) => {
  let payload = null;
  try {
    payload = event.data ? event.data.json() : null;
  } catch {
    payload = null;
  }
  if (!payload || typeof payload !== "object") {
    payload = {};
  }
  const displayId = payload.display_id || "";
  const projectPrefix = payload.project_prefix || "";
  const tag = payload.tag || "";
  const sessionId = payload.session_id || "";
  // Pushes from before kind and tab existed are agent pushes. Only known
  // values pass, since the tab ends up in the click URL.
  const kind =
    payload.kind === "refine"
      ? "refine"
      : payload.kind === "chat"
        ? "chat"
        : payload.kind === "analysis"
          ? "analysis"
          : "agent";
  const tab = payload.tab === "detail" ? "detail" : "agent";

  // A push that shows nothing is penalized by browsers, so even unusable data
  // gets a generic notification.
  const show = self.registration.showNotification(payload.title || "milepost", {
    body: payload.body || "",
    tag: tag || undefined,
    silent: payload.silent === true,
    data: { displayId, projectPrefix, tab, kind, sessionId },
  });
  // Tells open pages so they can close the notification of a task or chat
  // they show. A chat push travels as an agent push that names its kind.
  const type = kind === "refine" ? "refine-push" : "agent-push";
  const notify = self.clients
    .matchAll({ type: "window", includeUncontrolled: true })
    .then((windows) => {
      for (const client of windows) {
        client.postMessage({ type, displayId, tag, kind, sessionId });
      }
    });
  // The count is absent in pushes from an older server: leave the badge alone.
  // Badging is missing in some browsers and can be refused, so failures are
  // ignored.
  const nav = self.navigator;
  let badge = Promise.resolve();
  if (typeof payload.needs_you === "number" && nav && "setAppBadge" in nav) {
    const n = payload.needs_you;
    try {
      badge = (n > 0 ? nav.setAppBadge(n) : nav.clearAppBadge()).catch(() => undefined);
    } catch {
      badge = Promise.resolve();
    }
  }
  event.waitUntil(Promise.all([show, notify, badge]));
});

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  const data = event.notification.data || {};
  // Relative to the scope: the app may be served under a base path. Segments
  // are encoded so a odd prefix cannot escape the path.
  const tab = data.tab === "detail" ? "detail" : "agent";
  let path = "";
  if (data.kind === "chat") {
    if (data.sessionId && data.projectPrefix) {
      path = `p/${encodeURIComponent(data.projectPrefix)}/ask/${encodeURIComponent(data.sessionId)}`;
    } else if (data.sessionId) {
      // A help chat belongs to no project.
      path = `help/${encodeURIComponent(data.sessionId)}`;
    }
  } else if (data.kind === "analysis") {
    // The payload has no task or chat, so the project's Refine page is the target.
    if (data.projectPrefix) path = `p/${encodeURIComponent(data.projectPrefix)}/refine`;
  } else if (data.displayId && data.projectPrefix) {
    path = `p/${encodeURIComponent(data.projectPrefix)}/tasks/${encodeURIComponent(data.displayId)}?tab=${tab}`;
  }
  const scope = self.registration.scope;
  const url = new URL(path, scope).href;

  event.waitUntil(
    self.clients.matchAll({ type: "window", includeUncontrolled: true }).then(async (windows) => {
      // Prefer a window of this app that the owner can already see.
      const inScope = windows.filter((c) => typeof c.url !== "string" || c.url.startsWith(scope));
      const client =
        inScope.find((c) => c.focused) ||
        inScope.find((c) => c.visibilityState === "visible") ||
        inScope[0];
      if (client) {
        try {
          // navigate is missing on uncontrolled clients and in some
          // browsers, and focus can reject; both fall back to a new window.
          await client.focus();
          await client.navigate(url);
          return undefined;
        } catch {
          // fall through to openWindow
        }
      }
      return self.clients.openWindow(url);
    }),
  );
});

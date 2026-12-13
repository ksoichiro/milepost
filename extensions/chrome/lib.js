export const TITLE_MAX = 200;
export const DEFAULT_ACTOR = "chrome-extension";

// Collapse the selection to one line for the title. The full text goes to the
// body when anything was lost, so a long comment is never silently truncated.
export function buildDraft(selection, pageTitle, pageUrl) {
  const raw = (selection ?? "").trim();
  const oneLine = raw.replace(/\s+/g, " ");
  let title = oneLine;
  if ([...title].length > TITLE_MAX) {
    title = [...title].slice(0, TITLE_MAX - 1).join("") + "…";
  }
  const parts = [];
  if (title !== raw) {
    parts.push(raw);
  }
  const label = (pageTitle ?? "").trim();
  const url = (pageUrl ?? "").trim();
  if (url) {
    parts.push(label ? `Source: [${label}](${url})` : `Source: ${url}`);
  } else if (label) {
    parts.push(`Source: ${label}`);
  }
  return { title, body: parts.join("\n\n") };
}

// Returns the origin of a user-typed server URL, or null when it is not an
// http(s) URL. A path is dropped because the extension only needs the origin
// for host permission, but the base path is kept by baseUrl for sub-path setups.
export function baseUrl(input) {
  try {
    const u = new URL((input ?? "").trim());
    if (u.protocol !== "http:" && u.protocol !== "https:") return null;
    return u.origin + u.pathname.replace(/\/+$/, "");
  } catch {
    return null;
  }
}

export function originPattern(base) {
  return new URL(base).origin + "/*";
}

export function headers(settings) {
  const h = {
    "Content-Type": "application/json",
    "X-Milepost-Actor": (settings.actor ?? "").trim() || DEFAULT_ACTOR,
  };
  if (settings.token) h.Authorization = `Bearer ${settings.token}`;
  return h;
}

export function projectsRequest(settings) {
  return { url: `${settings.baseUrl}/api/v1/projects`, init: { headers: headers(settings) } };
}

export function createTaskRequest(settings, prefix, draft) {
  const payload = { title: draft.title };
  if (draft.body) payload.body = draft.body;
  return {
    url: `${settings.baseUrl}/api/v1/projects/${encodeURIComponent(prefix)}/tasks`,
    init: { method: "POST", headers: headers(settings), body: JSON.stringify(payload) },
  };
}

// Key handling of the project dropdown, same as web/src/components/Listbox.tsx.
// Returns the new active index, or null when the key is not one of the
// navigation keys (the caller handles Enter, Escape and Tab itself).
export function moveActive(labels, active, key) {
  if (key === "ArrowDown") return Math.min(active + 1, labels.length - 1);
  if (key === "ArrowUp") return Math.max(active - 1, 0);
  if (key === "Home") return 0;
  if (key === "End") return labels.length - 1;
  if (key.length === 1 && key.trim() !== "") {
    // Repeating a letter cycles through the labels that start with it.
    const letter = key.toLowerCase();
    for (let n = 1; n <= labels.length; n++) {
      const i = (active + n) % labels.length;
      if (labels[i].toLowerCase().startsWith(letter)) return i;
    }
    return active;
  }
  return null;
}

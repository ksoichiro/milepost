import { useEffect, useState } from "react";
import { api } from "../../api/client";

// One object URL per image for the page lifetime: a conversation shows the
// same image in the list and again in the dialog, and rows remount while the
// owner scrolls. A URL is never revoked while a row may still show it.
const urls = new Map<string, Promise<string>>();

function load(sessionId: string, id: string): Promise<string> {
  const cacheKey = `${sessionId}/${id}`;
  let pending = urls.get(cacheKey);
  if (pending === undefined) {
    // A plain <img src> cannot send the bearer token, so the bytes come
    // through the API client and are shown from a blob.
    pending = api
      .GET("/api/v1/agent-sessions/{sid}/images/{id}", {
        params: { path: { sid: sessionId, id } },
        parseAs: "blob",
      })
      .then(({ data }) => {
        // parseAs "blob" gives a Blob, but the generated type says string.
        if (!((data as unknown) instanceof Blob)) throw new Error("empty image");
        return URL.createObjectURL(data as unknown as Blob);
      });
    // A failure is not cached, so a later mount can try again.
    pending.catch(() => urls.delete(cacheKey));
    urls.set(cacheKey, pending);
  }
  return pending;
}

// Object URLs hold the bytes until the document goes away; release them
// explicitly when the page is hidden for good.
if (typeof window !== "undefined") {
  window.addEventListener("pagehide", (event) => {
    if (event.persisted) return;
    for (const pending of urls.values()) void pending.then((url) => URL.revokeObjectURL(url));
    urls.clear();
  });
}

type State = { image: string; url?: string; error?: boolean };

export function useAgentImage(
  sessionId: string,
  id: string,
  enabled = true,
): { url?: string; error?: boolean } {
  const image = `${sessionId}/${id}`;
  const [state, setState] = useState<State>({ image });
  useEffect(() => {
    if (!enabled) return;
    let live = true;
    load(sessionId, id).then(
      (url) => live && setState({ image, url }),
      () => live && setState({ image, error: true }),
    );
    return () => {
      live = false;
    };
  }, [sessionId, id, image, enabled]);
  // A state from another image must not leak into this one.
  return state.image === image ? { url: state.url, error: state.error } : {};
}

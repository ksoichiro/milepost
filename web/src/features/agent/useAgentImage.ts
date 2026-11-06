import { useEffect, useRef, useState } from "react";
import { api } from "../../api/client";

// One object URL per image for the page lifetime: a conversation shows the
// same image in the list and again in the dialog, and rows remount while the
// owner scrolls. A URL is never revoked while a row may still show it.
const urls = new Map<string, Promise<string>>();

function load(cacheKey: string, fetchBlob: () => Promise<unknown>): Promise<string> {
  let pending = urls.get(cacheKey);
  if (pending === undefined) {
    // A plain <img src> cannot send the bearer token, so the bytes come
    // through the API client and are shown from a blob.
    pending = fetchBlob().then((data) => {
      // parseAs "blob" gives a Blob, but the generated type says string.
      if (!(data instanceof Blob)) throw new Error("empty image");
      return URL.createObjectURL(data);
    });
    // A failure is not cached, so a later mount can try again.
    pending.catch(() => urls.delete(cacheKey));
    urls.set(cacheKey, pending);
  }
  return pending;
}

// Releases every cached object URL. Also lets tests start from an empty cache.
export function clearImageCache(): void {
  for (const pending of urls.values()) void pending.then((url) => URL.revokeObjectURL(url));
  urls.clear();
}

// Object URLs hold the bytes until the document goes away; release them
// explicitly when the page is hidden for good.
if (typeof window !== "undefined") {
  window.addEventListener("pagehide", (event) => {
    if (event.persisted) return;
    clearImageCache();
  });
}

type State = { image: string; url?: string; error?: boolean };

// Shared by agent and task images: `cacheKey` names the image for the page
// lifetime and `fetchBlob` resolves to the body fetched with parseAs "blob".
export function useCachedImage(
  cacheKey: string,
  fetchBlob: () => Promise<unknown>,
  enabled = true,
): { url?: string; error?: boolean } {
  const [state, setState] = useState<State>({ image: cacheKey });
  const fetchRef = useRef(fetchBlob);
  useEffect(() => {
    fetchRef.current = fetchBlob;
  });
  useEffect(() => {
    if (!enabled) return;
    let live = true;
    load(cacheKey, () => fetchRef.current()).then(
      (url) => live && setState({ image: cacheKey, url }),
      () => live && setState({ image: cacheKey, error: true }),
    );
    return () => {
      live = false;
    };
  }, [cacheKey, enabled]);
  // A state from another image must not leak into this one.
  return state.image === cacheKey ? { url: state.url, error: state.error } : {};
}

export function useAgentImage(
  sessionId: string,
  id: string,
  enabled = true,
): { url?: string; error?: boolean } {
  return useCachedImage(
    `${sessionId}/${id}`,
    async () =>
      (
        await api.GET("/api/v1/agent-sessions/{sid}/images/{id}", {
          params: { path: { sid: sessionId, id } },
          parseAs: "blob",
        })
      ).data,
    enabled,
  );
}

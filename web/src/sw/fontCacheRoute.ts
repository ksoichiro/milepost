// Runs inside the service worker: vite.config.ts hands these to Workbox as
// the urlPattern of the font caches, and Workbox serializes them into the
// worker as source. They must therefore not refer to anything outside
// themselves.

// Matching by request destination and origin, not by host, is what makes web
// font providers other than Google work: the owner can link any stylesheet in
// Preferences, and its host is unknown when the worker is built. Same-origin
// assets are already precached, so only cross-origin GETs are handled here.
export const cachedFontStylesheet = ({ url, request }: { url: URL; request: Request }): boolean =>
  request.method === "GET" &&
  request.destination === "style" &&
  url.origin !== self.location.origin;

export const cachedFontFile = ({ url, request }: { url: URL; request: Request }): boolean =>
  request.method === "GET" && request.destination === "font" && url.origin !== self.location.origin;

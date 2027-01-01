import { tanstackRouter } from "@tanstack/router-plugin/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";
import { VitePWA } from "vite-plugin-pwa";
import { cachedApiRequest } from "./src/sw/apiCacheRoute.ts";
import { apiFallbackPlugin } from "./src/sw/apiFallback.ts";
import { cachedFontFile, cachedFontStylesheet } from "./src/sw/fontCacheRoute.ts";

export default defineConfig({
  // Relative URLs: one dist works under any base path chosen at run time. The
  // server injects <base href> into index.html, which every relative URL
  // (assets, manifest, icons) then resolves against.
  base: "./",
  // The router plugin must run before the React plugin so that it can
  // generate the route tree and split route chunks first.
  plugins: [
    tanstackRouter({
      target: "react",
      // Off under Vitest: a split route component is a dynamic import that Vite
      // transforms on first use, inside the test's findBy wait. On a busy
      // machine that transform outlasts asyncUtilTimeout and the first render
      // never shows. Without splitting, the same modules load while the test
      // file is imported, before any wait starts.
      autoCodeSplitting: !process.env.VITEST,
      // Route tests sit next to the routes they cover.
      routeFileIgnorePattern: "\\.test\\.tsx?$",
    }),
    react(),
    VitePWA({
      registerType: "autoUpdate",
      // registration is explicit in src/pwa.ts so it can be gated
      injectRegister: false,
      devOptions: { enabled: false },
      manifest: {
        name: "milepost",
        short_name: "milepost",
        display: "standalone",
        start_url: ".",
        scope: ".",
        // Matches --bg in tokens.css (light theme).
        theme_color: "#ffffff",
        background_color: "#ffffff",
        // Dark OS values from the web manifest spec. Browsers that do not know
        // the member ignore it and keep the light values above.
        // Spread so the plugin's manifest type, which lacks the member, accepts it.
        ...{ color_scheme_dark: { theme_color: "#16181b", background_color: "#16181b" } },
        icons: [
          { src: "icons/icon-192.png", sizes: "192x192", type: "image/png" },
          { src: "icons/icon-512.png", sizes: "512x512", type: "image/png" },
          {
            src: "icons/maskable-512.png",
            sizes: "512x512",
            type: "image/png",
            purpose: "maskable",
          },
        ],
      },
      workbox: {
        // The worker is registered by hand (see src/pwa.ts), so nobody sends
        // the SKIP_WAITING message that workbox-window would. Without these
        // two flags a new worker sits in "waiting" until every tab closes and
        // deploys never reach an open app.
        skipWaiting: true,
        clientsClaim: true,
        // Push and notification-click handlers; a plain script in public/ so
        // it is copied as-is next to the generated worker.
        importScripts: ["push-sw.js"],
        // Relative to the worker, so it resolves to the precached
        // <base>/index.html. The denylist is unanchored because the base
        // prefix is unknown at build time.
        navigateFallback: "index.html",
        navigateFallbackDenylist: [/\/api\//, /\/mcp(\/|$)/, /\/oauth\//, /\/\.well-known\/oauth-/],
        // Reads stay available offline (last list renders); writes are never
        // cached and fail fast in the UI. Network-first, not
        // stale-while-revalidate: the refetch after a write must see fresh
        // data, and React Query never sees an SWR background update.
        runtimeCaching: [
          {
            // API reads, but not the agent event stream (Server-Sent Events,
            // a response that never ends), not agent images and not the
            // updater. See src/sw/apiCacheRoute.ts.
            urlPattern: cachedApiRequest,
            handler: "NetworkFirst",
            options: {
              cacheName: "milepost-api",
              networkTimeoutSeconds: 3,
              expiration: { maxEntries: 200, maxAgeSeconds: 604800 },
              // Marks cache fallbacks and reports late network answers;
              // see src/sw/apiFallback.ts.
              plugins: [apiFallbackPlugin],
            },
          },
          {
            // Stylesheets of web fonts linked in Preferences. They are small
            // and a day-old copy is fine, so stale-while-revalidate keeps
            // text styled offline. Only 200: an opaque or failed response
            // must not stick. See src/sw/fontCacheRoute.ts.
            urlPattern: cachedFontStylesheet,
            handler: "StaleWhileRevalidate",
            options: {
              cacheName: "milepost-font-css",
              cacheableResponse: { statuses: [200] },
              expiration: { maxEntries: 10 },
            },
          },
          {
            // Font files. A face never changes under its URL, so cache-first
            // is safe and avoids a network round trip on every load.
            urlPattern: cachedFontFile,
            handler: "CacheFirst",
            options: {
              cacheName: "milepost-font-files",
              cacheableResponse: { statuses: [200] },
              expiration: { maxEntries: 400, maxAgeSeconds: 31536000 },
            },
          },
        ],
      },
    }),
  ],
  build: {
    // The Go binary embeds internal/webui/dist, so the build goes straight
    // there. emptyOutDir also deletes the tracked .gitkeep; the build script
    // restores it.
    outDir: "../internal/webui/dist",
    emptyOutDir: true,
  },
  server: {
    host: "127.0.0.1",
    port: 5173,
    // The dev server only serves the UI; API and MCP calls go to a locally
    // running `milepost server run`, which keeps the browser on one origin.
    proxy: {
      "/api": "http://127.0.0.1:3832",
      "/mcp": "http://127.0.0.1:3832",
    },
  },
});

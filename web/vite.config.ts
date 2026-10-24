import { tanstackRouter } from "@tanstack/router-plugin/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";
import { VitePWA } from "vite-plugin-pwa";

export default defineConfig({
  // The router plugin must run before the React plugin so that it can
  // generate the route tree and split route chunks first.
  plugins: [
    tanstackRouter({
      target: "react",
      autoCodeSplitting: true,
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
        name: "fuda",
        short_name: "fuda",
        display: "standalone",
        start_url: "/",
        // Matches --bg in tokens.css (light theme).
        theme_color: "#ffffff",
        background_color: "#ffffff",
        icons: [
          { src: "/icons/icon-192.png", sizes: "192x192", type: "image/png" },
          { src: "/icons/icon-512.png", sizes: "512x512", type: "image/png" },
          {
            src: "/icons/maskable-512.png",
            sizes: "512x512",
            type: "image/png",
            purpose: "maskable",
          },
        ],
      },
      workbox: {
        navigateFallback: "/index.html",
        navigateFallbackDenylist: [/^\/api\//, /^\/mcp/],
        // Reads stay available offline (last list renders); writes are never
        // cached and fail fast in the UI. Network-first, not
        // stale-while-revalidate: the refetch after a write must see fresh
        // data, and React Query never sees an SWR background update.
        runtimeCaching: [
          {
            urlPattern: ({ url, request }) =>
              url.pathname.startsWith("/api/v1/") && request.method === "GET",
            handler: "NetworkFirst",
            options: {
              cacheName: "fuda-api",
              networkTimeoutSeconds: 3,
              expiration: { maxEntries: 200, maxAgeSeconds: 604800 },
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
    // running `fuda server run`, which keeps the browser on one origin.
    proxy: {
      "/api": "http://127.0.0.1:3832",
      "/mcp": "http://127.0.0.1:3832",
    },
  },
});

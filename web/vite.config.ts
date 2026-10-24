import { tanstackRouter } from "@tanstack/router-plugin/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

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

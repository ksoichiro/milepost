import { defineConfig, mergeConfig } from "vitest/config";
import viteConfig from "./vite.config.ts";

export default mergeConfig(
  viteConfig,
  defineConfig({
    test: {
      environment: "jsdom",
      globals: false,
      setupFiles: ["src/test/setup.ts"],
      include: ["src/**/*.test.{ts,tsx}"],
      // Room for several waits at the raised asyncUtilTimeout in src/test/setup.ts.
      testTimeout: 15_000,
      coverage: {
        provider: "v8",
        include: ["src/**/*.{ts,tsx}"],
        exclude: ["src/**/*.test.{ts,tsx}", "src/test/**", "src/**/*.d.ts", "src/routeTree.gen.ts"],
        reporter: ["text-summary", "html"],
        reportsDirectory: "coverage",
        // Floors, not targets: the measured value rounded down. Raise them when
        // coverage goes up so it cannot slip back (see "Coverage" in AGENTS.md).
        thresholds: {
          statements: 92,
          branches: 85,
          functions: 90,
          lines: 94,
        },
      },
    },
  }),
);

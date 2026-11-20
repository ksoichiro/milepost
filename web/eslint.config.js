import { defineConfig, globalIgnores } from "eslint/config";
import reactHooks from "eslint-plugin-react-hooks";
import { reactRefresh } from "eslint-plugin-react-refresh";
import tseslint from "typescript-eslint";

export default defineConfig(
  globalIgnores([
    "node_modules",
    "dist",
    "playwright-report",
    "test-results",
    "coverage",
    "src/routeTree.gen.ts",
  ]),
  {
    files: ["**/*.{ts,tsx}"],
    extends: [
      tseslint.configs.recommended,
      reactHooks.configs.flat.recommended,
      reactRefresh.configs.vite(),
    ],
  },
  {
    // Route files export only Route and keep their component local. With
    // autoCodeSplitting the router plugin moves that component into its own
    // module and owns its hot reload, so the rule's premise does not hold.
    files: ["src/routes/**/*.tsx"],
    rules: {
      "react-refresh/only-export-components": "off",
    },
  },
  {
    // toast is a plain function object over a module store; editing it needs
    // a full reload anyway, and it belongs beside the host that renders it.
    files: ["src/components/Toast.tsx"],
    rules: {
      "react-refresh/only-export-components": ["error", { allowExportNames: ["toast"] }],
    },
  },
);

import { fileURLToPath } from "node:url";
import { defineConfig } from "vitest/config";

// The aliases the app's own modules import with (vite.config.ts), so their tests resolve them as the app does.
export default defineConfig({
  resolve: {
    alias: {
      "#shared": fileURLToPath(new URL("./shared", import.meta.url)),
      "~": fileURLToPath(new URL("./resources/js", import.meta.url)),
    },
  },
  test: {
    coverage: {
      provider: "v8",
      // The modules unit tests can reach: Vue components and pages are checked in the browser instead.
      include: ["shared/**/*.ts", "resources/js/utils/**/*.ts", "scripts/**/*.ts", "i18n/**/*.ts"],
      exclude: ["**/*.test.ts", "**/*.types.ts"],
      reporter: ["text-summary", "html", "lcov"],
      reportsDirectory: "coverage",
      // A floor for the pure rules (plan generator, scaling, shopping list merging, diets and the rest of shared/):
      // they are fully unit tested, so a drop means new logic came without tests.
      thresholds: {
        "shared/**/*.ts": { statements: 95, branches: 90, functions: 95, lines: 95 },
      },
    },
  },
});

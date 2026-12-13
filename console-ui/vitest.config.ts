import { defineConfig, mergeConfig } from "vitest/config";
import viteConfig from "./vite.config.ts";

// Unit tests (npm test). They run in jsdom and never touch web/static.
export default mergeConfig(
  viteConfig,
  defineConfig({
    test: {
      environment: "jsdom",
      include: ["src/**/*.test.{ts,tsx}"],
      reporters: process.env.CI ? ["default", "junit"] : ["default"],
      outputFile: { junit: "reports/junit.xml" },
      coverage: {
        provider: "v8",
        include: ["src/**/*.{ts,tsx}"],
        exclude: ["src/**/*.test.{ts,tsx}", "src/main.tsx"],
        reporter: ["text-summary", "json-summary", "lcov"],
        reportsDirectory: "reports/coverage",
      },
    },
  }),
);

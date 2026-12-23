import { defineConfig } from "vitest/config";

export default defineConfig({
  test: {
    pool: "forks",
    minWorkers: 1,
    maxWorkers: 1,
    environment: "jsdom",
    exclude: ["scripts/**", "**/node_modules/**", "**/dist/**"],
    setupFiles: ["./src/test/setup.ts"],
  },
});

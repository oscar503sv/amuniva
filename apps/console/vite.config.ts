import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

export default defineConfig({
  plugins: [react()],
  envDir: false,
  build: { assetsInlineLimit: 0, manifest: true },
  test: { environment: "jsdom" },
});

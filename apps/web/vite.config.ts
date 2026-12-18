import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

export default defineConfig({
  plugins: [react()],
  // Evita data: URIs inline (por ejemplo fuentes de Fontsource) para que la CSP
  // pueda mantener font-src 'self' sin 'data:'.
  build: {
    assetsInlineLimit: 0,
  },
  // Vite does not need to load environment files for the same-origin proxy.
  envDir: false,
  server: {
    host: "localhost",
    port: 5173,
    strictPort: true,
    proxy: { "/api": "http://127.0.0.1:8080" },
  },
  test: {
    environment: "jsdom",
    css: true,
    setupFiles: ["./src/test-setup.ts"],
  },
});

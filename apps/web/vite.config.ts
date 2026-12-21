import { availableParallelism } from "node:os";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

export default defineConfig({
  plugins: [react()],
  // Evita data: URIs inline (por ejemplo fuentes de Fontsource) para que la CSP
  // pueda mantener font-src 'self' sin 'data:'.
  build: {
    assetsInlineLimit: 0,
    // Dialogs and dashboard widgets share feature styles across entry routes.
    cssCodeSplit: false,
    rolldownOptions: {
      output: {
        codeSplitting: {
          includeDependenciesRecursively: false,
          groups: [
            {
              name: "react",
              test: /node_modules[\\/](react|react-dom|scheduler)[\\/]/,
            },
            {
              name: "tanstack",
              test: /node_modules[\\/](@tanstack|use-sync-external-store)[\\/]/,
            },
          ],
        },
      },
    },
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
    // Bound contention while Vitest transforms lazy imports on first navigation.
    maxWorkers: Math.min(4, availableParallelism()),
    environment: "jsdom",
    css: true,
    setupFiles: ["./src/test-setup.ts"],
  },
});

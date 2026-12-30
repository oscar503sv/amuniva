import { availableParallelism } from "node:os";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

const apiOrigin = "http://127.0.0.1:8080";

export default defineConfig({
  plugins: [react()],
  // Evita data: URIs inline (por ejemplo fuentes de Fontsource) para que la CSP
  // pueda mantener font-src 'self' sin 'data:'.
  build: {
    assetsInlineLimit: 0,
    manifest: true,
    // Dialogs and dashboard widgets share feature styles across entry routes.
    cssCodeSplit: false,
    rolldownOptions: {
      // Public feature indexes contain exports only. Importing a shared helper
      // must not preload all dialogs re-exported from the same index.
      treeshake: {
        moduleSideEffects: [
          {
            test: /[\\/]src[\\/]features[\\/][^\\/]+[\\/]index\.ts$/,
            sideEffects: false,
          },
        ],
      },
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
            {
              name: "common",
              tags: ["$initial"],
              test: /[\\/]src[\\/]/,
            },
            {
              // Shared by several household routes, never needed by the dashboard.
              name: "household-expenses",
              test: /[\\/]features[\\/]shared-expenses[\\/]/,
              minShareCount: 2,
            },
            {
              // Profile and legal renewal share security controls outside the dashboard.
              name: "account-security",
              test: /[\\/]src[\\/](features[\\/]profile[\\/]|lib[\\/](queries|commands)[\\/]security\.)/,
              minShareCount: 2,
            },
            {
              name: "plus-notices",
              test: /[\\/]lib[\\/](queries[\\/]plus|catalogs[\\/]plus-notice)\.ts$/,
            },
            {
              // Keep the shared presentation off the dashboard and the notice path.
              name: "plus",
              test: /[\\/](lib[\\/]catalogs[\\/]plus\.ts|features[\\/]plus-summary\.tsx)$/,
            },
            {
              // Usage is shared by profile and household pages.
              name: "space-plan",
              test: /[\\/](features[\\/]space-plan\.tsx|lib[\\/]catalogs[\\/]plans\.ts)$/,
            },
            {
              // Event controls are shared by three lazy pages, never by the dashboard.
              name: "event-budgets",
              test: /[\\/]lib[\\/]((queries|commands|catalogs)[\\/]events|use-event-write|event-expenses)\./,
            },
            {
              // The overview only loads history when it has a recent activity card.
              name: "activity",
              test: /[\\/]features[\\/]activity[\\/](index\.ts|activity\.tsx)$/,
            },
            {
              // Coalesce small helpers shared by lazy screens, leaving entry dependencies in common.
              name: "finance-shared",
              test: /[\\/]src[\\/](features|lib)[\\/]/,
              minShareCount: 2,
              maxModuleSize: 10000,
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
    proxy: { "/api": apiOrigin, "/email": apiOrigin },
  },
  test: {
    // Bound contention while Vitest transforms lazy imports on first navigation.
    maxWorkers: Math.min(4, availableParallelism()),
    environment: "jsdom",
    css: true,
    setupFiles: ["./src/test-setup.ts"],
  },
});

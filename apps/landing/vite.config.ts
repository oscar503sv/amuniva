import { defineConfig } from "vite";
import { origin, pages, path, render } from "./src/page.tsx";

export default defineConfig({
  envDir: false,
  build: {
    assetsInlineLimit: 0,
    rolldownOptions: { input: "src/styles.css" },
  },
  plugins: [
    {
      name: "static-pages",
      generateBundle(_, bundle) {
        const css = Object.keys(bundle).find((name) => name.endsWith(".css"));
        if (!css) throw new Error("Missing landing styles");
        const urls = [];
        for (const lang of ["es", "en"] as const) {
          for (const page of pages) {
            const route = path(lang, page);
            const fileName = route.slice(1) + (page ? ".html" : "index.html");
            this.emitFile({
              type: "asset",
              fileName,
              source: render(lang, page, "/" + css),
            });
            if (page !== "404")
              urls.push("<url><loc>" + origin + route + "</loc></url>");
          }
        }
        this.emitFile({
          type: "asset",
          fileName: "robots.txt",
          source:
            "User-agent: *\nAllow: /\nSitemap: " + origin + "/sitemap.xml\n",
        });
        this.emitFile({
          type: "asset",
          fileName: "sitemap.xml",
          source:
            '<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n' +
            urls.join("\n") +
            "\n</urlset>\n",
        });
      },
    },
  ],
});

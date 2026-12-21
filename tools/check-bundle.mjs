import { readFileSync } from "node:fs";
import { gzipSync } from "node:zlib";

// Include every static dependency of the HTML entry and the matched lazy
// components. A shared chunk is fetched only once per cold navigation.
function check(route, entries, limit, app = "web") {
  const dist = new URL(`../apps/${app}/dist/`, import.meta.url);
  const manifest = JSON.parse(
    readFileSync(new URL(".vite/manifest.json", dist), "utf8"),
  );
  const visited = new Set();
  let bytes = 0;
  function visit(id) {
    const chunk = manifest[id];
    if (!chunk?.file.endsWith(".js")) throw new Error("Missing JS chunk " + id);
    if (visited.has(chunk.file)) return;
    visited.add(chunk.file);
    bytes += gzipSync(readFileSync(new URL(chunk.file, dist))).length;
    chunk.imports?.forEach(visit);
  }
  entries.forEach(visit);
  console.log(route, bytes, "gzip bytes, limit", limit);
  if (bytes > limit) process.exitCode = 1;
}
check("/login", ["index.html"], 165000);
check(
  "/app",
  ["index.html", "src/layout/app-shell.tsx", "src/features/dashboard.tsx"],
  198000,
);
check("console", ["index.html"], 125000, "console");
for (const route of ["login", "users", "support"]) {
  check(
    "console/" + route,
    ["index.html", `src/${route}.tsx`],
    125000,
    "console",
  );
}

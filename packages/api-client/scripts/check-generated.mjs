import { spawnSync } from "node:child_process";
import { existsSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const spec = resolve(root, "../../api/openapi.yaml");
const committedPath = resolve(root, "src/schema.d.ts");
const binName = process.platform === "win32" ? "openapi-typescript.cmd" : "openapi-typescript";
const bin = resolve(root, "node_modules/.bin", binName);
const tempDir = mkdtempSync(join(tmpdir(), "amuniva-api-client-"));
const generatedPath = join(tempDir, "schema.d.ts");

try {
  const result = spawnSync(bin, [spec, "-o", generatedPath], {
    cwd: root,
    encoding: "utf8",
  });
  if (result.status !== 0) {
    process.stderr.write(result.stderr || result.stdout || "openapi-typescript failed\n");
    process.exit(result.status ?? 1);
  }
  if (!existsSync(committedPath)) {
    process.stderr.write("src/schema.d.ts is missing; run `pnpm generate`.\n");
    process.exit(1);
  }
  const generated = readFileSync(generatedPath, "utf8");
  const committed = readFileSync(committedPath, "utf8");
  if (generated !== committed) {
    process.stderr.write(
      "src/schema.d.ts is stale relative to api/openapi.yaml; run `pnpm generate` and commit the result.\n",
    );
    process.exit(1);
  }
  process.stdout.write("src/schema.d.ts matches api/openapi.yaml\n");
} finally {
  rmSync(tempDir, { recursive: true, force: true });
}

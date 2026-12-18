import { spawnSync } from "node:child_process";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const spec = resolve(root, "../../api/openapi.yaml");
const config = resolve(root, "redocly.yaml");
const binName = process.platform === "win32" ? "redocly.cmd" : "redocly";
const bin = resolve(root, "node_modules/.bin", binName);

const result = spawnSync(
  bin,
  ["lint", spec, "--config", config, "--format=json", "--lint-config=error"],
  { cwd: root, encoding: "utf8" },
);

if (result.stderr) {
  process.stderr.write(result.stderr);
}
let report;
try {
  report = JSON.parse(result.stdout);
} catch {
  process.stderr.write(result.stdout || "redocly lint did not return JSON\n");
  process.exit(result.status ?? 1);
}

const { errors, warnings } = report.totals;
if (errors > 0 || warnings > 0) {
  process.stderr.write(`${JSON.stringify(report, null, 2)}\n`);
  process.stderr.write(`OpenAPI contract has ${errors} error(s) and ${warnings} warning(s).\n`);
  process.exit(1);
}
if (result.status !== 0) {
  process.exit(result.status ?? 1);
}
process.stdout.write("api/openapi.yaml is valid and lint-clean\n");

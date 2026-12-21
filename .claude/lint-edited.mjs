import { existsSync, readFileSync, realpathSync } from "node:fs";
import { resolve, relative, sep } from "node:path";

const root = realpathSync(new URL("../", import.meta.url));
const file = JSON.parse(readFileSync(0, "utf8")).tool_input?.file_path;
if (typeof file !== "string" || !/\.tsx?$/.test(file)) process.exit(0);
if (!existsSync(resolve(root, "node_modules/eslint"))) process.exit(0);

const target = resolve(root, file);
if (!existsSync(target)) process.exit(0);
const path = relative(root, realpathSync(target));
if (path.startsWith(".." + sep) || !/\.tsx?$/.test(path)) process.exit(0);

const { ESLint } = await import("eslint");
const eslint = new ESLint({ cwd: root, globInputPaths: false });
const results = await eslint.lintFiles([path]);
if (results.some((result) => result.errorCount)) {
  const formatter = await eslint.loadFormatter("stylish");
  console.error(formatter.format(results));
  process.exitCode = 2;
}

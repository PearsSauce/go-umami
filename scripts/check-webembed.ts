import { readdir, readFile } from "node:fs/promises";
import { join, relative } from "node:path";

async function files(root: string, path = root): Promise<string[]> {
  const entries = await readdir(path, { withFileTypes: true });
  const names = [];
  for (const entry of entries) {
    const full = join(path, entry.name);
    if (entry.isDirectory()) names.push(...await files(root, full));
    else if (entry.isFile() && entry.name !== ".gitkeep") names.push(relative(root, full));
    else if (!entry.isFile()) throw new Error(`Unexpected asset type: ${full}`);
  }
  return names.sort();
}

// 比对文件清单和原始字节，防止旧哈希文件或未跟踪的新增资源被漏检。
const embedded = "internal/platform/webembed/assets";
const actual = new Set([
  ...await files(embedded, join(embedded, "dist")),
  ...await files(embedded, join(embedded, "scripts")),
]);
const expected = new Map<string, string>([["scripts/script.js", "packages/tracker/dist/script.js"]]);
for (const file of await files("apps/web/dist")) expected.set(join("dist", file), join("apps/web/dist", file));
if (!expected.has("dist/index.html")) throw new Error("SPA entry is missing");
const differences: string[] = [];
for (const [name, source] of expected) {
  if (!actual.delete(name)) differences.push(`missing ${name}`);
  else if (!(await readFile(source)).equals(await readFile(join(embedded, name)))) differences.push(`changed ${name}`);
}
for (const name of actual) differences.push(`stale ${name}`);
if (differences.length) {
  console.error(differences.slice(0, 30).join("\n"));
  throw new Error(`${differences.length} web asset differences. Run make build-single-binary and include the generated files.`);
}
console.log(`webembed-check: ${expected.size} assets match`);

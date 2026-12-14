import { readdirSync, readFileSync } from "node:fs";
import { gzipSync } from "node:zlib";

// SPA 首屏主壳体积门禁：Entry Chunk <= 150 KB gz（规范 §10.2）。
const MAX_ENTRY_GZIP = 150 * 1024;
const assetsDir = new URL("../dist/assets/", import.meta.url);
const jsFiles = readdirSync(assetsDir).filter((f) => f.endsWith(".js"));

let entryFile = jsFiles.find((f) => f.startsWith("index-")) ?? jsFiles[0];
if (!entryFile) {
  console.error("SPA_BUNDLE_GATE_FAIL: no JS assets found in dist/assets");
  process.exit(1);
}

const raw = readFileSync(new URL(entryFile, assetsDir));
const gz = gzipSync(raw, { level: 9 }).byteLength;
console.log(`SPA entry ${entryFile}: raw=${(raw.byteLength / 1024).toFixed(1)} KB, gzip=${(gz / 1024).toFixed(1)} KB (limit=150.0 KB)`);
if (gz > MAX_ENTRY_GZIP) {
  console.error(`SPA_BUNDLE_GATE_FAIL: entry gzip ${(gz / 1024).toFixed(1)} KB exceeds 150 KB`);
  process.exit(1);
}

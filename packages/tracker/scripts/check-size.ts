import { readFileSync } from "node:fs";
import { gzipSync } from "node:zlib";

const MAX_GZIP_BYTES = 2252; // 2.2 KB 硬门禁（规范 §10.2）
const content = readFileSync(new URL("../dist/script.js", import.meta.url));
const text = content.toString("utf8");

if (/\bexport\s+/.test(text)) {
  console.error("TRACKER_GATE_FAIL: dist/script.js contains ESM export syntax");
  process.exit(1);
}

const gzBytes = gzipSync(content, { level: 9 }).byteLength;
console.log(`tracker script.js: raw=${content.byteLength} B, gzip=${gzBytes} B (limit=${MAX_GZIP_BYTES} B)`);
if (gzBytes > MAX_GZIP_BYTES) {
  console.error(`TRACKER_GATE_FAIL: gzip size ${gzBytes} B exceeds ${MAX_GZIP_BYTES} B`);
  process.exit(1);
}

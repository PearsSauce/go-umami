import { readFileSync } from "node:fs";
import { gzipSync } from "node:zlib";

const MAX_BOOTSTRAP_GZIP = 716; // 0.7 KB 硬门禁（规范 §10.2）
const MAX_HEATMAP_GZIP = 2560; // 2.5 KB 硬门禁

for (const [file, limit] of [
  ["recorder.js", MAX_BOOTSTRAP_GZIP],
  ["recorder-heatmap.js", MAX_HEATMAP_GZIP],
] as const) {
  const content = readFileSync(new URL(`../dist/${file}`, import.meta.url));
  const text = content.toString("utf8");
  if (/\bexport\s+/.test(text)) {
    console.error(`RECORDER_GATE_FAIL: dist/${file} contains ESM export syntax`);
    process.exit(1);
  }
  const gzBytes = gzipSync(content, { level: 9 }).byteLength;
  console.log(`recorder ${file}: raw=${content.byteLength} B, gzip=${gzBytes} B (limit=${limit} B)`);
  if (gzBytes > limit) {
    console.error(`RECORDER_GATE_FAIL: ${file} gzip size ${gzBytes} B exceeds ${limit} B`);
    process.exit(1);
  }
}

import { describe, expect, it } from "vitest";

import { buildCsvContent, escapeCsvCell } from "./csvExport";

describe("csvExport RFC 4180 serialization", () => {
  it("escapes commas, double quotes, and newlines properly", () => {
    expect(escapeCsvCell("plain")).toBe("plain");
    expect(escapeCsvCell(null)).toBe("");
    expect(escapeCsvCell(undefined)).toBe("");
    expect(escapeCsvCell("a,b")).toBe('"a,b"');
    expect(escapeCsvCell('say "hi"')).toBe('"say ""hi"""');
    expect(escapeCsvCell("line1\nline2")).toBe('"line1\nline2"');
  });

  it("prefixes UTF-8 BOM and joins rows with CRLF for Excel Chinese compatibility", () => {
    const csv = buildCsvContent(
      ["排名", "页面路径", "访客数"],
      [
        [1, "/pricing?a=1,2", 42],
        [2, '"/docs"', 18],
      ],
    );
    expect(csv.startsWith("\uFEFF")).toBe(true);
    expect(csv).toBe('\uFEFF排名,页面路径,访客数\r\n1,"/pricing?a=1,2",42\r\n2,"""/docs""",18');
  });
});

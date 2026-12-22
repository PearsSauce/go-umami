import { describe, expect, it } from "vitest";
import { formatCoverageNotice } from "./coverageNotice";

describe("formatCoverageNotice", () => {
  const stats = {
    detail_available_since: "2026-01-01T06:45:00Z",
    detail_coverage: "partial" as const,
    timezone: "UTC",
  };
  it("displays a mid-day cutoff in the viewer's time zone", () => {
    const notice = formatCoverageNotice(stats, "Asia/Kathmandu", false);
    expect(notice).toContain("2026-01-01 12:30:00（Asia/Kathmandu）");
    expect(notice).toContain("排行和地图");
  });
  it("does not promise complete filtered results or lifetime totals", () => {
    const notice = formatCoverageNotice({ ...stats, detail_coverage: "summary_only", history_gap: true }, "UTC", true);
    expect(notice).toContain("筛选结果");
    expect(notice).toContain("已无法恢复");
    expect(notice).toContain("已无访问明细");
  });
  it("keeps fully retained windows quiet and reports timezone fallback separately", () => {
    const full = { ...stats, detail_coverage: "full" as const };
    expect(formatCoverageNotice(full, "UTC", false)).toBe("");
    expect(formatCoverageNotice({ ...full, timezone_fallback: true }, "Asia/Kolkata", false)).toContain("主时区（UTC）");
  });
});

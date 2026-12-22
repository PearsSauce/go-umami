import { describe, expect, it } from "vitest";

import type { AttributionResponse } from "./apiClient";
import { attributionCsvRows, channelLabel, hasHistoryGap } from "./reportCoverage";

const result: AttributionResponse = {
  website_id: "demo", model: "first_touch", channel: "utm_source", goal_type: "path", goal_value: "/checkout",
  lookback_days: 30, coverage: "full", lookback_coverage: "history_gap",
  detail_available_since: "2026-11-01T00:00:00Z", total_conversions: 2, unknown_conversions: 1,
  items: [
    { channel: "(unknown)", source_status: "unknown", conversions: 1, share: 50 },
    { channel: "(direct)", source_status: "direct", conversions: 1, share: 50 },
  ],
};

describe("report history", () => {
  it("distinguishes direct visits and missing sources in CSV, including the cutoff", () => {
    expect(hasHistoryGap(result)).toBe(false);
    const rows = attributionCsvRows(result);
    expect(rows.map((row) => row[0])).toEqual(["来源未知", "直接访问"]);
    expect(rows[0].slice(3)).toEqual(["unknown", "历史数据不完整", result.detail_available_since]);
    expect(channelLabel({ ...result.items[0], source_status: "known" })).toBe("(unknown)");
  });

  it("excludes results with missing conversion history", () => {
    expect(attributionCsvRows({ ...result, coverage: "history_gap" })).toEqual([]);
  });
});

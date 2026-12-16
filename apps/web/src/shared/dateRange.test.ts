import { describe, expect, it } from "vitest";

import {
  buildDateWindow,
  buildPreviousDateWindow,
  computeTrendDelta,
  formatBytes,
  formatChartAxisLabel,
  formatDate,
  formatDateTime,
  formatDateWindowLabel,
  formatDurationSeconds,
  formatExactNumber,
  formatPercent,
  formatRelativeTime,
  formatShortDateTime,
  formatShortNumber,
  formatVitalValue,
  normalizeTimezone,
  zonedMidnightToUTC,
} from "./dateRange";

describe("dateRange & number formatting utilities", () => {
  it("resolves exact IANA zoned midnights including UTC+8, half-hour UTC+5:30 and US DST transitions", () => {
    // Asia/Shanghai (UTC+8)
    expect(new Date(zonedMidnightToUTC(2026, 12, 15, "Asia/Shanghai")).toISOString()).toBe("2026-12-14T16:00:00.000Z");

    // Asia/Kolkata (+05:30 半小时时区)
    expect(new Date(zonedMidnightToUTC(2026, 12, 15, "Asia/Kolkata")).toISOString()).toBe("2026-12-14T18:30:00.000Z");

    // America/New_York 夏令时春拨日（2026-03-08 仅 23 小时）
    const springStart = zonedMidnightToUTC(2026, 3, 8, "America/New_York");
    const springEnd = zonedMidnightToUTC(2026, 3, 9, "America/New_York");
    expect(new Date(springStart).toISOString()).toBe("2026-03-08T05:00:00.000Z");
    expect(new Date(springEnd).toISOString()).toBe("2026-03-09T04:00:00.000Z");
    expect((springEnd - springStart) / (3600 * 1000)).toBe(23);

    // America/New_York 夏令时秋拨日（2026-11-01 共 25 小时）
    const fallStart = zonedMidnightToUTC(2026, 11, 1, "America/New_York");
    const fallEnd = zonedMidnightToUTC(2026, 11, 2, "America/New_York");
    expect(new Date(fallStart).toISOString()).toBe("2026-11-01T04:00:00.000Z");
    expect(new Date(fallEnd).toISOString()).toBe("2026-11-02T05:00:00.000Z");
    expect((fallEnd - fallStart) / (3600 * 1000)).toBe(25);

    // 非法时区安全回退至 UTC
    expect(normalizeTimezone("Mars/Olympus")).toBe("UTC");
    expect(normalizeTimezone("")).toBe("UTC");
  });

  it("builds timezone-aligned windows for today, 24h, 7d, 30d, 90d, this_month and this_year", () => {
    // 2026-12-15 09:30:00 Asia/Shanghai == 2026-12-15T01:30:00Z
    const now = new Date("2026-12-15T01:30:00.000Z");

    const wToday = buildDateWindow("today", "Asia/Shanghai", now);
    expect(wToday).toEqual({
      startAt: "2026-12-14T16:00:00.000Z",
      endAt: "2026-12-15T16:00:00.000Z",
    });
    expect(formatDateWindowLabel("today", wToday.startAt, wToday.endAt, "Asia/Shanghai")).toBe("2026-12-15");

    // 同一时刻在 America/New_York 为 2026-12-14 20:30（前一日）
    const wTodayNY = buildDateWindow("today", "America/New_York", now);
    expect(wTodayNY).toEqual({
      startAt: "2026-12-14T05:00:00.000Z",
      endAt: "2026-12-15T05:00:00.000Z",
    });
    expect(formatDateWindowLabel("today", wTodayNY.startAt, wTodayNY.endAt, "America/New_York")).toBe("2026-12-14");

    const w7d = buildDateWindow("7d", "Asia/Shanghai", now);
    expect(w7d).toEqual({
      startAt: "2026-12-08T16:00:00.000Z",
      endAt: "2026-12-15T16:00:00.000Z",
    });
    expect(formatDateWindowLabel("7d", w7d.startAt, w7d.endAt, "Asia/Shanghai")).toBe("2026-12-09 – 2026-12-15");

    const wMonth = buildDateWindow("this_month", "Asia/Shanghai", now);
    expect(formatDateWindowLabel("this_month", wMonth.startAt, wMonth.endAt, "Asia/Shanghai")).toBe(
      "2026-12-01 – 2026-12-15",
    );

    const wYear = buildDateWindow("this_year", "Asia/Shanghai", now);
    expect(formatDateWindowLabel("this_year", wYear.startAt, wYear.endAt, "Asia/Shanghai")).toBe(
      "2026-01-01 – 2026-12-15",
    );

    const w24h = buildDateWindow("24h", "Asia/Shanghai", now);
    expect(w24h).toEqual({
      startAt: "2026-12-14T02:00:00.000Z",
      endAt: "2026-12-15T02:00:00.000Z",
    });
    expect(formatDateWindowLabel("24h", w24h.startAt, w24h.endAt, "Asia/Shanghai")).toBe("12-14 10:00 – 12-15 10:00");
  });

  it("formats dates, timestamps and relative times deterministically", () => {
    const iso = "2026-03-08T01:05:09.000Z";
    expect(formatDate(iso, "Asia/Shanghai")).toBe("2026-03-08");
    expect(formatDateTime(iso, "Asia/Shanghai")).toBe("2026-03-08 09:05:09");
    expect(formatShortDateTime(iso, "Asia/Shanghai")).toBe("03-08 09:05:09");
    expect(formatShortDateTime(iso, "Asia/Shanghai", false)).toBe("03-08 09:05");
    expect(formatDate("invalid-date", "UTC")).toBe("—");
    expect(formatDateTime(null, "UTC")).toBe("—");

    const base = new Date("2026-12-15T10:00:00.000Z").getTime();
    expect(formatRelativeTime("2026-12-15T09:59:55.000Z", base, "UTC")).toBe("刚刚");
    expect(formatRelativeTime("2026-12-15T09:59:20.000Z", base, "UTC")).toBe("40 秒前");
    expect(formatRelativeTime("2026-12-15T09:42:00.000Z", base, "UTC")).toBe("18 分钟前");
    expect(formatRelativeTime("2026-12-15T07:00:00.000Z", base, "UTC")).toBe("3 小时前");
    expect(formatRelativeTime("2026-12-13T10:00:00.000Z", base, "UTC")).toBe("2 天前");
    expect(formatRelativeTime("2026-12-01T10:00:00.000Z", base, "UTC")).toBe("2026-12-01");
  });

  it("formats numbers, percentages, durations, bytes, vitals and chart axis labels cleanly", () => {
    expect(formatExactNumber(0)).toBe("0");
    expect(formatExactNumber(1234567)).toBe("1,234,567");
    expect(formatExactNumber(Number.NaN)).toBe("0");

    expect(formatShortNumber(88)).toBe("88");
    expect(formatShortNumber(9999)).toBe("9,999");
    expect(formatShortNumber(10_000)).toBe("10k");
    expect(formatShortNumber(12_540)).toBe("12.5k");
    expect(formatShortNumber(999_960)).toBe("1M");
    expect(formatShortNumber(1_250_000)).toBe("1.3M");
    expect(formatShortNumber(1_500_000_000)).toBe("1.5B");
    expect(formatShortNumber(-15_000)).toBe("-15k");

    expect(formatPercent(42.6)).toBe("43%");
    expect(formatPercent(42.56, 1)).toBe("42.6%");
    expect(formatPercent(100.0, 1)).toBe("100%");
    expect(formatPercent(120)).toBe("100%");
    expect(formatPercent(-5)).toBe("0%");

    expect(formatDurationSeconds(0)).toBe("0s");
    expect(formatDurationSeconds(45)).toBe("45s");
    expect(formatDurationSeconds(180)).toBe("3m");
    expect(formatDurationSeconds(192)).toBe("3m 12s");
    expect(formatDurationSeconds(7200)).toBe("2h");
    expect(formatDurationSeconds(8100)).toBe("2h 15m");
    expect(formatDurationSeconds(90_000)).toBe("1d 1h");

    expect(formatBytes(0)).toBe("0 B");
    expect(formatBytes(512)).toBe("512 B");
    expect(formatBytes(1536)).toBe("1.5 KB");
    expect(formatBytes(2 * 1024 * 1024)).toBe("2 MB");

    expect(formatVitalValue("CLS", 0.04)).toBe("0.040");
    expect(formatVitalValue("LCP", 1850)).toBe("1,850 ms");
    expect(formatVitalValue("INP", undefined)).toBe("—");

    expect(formatChartAxisLabel("2026-12-14")).toBe("12-14");
    expect(formatChartAxisLabel("2026-12-14T14:00:00Z")).toBe("14:00");
    expect(formatChartAxisLabel("2026-06")).toBe("2026-06");

    const wAll = buildDateWindow("all_time", "Asia/Shanghai", new Date("2026-12-15T01:30:00.000Z"));
    expect(wAll).toEqual({
      startAt: "1970-01-01T00:00:00.000Z",
      endAt: "2026-12-15T16:00:00.000Z",
    });
    expect(formatDateWindowLabel("all_time", wAll.startAt, wAll.endAt, "Asia/Shanghai", "2025-11-16")).toBe(
      "2025-11-16 – 2026-12-15",
    );
    expect(formatDateWindowLabel("all_time", wAll.startAt, wAll.endAt, "Asia/Shanghai")).toBe("开站至今 – 2026-12-15");
  });

  it("supports custom date ranges, equal-span previous period windows, and trend deltas", () => {
    const win = buildDateWindow("custom", "Asia/Shanghai", new Date("2026-12-15T10:00:00Z"), {
      startDate: "2026-12-01",
      endDate: "2026-12-07",
    });
    expect(win.startAt).toBe("2026-11-30T16:00:00.000Z");
    expect(win.endAt).toBe("2026-12-07T16:00:00.000Z");

    const prev = buildPreviousDateWindow(win.startAt, win.endAt);
    expect(prev.startAt).toBe("2026-11-23T16:00:00.000Z");
    expect(prev.endAt).toBe("2026-11-30T16:00:00.000Z");

    expect(computeTrendDelta(120, 100)).toEqual({ pct: 20, direction: "up", label: "+20%" });
    expect(computeTrendDelta(80, 100)).toEqual({ pct: -20, direction: "down", label: "-20%" });
    // 跳出率下降视为正向改善
    expect(computeTrendDelta(40, 50, true)).toEqual({ pct: -20, direction: "up", label: "-20%" });
    expect(computeTrendDelta(60, 50, true)).toEqual({ pct: 20, direction: "down", label: "+20%" });
    expect(computeTrendDelta(0, 0)).toEqual({ pct: 0, direction: "neutral", label: "0%" });
  });
});

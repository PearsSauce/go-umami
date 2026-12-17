import { describe, expect, it } from "vitest";

import {
  parseAnalyticsSearch,
  resolveEffectiveTimezone,
  serializeAnalyticsSearch,
} from "./useAnalyticsContext";

describe("useAnalyticsContext", () => {
  it("resolves effective timezone without hardcoded short-circuiting", () => {
    // 1. 服务端 default_timezone 生效（不再被硬编码 Asia/Shanghai 短路）
    expect(
      resolveEffectiveTimezone({
        urlTimezone: null,
        userTimezone: null,
        siteTimezone: undefined,
        systemDefaultTimezone: "America/New_York",
        browserTimezone: "Asia/Shanghai",
      }),
    ).toBe("America/New_York");

    // 2. 当前站点主报表时区优先于服务端默认时区
    expect(
      resolveEffectiveTimezone({
        urlTimezone: null,
        userTimezone: null,
        siteTimezone: "Europe/London",
        systemDefaultTimezone: "America/New_York",
        browserTimezone: "Asia/Shanghai",
      }),
    ).toBe("Europe/London");

    // 3. URL ?tz= 优先于站点主时区与系统默认
    expect(
      resolveEffectiveTimezone({
        urlTimezone: "Asia/Tokyo",
        userTimezone: null,
        siteTimezone: "Europe/London",
        systemDefaultTimezone: "America/New_York",
        browserTimezone: "Asia/Shanghai",
      }),
    ).toBe("Asia/Tokyo");

    // 4. 用户本次手动切换优先级最高
    expect(
      resolveEffectiveTimezone({
        urlTimezone: "Asia/Tokyo",
        userTimezone: "UTC",
        siteTimezone: "Europe/London",
        systemDefaultTimezone: "America/New_York",
        browserTimezone: "Asia/Shanghai",
      }),
    ).toBe("UTC");

    // 5. 全部缺省或非法时回落至浏览器时区或 UTC
    expect(
      resolveEffectiveTimezone({
        urlTimezone: null,
        userTimezone: null,
        siteTimezone: "Invalid/Zone",
        systemDefaultTimezone: "",
        browserTimezone: "Invalid/Browser",
      }),
    ).toBe("UTC");
  });

  it("parses valid and invalid URL search parameters safely", () => {
    expect(parseAnalyticsSearch("?range=30d&tz=America%2FNew_York")).toEqual({
      datePreset: "30d",
      customDateRange: null,
      urlTimezone: "America/New_York",
      hasExplicitRange: true,
    });

    expect(parseAnalyticsSearch("?range=custom&start=2026-11-01&end=2026-11-15&tz=UTC")).toEqual({
      datePreset: "custom",
      customDateRange: { startDate: "2026-11-01", endDate: "2026-11-15" },
      urlTimezone: "UTC",
      hasExplicitRange: true,
    });

    // 非法 range / 反转自定义区间 / 非法时区安全回落默认值
    expect(parseAnalyticsSearch("?range=custom&start=2026-12-20&end=2026-12-01&tz=Not/AZone")).toEqual({
      datePreset: "7d",
      customDateRange: null,
      urlTimezone: null,
      hasExplicitRange: false,
    });
  });

  it("serializes analytics search while preserving unrelated query parameters", () => {
    const out = serializeAnalyticsSearch("?foo=bar&start=2026-01-01", {
      datePreset: "30d",
      customDateRange: null,
      timezone: "Europe/London",
      hasExplicitRange: true,
      hasExplicitTimezone: true,
    });
    expect(out).toBe("?foo=bar&range=30d&tz=Europe%2FLondon");

    const customOut = serializeAnalyticsSearch("", {
      datePreset: "custom",
      customDateRange: { startDate: "2026-10-01", endDate: "2026-10-31" },
      timezone: "UTC",
      hasExplicitRange: true,
      hasExplicitTimezone: false,
    });
    expect(customOut).toBe("?range=custom&start=2026-10-01&end=2026-10-31");
  });
});

import { describe, expect, it } from "vitest";

import {
  CHINA_PROVINCES,
  formatRegionDisplayName,
  formatRegionShortName,
  lookupChinaProvinceName,
  normalizeChinaProvinceName,
} from "./chinaRegions";

describe("chinaRegions", () => {
  it("maps all 34 ISO 3166-2 CN-* alpha and numeric codes to canonical province short names", () => {
    expect(CHINA_PROVINCES).toHaveLength(34);
    for (const p of CHINA_PROVINCES) {
      expect(lookupChinaProvinceName(p.isoCode, "CN")).toBe(p.shortName);
      expect(lookupChinaProvinceName(p.isoCode.toLowerCase())).toBe(p.shortName);
      expect(lookupChinaProvinceName(`CN-${p.numericCode}`)).toBe(p.shortName);
    }
    expect(lookupChinaProvinceName("CN-SN")).toBe("陕西");
    expect(lookupChinaProvinceName("CN-SX")).toBe("山西");
    expect(lookupChinaProvinceName("CN-HA")).toBe("河南");
    expect(lookupChinaProvinceName("CN-HB")).toBe("湖北");
    expect(lookupChinaProvinceName("CN-HN")).toBe("湖南");
    expect(lookupChinaProvinceName("CN-HI")).toBe("海南");
    expect(lookupChinaProvinceName("CN-NM")).toBe("内蒙古");
    expect(lookupChinaProvinceName("CN-XZ")).toBe("西藏");
  });

  it("maps Taiwan, Hong Kong, Macao subdivisions and English/Chinese province names", () => {
    expect(lookupChinaProvinceName("TW-TPE", "TW")).toBe("台湾");
    expect(lookupChinaProvinceName("TW-TXG")).toBe("台湾");
    expect(lookupChinaProvinceName("HK-NKT", "HK")).toBe("香港");
    expect(lookupChinaProvinceName("MO-01", "MO")).toBe("澳门");
    expect(lookupChinaProvinceName("Guangdong Province")).toBe("广东");
    expect(lookupChinaProvinceName("Inner Mongolia")).toBe("内蒙古");
    expect(lookupChinaProvinceName("广东省")).toBe("广东");
    expect(lookupChinaProvinceName("北京市")).toBe("北京");
    expect(lookupChinaProvinceName("广西壮族自治区")).toBe("广西");
    expect(lookupChinaProvinceName("California", "US")).toBeNull();
    expect(lookupChinaProvinceName("US-CA", "US")).toBeNull();
  });

  it("formats region display names cleanly for migrated ISO codes and native Chinese names", () => {
    expect(formatRegionDisplayName("CN-GD", "CN")).toBe("广东 (CN-GD)");
    expect(formatRegionDisplayName("CN-BJ")).toBe("北京 (CN-BJ)");
    expect(formatRegionDisplayName("TW-TPE", "TW")).toBe("台湾 (TW-TPE)");
    expect(formatRegionDisplayName("HK-NKT", "HK")).toBe("香港 (HK-NKT)");
    expect(formatRegionDisplayName("广东", "CN")).toBe("广东");
    expect(formatRegionDisplayName("California", "US")).toBe("California");
    expect(formatRegionShortName("CN-GD", "CN")).toBe("广东");
    expect(formatRegionShortName("California", "US")).toBe("California");
    expect(normalizeChinaProvinceName("CN-ZJ", "CN")).toBe("浙江");
  });
});

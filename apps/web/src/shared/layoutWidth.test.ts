import { describe, expect, it } from "vitest";

import {
  FORM_READING_MAX_WIDTH_CLASS,
  LAYOUT_CONTAINER_CLASS,
  resolveLayoutWidthTier,
} from "./layoutWidth";

describe("resolveLayoutWidthTier", () => {
  it("将高密度分析页、自定义看板与站点设置外层映射为工作台档（1440px）", () => {
    expect(resolveLayoutWidthTier({ section: "boards" })).toBe("workbench");
    for (const tab of ["overview", "realtime", "sessions", "events", "reports", "experience", "settings"] as const) {
      expect(resolveLayoutWidthTier({ section: "websites", websiteId: "site-1", websiteTab: tab })).toBe("workbench");
    }
    expect(LAYOUT_CONTAINER_CLASS.workbench).toBe("max-w-[1440px]");
  });

  it("将管理列表页、分段标注与全局设置外层映射为标准档（1280px）", () => {
    for (const section of ["websites", "links", "pixels", "teams", "users", "settings"] as const) {
      expect(resolveLayoutWidthTier({ section })).toBe("standard");
    }
    expect(resolveLayoutWidthTier({ section: "websites", websiteId: "site-1", websiteTab: "segments" })).toBe("standard");
    expect(LAYOUT_CONTAINER_CLASS.standard).toBe("max-w-[1280px]");
    expect(FORM_READING_MAX_WIDTH_CLASS).toBe("max-w-[960px]");
  });
});

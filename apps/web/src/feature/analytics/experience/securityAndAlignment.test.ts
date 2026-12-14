import { describe, expect, it } from "vitest";

import { evaluateScenarioAlignment, HEATMAP_SCENARIOS, sanitizeHeatmapHtml } from "./heatmapEngine";
import { buildSyntheticReplayWithXSS, sanitizeReplayEvents } from "./replaySanitizer";

describe("Phase 0 Frontend Security & Alignment Gates", () => {
  it("strips all 6 Replay XSS vectors from full snapshot and incremental mutations", () => {
    const raw = buildSyntheticReplayWithXSS();
    const { events, stats } = sanitizeReplayEvents(raw);
    const serialized = JSON.stringify(events);

    expect(stats.strippedNodes).toBeGreaterThanOrEqual(2);
    expect(stats.strippedAttributes).toBeGreaterThanOrEqual(5);
    expect(stats.blockedURIs).toBeGreaterThanOrEqual(1);
    expect(serialized).not.toContain("__xss_replay");
    expect(serialized).not.toContain("javascript:");
    expect(serialized).not.toContain("onerror");
    expect(serialized).not.toContain("onload");
    expect(serialized).not.toContain("srcdoc");
  });

  it("sanitizes Heatmap HTML and injects script-src none CSP", () => {
    const { html, strippedCount } = sanitizeHeatmapHtml(HEATMAP_SCENARIOS[0].rawHtml);
    expect(strippedCount).toBeGreaterThanOrEqual(2);
    expect(html).toContain("script-src 'none'");
    expect(html).not.toContain("__xss_heatmap");
    expect(html).not.toContain("<script");
  });

  it("passes Heatmap dual-strategy coordinate gates across all 3 canonical pages", () => {
    for (const scenario of HEATMAP_SCENARIOS) {
      const report = evaluateScenarioAlignment(scenario);
      expect(report.ctaGatePass, `${scenario.id} CTA error ${report.ctaErrorDualPx}px`).toBe(true);
      expect(report.tailGatePass, `${scenario.id} tail drift ${report.tailDriftDualPct}%`).toBe(true);
      expect(report.ctaErrorDualPx).toBeLessThanOrEqual(12);
      expect(report.tailDriftDualPct).toBeLessThanOrEqual(2.0);
    }

    // 验证 WebFont 回退场景下，双策略显著优于纯绝对像素（纯像素 28px 失败，双策略 <= 12px 通过）。
    const webfontReport = evaluateScenarioAlignment(HEATMAP_SCENARIOS[1]);
    expect(webfontReport.ctaErrorNaivePx).toBeGreaterThan(12);
    expect(webfontReport.ctaErrorDualPx).toBeLessThanOrEqual(12);

    // 验证 3,600px 长页下，双策略尾部漂移 <= 2%，而纯比例坐标 > 2%。
    const longReport = evaluateScenarioAlignment(HEATMAP_SCENARIOS[2]);
    expect(longReport.tailDriftNaivePct).toBeGreaterThan(2.0);
    expect(longReport.tailDriftDualPct).toBeLessThanOrEqual(2.0);
  });
});

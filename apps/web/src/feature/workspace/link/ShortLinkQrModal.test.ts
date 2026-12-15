import { describe, expect, it } from "vitest";

import { buildQrVectorModel } from "./ShortLinkQrModal";

describe("ShortLinkQrModal vector QR matrix builder", () => {
  it("returns null for blank URLs", () => {
    expect(buildQrVectorModel("")).toBeNull();
    expect(buildQrVectorModel("   ")).toBeNull();
  });

  it("generates deterministic square QR matrix and SVG path for short links", () => {
    const url = "https://analytics.example.com/q/spring2026";
    const modelM = buildQrVectorModel(url, "M");
    const modelH = buildQrVectorModel(url, "H");

    expect(modelM).not.toBeNull();
    expect(modelH).not.toBeNull();
    expect(modelM!.size).toBeGreaterThanOrEqual(25);
    expect(modelM!.data.length).toBe(modelM!.size);
    expect(modelM!.data[0].length).toBe(modelM!.size);
    expect(modelM!.path).toMatch(/^M\d+,\d+h1v1h-1z/);

    // 高容错 H 需要更多纠错码字，矩阵边长不小于 M 级。
    expect(modelH!.size).toBeGreaterThanOrEqual(modelM!.size);
    expect(modelH!.path.length).toBeGreaterThan(0);

    // 静默白边（border=2）保证四个角外圈全为 false。
    expect(modelM!.data[0][0]).toBe(false);
    expect(modelM!.data[0][modelM!.size - 1]).toBe(false);
    expect(modelM!.data[modelM!.size - 1][0]).toBe(false);
  });
});

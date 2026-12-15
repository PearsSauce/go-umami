import { describe, expect, it } from "vitest";

import {
  FLIGHT_ARC_CURVATURE,
  type FlightNodeInput,
  buildVisitorFlightArcs,
  computeGlobeCenter,
  haversineKm,
  sampleFlightArcPoint,
} from "./flightPaths";

const BEIJING: FlightNodeInput = {
  key: "CN-北京-北京",
  name: "北京",
  region: "北京",
  country: "CN",
  countryNumericId: "156",
  lng: 116.41,
  lat: 39.9,
  visitors: 3,
  sharePct: 21.4,
};

const MOUNTAIN_VIEW: FlightNodeInput = {
  key: "US-California-Mountain View",
  name: "Mountain View",
  region: "California",
  country: "US",
  countryNumericId: "840",
  lng: -122.08,
  lat: 37.39,
  visitors: 2,
  sharePct: 14.3,
};

const BRISBANE: FlightNodeInput = {
  key: "AU-Queensland-Brisbane",
  name: "Brisbane",
  region: "Queensland",
  country: "AU",
  countryNumericId: "036",
  lng: 153.03,
  lat: -27.47,
  visitors: 1,
  sharePct: 7.1,
};

describe("flightPaths geometry helpers", () => {
  it("computes accurate great-circle distance across Pacific", () => {
    const dist = haversineKm([MOUNTAIN_VIEW.lng, MOUNTAIN_VIEW.lat], [BEIJING.lng, BEIJING.lat]);
    expect(dist).toBeGreaterThan(9400);
    expect(dist).toBeLessThan(9700);
  });

  it("unwraps trans-Pacific longitude along shortest path and bows northward", () => {
    const arcs = buildVisitorFlightArcs([BEIJING, MOUNTAIN_VIEW, BRISBANE], BEIJING);
    expect(arcs).toHaveLength(2);

    const usArc = arcs.find((a) => a.originName === "Mountain View");
    expect(usArc).toBeDefined();
    expect(usArc!.from[0]).toBeCloseTo(116.41, 2);
    expect(usArc!.to[0]).toBeCloseTo(237.92, 2);
    expect(usArc!.to[0] - usArc!.from[0]).toBeLessThan(180);
    expect(usArc!.reversedForCurve).toBe(true);

    // 采样起点应准确落在 Mountain View，终点应落在北京，中点跨过北太平洋且向北拱起。
    const startPt = sampleFlightArcPoint(usArc!, 0, FLIGHT_ARC_CURVATURE);
    const midPt = sampleFlightArcPoint(usArc!, 0.5, FLIGHT_ARC_CURVATURE);
    const endPt = sampleFlightArcPoint(usArc!, 1, FLIGHT_ARC_CURVATURE);

    expect(startPt[0]).toBeCloseTo(MOUNTAIN_VIEW.lng, 2);
    expect(startPt[1]).toBeCloseTo(MOUNTAIN_VIEW.lat, 2);
    expect(endPt[0]).toBeCloseTo(BEIJING.lng, 2);
    expect(endPt[1]).toBeCloseTo(BEIJING.lat, 2);
    expect(midPt[1]).toBeGreaterThan(45);
    expect(midPt[1]).toBeLessThan(80);
    expect(Math.abs(midPt[0])).toBeGreaterThan(150);
  });

  it("computes spherical weighted circular mean center across Pacific", () => {
    const center = computeGlobeCenter([BEIJING, MOUNTAIN_VIEW, BRISBANE]);
    // 北京(116°E)、布里斯班(153°E)与加州(-122°W)的球面加权中心应落在西太平洋东亚侧，同时框住三地。
    expect(center[0]).toBeGreaterThan(125);
    expect(center[0]).toBeLessThan(175);
    expect(center[1]).toBeGreaterThan(-10);
    expect(center[1]).toBeLessThan(30);
  });
});

import type { MapArcDatum } from "@heroui-pro/react/map";

export interface FlightNodeInput {
  key: string;
  name: string;
  region: string;
  country: string;
  countryNumericId: string;
  lng: number;
  lat: number;
  visitors: number;
  sharePct: number;
}

export interface VisitorFlightArc extends MapArcDatum {
  id: string;
  from: [number, number];
  to: [number, number];
  originKey: string;
  originName: string;
  originRegion: string;
  originCountry: string;
  originCountryNumericId: string;
  hubKey: string;
  hubName: string;
  visitors: number;
  sharePct: number;
  ratio: number;
  distanceKm: number;
  reversedForCurve: boolean;
}

export const FLIGHT_ARC_CURVATURE = 0.16;

// 计算地球表面两经纬度点之间的大圆球面距离（单位：千米）。
export function haversineKm(a: [number, number], b: [number, number]): number {
  const toRad = (deg: number) => (deg * Math.PI) / 180;
  const dLat = toRad(b[1] - a[1]);
  const dLng = toRad(b[0] - a[0]);
  const lat1 = toRad(a[1]);
  const lat2 = toRad(b[1]);
  const h =
    Math.sin(dLat / 2) ** 2 + Math.cos(lat1) * Math.cos(lat2) * Math.sin(dLng / 2) ** 2;
  return Math.round(2 * 6371 * Math.asin(Math.min(1, Math.sqrt(h))));
}

export function wrapLongitude(lng: number): number {
  return ((((lng + 180) % 360) + 360) % 360) - 180;
}

// 按访客量加权计算球面圆均值中心，确保 3D 地球初始视角同时尽量覆盖跨洋主要访客节点。
export function computeGlobeCenter(
  nodes: Pick<FlightNodeInput, "lng" | "lat" | "visitors">[],
  fallback: [number, number] = [105, 22],
): [number, number] {
  if (nodes.length === 0) return fallback;
  let sumSin = 0;
  let sumCos = 0;
  let sumLat = 0;
  let sumWeight = 0;

  for (const n of nodes) {
    const w = Math.max(1, Math.sqrt(n.visitors));
    const rad = (n.lng * Math.PI) / 180;
    sumSin += Math.sin(rad) * w;
    sumCos += Math.cos(rad) * w;
    sumLat += n.lat * w;
    sumWeight += w;
  }

  if (sumWeight === 0 || (Math.abs(sumSin) < 1e-6 && Math.abs(sumCos) < 1e-6)) {
    return fallback;
  }
  const lng = (Math.atan2(sumSin, sumCos) * 180) / Math.PI;
  const lat = Math.max(-28, Math.min(30, (sumLat / sumWeight) * 0.72));
  return [wrapLongitude(lng), lat];
}

// 依据真实访客节点构造发往主流量汇聚中心的飞线集合：
// 跨 ±180° 国际日期变更线时展开经度走太平洋最短航路，并按西向东排列端点使北半球航线自然向高纬拱起。
export function buildVisitorFlightArcs(
  nodes: FlightNodeInput[],
  hub: FlightNodeInput | null,
  maxArcs = 32,
): VisitorFlightArc[] {
  if (!hub || nodes.length < 2) return [];

  const candidates = nodes
    .filter((n) => n.key !== hub.key && n.visitors > 0)
    .filter((n) => Math.hypot(n.lng - hub.lng, n.lat - hub.lat) >= 0.08)
    .sort((a, b) => b.visitors - a.visitors)
    .slice(0, maxArcs);

  if (candidates.length === 0) return [];
  const maxVisitors = Math.max(1, ...candidates.map((c) => c.visitors));

  return candidates.map((origin) => {
    let oLng = origin.lng;
    let hLng = hub.lng;
    const rawDelta = hLng - oLng;
    if (rawDelta > 180) {
      oLng += 360;
    } else if (rawDelta < -180) {
      hLng += 360;
    }

    const originPt: [number, number] = [oLng, origin.lat];
    const hubPt: [number, number] = [hLng, hub.lat];
    const reversedForCurve = oLng > hLng;

    return {
      id: `flight-${origin.key}-to-${hub.key}`,
      from: reversedForCurve ? hubPt : originPt,
      to: reversedForCurve ? originPt : hubPt,
      originKey: origin.key,
      originName: origin.name,
      originRegion: origin.region,
      originCountry: origin.country,
      originCountryNumericId: origin.countryNumericId,
      hubKey: hub.key,
      hubName: hub.name,
      visitors: origin.visitors,
      sharePct: origin.sharePct,
      ratio: origin.visitors / maxVisitors,
      distanceKm: haversineKm([origin.lng, origin.lat], [hub.lng, hub.lat]),
      reversedForCurve,
    };
  });
}

// 与 @heroui-pro/react/map 的 MapArc 二次贝塞尔曲线保持完全一致的采样公式，
// 按真实业务方向（访客来源 -> 汇聚中心）返回流光粒子当前的标准化经纬度坐标。
export function sampleFlightArcPoint(
  arc: Pick<VisitorFlightArc, "from" | "to" | "reversedForCurve">,
  progress: number,
  curvature = FLIGHT_ARC_CURVATURE,
): [number, number] {
  const clampedProgress = Math.max(0, Math.min(1, progress));
  const t = arc.reversedForCurve ? 1 - clampedProgress : clampedProgress;
  const [n, a] = arc.from;
  const [i, l] = arc.to;
  const s = i - n;
  const c = l - a;
  const u = Math.hypot(s, c);

  if (u === 0 || curvature === 0) {
    const x = n + s * t;
    const y = a + c * t;
    return [wrapLongitude(x), Math.max(-85, Math.min(85, y))];
  }

  const d = u * curvature;
  const ctrlX = (n + i) / 2 + (-c / u) * d;
  const ctrlY = (a + l) / 2 + (s / u) * d;
  const inv = 1 - t;
  const x = inv * inv * n + 2 * inv * t * ctrlX + t * t * i;
  const y = inv * inv * a + 2 * inv * t * ctrlY + t * t * l;
  return [wrapLongitude(x), Math.max(-85, Math.min(85, y))];
}

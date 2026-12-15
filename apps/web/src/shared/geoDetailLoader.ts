import type { Feature, FeatureCollection, Geometry, LineString, MultiLineString, Point } from "geojson";
import { feature as topoToGeo, mesh as topoToMesh } from "topojson-client";
import type { GeometryCollection, Topology } from "topojson-specification";

export interface Admin1RegionProps {
  id: string;
  /** 中文或标准全称（例如“广东省”“加利福尼亚州”）。 */
  name: string;
  /** 英文名称（用于非中文国家辅助展示）。 */
  nameEn: string;
  /** 地图标签简称（例如“广东”“CA”）。 */
  shortName: string;
  /** 省会/首府名称（若具备）。 */
  capital: string;
  lng: number;
  lat: number;
  /** 0..3 分层底色索引，用于区分相邻省/州。 */
  tone: number;
}

export interface Admin1Bundle {
  isoCode: string;
  regions: FeatureCollection<Geometry, Admin1RegionProps>;
  internalBorders: Feature<MultiLineString>;
  outerBorder: Feature<MultiLineString>;
  extraLines: FeatureCollection<Geometry>;
  regionCount: number;
}

export interface CityPoint {
  lng: number;
  lat: number;
  nameZh: string;
  nameEn: string;
  isCapital: boolean;
}

export interface CountryHydrology {
  rivers: FeatureCollection<Geometry, { cid: string; n: string }>;
  lakes: FeatureCollection<Geometry, { cid: string; n: string }>;
}

interface RawAdmin1Props {
  id?: string;
  n?: string;
  e?: string;
  s?: string;
  c?: string;
  x?: number;
  y?: number;
  t?: number;
}

type RawAdmin1Topology = Topology<{
  regions: GeometryCollection<RawAdmin1Props>;
  lines?: GeometryCollection<Record<string, unknown>>;
}>;

type RawHydroTopology = Topology<{
  rivers: GeometryCollection<{ cid: string; n: string }>;
  lakes: GeometryCollection<{ cid: string; n: string }>;
}>;

type RawCityTuple = [number, number, string, string, number];

// 按国家 ISO-2 动态拆包加载一级行政区划 TopoJSON，不增加 SPA 首屏与全球视图初始体积。
const ADMIN1_LOADERS: Record<string, () => Promise<{ default: unknown }>> = {
  CN: () => import("./geo/admin1/cn.topo.json"),
  US: () => import("./geo/admin1/us.topo.json"),
  JP: () => import("./geo/admin1/jp.topo.json"),
  GB: () => import("./geo/admin1/gb.topo.json"),
  DE: () => import("./geo/admin1/de.topo.json"),
  FR: () => import("./geo/admin1/fr.topo.json"),
  CA: () => import("./geo/admin1/ca.topo.json"),
  AU: () => import("./geo/admin1/au.topo.json"),
  IN: () => import("./geo/admin1/in.topo.json"),
  BR: () => import("./geo/admin1/br.topo.json"),
  RU: () => import("./geo/admin1/ru.topo.json"),
  KR: () => import("./geo/admin1/kr.topo.json"),
  IT: () => import("./geo/admin1/it.topo.json"),
  ES: () => import("./geo/admin1/es.topo.json"),
  MX: () => import("./geo/admin1/mx.topo.json"),
  ID: () => import("./geo/admin1/id.topo.json"),
  NL: () => import("./geo/admin1/nl.topo.json"),
  ZA: () => import("./geo/admin1/za.topo.json"),
};

const admin1Cache = new Map<string, Admin1Bundle>();
let hydroPromise: Promise<{
  rivers: FeatureCollection<Geometry, { cid: string; n: string }>;
  lakes: FeatureCollection<Geometry, { cid: string; n: string }>;
}> | null = null;
let citiesPromise: Promise<Record<string, RawCityTuple[]>> | null = null;

export function hasAdmin1Support(isoCode: string): boolean {
  return Boolean(ADMIN1_LOADERS[isoCode.trim().toUpperCase()]);
}

export async function loadAdmin1Bundle(isoCode: string): Promise<Admin1Bundle | null> {
  const upper = isoCode.trim().toUpperCase();
  if (!upper || !ADMIN1_LOADERS[upper]) return null;
  const cached = admin1Cache.get(upper);
  if (cached) return cached;

  const mod = await ADMIN1_LOADERS[upper]();
  const topo = mod.default as RawAdmin1Topology;
  const rawRegions = topoToGeo(topo, topo.objects.regions) as FeatureCollection<Geometry, RawAdmin1Props>;

  const normalizedRegions: FeatureCollection<Geometry, Admin1RegionProps> = {
    type: "FeatureCollection",
    features: rawRegions.features.map((f, idx) => {
      const p = f.properties ?? {};
      const id = p.id ?? String(f.id ?? `${upper}-${idx}`);
      const name = p.n ?? p.e ?? id;
      return {
        type: "Feature",
        id,
        geometry: f.geometry,
        properties: {
          id,
          name,
          nameEn: p.e ?? "",
          shortName: p.s ?? name,
          capital: p.c ?? "",
          lng: typeof p.x === "number" ? p.x : 0,
          lat: typeof p.y === "number" ? p.y : 0,
          tone: typeof p.t === "number" ? p.t : idx % 4,
        },
      };
    }),
  };

  // 利用 TopoJSON 拓扑邻接关系分离内部省/州界与外轮廓国界，避免双重边界错位。
  const internalGeom = topoToMesh(topo, topo.objects.regions, (a, b) => a !== b);
  const outerGeom = topoToMesh(topo, topo.objects.regions, (a, b) => a === b);

  const extraLines: FeatureCollection<Geometry> = topo.objects.lines
    ? (topoToGeo(topo, topo.objects.lines) as FeatureCollection<Geometry>)
    : { type: "FeatureCollection", features: [] };

  const bundle: Admin1Bundle = {
    isoCode: upper,
    regions: normalizedRegions,
    internalBorders: { type: "Feature", properties: {}, geometry: internalGeom },
    outerBorder: { type: "Feature", properties: {}, geometry: outerGeom },
    extraLines,
    regionCount: normalizedRegions.features.length,
  };

  admin1Cache.set(upper, bundle);
  return bundle;
}

export async function loadCountryHydrology(numericIds: string[]): Promise<CountryHydrology> {
  if (!hydroPromise) {
    hydroPromise = import("./geo/hydrology.topo.json").then((mod) => {
      const topo = mod.default as unknown as RawHydroTopology;
      return {
        rivers: topoToGeo(topo, topo.objects.rivers) as FeatureCollection<Geometry, { cid: string; n: string }>,
        lakes: topoToGeo(topo, topo.objects.lakes) as FeatureCollection<Geometry, { cid: string; n: string }>,
      };
    });
  }
  const all = await hydroPromise;
  const idSet = new Set(numericIds);
  return {
    rivers: {
      type: "FeatureCollection",
      features: all.rivers.features.filter((f) => idSet.has(f.properties?.cid ?? "")),
    },
    lakes: {
      type: "FeatureCollection",
      features: all.lakes.features.filter((f) => idSet.has(f.properties?.cid ?? "")),
    },
  };
}

export async function loadCountryCities(isoCode: string): Promise<CityPoint[]> {
  const upper = isoCode.trim().toUpperCase();
  if (!upper) return [];
  if (!citiesPromise) {
    citiesPromise = import("./geo/cities.json").then((mod) => mod.default as unknown as Record<string, RawCityTuple[]>);
  }
  const all = await citiesPromise;
  const raw = all[upper];
  if (!raw) return [];
  return raw.map(([lng, lat, nameZh, nameEn, isCap]) => ({
    lng,
    lat,
    nameZh,
    nameEn,
    isCapital: isCap === 1,
  }));
}

export function buildCitiesGeoJSON(cities: CityPoint[]): FeatureCollection<Point, { nameZh: string; nameEn: string; isCap: number }> {
  return {
    type: "FeatureCollection",
    features: cities.map((c) => ({
      type: "Feature",
      geometry: { type: "Point", coordinates: [c.lng, c.lat] },
      properties: {
        nameZh: c.nameZh,
        nameEn: c.nameEn,
        isCap: c.isCapital ? 1 : 0,
      },
    })),
  };
}

// 生成 5 度间隔经纬参考网，用于单国详图呈现地理制图坐标参考感。
export const GRATICULE_GEOJSON: FeatureCollection<LineString> = (() => {
  const features: Feature<LineString>[] = [];
  for (let lng = -180; lng <= 180; lng += 5) {
    const coords: [number, number][] = [];
    for (let lat = -75; lat <= 80; lat += 5) {
      coords.push([lng, lat]);
    }
    features.push({
      type: "Feature",
      properties: { major: lng % 10 === 0 ? 1 : 0 },
      geometry: { type: "LineString", coordinates: coords },
    });
  }
  for (let lat = -70; lat <= 80; lat += 5) {
    const coords: [number, number][] = [];
    for (let lng = -180; lng <= 180; lng += 5) {
      coords.push([lng, lat]);
    }
    features.push({
      type: "Feature",
      properties: { major: lat % 10 === 0 ? 1 : 0 },
      geometry: { type: "LineString", coordinates: coords },
    });
  }
  return { type: "FeatureCollection", features };
})();

import type { Feature, FeatureCollection, Geometry, LineString, MultiLineString } from "geojson";
import { feature as topoToGeo, mesh as topoToMesh } from "topojson-client";
import type { GeometryCollection, Topology } from "topojson-specification";

export interface ChinaProvinceProps {
  id: string;
  /** 省级行政区中文全称（例如“浙江省”“北京市”）。 */
  name: string;
  /** 英文名称。 */
  nameEn: string;
  /** 地图标签简称（例如“浙江”“北京”）。 */
  shortName: string;
  /** 省会/首府名称。 */
  capital: string;
  lng: number;
  lat: number;
}

export interface ChinaAdmin1Bundle {
  regions: FeatureCollection<Geometry, ChinaProvinceProps>;
  internalBorders: Feature<MultiLineString>;
  outerBorder: Feature<MultiLineString>;
  extraLines: FeatureCollection<Geometry>;
  regionCount: number;
}

interface RawAdmin1Props {
  id?: string;
  n?: string;
  e?: string;
  s?: string;
  c?: string;
  x?: number;
  y?: number;
}

type RawAdmin1Topology = Topology<{
  regions: GeometryCollection<RawAdmin1Props>;
  lines?: GeometryCollection<Record<string, unknown>>;
}>;

let chinaBundleCache: ChinaAdmin1Bundle | null = null;

// 按需懒加载中国完整省级行政区划 TopoJSON（含港澳台与南海九段线），不增加世界视图首屏体积。
export async function loadChinaAdmin1Bundle(): Promise<ChinaAdmin1Bundle> {
  if (chinaBundleCache) return chinaBundleCache;

  const mod = await import("./geo/admin1/cn.topo.json");
  const topo = mod.default as unknown as RawAdmin1Topology;
  const rawRegions = topoToGeo(topo, topo.objects.regions) as FeatureCollection<Geometry, RawAdmin1Props>;

  const normalizedRegions: FeatureCollection<Geometry, ChinaProvinceProps> = {
    type: "FeatureCollection",
    features: rawRegions.features.map((f, idx) => {
      const p = f.properties ?? {};
      const id = p.id ?? String(f.id ?? `CN-${idx}`);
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
        },
      };
    }),
  };

  // 利用 TopoJSON 拓扑邻接关系分离省界与国界外轮廓，避免双重边界错位。
  const internalGeom = topoToMesh(topo, topo.objects.regions, (a, b) => a !== b);
  const outerGeom = topoToMesh(topo, topo.objects.regions, (a, b) => a === b);

  const extraLines: FeatureCollection<Geometry> = topo.objects.lines
    ? (topoToGeo(topo, topo.objects.lines) as FeatureCollection<Geometry>)
    : { type: "FeatureCollection", features: [] };

  chinaBundleCache = {
    regions: normalizedRegions,
    internalBorders: { type: "Feature", properties: {}, geometry: internalGeom },
    outerBorder: { type: "Feature", properties: {}, geometry: outerGeom },
    extraLines,
    regionCount: normalizedRegions.features.length,
  };
  return chinaBundleCache;
}

// 生成 5 度间隔经纬参考网，用于 2D 与 3D 球面呈现制图坐标参考感。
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

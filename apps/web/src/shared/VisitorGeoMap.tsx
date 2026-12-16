import { Map as GeoMap, type MapArcEvent, useMap } from "@heroui-pro/react/map";
import { Widget } from "@heroui-pro/react/widget";
import { Button, Chip, Spinner, Surface, ToggleButton, ToggleButtonGroup } from "@heroui/react";
import type { Feature, FeatureCollection, Geometry, Point, Position } from "geojson";
import type {
  ExpressionSpecification,
  FilterSpecification,
  GeoJSONSource,
  LineLayerSpecification,
  MapLayerMouseEvent,
  ProjectionSpecification,
  SkySpecification,
  StyleSpecification,
} from "maplibre-gl";
import maplibreWorkerUrl from "maplibre-gl/dist/maplibre-gl-worker.mjs?url";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { feature as topoToGeo } from "topojson-client";
import type { GeometryCollection, Topology } from "topojson-specification";
import worldAtlas from "world-atlas/countries-50m.json";

import type { MetricItem } from "./apiClient";
import {
  formatRegionDisplayName,
  formatRegionShortName,
  lookupChinaProvinceName,
  normalizeChinaProvinceName,
} from "./chinaRegions";
import {
  type CountryGeoEntry,
  type LngLatBoundsTuple,
  lookupCountryByAlpha2,
  lookupCountryByNumericId,
} from "./countryGeo";
import { formatExactNumber, formatPercent } from "./dateRange";
import {
  FLIGHT_ARC_CURVATURE,
  type FlightNodeInput,
  type VisitorFlightArc,
  buildVisitorFlightArcs,
  computeGlobeCenter,
  sampleFlightArcPoint,
  wrapLongitude,
} from "./flightPaths";
import {
  type ChinaAdmin1Bundle,
  type ChinaProvinceProps,
  GRATICULE_GEOJSON,
  loadChinaAdmin1Bundle,
} from "./geoDetailLoader";
import { CloseIcon, GlobeIcon, PauseIcon, PlayIcon } from "./icons";

export type GeoMapMode = "world-2d" | "china-2d" | "world-3d";

export interface VisitorGeoMapProps {
  items: MetricItem[];
  regionItems?: MetricItem[];
  cityItems?: MetricItem[];
  totalVisitors: number;
  activeCountry?: string;
  activeRegion?: string;
  activeCity?: string;
  defaultMode?: GeoMapMode;
  storageKey?: string;
  titlePrefix?: string;
  embedded?: boolean;
  onSelectCountry: (countryCode: string) => void;
  onSelectRegion?: (region: string) => void;
  onSelectCity?: (city: string) => void;
}

interface CountryFeatureProps {
  featureKey: string;
  numericId: string;
  name: string;
  code: string;
  visitors: number;
  ratio: number;
  selected: number;
}

interface EnrichedChinaProvinceProps extends ChinaProvinceProps {
  visitors: number;
  sharePct: number;
  ratio: number;
  selected: number;
  rawRegionKey: string;
  topCitiesLabel: string;
}

interface ResolvedCountryPoint {
  geo: CountryGeoEntry;
  visitors: number;
  sharePct: number;
}

interface HoverCountryPreview {
  featureKey: string;
  name: string;
  code: string;
  visitors: number;
  sharePct: number;
}

interface HoveredArcPreview {
  arc: VisitorFlightArc;
  longitude: number;
  latitude: number;
}

const WORLD_2D_CENTER: [number, number] = [20, 22];
const WORLD_2D_ZOOM = 1.15;
const GLOBE_DEFAULT_CENTER: [number, number] = [105, 20];
const GLOBE_DEFAULT_ZOOM = 1.28;
const CHINA_BOUNDS: LngLatBoundsTuple = [
  [73.2, 16.5],
  [135.2, 53.8],
];
const MAP_MODE_STORAGE_KEY = "umami_geo_map_mode";

const CHINA_ISO_SET = new Set(["CN", "TW", "HK", "MO"]);
const CHINA_NUMERIC_KEYS = ["156", "158", "344", "446"];

const EMPTY_FC: FeatureCollection<Geometry> = {
  type: "FeatureCollection",
  features: [],
};

const FLAT_SKY: SkySpecification = {
  "sky-color": "transparent",
  "horizon-color": "transparent",
  "fog-color": "transparent",
  "atmosphere-blend": 0,
};

function buildGlobeSky(isDark: boolean): SkySpecification {
  if (isDark) {
    return {
      "sky-color": "#0b1a33",
      "horizon-color": "#38bdf8",
      "fog-color": "#091326",
      "sky-horizon-blend": 0.55,
      "horizon-fog-blend": 0.65,
      "fog-ground-blend": 0.3,
      "atmosphere-blend": ["interpolate", ["linear"], ["zoom"], 0, 0.85, 4, 0.45, 6, 0],
    };
  }
  return {
    "sky-color": "#bfdbfe",
    "horizon-color": "#60a5fa",
    "fog-color": "#e0f2fe",
    "sky-horizon-blend": 0.48,
    "horizon-fog-blend": 0.58,
    "fog-ground-blend": 0.2,
    "atmosphere-blend": ["interpolate", ["linear"], ["zoom"], 0, 0.65, 4, 0.3, 6, 0],
  };
}

function readInitialMapMode(storageKey: string, fallback: GeoMapMode): GeoMapMode {
  if (typeof window === "undefined") return fallback;
  try {
    const saved = window.localStorage.getItem(storageKey);
    if (saved === "world-2d" || saved === "china-2d" || saved === "world-3d") {
      return saved;
    }
    return fallback;
  } catch {
    return fallback;
  }
}

// 切分跨 ±180° 国际日期变更线的多边形环（如俄罗斯楚科奇半岛与斐济），
// 消除 MapLibre WebGL 三角剖分在墨卡托投影下跨海拉出的水平/斜向撕裂线。
function splitAntimeridianRing(ring: Position[]): Position[][] {
  let hasWrap = false;
  for (let i = 1; i < ring.length; i++) {
    if (Math.abs((ring[i]?.[0] ?? 0) - (ring[i - 1]?.[0] ?? 0)) > 180) {
      hasWrap = true;
      break;
    }
  }
  if (!hasWrap) return [ring];

  const east: Position[] = [];
  const west: Position[] = [];
  for (let i = 0; i < ring.length; i++) {
    const curr = ring[i];
    if (!curr) continue;
    const prev = i > 0 ? ring[i - 1] : null;
    if (prev) {
      const dx = curr[0] - prev[0];
      if (Math.abs(dx) > 180) {
        const prevIsEast = prev[0] >= 0;
        const p1x = prev[0];
        const p2x = prevIsEast ? curr[0] + 360 : curr[0] - 360;
        const seam = prevIsEast ? 180 : -180;
        const denom = p2x - p1x;
        const t = Math.abs(denom) > 1e-9 ? (seam - p1x) / denom : 0.5;
        const latCross = prev[1] + (curr[1] - prev[1]) * Math.max(0, Math.min(1, t));
        if (prevIsEast) {
          east.push([179.999, latCross]);
          west.push([-179.999, latCross]);
        } else {
          west.push([-179.999, latCross]);
          east.push([179.999, latCross]);
        }
      }
    }
    if (curr[0] >= 0) {
      east.push(curr);
    } else {
      west.push(curr);
    }
  }

  const out: Position[][] = [];
  for (const part of [east, west]) {
    if (part.length < 3) continue;
    const first = part[0];
    const last = part[part.length - 1];
    if (first && last && (first[0] !== last[0] || first[1] !== last[1])) {
      part.push([first[0], first[1]]);
    }
    if (part.length >= 4) {
      out.push(part);
    }
  }
  return out.length > 0 ? out : [ring];
}

function fixAntimeridianGeometry(geometry: Geometry): Geometry {
  if (geometry.type === "Polygon") {
    const outerParts = splitAntimeridianRing(geometry.coordinates[0] ?? []);
    if (outerParts.length <= 1) return geometry;
    return {
      type: "MultiPolygon",
      coordinates: outerParts.map((r) => [r]),
    };
  }
  if (geometry.type === "MultiPolygon") {
    const nextPolys: Position[][][] = [];
    let changed = false;
    for (const poly of geometry.coordinates) {
      const outerParts = splitAntimeridianRing(poly[0] ?? []);
      if (outerParts.length > 1) {
        changed = true;
        for (const r of outerParts) {
          nextPolys.push([r]);
        }
      } else {
        nextPolys.push(poly);
      }
    }
    return changed ? { type: "MultiPolygon", coordinates: nextPolys } : geometry;
  }
  return geometry;
}

// 预解析 Natural Earth 50m 离线世界矢量边界（剔除南极洲 010 并修复跨经线多边形），零外部瓦片依赖。
const BASE_WORLD_GEOJSON: FeatureCollection<Geometry, CountryFeatureProps> = (() => {
  const topology = worldAtlas as unknown as Topology<{ countries: GeometryCollection<{ name?: string }> }>;
  const raw = topoToGeo(topology, topology.objects.countries) as FeatureCollection<Geometry, { name?: string }>;
  const features: Feature<Geometry, CountryFeatureProps>[] = [];

  raw.features.forEach((f, idx) => {
    const rawId = f.id;
    const numericId = rawId !== undefined && rawId !== null ? String(rawId).padStart(3, "0") : "";
    if (numericId === "010") return;

    const cleanGeometry = fixAntimeridianGeometry(f.geometry);
    const rawName = f.properties?.name?.trim() ?? "";
    const featureKey = numericId || `ext:${rawName || idx}`;
    const geoEntry = numericId ? lookupCountryByNumericId(numericId) : null;
    features.push({
      ...f,
      geometry: cleanGeometry,
      properties: {
        featureKey,
        numericId,
        name: geoEntry?.name ?? (rawName || "未知区域"),
        code: geoEntry?.code ?? "",
        visitors: 0,
        ratio: 0,
        selected: 0,
      },
    });
  });

  return { type: "FeatureCollection", features };
})();

function createOfflineStyle(theme: "light" | "dark"): StyleSpecification {
  const isDark = theme === "dark";
  return {
    version: 8,
    sources: {
      "world-base": {
        type: "geojson",
        data: BASE_WORLD_GEOJSON,
      },
      "graticule-src": {
        type: "geojson",
        data: GRATICULE_GEOJSON,
      },
    },
    layers: [
      {
        id: "ocean-bg",
        type: "background",
        paint: {
          "background-color": isDark ? "#0d1117" : "#f4f7fb",
        },
      },
      {
        id: "graticule-lines",
        type: "line",
        source: "graticule-src",
        paint: {
          "line-color": isDark ? "#334155" : "#cbd5e1",
          "line-width": ["case", ["==", ["get", "major"], 1], 0.75, 0.45],
          "line-dasharray": [2, 3],
          "line-opacity": isDark ? 0.14 : 0.2,
        },
      },
      {
        id: "land-fill",
        type: "fill",
        source: "world-base",
        paint: {
          "fill-color": isDark ? "#1c222d" : "#e5ebf3",
          "fill-opacity": 1,
        },
      },
      {
        id: "land-border",
        type: "line",
        source: "world-base",
        paint: {
          "line-color": isDark ? "#2d3748" : "#cbd5e1",
          "line-width": 0.7,
          "line-opacity": 1,
        },
      },
    ],
  };
}

const LIGHT_MAP_STYLE = createOfflineStyle("light");
const DARK_MAP_STYLE = createOfflineStyle("dark");

const CHOROPLETH_SOURCE_ID = "visitor-choropleth-src";
const CHOROPLETH_FILL_ID = "visitor-choropleth-fill";
const CHOROPLETH_OUTLINE_ID = "visitor-choropleth-outline";
const COUNTRY_HOVER_OUTLINE_ID = "visitor-country-hover-outline";

const CHINA_REGIONS_SRC = "china-regions-src";
const CHINA_INTERNAL_SRC = "china-internal-src";
const CHINA_OUTER_SRC = "china-outer-src";
const CHINA_EXTRA_SRC = "china-extra-src";

const CHINA_GLOW_ID = "china-outer-glow";
const CHINA_FILL_ID = "china-regions-fill";
const CHINA_INTERNAL_ID = "china-internal-borders";
const CHINA_HOVER_OUTLINE_ID = "china-hover-outline";
const CHINA_OUTER_ID = "china-outer-border";
const CHINA_EXTRA_ID = "china-extra-lines";

const FLIGHT_ANCHOR_SRC = "visitor-flight-anchor-src";
const FLIGHT_ANCHOR_GLOW_ID = "visitor-flight-anchor-glow";
const FLIGHT_ANCHOR_CORE_ID = "visitor-flight-anchor-core";
const FLIGHT_PULSE_SRC = "visitor-flight-pulse-src";
const FLIGHT_PULSE_GLOW_ID = "visitor-flight-pulse-glow";
const FLIGHT_PULSE_CORE_ID = "visitor-flight-pulse-core";

function detectDarkTheme(): boolean {
  if (typeof document === "undefined") return false;
  const el = document.documentElement;
  const attr = el.getAttribute("data-theme");
  return attr === "dark" || Boolean(attr?.endsWith("-dark")) || el.classList.contains("dark");
}

function useDocumentDarkTheme(): boolean {
  const [isDark, setIsDark] = useState<boolean>(() => detectDarkTheme());
  useEffect(() => {
    if (typeof document === "undefined") return;
    const sync = () => setIsDark(detectDarkTheme());
    sync();
    const observer = new MutationObserver(sync);
    observer.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["class", "data-theme"],
    });
    return () => observer.disconnect();
  }, []);
  return isDark;
}

function buildChinaProvinceFillColor(
  isDark: boolean,
  hoveredProvinceId: string,
): ExpressionSpecification {
  const neutralFill = isDark ? "#1a2436" : "#edf2f8";
  const hoverNeutral = isDark ? "#283956" : "#dbeafe";
  const heatRamp: ExpressionSpecification = isDark
    ? ["interpolate", ["linear"], ["get", "ratio"], 0.01, "#1e3a6e", 0.5, "#2553a8", 1, "#3b76f6"]
    : ["interpolate", ["linear"], ["get", "ratio"], 0.01, "#c7d9fd", 0.5, "#6b9cf8", 1, "#2563eb"];

  return [
    "case",
    ["==", ["get", "selected"], 1],
    "#f59e0b",
    [">", ["get", "visitors"], 0],
    heatRamp,
    ["==", ["get", "id"], hoveredProvinceId],
    hoverNeutral,
    neutralFill,
  ];
}

interface VisitorMapControllerProps {
  mapMode: GeoMapMode;
  isDark: boolean;
  geojson: FeatureCollection<Geometry, CountryFeatureProps>;
  hoveredCountryKey: string;
  chinaBundle: ChinaAdmin1Bundle | null;
  enrichedChinaRegions: FeatureCollection<Geometry, EnrichedChinaProvinceProps>;
  hoveredProvinceId: string;
  showFlightPaths: boolean;
  flightArcs: VisitorFlightArc[];
  anchorGeoJSON: FeatureCollection<Point>;
  autoSpin: boolean;
  hasHoveredArc: boolean;
  globeCenter: [number, number];
  onSelectCountryCode: (code: string) => void;
  onHoverCountry: (preview: HoverCountryPreview | null) => void;
  onHoverProvince: (province: EnrichedChinaProvinceProps | null) => void;
  onClickProvince: (province: EnrichedChinaProvinceProps) => void;
  onZoomSettled: (zoom: number) => void;
}

function VisitorMapController({
  mapMode,
  isDark,
  geojson,
  hoveredCountryKey,
  chinaBundle,
  enrichedChinaRegions,
  hoveredProvinceId,
  showFlightPaths,
  flightArcs,
  anchorGeoJSON,
  autoSpin,
  hasHoveredArc,
  globeCenter,
  onSelectCountryCode,
  onHoverCountry,
  onHoverProvince,
  onClickProvince,
  onZoomSettled,
}: VisitorMapControllerProps) {
  const { map, isLoaded } = useMap();
  const prevModeRef = useRef<GeoMapMode | null>(null);
  const geojsonRef = useRef(geojson);
  geojsonRef.current = geojson;
  const chinaRegionsRef = useRef(enrichedChinaRegions);
  chinaRegionsRef.current = enrichedChinaRegions;
  const globeCenterRef = useRef(globeCenter);
  globeCenterRef.current = globeCenter;
  const totalVisitorsRef = useRef(0);
  totalVisitorsRef.current = geojson.features.reduce((acc, f) => acc + f.properties.visitors, 0);

  // 在样式加载完成（含浅深色主题切换触发 setStyle 重建）后挂载图层并绑定交互事件。
  useEffect(() => {
    if (!map || !isLoaded) return;
    const dark = detectDarkTheme();

    const ensureSource = (id: string, data: FeatureCollection<Geometry> | Feature<Geometry>) => {
      if (!map.getSource(id)) {
        map.addSource(id, { type: "geojson", data });
      }
    };

    ensureSource(CHOROPLETH_SOURCE_ID, geojsonRef.current);
    ensureSource(CHINA_REGIONS_SRC, chinaRegionsRef.current);
    ensureSource(CHINA_INTERNAL_SRC, EMPTY_FC);
    ensureSource(CHINA_OUTER_SRC, EMPTY_FC);
    ensureSource(CHINA_EXTRA_SRC, EMPTY_FC);
    ensureSource(FLIGHT_ANCHOR_SRC, EMPTY_FC);
    ensureSource(FLIGHT_PULSE_SRC, EMPTY_FC);

    if (!map.getLayer(CHOROPLETH_FILL_ID)) {
      map.addLayer({
        id: CHOROPLETH_FILL_ID,
        type: "fill",
        source: CHOROPLETH_SOURCE_ID,
        filter: [">", ["get", "visitors"], 0],
        paint: {
          "fill-color": [
            "case",
            ["==", ["get", "selected"], 1],
            "#f59e0b",
            [">", ["get", "visitors"], 0],
            dark
              ? ["interpolate", ["linear"], ["get", "ratio"], 0.01, "#1e3a6e", 0.5, "#2553a8", 1, "#3b76f6"]
              : ["interpolate", ["linear"], ["get", "ratio"], 0.01, "#c7d9fd", 0.5, "#6b9cf8", 1, "#2563eb"],
            dark ? "#1e3a5f" : "#c7d9fd",
          ],
          "fill-opacity": dark ? 0.9 : 0.84,
        },
      });
    }

    if (!map.getLayer(CHOROPLETH_OUTLINE_ID)) {
      map.addLayer({
        id: CHOROPLETH_OUTLINE_ID,
        type: "line",
        source: CHOROPLETH_SOURCE_ID,
        filter: [">", ["get", "visitors"], 0],
        paint: {
          "line-color": [
            "case",
            ["==", ["get", "selected"], 1],
            "#d97706",
            dark ? "#60a5fa" : "#2563eb",
          ],
          "line-width": ["case", ["==", ["get", "selected"], 1], 1.6, 0.85],
        },
      });
    }

    if (!map.getLayer(COUNTRY_HOVER_OUTLINE_ID)) {
      map.addLayer({
        id: COUNTRY_HOVER_OUTLINE_ID,
        type: "line",
        source: CHOROPLETH_SOURCE_ID,
        filter: ["==", ["get", "featureKey"], ""],
        paint: {
          "line-color": dark ? "#93c5fd" : "#1d4ed8",
          "line-width": 1.6,
          "line-opacity": 0.92,
        },
      });
    }

    if (!map.getLayer(CHINA_GLOW_ID)) {
      map.addLayer({
        id: CHINA_GLOW_ID,
        type: "line",
        source: CHINA_OUTER_SRC,
        paint: {
          "line-color": dark ? "#60a5fa" : "#3b82f6",
          "line-width": 8,
          "line-blur": 6,
          "line-opacity": dark ? 0.28 : 0.2,
        },
      });
    }

    if (!map.getLayer(CHINA_FILL_ID)) {
      map.addLayer({
        id: CHINA_FILL_ID,
        type: "fill",
        source: CHINA_REGIONS_SRC,
        paint: {
          "fill-color": dark ? "#1a2436" : "#edf2f8",
          "fill-opacity": 0.96,
        },
      });
    }

    if (!map.getLayer(CHINA_INTERNAL_ID)) {
      map.addLayer({
        id: CHINA_INTERNAL_ID,
        type: "line",
        source: CHINA_INTERNAL_SRC,
        layout: { "line-join": "round" },
        paint: {
          "line-color": dark ? "#93c5fd" : "#ffffff",
          "line-width": dark ? 0.85 : 1.05,
          "line-opacity": dark ? 0.42 : 0.92,
        },
      });
    }

    if (!map.getLayer(CHINA_HOVER_OUTLINE_ID)) {
      map.addLayer({
        id: CHINA_HOVER_OUTLINE_ID,
        type: "line",
        source: CHINA_REGIONS_SRC,
        filter: ["==", ["get", "id"], ""],
        paint: {
          "line-color": dark ? "#93c5fd" : "#1d4ed8",
          "line-width": 1.85,
          "line-opacity": 0.95,
        },
      });
    }

    if (!map.getLayer(CHINA_OUTER_ID)) {
      map.addLayer({
        id: CHINA_OUTER_ID,
        type: "line",
        source: CHINA_OUTER_SRC,
        layout: { "line-join": "round" },
        paint: {
          "line-color": dark ? "#60a5fa" : "#2563eb",
          "line-width": 1.75,
          "line-opacity": 0.95,
        },
      });
    }

    if (!map.getLayer(CHINA_EXTRA_ID)) {
      map.addLayer({
        id: CHINA_EXTRA_ID,
        type: "line",
        source: CHINA_EXTRA_SRC,
        paint: {
          "line-color": dark ? "#60a5fa" : "#2563eb",
          "line-width": 1.15,
          "line-dasharray": [4, 3],
          "line-opacity": 0.65,
        },
      });
    }

    // 3D 飞线极细微光锚点（无数字、无气泡外框，仅用于承接弧线起止坐标与汇聚中心）。
    if (!map.getLayer(FLIGHT_ANCHOR_GLOW_ID)) {
      map.addLayer({
        id: FLIGHT_ANCHOR_GLOW_ID,
        type: "circle",
        source: FLIGHT_ANCHOR_SRC,
        paint: {
          "circle-radius": ["case", ["==", ["get", "isHub"], 1], 11, 6.5],
          "circle-color": dark ? "#fb923c" : "#f97316",
          "circle-opacity": ["case", ["==", ["get", "isHub"], 1], dark ? 0.42 : 0.34, dark ? 0.28 : 0.22],
          "circle-blur": 0.85,
        },
      });
    }

    if (!map.getLayer(FLIGHT_ANCHOR_CORE_ID)) {
      map.addLayer({
        id: FLIGHT_ANCHOR_CORE_ID,
        type: "circle",
        source: FLIGHT_ANCHOR_SRC,
        paint: {
          "circle-radius": ["case", ["==", ["get", "isHub"], 1], 4.0, 2.8],
          "circle-color": ["case", ["==", ["get", "isHub"], 1], "#ffffff", dark ? "#fdba74" : "#f97316"],
          "circle-stroke-color": ["case", ["==", ["get", "isHub"], 1], "#ea580c", dark ? "#0d1b30" : "#ffffff"],
          "circle-stroke-width": ["case", ["==", ["get", "isHub"], 1], 1.6, 1.0],
          "circle-opacity": 0.95,
        },
      });
    }

    if (!map.getLayer(FLIGHT_PULSE_GLOW_ID)) {
      map.addLayer({
        id: FLIGHT_PULSE_GLOW_ID,
        type: "circle",
        source: FLIGHT_PULSE_SRC,
        paint: {
          "circle-radius": 6.0,
          "circle-color": dark ? "#fb923c" : "#f97316",
          "circle-opacity": dark ? 0.46 : 0.36,
          "circle-blur": 0.9,
        },
      });
    }

    if (!map.getLayer(FLIGHT_PULSE_CORE_ID)) {
      map.addLayer({
        id: FLIGHT_PULSE_CORE_ID,
        type: "circle",
        source: FLIGHT_PULSE_SRC,
        paint: {
          "circle-radius": 2.4,
          "circle-color": "#ffffff",
          "circle-stroke-color": dark ? "#fb923c" : "#ea580c",
          "circle-stroke-width": 1.3,
          "circle-opacity": 0.96,
        },
      });
    }

    let lastCountryKey = "";
    let lastProvinceId = "";

    const arcHitLayerId = "visitor-flight-paths-hit-layer";
    const isOverFlightArc = (point: MapLayerMouseEvent["point"]) =>
      Boolean(map.getLayer(arcHitLayerId) && map.queryRenderedFeatures(point, { layers: [arcHitLayerId] }).length > 0);

    const handleLandClick = (ev: MapLayerMouseEvent) => {
      if (isOverFlightArc(ev.point)) return;
      const key = ev.features?.[0]?.properties?.featureKey;
      if (typeof key !== "string" || !key) return;
      const match = geojsonRef.current.features.find((f) => f.properties.featureKey === key);
      if (match?.properties.code) {
        onSelectCountryCode(match.properties.code);
      }
    };

    const handleLandMove = (ev: MapLayerMouseEvent) => {
      if (isOverFlightArc(ev.point)) {
        if (lastCountryKey !== "") {
          lastCountryKey = "";
          onHoverCountry(null);
        }
        return;
      }
      const props = ev.features?.[0]?.properties;
      const key = typeof props?.featureKey === "string" ? props.featureKey : "";
      if (!key) return;
      const match = geojsonRef.current.features.find((f) => f.properties.featureKey === key);
      map.getCanvas().style.cursor = match?.properties.code ? "pointer" : "";
      if (key === lastCountryKey) return;
      lastCountryKey = key;
      const visitors = match?.properties.visitors ?? 0;
      const total = totalVisitorsRef.current;
      onHoverCountry({
        featureKey: key,
        name: match?.properties.name ?? (typeof props?.name === "string" ? props.name : ""),
        code: match?.properties.code ?? "",
        visitors,
        sharePct: total > 0 ? (visitors / total) * 100 : 0,
      });
    };

    const handleLandLeave = () => {
      map.getCanvas().style.cursor = "";
      if (lastCountryKey !== "") {
        lastCountryKey = "";
        onHoverCountry(null);
      }
    };

    const resolveProvince = (ev: MapLayerMouseEvent): EnrichedChinaProvinceProps | null => {
      const pid = ev.features?.[0]?.properties?.id;
      if (typeof pid !== "string" || !pid) return null;
      return chinaRegionsRef.current.features.find((f) => f.properties.id === pid)?.properties ?? null;
    };

    const handleProvinceMove = (ev: MapLayerMouseEvent) => {
      const prov = resolveProvince(ev);
      if (!prov) return;
      map.getCanvas().style.cursor = "pointer";
      if (prov.id === lastProvinceId) return;
      lastProvinceId = prov.id;
      onHoverProvince(prov);
    };

    const handleProvinceLeave = () => {
      map.getCanvas().style.cursor = "";
      if (lastProvinceId !== "") {
        lastProvinceId = "";
        onHoverProvince(null);
      }
    };

    const handleProvinceClick = (ev: MapLayerMouseEvent) => {
      const prov = resolveProvince(ev);
      if (prov) {
        onClickProvince(prov);
      }
    };

    const handleZoomEnd = () => {
      onZoomSettled(map.getZoom());
    };

    map.on("click", "land-fill", handleLandClick);
    map.on("mousemove", "land-fill", handleLandMove);
    map.on("mouseleave", "land-fill", handleLandLeave);
    map.on("mousemove", CHINA_FILL_ID, handleProvinceMove);
    map.on("mouseleave", CHINA_FILL_ID, handleProvinceLeave);
    map.on("click", CHINA_FILL_ID, handleProvinceClick);
    map.on("zoomend", handleZoomEnd);

    return () => {
      map.off("click", "land-fill", handleLandClick);
      map.off("mousemove", "land-fill", handleLandMove);
      map.off("mouseleave", "land-fill", handleLandLeave);
      map.off("mousemove", CHINA_FILL_ID, handleProvinceMove);
      map.off("mouseleave", CHINA_FILL_ID, handleProvinceLeave);
      map.off("click", CHINA_FILL_ID, handleProvinceClick);
      map.off("zoomend", handleZoomEnd);
    };
  }, [map, isLoaded, onSelectCountryCode, onHoverCountry, onHoverProvince, onClickProvince, onZoomSettled]);

  // 同步世界热力与 3D 飞线锚点数据源。
  useEffect(() => {
    if (!map || !isLoaded) return;
    (map.getSource(CHOROPLETH_SOURCE_ID) as GeoJSONSource | undefined)?.setData(geojson);
  }, [map, isLoaded, geojson]);

  useEffect(() => {
    if (!map || !isLoaded) return;
    const active = mapMode === "world-3d" && showFlightPaths && flightArcs.length > 0;
    (map.getSource(FLIGHT_ANCHOR_SRC) as GeoJSONSource | undefined)?.setData(active ? anchorGeoJSON : EMPTY_FC);
  }, [map, isLoaded, mapMode, showFlightPaths, flightArcs.length, anchorGeoJSON]);

  // 同步中国省级纯热力与边界数据源（仅在 2D 中国视图激活）。
  useEffect(() => {
    if (!map || !isLoaded) return;
    const isChina = mapMode === "china-2d" && Boolean(chinaBundle);
    (map.getSource(CHINA_REGIONS_SRC) as GeoJSONSource | undefined)?.setData(isChina ? enrichedChinaRegions : EMPTY_FC);
    (map.getSource(CHINA_INTERNAL_SRC) as GeoJSONSource | undefined)?.setData(
      isChina && chinaBundle ? chinaBundle.internalBorders : EMPTY_FC,
    );
    (map.getSource(CHINA_OUTER_SRC) as GeoJSONSource | undefined)?.setData(
      isChina && chinaBundle ? chinaBundle.outerBorder : EMPTY_FC,
    );
    (map.getSource(CHINA_EXTRA_SRC) as GeoJSONSource | undefined)?.setData(
      isChina && chinaBundle ? chinaBundle.extraLines : EMPTY_FC,
    );
  }, [map, isLoaded, mapMode, chinaBundle, enrichedChinaRegions]);

  // 同步三态模式的图层显隐、底色、悬停轮廓与热力着色。
  useEffect(() => {
    if (!map || !isLoaded) return;
    if (!map.getLayer("land-fill") || !map.getLayer("land-border")) return;

    const isChina = mapMode === "china-2d";
    const is3D = mapMode === "world-3d";
    const hideAllFilter: FilterSpecification = ["==", ["get", "featureKey"], "__none__"];

    if (map.getLayer("graticule-lines")) {
      map.setPaintProperty(
        "graticule-lines",
        "line-opacity",
        isChina ? (isDark ? 0.2 : 0.26) : is3D ? (isDark ? 0.24 : 0.3) : isDark ? 0.14 : 0.2,
      );
    }

    if (map.getLayer("ocean-bg")) {
      map.setPaintProperty(
        "ocean-bg",
        "background-color",
        is3D ? (isDark ? "#0d1b30" : "#cfe0f7") : isDark ? "#0d1117" : "#f4f7fb",
      );
    }

    if (map.getLayer("land-fill")) {
      map.setPaintProperty(
        "land-fill",
        "fill-color",
        is3D ? (isDark ? "#1c2638" : "#f8fafc") : isDark ? "#1c222d" : "#e5ebf3",
      );
    }

    if (isChina) {
      map.setFilter("land-fill", hideAllFilter);
      map.setFilter("land-border", hideAllFilter);
      if (map.getLayer(CHOROPLETH_FILL_ID)) map.setFilter(CHOROPLETH_FILL_ID, hideAllFilter);
      if (map.getLayer(CHOROPLETH_OUTLINE_ID)) map.setFilter(CHOROPLETH_OUTLINE_ID, hideAllFilter);
      if (map.getLayer(COUNTRY_HOVER_OUTLINE_ID)) map.setFilter(COUNTRY_HOVER_OUTLINE_ID, hideAllFilter);
    } else {
      map.setFilter("land-fill", null);
      map.setFilter("land-border", null);
      if (map.getLayer(CHOROPLETH_FILL_ID)) map.setFilter(CHOROPLETH_FILL_ID, [">", ["get", "visitors"], 0]);
      if (map.getLayer(CHOROPLETH_OUTLINE_ID)) map.setFilter(CHOROPLETH_OUTLINE_ID, [">", ["get", "visitors"], 0]);
      if (map.getLayer(COUNTRY_HOVER_OUTLINE_ID)) {
        map.setFilter(COUNTRY_HOVER_OUTLINE_ID, ["==", ["get", "featureKey"], hoveredCountryKey]);
      }
    }

    if (map.getLayer(CHINA_FILL_ID)) {
      map.setPaintProperty(CHINA_FILL_ID, "fill-color", buildChinaProvinceFillColor(isDark, hoveredProvinceId));
    }
    if (map.getLayer(CHINA_HOVER_OUTLINE_ID)) {
      map.setFilter(CHINA_HOVER_OUTLINE_ID, ["==", ["get", "id"], isChina ? hoveredProvinceId : ""]);
    }
  }, [map, isLoaded, mapMode, isDark, hoveredCountryKey, hoveredProvinceId]);

  // 同步 3D 地球投影/大气层、3D 旋转手势以及三态切换的相机平滑过渡。
  // 显式先执行 setProjection 再调用 flyTo/fitBounds，避免父组件后置 setProjection 打断过渡镜头。
  useEffect(() => {
    if (!map || !isLoaded) return;
    const is3D = mapMode === "world-3d";

    map.setProjection({ type: is3D ? "globe" : "mercator" });
    if (is3D) {
      map.setSky(buildGlobeSky(isDark));
      map.dragRotate.enable();
      map.touchPitch.enable();
    } else {
      map.setSky(FLAT_SKY);
      map.dragRotate.disable();
      map.touchPitch.disable();
    }

    const prevMode = prevModeRef.current;
    prevModeRef.current = mapMode;
    if (prevMode === mapMode) return;

    const isInitialMount = prevMode === null;
    if (mapMode === "china-2d") {
      map.fitBounds(CHINA_BOUNDS, {
        padding: { top: 24, bottom: 56, left: 24, right: 48 },
        duration: isInitialMount ? 0 : 620,
        maxZoom: 5.5,
        pitch: 0,
        bearing: 0,
      });
    } else if (mapMode === "world-3d") {
      const targetCenter = globeCenterRef.current;
      if (isInitialMount) {
        map.jumpTo({ center: targetCenter, zoom: GLOBE_DEFAULT_ZOOM, pitch: 0, bearing: 0 });
      } else {
        map.flyTo({ center: targetCenter, zoom: GLOBE_DEFAULT_ZOOM, pitch: 0, bearing: 0, duration: 720 });
      }
    } else if (!isInitialMount) {
      map.easeTo({ center: WORLD_2D_CENTER, zoom: WORLD_2D_ZOOM, pitch: 0, bearing: 0, duration: 520 });
    }
  }, [map, isLoaded, mapMode, isDark]);

  // 3D 地球飞线流光粒子：沿每条 Map.Arc 轨迹由访客来源城市流向主流量汇聚中心。
  useEffect(() => {
    if (!map || !isLoaded) return;
    const src = map.getSource(FLIGHT_PULSE_SRC) as GeoJSONSource | undefined;
    if (!src) return;

    if (mapMode !== "world-3d" || !showFlightPaths || flightArcs.length === 0) {
      src.setData(EMPTY_FC);
      return;
    }

    const reducedMotion =
      typeof window !== "undefined" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (reducedMotion) {
      src.setData({
        type: "FeatureCollection",
        features: flightArcs.map((arc) => ({
          type: "Feature",
          geometry: { type: "Point", coordinates: sampleFlightArcPoint(arc, 0.5, FLIGHT_ARC_CURVATURE) },
          properties: { id: arc.id },
        })),
      });
      return;
    }

    let rafId = 0;
    let lastDraw = 0;
    const cycleMs = 4600;

    const tick = (now: number) => {
      if (now - lastDraw >= 33) {
        lastDraw = now;
        const features: Feature<Geometry>[] = [];
        for (let idx = 0; idx < flightArcs.length; idx++) {
          const arc = flightArcs[idx];
          if (!arc) continue;
          const phaseOffset = (idx * 0.19) % 1;
          for (let pulse = 0; pulse < 2; pulse++) {
            const progress = (now / cycleMs + phaseOffset + pulse * 0.5) % 1;
            const coords = sampleFlightArcPoint(arc, progress, FLIGHT_ARC_CURVATURE);
            features.push({
              type: "Feature",
              geometry: { type: "Point", coordinates: coords },
              properties: { id: `${arc.id}-${pulse}` },
            });
          }
        }
        src.setData({ type: "FeatureCollection", features });
      }
      rafId = window.requestAnimationFrame(tick);
    };

    rafId = window.requestAnimationFrame(tick);
    return () => {
      window.cancelAnimationFrame(rafId);
    };
  }, [map, isLoaded, mapMode, showFlightPaths, flightArcs]);

  // 3D 地球柔和自转：拖拽、滚轮或悬停飞线时立即暂停，结束后延迟恢复。
  useEffect(() => {
    if (!map || !isLoaded || mapMode !== "world-3d" || !autoSpin || hasHoveredArc) return;
    const reducedMotion =
      typeof window !== "undefined" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (reducedMotion) return;

    let rafId = 0;
    let lastTs = performance.now();
    let interacting = false;
    let resumeTimer: ReturnType<typeof setTimeout> | null = null;
    const spinStartAt = performance.now() + 900;

    const pauseInteraction = () => {
      interacting = true;
      if (resumeTimer) {
        clearTimeout(resumeTimer);
        resumeTimer = null;
      }
    };

    const scheduleResume = () => {
      if (resumeTimer) clearTimeout(resumeTimer);
      resumeTimer = setTimeout(() => {
        interacting = false;
        lastTs = performance.now();
      }, 2400);
    };

    map.on("mousedown", pauseInteraction);
    map.on("touchstart", pauseInteraction);
    map.on("dragstart", pauseInteraction);
    map.on("wheel", pauseInteraction);
    map.on("mouseup", scheduleResume);
    map.on("touchend", scheduleResume);
    map.on("dragend", scheduleResume);
    map.on("zoomend", scheduleResume);

    const spin = (now: number) => {
      const dtSec = Math.min(0.1, Math.max(0, (now - lastTs) / 1000));
      lastTs = now;
      if (now >= spinStartAt && !interacting && !map.isMoving()) {
        const c = map.getCenter();
        map.jumpTo({ center: [wrapLongitude(c.lng + dtSec * 3.0), c.lat] });
      }
      rafId = window.requestAnimationFrame(spin);
    };

    rafId = window.requestAnimationFrame(spin);
    return () => {
      window.cancelAnimationFrame(rafId);
      if (resumeTimer) clearTimeout(resumeTimer);
      map.off("mousedown", pauseInteraction);
      map.off("touchstart", pauseInteraction);
      map.off("dragstart", pauseInteraction);
      map.off("wheel", pauseInteraction);
      map.off("mouseup", scheduleResume);
      map.off("touchend", scheduleResume);
      map.off("dragend", scheduleResume);
      map.off("zoomend", scheduleResume);
    };
  }, [map, isLoaded, mapMode, autoSpin, hasHoveredArc]);

  return null;
}

export function VisitorGeoMap({
  items,
  regionItems = [],
  cityItems = [],
  totalVisitors,
  activeCountry,
  activeRegion,
  activeCity,
  defaultMode = "world-2d",
  storageKey = MAP_MODE_STORAGE_KEY,
  titlePrefix = "",
  embedded = false,
  onSelectCountry,
  onSelectRegion,
  onSelectCity,
}: VisitorGeoMapProps) {
  const activeUpper = activeCountry?.trim().toUpperCase();
  const isDark = useDocumentDarkTheme();
  const [mapMode, setMapMode] = useState<GeoMapMode>(() => readInitialMapMode(storageKey, defaultMode));
  const [showProvinceLabels, setShowProvinceLabels] = useState(true);
  const [showFlightPaths, setShowFlightPaths] = useState(true);
  const [autoSpin, setAutoSpin] = useState(true);
  const [mapZoom, setMapZoom] = useState<number>(WORLD_2D_ZOOM);

  const [hoverCountry, setHoverCountry] = useState<HoverCountryPreview | null>(null);
  const [hoveredProvince, setHoveredProvince] = useState<EnrichedChinaProvinceProps | null>(null);
  const [hoveredArc, setHoveredArc] = useState<HoveredArcPreview | null>(null);

  const [chinaLoading, setChinaLoading] = useState(false);
  const [chinaBundle, setChinaBundle] = useState<ChinaAdmin1Bundle | null>(null);

  const handleChangeMapMode = useCallback(
    (next: GeoMapMode) => {
      setMapMode(next);
      setHoverCountry(null);
      setHoveredProvince(null);
      setHoveredArc(null);
      if (typeof window !== "undefined") {
        try {
          window.localStorage.setItem(storageKey, next);
        } catch {
          // 存储不可用时回退至内存态切换。
        }
      }
    },
    [storageKey],
  );

  // 按需懒加载中国省级行政区边界（进入 2D 中国时触发一次并缓存）。
  useEffect(() => {
    if (mapMode !== "china-2d" || chinaBundle) return;
    let cancelled = false;
    setChinaLoading(true);
    void loadChinaAdmin1Bundle()
      .then((bundle) => {
        if (!cancelled) setChinaBundle(bundle);
      })
      .finally(() => {
        if (!cancelled) setChinaLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [mapMode, chinaBundle]);

  // 当右侧地理排行卡片选中中国的省/直辖市或境内城市筛选时，自动切至 2D 中国视图高亮对应省份。
  const prevSubGeoRef = useRef<string>("");
  useEffect(() => {
    const token = `${activeRegion ?? ""}|${activeCity ?? ""}`;
    if (prevSubGeoRef.current === token) return;
    prevSubGeoRef.current = token;
    if (!activeRegion && !activeCity) return;

    const hitCountry = activeCity
      ? cityItems.find((c) => c.value === activeCity && c.country)?.country
      : regionItems.find((r) => r.value === activeRegion && r.country)?.country;
    const isChinaHit =
      (hitCountry && CHINA_ISO_SET.has(hitCountry.trim().toUpperCase())) ||
      Boolean(activeRegion && lookupChinaProvinceName(activeRegion));
    if (isChinaHit) {
      handleChangeMapMode("china-2d");
    }
  }, [activeRegion, activeCity, regionItems, cityItems, handleChangeMapMode]);

  // 合并国家维度热力数据，供 2D 世界与 3D 地球共用。
  const { countryPoints, chinaVisitors, choroplethGeoJSON } = useMemo(() => {
    const resolved: ResolvedCountryPoint[] = [];
    const byNumeric = new Map<string, { code: string; visitors: number }>();

    for (const item of items) {
      const geo = lookupCountryByAlpha2(item.value);
      if (!geo || item.visitors <= 0) continue;
      const existing = byNumeric.get(geo.numericId);
      byNumeric.set(geo.numericId, {
        code: geo.code,
        visitors: (existing?.visitors ?? 0) + item.visitors,
      });
      resolved.push({
        geo,
        visitors: item.visitors,
        sharePct: totalVisitors > 0 ? (item.visitors / totalVisitors) * 100 : 0,
      });
    }

    resolved.sort((a, b) => b.visitors - a.visitors);
    const maxV = Math.max(1, ...resolved.map((r) => r.visitors));

    let cnSum = 0;
    for (const k of CHINA_NUMERIC_KEYS) {
      cnSum += byNumeric.get(k)?.visitors ?? 0;
    }

    const fc: FeatureCollection<Geometry, CountryFeatureProps> = {
      type: "FeatureCollection",
      features: BASE_WORLD_GEOJSON.features.map((f) => {
        const key = f.properties.featureKey;
        const hit = byNumeric.get(key);
        const visitors = hit?.visitors ?? 0;
        const code = hit?.code ?? f.properties.code;
        const isSelected = Boolean(activeUpper && code === activeUpper);
        return {
          ...f,
          properties: {
            ...f.properties,
            code,
            visitors,
            ratio: visitors > 0 ? visitors / maxV : 0,
            selected: isSelected ? 1 : 0,
          },
        };
      }),
    };

    return { countryPoints: resolved, chinaVisitors: cnSum, choroplethGeoJSON: fc };
  }, [items, totalVisitors, activeUpper]);

  // 合并中国真实省级访客分布（含每省主要城市摘要，供悬停信息栏展示）。
  const { enrichedChinaRegions, activeProvinceCount } = useMemo(() => {
    if (!chinaBundle) {
      return {
        enrichedChinaRegions: EMPTY_FC as FeatureCollection<Geometry, EnrichedChinaProvinceProps>,
        activeProvinceCount: 0,
      };
    }

    const normRegionMap = new Map<string, { visitors: number; rawValue: string; bestVisitors: number }>();
    for (const item of regionItems) {
      const val = item.value?.trim();
      if (!val || val === "(direct)" || item.visitors <= 0) continue;
      const c = (item.country ?? "").trim().toUpperCase();
      if (c && !CHINA_ISO_SET.has(c)) continue;
      const key = normalizeChinaProvinceName(val, c);
      if (!key) continue;
      const prev = normRegionMap.get(key);
      if (!prev) {
        normRegionMap.set(key, { visitors: item.visitors, rawValue: val, bestVisitors: item.visitors });
      } else {
        normRegionMap.set(key, {
          visitors: prev.visitors + item.visitors,
          rawValue: item.visitors > prev.bestVisitors ? val : prev.rawValue,
          bestVisitors: Math.max(prev.bestVisitors, item.visitors),
        });
      }
    }

    // 港澳台在原版 Umami 或部分归属地库中可能仅带国家/地区码（HK/TW/MO）而无细分 region，取两者较大值确保热力准确。
    const sarCountryMap: Record<string, string> = { HK: "香港", MO: "澳门", TW: "台湾" };
    for (const item of items) {
      const code = (item.value ?? "").trim().toUpperCase();
      const shortName = sarCountryMap[code];
      if (!shortName || item.visitors <= 0) continue;
      const prev = normRegionMap.get(shortName);
      if (!prev) {
        normRegionMap.set(shortName, { visitors: item.visitors, rawValue: shortName, bestVisitors: item.visitors });
      } else if (item.visitors > prev.visitors) {
        normRegionMap.set(shortName, { ...prev, visitors: item.visitors });
      }
    }

    const citiesByProvince = new Map<string, { city: string; visitors: number }[]>();
    for (const item of cityItems) {
      const cityName = item.value?.trim();
      const regionName = item.region?.trim();
      if (!cityName || cityName === "(direct)" || !regionName || item.visitors <= 0) continue;
      const c = (item.country ?? "").trim().toUpperCase();
      if (c && !CHINA_ISO_SET.has(c)) continue;
      const key = normalizeChinaProvinceName(regionName, c);
      if (!key) continue;
      const list = citiesByProvince.get(key) ?? [];
      list.push({ city: cityName, visitors: item.visitors });
      citiesByProvince.set(key, list);
    }

    const activeRegionNorm = activeRegion ? normalizeChinaProvinceName(activeRegion) : "";
    let maxProvV = 0;
    let hitCount = 0;

    const prelim = chinaBundle.regions.features.map((f) => {
      const p = f.properties;
      const candidates = [p.name, p.shortName, p.nameEn].map((c) => normalizeChinaProvinceName(c)).filter(Boolean);
      let visitors = 0;
      let rawRegionKey = "";
      let topCitiesLabel = "";
      for (const cand of candidates) {
        const hit = normRegionMap.get(cand);
        if (hit) {
          visitors = hit.visitors;
          rawRegionKey = hit.rawValue;
          const cList = citiesByProvince.get(cand);
          if (cList && cList.length > 0) {
            topCitiesLabel = [...cList]
              .sort((a, b) => b.visitors - a.visitors)
              .slice(0, 3)
              .map((x) => `${x.city} ${formatExactNumber(x.visitors)}`)
              .join("、");
          }
          break;
        }
      }
      if (visitors > maxProvV) maxProvV = visitors;
      if (visitors > 0) hitCount++;
      const selected = activeRegionNorm !== "" && candidates.includes(activeRegionNorm) ? 1 : 0;
      return { f, visitors, rawRegionKey, topCitiesLabel, selected };
    });

    const denom = Math.max(1, maxProvV);
    const fc: FeatureCollection<Geometry, EnrichedChinaProvinceProps> = {
      type: "FeatureCollection",
      features: prelim.map(({ f, visitors, rawRegionKey, topCitiesLabel, selected }) => ({
        ...f,
        properties: {
          ...f.properties,
          visitors,
          sharePct: totalVisitors > 0 ? (visitors / totalVisitors) * 100 : 0,
          ratio: visitors > 0 ? visitors / denom : 0,
          selected,
          rawRegionKey,
          topCitiesLabel,
        },
      })),
    };

    return { enrichedChinaRegions: fc, activeProvinceCount: hitCount };
  }, [chinaBundle, items, regionItems, cityItems, activeRegion, totalVisitors]);

  // 2D 中国省名标注：按缩放层级做空间避让，防止京津与港澳重影。
  const visibleProvinceLabels = useMemo(() => {
    if (mapMode !== "china-2d" || !showProvinceLabels || !chinaBundle) return [];
    const minDistDeg = mapZoom >= 5.0 ? 0.35 : mapZoom >= 4.0 ? 0.95 : 1.15;
    const picked: EnrichedChinaProvinceProps[] = [];
    for (const feat of enrichedChinaRegions.features) {
      const p = feat.properties;
      if (!p.shortName) continue;
      if (picked.some((k) => Math.hypot(k.lng - p.lng, k.lat - p.lat) < minDistDeg)) {
        continue;
      }
      picked.push(p);
    }
    return picked;
  }, [mapMode, showProvinceLabels, chinaBundle, enrichedChinaRegions, mapZoom]);

  // 3D 地球 Flight Paths：依据真实 IP 归属地城市坐标（缺城市时回落国家坐标）生成航线与微光锚点。
  const { activeHub, flightArcs, anchorGeoJSON, globeCenter } = useMemo(() => {
    const nodes: FlightNodeInput[] = [];
    const countriesWithCities = new Set<string>();

    for (const item of cityItems) {
      const cityName = item.value?.trim();
      if (!cityName || cityName === "(direct)" || item.visitors <= 0) continue;
      const lng = typeof item.longitude === "number" && Number.isFinite(item.longitude) ? item.longitude : NaN;
      const lat = typeof item.latitude === "number" && Number.isFinite(item.latitude) ? item.latitude : NaN;
      if (!Number.isFinite(lng) || !Number.isFinite(lat)) continue;

      const countryCode = (item.country ?? "").trim().toUpperCase();
      if (countryCode) countriesWithCities.add(countryCode);
      const geo = countryCode ? lookupCountryByAlpha2(countryCode) : null;

      nodes.push({
        key: `${countryCode}-${item.region ?? ""}-${cityName}`,
        name: cityName,
        region: (item.region ?? "").trim(),
        country: countryCode,
        countryNumericId: geo?.numericId ?? "",
        lng,
        lat,
        visitors: item.visitors,
        sharePct: totalVisitors > 0 ? (item.visitors / totalVisitors) * 100 : 0,
      });
    }

    for (const pt of countryPoints) {
      if (countriesWithCities.has(pt.geo.code)) continue;
      nodes.push({
        key: `country-${pt.geo.code}`,
        name: pt.geo.name,
        region: "",
        country: pt.geo.code,
        countryNumericId: pt.geo.numericId,
        lng: pt.geo.lng,
        lat: pt.geo.lat,
        visitors: pt.visitors,
        sharePct: pt.sharePct,
      });
    }

    nodes.sort((a, b) => b.visitors - a.visitors);
    const hub = nodes[0] ?? null;
    const arcs = buildVisitorFlightArcs(nodes, hub, 32);

    const anchorKeys = new Set<string>();
    const anchorFeatures: Feature<Point>[] = [];
    if (hub && arcs.length > 0) {
      anchorKeys.add(hub.key);
      anchorFeatures.push({
        type: "Feature",
        geometry: { type: "Point", coordinates: [hub.lng, hub.lat] },
        properties: { key: hub.key, name: hub.name, isHub: 1 },
      });
      for (const arc of arcs) {
        if (anchorKeys.has(arc.originKey)) continue;
        anchorKeys.add(arc.originKey);
        const node = nodes.find((n) => n.key === arc.originKey);
        if (!node) continue;
        anchorFeatures.push({
          type: "Feature",
          geometry: { type: "Point", coordinates: [node.lng, node.lat] },
          properties: { key: node.key, name: node.name, isHub: 0 },
        });
      }
    }

    return {
      activeHub: hub,
      flightArcs: arcs,
      anchorGeoJSON: { type: "FeatureCollection" as const, features: anchorFeatures },
      globeCenter: computeGlobeCenter(nodes, GLOBE_DEFAULT_CENTER),
    };
  }, [cityItems, countryPoints, totalVisitors]);

  const mapProjection = useMemo<ProjectionSpecification>(
    () => ({ type: mapMode === "world-3d" ? "globe" : "mercator" }),
    [mapMode],
  );

  // 缓存 Map.Arc 的样式对象引用，避免悬停重渲染时触发底层图层重建闪烁。
  const arcGlowPaint = useMemo<NonNullable<LineLayerSpecification["paint"]>>(
    () => ({
      "line-color": isDark ? "#fb923c" : "#f97316",
      "line-opacity": isDark ? 0.34 : 0.24,
      "line-width": 6.5,
      "line-blur": 4,
    }),
    [isDark],
  );

  const arcPaint = useMemo<NonNullable<LineLayerSpecification["paint"]>>(
    () => ({
      "line-color": isDark
        ? ["interpolate", ["linear"], ["get", "ratio"], 0, "#fdba74", 0.5, "#fb923c", 1, "#f97316"]
        : ["interpolate", ["linear"], ["get", "ratio"], 0, "#fb923c", 0.5, "#f97316", 1, "#ea580c"],
      "line-opacity": isDark ? 0.9 : 0.86,
      "line-width": ["interpolate", ["linear"], ["get", "ratio"], 0, 1.6, 1, 3.0],
    }),
    [isDark],
  );

  const arcHoverPaint = useMemo<NonNullable<LineLayerSpecification["paint"]>>(
    () => ({
      "line-color": isDark ? "#a78bfa" : "#7c3aed",
      "line-opacity": 1,
      "line-width": 4.2,
    }),
    [isDark],
  );

  const arcLayout = useMemo<NonNullable<LineLayerSpecification["layout"]>>(
    () => ({
      "line-cap": "round",
      "line-join": "round",
    }),
    [],
  );

  const handleArcHover = useCallback((ev: MapArcEvent<VisitorFlightArc> | null) => {
    if (!ev) {
      setHoveredArc(null);
      return;
    }
    setHoveredArc({
      arc: ev.arc,
      longitude: ev.longitude,
      latitude: ev.latitude,
    });
  }, []);

  const handleArcClick = useCallback(
    (ev: MapArcEvent<VisitorFlightArc>) => {
      setHoveredArc(null);
      if (ev.arc.originCountry) {
        onSelectCountry(ev.arc.originCountry);
      } else if (ev.arc.originName) {
        onSelectCity?.(ev.arc.originName);
      }
    },
    [onSelectCountry, onSelectCity],
  );

  const handleClickProvince = useCallback(
    (prov: EnrichedChinaProvinceProps) => {
      if (!onSelectRegion) return;
      onSelectRegion(prov.rawRegionKey || prov.shortName);
    },
    [onSelectRegion],
  );

  const renderFlightArcs = mapMode === "world-3d" && showFlightPaths && flightArcs.length > 0;
  const chinaSharePct = totalVisitors > 0 ? (chinaVisitors / totalVisitors) * 100 : 0;
  const activeCountryName = activeUpper ? (lookupCountryByAlpha2(activeUpper)?.name ?? activeUpper) : "";

  const mapCanvas = (
    <div
      className={`relative w-full ${embedded ? "h-[330px] overflow-hidden rounded-xl" : "h-[440px] sm:h-[470px]"} ${
        mapMode === "world-3d"
          ? "bg-[radial-gradient(ellipse_at_center,#ffffff_0%,#f1f5f9_70%,#e2e8f0_100%)] dark:bg-[radial-gradient(ellipse_at_center,#101d35_0%,#090f1d_65%,#050811_100%)]"
          : ""
      }`}
    >
          <GeoMap
            aria-label={
              mapMode === "china-2d"
                ? "中国省级行政区访客热力地图"
                : mapMode === "world-3d"
                  ? "全球访客 3D 地球与流量飞线地图"
                  : "全球国家访客热力分布地图"
            }
            workerUrl={maplibreWorkerUrl}
            styles={{ light: LIGHT_MAP_STYLE, dark: DARK_MAP_STYLE }}
            projection={mapProjection}
            center={WORLD_2D_CENTER}
            zoom={WORLD_2D_ZOOM}
            minZoom={0.8}
            maxZoom={7}
            dragRotate={mapMode === "world-3d"}
            pitchWithRotate={mapMode === "world-3d"}
            attributionControl={false}
            className="h-full w-full"
          >
            <VisitorMapController
              mapMode={mapMode}
              isDark={isDark}
              geojson={choroplethGeoJSON}
              hoveredCountryKey={hoverCountry?.featureKey ?? ""}
              chinaBundle={chinaBundle}
              enrichedChinaRegions={enrichedChinaRegions}
              hoveredProvinceId={hoveredProvince?.id ?? ""}
              showFlightPaths={showFlightPaths}
              flightArcs={flightArcs}
              anchorGeoJSON={anchorGeoJSON}
              autoSpin={autoSpin}
              hasHoveredArc={Boolean(hoveredArc)}
              globeCenter={globeCenter}
              onSelectCountryCode={onSelectCountry}
              onHoverCountry={setHoverCountry}
              onHoverProvince={setHoveredProvince}
              onClickProvince={handleClickProvince}
              onZoomSettled={setMapZoom}
            />

            {/* 3D 地球 Flight Paths：使用 HeroUI Pro Map.Arc 渲染底层辉光与交互式主航线（置于微光锚点之下）。 */}
            {renderFlightArcs && (
              <>
                <GeoMap.Arc
                  id="visitor-flight-glow"
                  beforeId={FLIGHT_ANCHOR_GLOW_ID}
                  data={flightArcs}
                  curvature={FLIGHT_ARC_CURVATURE}
                  samples={72}
                  interactive={false}
                  paint={arcGlowPaint}
                  layout={arcLayout}
                />
                <GeoMap.Arc
                  id="visitor-flight-paths"
                  beforeId={FLIGHT_ANCHOR_GLOW_ID}
                  data={flightArcs}
                  curvature={FLIGHT_ARC_CURVATURE}
                  samples={72}
                  interactive
                  paint={arcPaint}
                  hoverPaint={arcHoverPaint}
                  layout={arcLayout}
                  onHover={handleArcHover}
                  onClick={handleArcClick}
                />
              </>
            )}

            {/* 悬停任意 3D 飞线时弹出 HeroUI Pro Popup 展示起止城市与航距。 */}
            {renderFlightArcs && hoveredArc && (
              <GeoMap.Popup
                longitude={hoveredArc.longitude}
                latitude={hoveredArc.latitude}
                offset={12}
                closeButton={false}
              >
                <div className="min-w-[180px] space-y-1 text-xs">
                  <div className="font-semibold text-foreground">
                    {hoveredArc.arc.originName} → {hoveredArc.arc.hubName}
                  </div>
                  {(hoveredArc.arc.originRegion || hoveredArc.arc.originCountry) && (
                    <div className="text-[11px] text-muted">
                      {[
                        hoveredArc.arc.originRegion
                          ? formatRegionShortName(hoveredArc.arc.originRegion, hoveredArc.arc.originCountry)
                          : "",
                        hoveredArc.arc.originCountry,
                      ]
                        .filter(Boolean)
                        .join(" · ")}
                    </div>
                  )}
                  <div className="flex items-center justify-between gap-3 pt-0.5 tabular-nums text-foreground">
                    <span>
                      {formatExactNumber(hoveredArc.arc.visitors)} 访客 ({formatPercent(hoveredArc.arc.sharePct, 1)})
                    </span>
                    <span className="text-[11px] text-muted">
                      约 {formatExactNumber(hoveredArc.arc.distanceKm)} km
                    </span>
                  </div>
                  <div className="text-[11px] text-muted">点击飞线按来源国家筛选</div>
                </div>
              </GeoMap.Popup>
            )}

            {/* 2D 中国视图：纯省级行政区名称标注（全局无数字气泡）。 */}
            {visibleProvinceLabels.map((prov) => {
              const isActive = prov.id === hoveredProvince?.id || prov.selected === 1;
              const hasTraffic = prov.visitors > 0;
              return (
                <GeoMap.Marker
                  key={`cn-prov-${prov.id}`}
                  longitude={prov.lng}
                  latitude={prov.lat}
                  className="pointer-events-none"
                >
                  <GeoMap.MarkerContent className="pointer-events-none">
                    <span
                      className={`pointer-events-none select-none whitespace-nowrap text-[10px] leading-none tracking-tight ${
                        isActive || hasTraffic
                          ? "font-semibold text-slate-950 dark:text-white"
                          : "font-medium text-slate-700/85 dark:text-slate-300/80"
                      }`}
                      style={{
                        textShadow: isDark
                          ? "0 0 4px rgba(9, 15, 29, 0.96), 0 1px 2px rgba(0, 0, 0, 0.85)"
                          : "0 0 3px rgba(255, 255, 255, 0.95), 0 0 5px rgba(255, 255, 255, 0.9), 0 1px 2px rgba(15, 23, 42, 0.16)",
                      }}
                    >
                      {prov.shortName}
                    </span>
                  </GeoMap.MarkerContent>
                </GeoMap.Marker>
              );
            })}

            <GeoMap.Controls position="bottom-right">
              <GeoMap.ZoomControl
                variant="ghost"
                className="overflow-hidden rounded-3xl border border-border/80 bg-surface/95 shadow-sm backdrop-blur-md"
                zoomInLabel="放大地图"
                zoomOutLabel="缩小地图"
              />
              {mapMode === "world-3d" && (
                <>
                  <GeoMap.CompassControl
                    variant="ghost"
                    className="overflow-hidden rounded-3xl border border-border/80 bg-surface/95 shadow-sm backdrop-blur-md"
                    label="重置正北视角"
                  />
                  <GeoMap.ControlGroup
                    variant="ghost"
                    className="overflow-hidden rounded-3xl border border-border/80 bg-surface/95 shadow-sm backdrop-blur-md"
                  >
                    <GeoMap.ControlButton
                      label={autoSpin ? "暂停地球自转" : "开启地球自转"}
                      onPress={() => setAutoSpin((v) => !v)}
                    >
                      {autoSpin ? <PauseIcon className="h-3.5 w-3.5" /> : <PlayIcon className="h-3.5 w-3.5" />}
                    </GeoMap.ControlButton>
                  </GeoMap.ControlGroup>
                </>
              )}
              <GeoMap.FullscreenControl
                variant="ghost"
                className="overflow-hidden rounded-3xl border border-border/80 bg-surface/95 shadow-sm backdrop-blur-md"
                label="全屏查看地图"
              />
            </GeoMap.Controls>
          </GeoMap>

          {/* 底部极简信息浮条：仅展示悬停数据与当前地理筛选清除入口。 */}
          <div className="pointer-events-none absolute inset-x-3 bottom-3 z-10 flex items-end justify-between pr-14">
            <Surface
              variant="secondary"
              className="pointer-events-auto flex flex-wrap items-center gap-2 rounded-xl border border-separator/70 bg-surface/90 px-3 py-1.5 text-xs shadow-sm backdrop-blur-md"
            >
              <div className="flex items-center gap-1.5 text-muted">
                <GlobeIcon className="h-3.5 w-3.5 shrink-0 text-accent" />
                {mapMode === "china-2d" ? (
                  hoveredProvince ? (
                    <span className="text-foreground tabular-nums">
                      <span className="font-medium">{hoveredProvince.name}</span>
                      {hoveredProvince.visitors > 0
                        ? ` · ${formatExactNumber(hoveredProvince.visitors)} 访客 (${formatPercent(hoveredProvince.sharePct, 1)})`
                        : " · 暂无访客"}
                      {hoveredProvince.topCitiesLabel && (
                        <span className="text-muted"> · {hoveredProvince.topCitiesLabel}</span>
                      )}
                      {onSelectRegion && <span className="text-muted"> · 点击筛选</span>}
                    </span>
                  ) : (
                    <span>悬停查看各省/直辖市访客热力，点击按省筛选</span>
                  )
                ) : hoverCountry ? (
                  <span className="text-foreground tabular-nums">
                    <span className="font-medium">{hoverCountry.name}</span>
                    {hoverCountry.code ? ` (${hoverCountry.code})` : ""}
                    {hoverCountry.visitors > 0
                      ? ` · ${formatExactNumber(hoverCountry.visitors)} 访客 (${formatPercent(hoverCountry.sharePct, 1)})`
                      : " · 暂无访客"}
                    {hoverCountry.code && <span className="text-muted"> · 点击筛选</span>}
                  </span>
                ) : mapMode === "world-3d" && renderFlightArcs && activeHub ? (
                  <span className="tabular-nums">
                    汇聚中心：<span className="font-medium text-foreground">{activeHub.name}</span>（
                    {flightArcs.length} 条飞线）· 拖拽旋转地球，悬停飞线查看航距
                  </span>
                ) : mapMode === "world-3d" ? (
                  <span>拖拽旋转 3D 地球，点击国家按地区筛选</span>
                ) : (
                  <span>悬停查看各国访客分布，点击按国家筛选</span>
                )}
              </div>

              {mapMode === "china-2d" && activeRegion && onSelectRegion && (
                <Button size="sm" variant="ghost" onPress={() => onSelectRegion(activeRegion)}>
                  <CloseIcon className="h-3.5 w-3.5" />
                  <span>清除筛选</span>
                </Button>
              )}
              {mapMode !== "china-2d" && activeUpper && (
                <Button size="sm" variant="ghost" onPress={() => onSelectCountry(activeUpper)}>
                  <CloseIcon className="h-3.5 w-3.5" />
                  <span>清除筛选</span>
                </Button>
              )}
            </Surface>
          </div>
        </div>
  );

  const controlsBar = (
    <div className="flex flex-wrap items-center gap-2">
      {!embedded && (
        <Widget.Legend className="hidden lg:flex">
          <Widget.LegendItem color={isDark ? "#1e3a6e" : "#c7d9fd"}>低</Widget.LegendItem>
          <Widget.LegendItem color={isDark ? "#2553a8" : "#6b9cf8"}>中</Widget.LegendItem>
          <Widget.LegendItem color={isDark ? "#3b76f6" : "#2563eb"}>高</Widget.LegendItem>
          {renderFlightArcs && (
            <Widget.LegendItem color={isDark ? "#fb923c" : "#ea580c"}>流量飞线</Widget.LegendItem>
          )}
        </Widget.Legend>
      )}

      {mapMode === "china-2d" && (
        <ToggleButton
          size="sm"
          aria-label="开关省级名称标注"
          isSelected={showProvinceLabels}
          onChange={setShowProvinceLabels}
        >
          省名
        </ToggleButton>
      )}

      {mapMode === "world-3d" && flightArcs.length > 0 && (
        <ToggleButton
          size="sm"
          aria-label="开关 3D 访客飞线"
          isSelected={showFlightPaths}
          onChange={(selected) => {
            setShowFlightPaths(selected);
            if (!selected) setHoveredArc(null);
          }}
        >
          飞线
        </ToggleButton>
      )}

      <ToggleButtonGroup
        aria-label="切换地图视图模式"
        size="sm"
        selectionMode="single"
        disallowEmptySelection
        selectedKeys={new Set([mapMode])}
        onSelectionChange={(keys) => {
          const next = [...keys][0];
          if (next === "world-2d" || next === "china-2d" || next === "world-3d") {
            handleChangeMapMode(next);
          }
        }}
      >
        <ToggleButton id="world-2d">2D 世界</ToggleButton>
        <ToggleButton id="china-2d">2D 中国</ToggleButton>
        <ToggleButton id="world-3d">3D 地球</ToggleButton>
      </ToggleButtonGroup>
    </div>
  );

  const summaryChips = (
    <div className="flex flex-wrap items-center gap-2">
      {mapMode === "china-2d" ? (
        <>
          {!embedded && <Widget.Title>{titlePrefix ? `中国${titlePrefix}访客分布` : "中国访客分布"}</Widget.Title>}
          <Chip size="sm" variant="soft" color={chinaVisitors > 0 ? "accent" : "default"}>
            <Chip.Label className="tabular-nums">
              {formatExactNumber(chinaVisitors)} 访客
              {chinaVisitors > 0 ? ` · ${formatPercent(chinaSharePct, 1)}` : ""}
            </Chip.Label>
          </Chip>
          <Chip size="sm" variant="soft" color={activeProvinceCount > 0 ? "success" : "default"}>
            <Chip.Label className="tabular-nums">
              {activeProvinceCount > 0
                ? `${activeProvinceCount} 个省/直辖市有访客`
                : `${chinaBundle?.regionCount ?? 34} 个省级行政区`}
            </Chip.Label>
          </Chip>
          {chinaLoading && <Spinner size="sm" color="accent" aria-label="加载中国省级地图" />}
          {activeRegion && (
            <Chip size="sm" variant="soft" color="warning">
              <Chip.Label>已筛选：{formatRegionDisplayName(activeRegion)}</Chip.Label>
            </Chip>
          )}
        </>
      ) : (
        <>
          {!embedded && (
            <Widget.Title>
              {mapMode === "world-3d"
                ? titlePrefix
                  ? `${titlePrefix}访客 3D 航线地球`
                  : "全球访客 3D 地球"
                : titlePrefix
                  ? `${titlePrefix}访客分布`
                  : "全球访客分布"}
            </Widget.Title>
          )}
          <Chip size="sm" variant="soft" color={countryPoints.length > 0 ? "accent" : "default"}>
            <Chip.Label className="tabular-nums">
              {countryPoints.length > 0
                ? `${countryPoints.length} 个国家/地区有访客`
                : "暂无定位访客"}
            </Chip.Label>
          </Chip>
          {renderFlightArcs && (
            <Chip size="sm" variant="soft" color="warning">
              <Chip.Label className="tabular-nums">{flightArcs.length} 条流量飞线</Chip.Label>
            </Chip>
          )}
          {activeUpper && (
            <Chip size="sm" variant="soft" color="warning">
              <Chip.Label>已筛选：{activeCountryName}</Chip.Label>
            </Chip>
          )}
        </>
      )}
    </div>
  );

  if (embedded) {
    return (
      <div className="flex flex-col gap-2.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          {summaryChips}
          {controlsBar}
        </div>
        {mapCanvas}
      </div>
    );
  }

  return (
    <Widget>
      <Widget.Header className="flex-wrap gap-2 py-2.5">
        {summaryChips}
        {controlsBar}
      </Widget.Header>
      <Widget.Content style={{ padding: 0 }}>{mapCanvas}</Widget.Content>
    </Widget>
  );
}

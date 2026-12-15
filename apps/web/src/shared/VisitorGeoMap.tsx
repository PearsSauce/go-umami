import { Map as GeoMap, useMap } from "@heroui-pro/react/map";
import { Widget } from "@heroui-pro/react/widget";
import { Button, Chip, Spinner, Surface, ToggleButton, ToggleButtonGroup } from "@heroui/react";
import type { Feature, FeatureCollection, Geometry, Position } from "geojson";
import type {
  ExpressionSpecification,
  FilterSpecification,
  GeoJSONSource,
  MapLayerMouseEvent,
  StyleSpecification,
} from "maplibre-gl";
import maplibreWorkerUrl from "maplibre-gl/dist/maplibre-gl-worker.mjs?url";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { feature as topoToGeo } from "topojson-client";
import type { GeometryCollection, Topology } from "topojson-specification";
import worldAtlas from "world-atlas/countries-50m.json";

import type { MetricItem } from "./apiClient";
import {
  type CountryGeoEntry,
  type LngLatBoundsTuple,
  lookupCountryByAlpha2,
  lookupCountryByNumericId,
} from "./countryGeo";
import { formatExactNumber, formatPercent, formatShortNumber } from "./dateRange";
import {
  type Admin1Bundle,
  type Admin1RegionProps,
  type CityPoint,
  type CountryHydrology,
  GRATICULE_GEOJSON,
  buildCitiesGeoJSON,
  hasAdmin1Support,
  loadAdmin1Bundle,
  loadCountryCities,
  loadCountryHydrology,
} from "./geoDetailLoader";
import { ChevronLeftIcon, FilterIcon, GlobeIcon } from "./icons";

export interface VisitorGeoMapProps {
  items: MetricItem[];
  totalVisitors: number;
  activeCountry?: string;
  onSelectCountry: (countryCode: string) => void;
}

type IsolateMode = "solo" | "context";
type LabelMode = "admin1" | "cities" | "off";

interface CountryFeatureProps {
  featureKey: string;
  numericId: string;
  name: string;
  code: string;
  visitors: number;
  ratio: number;
  selected: number;
  focused: number;
}

interface CountryFocusTarget {
  featureKey: string;
  numericId: string;
  code: string;
  name: string;
  lng: number;
  lat: number;
  bounds: LngLatBoundsTuple;
}

interface ResolvedCountryPoint {
  geo: CountryGeoEntry;
  visitors: number;
  sharePct: number;
  ratio: number;
}

interface HoverCountryPreview {
  featureKey: string;
  name: string;
  code: string;
  visitors: number;
}

interface HoveredCityPreview {
  nameZh: string;
  nameEn: string;
  isCapital: boolean;
}

const GLOBAL_CENTER: [number, number] = [20, 22];
const GLOBAL_ZOOM = 1.15;

const EMPTY_FC: FeatureCollection<Geometry> = {
  type: "FeatureCollection",
  features: [],
};

// Natural Earth 50m 将中国大陆与港澳台拆分为独立要素，展开中国版图时按完整领土集合展示。
const SOLO_TERRITORY_GROUPS: Record<string, string[]> = {
  "156": ["156", "158", "344", "446"],
};

function getSoloTerritoryKeys(featureKey: string): string[] {
  return SOLO_TERRITORY_GROUPS[featureKey] ?? [featureKey];
}

function collectBounds(coords: Position[]): [number, number, number, number] {
  let minLng = Infinity;
  let maxLng = -Infinity;
  let minLat = Infinity;
  let maxLat = -Infinity;
  for (const pos of coords) {
    const lng = pos[0] ?? 0;
    const lat = pos[1] ?? 0;
    if (lng < minLng) minLng = lng;
    if (lng > maxLng) maxLng = lng;
    if (lat < minLat) minLat = lat;
    if (lat > maxLat) maxLat = lat;
  }
  return [minLng, minLat, maxLng, maxLat];
}

// 为未配置精选主领土包围盒的国家自动计算几何包围盒；当跨国际日期变更线导致经度跨度超过 160 度时取主陆多边形。
function computeGeometryBounds(geometry: Geometry): LngLatBoundsTuple {
  let minLng = Infinity;
  let maxLng = -Infinity;
  let minLat = Infinity;
  let maxLat = -Infinity;

  if (geometry.type === "Polygon") {
    const ring = geometry.coordinates[0] ?? [];
    [minLng, minLat, maxLng, maxLat] = collectBounds(ring);
  } else if (geometry.type === "MultiPolygon") {
    const allOuter: Position[] = [];
    let mainRing: Position[] = [];
    for (const poly of geometry.coordinates) {
      const outer = poly[0] ?? [];
      if (outer.length > mainRing.length) {
        mainRing = outer;
      }
      for (const p of outer) {
        allOuter.push(p);
      }
    }
    const combined = collectBounds(allOuter);
    if (combined[2] - combined[0] > 160 && mainRing.length > 0) {
      [minLng, minLat, maxLng, maxLat] = collectBounds(mainRing);
    } else {
      [minLng, minLat, maxLng, maxLat] = combined;
    }
  }

  if (!Number.isFinite(minLng) || !Number.isFinite(minLat)) {
    return [[-10, -10], [10, 10]];
  }
  const lngPad = Math.max(0.25, (maxLng - minLng) * 0.04);
  const latPad = Math.max(0.25, (maxLat - minLat) * 0.04);
  return [
    [Math.max(-179.5, minLng - lngPad), Math.max(-80, minLat - latPad)],
    [Math.min(179.5, maxLng + lngPad), Math.min(82, maxLat + latPad)],
  ];
}

// 预解析 Natural Earth 50m 离线世界矢量边界（剔除南极洲 010），并构建全国家包围盒索引，零外部瓦片依赖。
const { BASE_WORLD_GEOJSON, FOCUS_TARGET_BY_KEY } = (() => {
  const topology = worldAtlas as unknown as Topology<{ countries: GeometryCollection<{ name?: string }> }>;
  const raw = topoToGeo(topology, topology.objects.countries) as FeatureCollection<Geometry, { name?: string }>;

  const features: Feature<Geometry, CountryFeatureProps>[] = [];
  const targets = new Map<string, CountryFocusTarget>();

  raw.features.forEach((f, idx) => {
    const rawId = f.id;
    const numericId = rawId !== undefined && rawId !== null ? String(rawId).padStart(3, "0") : "";
    if (numericId === "010") return;

    const rawName = f.properties?.name?.trim() ?? "";
    const featureKey = numericId || `ext:${rawName || idx}`;
    const geoEntry = numericId ? lookupCountryByNumericId(numericId) : null;
    const displayName = geoEntry?.name ?? (rawName || "未知区域");
    const code = geoEntry?.code ?? "";

    features.push({
      ...f,
      properties: {
        featureKey,
        numericId,
        name: displayName,
        code,
        visitors: 0,
        ratio: 0,
        selected: 0,
        focused: 0,
      },
    });

    if (!targets.has(featureKey)) {
      const bounds = geoEntry?.focusBounds ?? computeGeometryBounds(f.geometry);
      const lng = geoEntry?.lng ?? (bounds[0][0] + bounds[1][0]) / 2;
      const lat = geoEntry?.lat ?? (bounds[0][1] + bounds[1][1]) / 2;
      targets.set(featureKey, {
        featureKey,
        numericId,
        code,
        name: displayName,
        lng,
        lat,
        bounds,
      });
    }
  });

  return {
    BASE_WORLD_GEOJSON: {
      type: "FeatureCollection" as const,
      features,
    },
    FOCUS_TARGET_BY_KEY: targets,
  };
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
          "line-opacity": isDark ? 0.16 : 0.22,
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
const SOLO_GLOW_ID = "visitor-solo-glow";
const CHOROPLETH_FILL_ID = "visitor-choropleth-fill";
const CHOROPLETH_OUTLINE_ID = "visitor-choropleth-outline";

const ADMIN1_REGIONS_SRC = "admin1-regions-src";
const ADMIN1_INTERNAL_SRC = "admin1-internal-src";
const ADMIN1_OUTER_SRC = "admin1-outer-src";
const ADMIN1_EXTRA_SRC = "admin1-extra-src";
const HYDRO_LAKES_SRC = "hydro-lakes-src";
const HYDRO_RIVERS_SRC = "hydro-rivers-src";
const CITIES_SRC = "cities-src";

const ADMIN1_GLOW_ID = "admin1-outer-glow";
const ADMIN1_FILL_ID = "admin1-regions-fill";
const HYDRO_LAKES_FILL_ID = "hydro-lakes-fill";
const HYDRO_LAKES_LINE_ID = "hydro-lakes-line";
const HYDRO_RIVERS_LINE_ID = "hydro-rivers-line";
const ADMIN1_INTERNAL_ID = "admin1-internal-borders";
const ADMIN1_HOVER_OUTLINE_ID = "admin1-hover-outline";
const ADMIN1_OUTER_ID = "admin1-outer-border";
const ADMIN1_EXTRA_ID = "admin1-extra-lines";
const CITIES_CIRCLE_ID = "cities-circle-layer";

function detectDarkTheme(): boolean {
  if (typeof document === "undefined") return false;
  const el = document.documentElement;
  const attr = el.getAttribute("data-theme");
  return attr === "dark" || Boolean(attr?.endsWith("-dark")) || el.classList.contains("dark");
}

function buildAdmin1FillColor(
  isDark: boolean,
  hasTraffic: boolean,
  isFiltered: boolean,
  activeRegionId: string,
): ExpressionSpecification {
  const palette: [string, string, string, string] = isFiltered
    ? isDark
      ? ["#452e0d", "#523711", "#604115", "#6e4b19"]
      : ["#fef3c7", "#fde89f", "#fcdd7d", "#fbd25f"]
    : hasTraffic
      ? isDark
        ? ["#152e52", "#1a3763", "#1f4173", "#254b84"]
        : ["#dbeafe", "#cfe4fe", "#c3dcfe", "#b6d4fd"]
      : isDark
        ? ["#162235", "#1b2940", "#21314c", "#263958"]
        : ["#ebf1fa", "#e1eaf8", "#d7e3f5", "#cddcf2"];

  const highlightColor = isFiltered
    ? isDark
      ? "#d97706"
      : "#f59e0b"
    : isDark
      ? "#3b82f6"
      : "#60a5fa";

  return [
    "case",
    ["==", ["get", "id"], activeRegionId],
    highlightColor,
    [
      "match",
      ["get", "tone"],
      0,
      palette[0],
      1,
      palette[1],
      2,
      palette[2],
      palette[3],
    ],
  ];
}

interface VisitorMapControllerProps {
  geojson: FeatureCollection<Geometry, CountryFeatureProps>;
  focusedTarget: CountryFocusTarget | null;
  focusedVisitors: number;
  isFilteredToFocused: boolean;
  isolateMode: IsolateMode;
  admin1: Admin1Bundle | null;
  hydrology: CountryHydrology | null;
  citiesGeoJSON: FeatureCollection<Geometry>;
  activeRegionId: string;
  onFocusFeature: (featureKey: string) => void;
  onHoverCountry: (preview: HoverCountryPreview | null) => void;
  onHoverRegion: (region: Admin1RegionProps | null) => void;
  onPinRegion: (region: Admin1RegionProps | null) => void;
  onHoverCity: (city: HoveredCityPreview | null) => void;
  onZoomSettled: (zoom: number) => void;
}

function VisitorMapController({
  geojson,
  focusedTarget,
  focusedVisitors,
  isFilteredToFocused,
  isolateMode,
  admin1,
  hydrology,
  citiesGeoJSON,
  activeRegionId,
  onFocusFeature,
  onHoverCountry,
  onHoverRegion,
  onPinRegion,
  onHoverCity,
  onZoomSettled,
}: VisitorMapControllerProps) {
  const { map, isLoaded } = useMap();
  const prevFocusedKeyRef = useRef<string | null>(null);
  const geojsonRef = useRef(geojson);
  geojsonRef.current = geojson;
  const admin1Ref = useRef(admin1);
  admin1Ref.current = admin1;

  // 在样式加载完成（含浅深色主题切换触发 setStyle 重建）后挂载全部自定义数据源、图层并绑定交互。
  useEffect(() => {
    if (!map || !isLoaded) return;

    const isDark = detectDarkTheme();

    const ensureSource = (id: string, data: FeatureCollection<Geometry> | Feature<Geometry>) => {
      if (!map.getSource(id)) {
        map.addSource(id, { type: "geojson", data });
      }
    };

    ensureSource(CHOROPLETH_SOURCE_ID, geojsonRef.current);
    ensureSource(ADMIN1_REGIONS_SRC, admin1Ref.current?.regions ?? EMPTY_FC);
    ensureSource(ADMIN1_INTERNAL_SRC, admin1Ref.current?.internalBorders ?? EMPTY_FC);
    ensureSource(ADMIN1_OUTER_SRC, admin1Ref.current?.outerBorder ?? EMPTY_FC);
    ensureSource(ADMIN1_EXTRA_SRC, admin1Ref.current?.extraLines ?? EMPTY_FC);
    ensureSource(HYDRO_LAKES_SRC, EMPTY_FC);
    ensureSource(HYDRO_RIVERS_SRC, EMPTY_FC);
    ensureSource(CITIES_SRC, EMPTY_FC);

    if (!map.getLayer(SOLO_GLOW_ID)) {
      map.addLayer({
        id: SOLO_GLOW_ID,
        type: "line",
        source: CHOROPLETH_SOURCE_ID,
        filter: ["==", ["get", "focused"], 1],
        paint: {
          "line-color": isDark ? "#60a5fa" : "#3b82f6",
          "line-width": 9,
          "line-blur": 7,
          "line-opacity": isDark ? 0.32 : 0.22,
        },
      });
    }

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
            [
              "interpolate",
              ["linear"],
              ["get", "ratio"],
              0.01,
              "#93c5fd",
              0.5,
              "#3b82f6",
              1,
              "#1d4ed8",
            ],
            isDark ? "#1e3a5f" : "#bfdbfe",
          ],
          "fill-opacity": 0.85,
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
            isDark ? "#60a5fa" : "#2563eb",
          ],
          "line-width": [
            "case",
            ["==", ["get", "focused"], 1],
            1.8,
            ["==", ["get", "selected"], 1],
            1.6,
            0.9,
          ],
        },
      });
    }

    // 单国详图：省/州级行政区划外光晕、分色填充、水系湖泊、内部省/州界、外轮廓国界与城市点位。
    if (!map.getLayer(ADMIN1_GLOW_ID)) {
      map.addLayer({
        id: ADMIN1_GLOW_ID,
        type: "line",
        source: ADMIN1_OUTER_SRC,
        paint: {
          "line-color": isDark ? "#60a5fa" : "#3b82f6",
          "line-width": 9,
          "line-blur": 7,
          "line-opacity": isDark ? 0.34 : 0.24,
        },
      });
    }

    if (!map.getLayer(ADMIN1_FILL_ID)) {
      map.addLayer({
        id: ADMIN1_FILL_ID,
        type: "fill",
        source: ADMIN1_REGIONS_SRC,
        paint: {
          "fill-color": isDark ? "#1b2940" : "#dbeafe",
          "fill-opacity": 0.96,
        },
      });
    }

    if (!map.getLayer(HYDRO_LAKES_FILL_ID)) {
      map.addLayer({
        id: HYDRO_LAKES_FILL_ID,
        type: "fill",
        source: HYDRO_LAKES_SRC,
        paint: {
          "fill-color": isDark ? "#0b1a2e" : "#93c5fd",
          "fill-opacity": isDark ? 0.88 : 0.65,
        },
      });
    }

    if (!map.getLayer(HYDRO_LAKES_LINE_ID)) {
      map.addLayer({
        id: HYDRO_LAKES_LINE_ID,
        type: "line",
        source: HYDRO_LAKES_SRC,
        paint: {
          "line-color": isDark ? "#38bdf8" : "#60a5fa",
          "line-width": 0.7,
          "line-opacity": isDark ? 0.55 : 0.75,
        },
      });
    }

    if (!map.getLayer(HYDRO_RIVERS_LINE_ID)) {
      map.addLayer({
        id: HYDRO_RIVERS_LINE_ID,
        type: "line",
        source: HYDRO_RIVERS_SRC,
        layout: {
          "line-cap": "round",
          "line-join": "round",
        },
        paint: {
          "line-color": isDark ? "#38bdf8" : "#3b82f6",
          "line-width": 1.05,
          "line-opacity": isDark ? 0.44 : 0.45,
        },
      });
    }

    if (!map.getLayer(ADMIN1_INTERNAL_ID)) {
      map.addLayer({
        id: ADMIN1_INTERNAL_ID,
        type: "line",
        source: ADMIN1_INTERNAL_SRC,
        layout: {
          "line-join": "round",
        },
        paint: {
          "line-color": isDark ? "#93c5fd" : "#ffffff",
          "line-width": isDark ? 0.85 : 1.05,
          "line-opacity": isDark ? 0.36 : 0.92,
        },
      });
    }

    if (!map.getLayer(ADMIN1_HOVER_OUTLINE_ID)) {
      map.addLayer({
        id: ADMIN1_HOVER_OUTLINE_ID,
        type: "line",
        source: ADMIN1_REGIONS_SRC,
        filter: ["==", ["get", "id"], ""],
        paint: {
          "line-color": isDark ? "#93c5fd" : "#1d4ed8",
          "line-width": 2,
          "line-opacity": 0.95,
        },
      });
    }

    if (!map.getLayer(ADMIN1_OUTER_ID)) {
      map.addLayer({
        id: ADMIN1_OUTER_ID,
        type: "line",
        source: ADMIN1_OUTER_SRC,
        layout: {
          "line-join": "round",
        },
        paint: {
          "line-color": isDark ? "#60a5fa" : "#2563eb",
          "line-width": 1.85,
          "line-opacity": 0.95,
        },
      });
    }

    if (!map.getLayer(ADMIN1_EXTRA_ID)) {
      map.addLayer({
        id: ADMIN1_EXTRA_ID,
        type: "line",
        source: ADMIN1_EXTRA_SRC,
        paint: {
          "line-color": isDark ? "#60a5fa" : "#2563eb",
          "line-width": 1.2,
          "line-dasharray": [4, 3],
          "line-opacity": 0.68,
        },
      });
    }

    if (!map.getLayer(CITIES_CIRCLE_ID)) {
      map.addLayer({
        id: CITIES_CIRCLE_ID,
        type: "circle",
        source: CITIES_SRC,
        paint: {
          "circle-radius": ["case", ["==", ["get", "isCap"], 1], 4.2, 2.7],
          "circle-color": [
            "case",
            ["==", ["get", "isCap"], 1],
            isDark ? "#f87171" : "#dc2626",
            isDark ? "#93c5fd" : "#1d4ed8",
          ],
          "circle-stroke-color": isDark ? "#0d1117" : "#ffffff",
          "circle-stroke-width": ["case", ["==", ["get", "isCap"], 1], 1.6, 1.2],
        },
      });
    }

    let lastCountryKey = "";
    let lastRegionId = "";
    let lastCityName = "";

    const handleLandClick = (ev: MapLayerMouseEvent) => {
      const key = ev.features?.[0]?.properties?.featureKey;
      if (typeof key === "string" && key.length > 0) {
        onFocusFeature(key);
      }
    };

    const handleLandMove = (ev: MapLayerMouseEvent) => {
      const props = ev.features?.[0]?.properties;
      const key = typeof props?.featureKey === "string" ? props.featureKey : "";
      if (!key) return;
      map.getCanvas().style.cursor = "pointer";
      if (key === lastCountryKey) return;
      lastCountryKey = key;
      const match = geojsonRef.current.features.find((f) => f.properties.featureKey === key);
      onHoverCountry({
        featureKey: key,
        name: match?.properties.name ?? (typeof props?.name === "string" ? props.name : ""),
        code: match?.properties.code ?? (typeof props?.code === "string" ? props.code : ""),
        visitors: match?.properties.visitors ?? 0,
      });
    };

    const handleLandLeave = () => {
      map.getCanvas().style.cursor = "";
      if (lastCountryKey !== "") {
        lastCountryKey = "";
        onHoverCountry(null);
      }
    };

    const resolveRegionFromEvent = (ev: MapLayerMouseEvent): Admin1RegionProps | null => {
      const rid = ev.features?.[0]?.properties?.id;
      if (typeof rid !== "string" || !rid) return null;
      return admin1Ref.current?.regions.features.find((f) => f.properties.id === rid)?.properties ?? null;
    };

    const handleRegionMove = (ev: MapLayerMouseEvent) => {
      const reg = resolveRegionFromEvent(ev);
      if (!reg) return;
      map.getCanvas().style.cursor = "pointer";
      if (reg.id === lastRegionId) return;
      lastRegionId = reg.id;
      onHoverRegion(reg);
    };

    const handleRegionLeave = () => {
      map.getCanvas().style.cursor = "";
      if (lastRegionId !== "") {
        lastRegionId = "";
        onHoverRegion(null);
      }
    };

    const handleRegionClick = (ev: MapLayerMouseEvent) => {
      const reg = resolveRegionFromEvent(ev);
      if (reg) {
        onPinRegion(reg);
      }
    };

    const handleCityMove = (ev: MapLayerMouseEvent) => {
      const props = ev.features?.[0]?.properties;
      const zh = typeof props?.nameZh === "string" ? props.nameZh : "";
      if (!zh) return;
      map.getCanvas().style.cursor = "pointer";
      if (zh === lastCityName) return;
      lastCityName = zh;
      onHoverCity({
        nameZh: zh,
        nameEn: typeof props?.nameEn === "string" ? props.nameEn : "",
        isCapital: Number(props?.isCap ?? 0) === 1,
      });
    };

    const handleCityLeave = () => {
      if (lastCityName !== "") {
        lastCityName = "";
        onHoverCity(null);
      }
    };

    const handleZoomEnd = () => {
      onZoomSettled(map.getZoom());
    };

    map.on("click", "land-fill", handleLandClick);
    map.on("mousemove", "land-fill", handleLandMove);
    map.on("mouseleave", "land-fill", handleLandLeave);
    map.on("mousemove", ADMIN1_FILL_ID, handleRegionMove);
    map.on("mouseleave", ADMIN1_FILL_ID, handleRegionLeave);
    map.on("click", ADMIN1_FILL_ID, handleRegionClick);
    map.on("mousemove", CITIES_CIRCLE_ID, handleCityMove);
    map.on("mouseleave", CITIES_CIRCLE_ID, handleCityLeave);
    map.on("zoomend", handleZoomEnd);

    return () => {
      map.off("click", "land-fill", handleLandClick);
      map.off("mousemove", "land-fill", handleLandMove);
      map.off("mouseleave", "land-fill", handleLandLeave);
      map.off("mousemove", ADMIN1_FILL_ID, handleRegionMove);
      map.off("mouseleave", ADMIN1_FILL_ID, handleRegionLeave);
      map.off("click", ADMIN1_FILL_ID, handleRegionClick);
      map.off("mousemove", CITIES_CIRCLE_ID, handleCityMove);
      map.off("mouseleave", CITIES_CIRCLE_ID, handleCityLeave);
      map.off("zoomend", handleZoomEnd);
    };
  }, [map, isLoaded, onFocusFeature, onHoverCountry, onHoverRegion, onPinRegion, onHoverCity, onZoomSettled]);

  // 同步全球热力数据源。
  useEffect(() => {
    if (!map || !isLoaded) return;
    (map.getSource(CHOROPLETH_SOURCE_ID) as GeoJSONSource | undefined)?.setData(geojson);
  }, [map, isLoaded, geojson]);

  // 同步单国 Admin-1、水系湖泊与城市点位数据源。
  useEffect(() => {
    if (!map || !isLoaded) return;
    const hasFocus = Boolean(focusedTarget);
    (map.getSource(ADMIN1_REGIONS_SRC) as GeoJSONSource | undefined)?.setData(
      hasFocus && admin1 ? admin1.regions : EMPTY_FC,
    );
    (map.getSource(ADMIN1_INTERNAL_SRC) as GeoJSONSource | undefined)?.setData(
      hasFocus && admin1 ? admin1.internalBorders : EMPTY_FC,
    );
    (map.getSource(ADMIN1_OUTER_SRC) as GeoJSONSource | undefined)?.setData(
      hasFocus && admin1 ? admin1.outerBorder : EMPTY_FC,
    );
    (map.getSource(ADMIN1_EXTRA_SRC) as GeoJSONSource | undefined)?.setData(
      hasFocus && admin1 ? admin1.extraLines : EMPTY_FC,
    );
    (map.getSource(HYDRO_LAKES_SRC) as GeoJSONSource | undefined)?.setData(
      hasFocus && hydrology ? hydrology.lakes : EMPTY_FC,
    );
    (map.getSource(HYDRO_RIVERS_SRC) as GeoJSONSource | undefined)?.setData(
      hasFocus && hydrology ? hydrology.rivers : EMPTY_FC,
    );
    (map.getSource(CITIES_SRC) as GeoJSONSource | undefined)?.setData(hasFocus ? citiesGeoJSON : EMPTY_FC);
  }, [map, isLoaded, focusedTarget, admin1, hydrology, citiesGeoJSON]);

  // 同步底图过滤、经纬网透明度以及省/州分层着色与悬停边框。
  useEffect(() => {
    if (!map || !isLoaded) return;
    if (!map.getLayer("land-fill") || !map.getLayer("land-border")) return;

    const isDark = detectDarkTheme();
    const hasDetailedAdmin1 = Boolean(focusedTarget && admin1);

    if (map.getLayer("graticule-lines")) {
      map.setPaintProperty("graticule-lines", "line-opacity", focusedTarget ? (isDark ? 0.28 : 0.36) : isDark ? 0.14 : 0.2);
    }

    if (!focusedTarget) {
      map.setFilter("land-fill", null);
      map.setFilter("land-border", null);
      map.setPaintProperty("land-fill", "fill-opacity", 1);
      map.setPaintProperty("land-border", "line-opacity", 1);
      if (map.getLayer(SOLO_GLOW_ID)) map.setFilter(SOLO_GLOW_ID, ["==", ["get", "featureKey"], "__none__"]);
      if (map.getLayer(CHOROPLETH_FILL_ID)) map.setFilter(CHOROPLETH_FILL_ID, [">", ["get", "visitors"], 0]);
      if (map.getLayer(CHOROPLETH_OUTLINE_ID)) map.setFilter(CHOROPLETH_OUTLINE_ID, [">", ["get", "visitors"], 0]);
      return;
    }

    const soloKeys = getSoloTerritoryKeys(focusedTarget.featureKey);
    const soloFilter: FilterSpecification = ["in", ["get", "featureKey"], ["literal", soloKeys]];
    const excludeSoloFilter: FilterSpecification = ["!", soloFilter];
    const hideAllFilter: FilterSpecification = ["==", ["get", "featureKey"], "__none__"];

    if (hasDetailedAdmin1) {
      // 有省/州级详图时，由 Admin-1 图层承担目标国主体渲染，避免与 50m 粗边界重叠错位。
      if (isolateMode === "solo") {
        map.setFilter("land-fill", hideAllFilter);
        map.setFilter("land-border", hideAllFilter);
      } else {
        map.setFilter("land-fill", excludeSoloFilter);
        map.setFilter("land-border", excludeSoloFilter);
        map.setPaintProperty("land-fill", "fill-opacity", 0.34);
        map.setPaintProperty("land-border", "line-opacity", 0.38);
      }
      if (map.getLayer(SOLO_GLOW_ID)) map.setFilter(SOLO_GLOW_ID, hideAllFilter);
      if (map.getLayer(CHOROPLETH_FILL_ID)) map.setFilter(CHOROPLETH_FILL_ID, hideAllFilter);
      if (map.getLayer(CHOROPLETH_OUTLINE_ID)) map.setFilter(CHOROPLETH_OUTLINE_ID, hideAllFilter);
    } else {
      if (isolateMode === "solo") {
        map.setFilter("land-fill", soloFilter);
        map.setFilter("land-border", soloFilter);
        map.setPaintProperty("land-fill", "fill-opacity", 1);
        map.setPaintProperty("land-border", "line-opacity", 1);
      } else {
        map.setFilter("land-fill", null);
        map.setFilter("land-border", null);
        map.setPaintProperty("land-fill", "fill-opacity", 0.32);
        map.setPaintProperty("land-border", "line-opacity", 0.36);
      }
      if (map.getLayer(SOLO_GLOW_ID)) map.setFilter(SOLO_GLOW_ID, soloFilter);
      if (map.getLayer(CHOROPLETH_FILL_ID)) map.setFilter(CHOROPLETH_FILL_ID, soloFilter);
      if (map.getLayer(CHOROPLETH_OUTLINE_ID)) map.setFilter(CHOROPLETH_OUTLINE_ID, soloFilter);
    }

    if (map.getLayer(ADMIN1_FILL_ID)) {
      map.setPaintProperty(
        ADMIN1_FILL_ID,
        "fill-color",
        buildAdmin1FillColor(isDark, focusedVisitors > 0, isFilteredToFocused, activeRegionId),
      );
    }
    if (map.getLayer(ADMIN1_HOVER_OUTLINE_ID)) {
      map.setFilter(ADMIN1_HOVER_OUTLINE_ID, ["==", ["get", "id"], activeRegionId]);
      map.setPaintProperty(
        ADMIN1_HOVER_OUTLINE_ID,
        "line-color",
        isFilteredToFocused ? (isDark ? "#fcd34d" : "#b45309") : isDark ? "#bfdbfe" : "#1d4ed8",
      );
    }
    if (map.getLayer(ADMIN1_OUTER_ID)) {
      map.setPaintProperty(
        ADMIN1_OUTER_ID,
        "line-color",
        isFilteredToFocused ? (isDark ? "#fbbf24" : "#d97706") : isDark ? "#60a5fa" : "#2563eb",
      );
    }
    if (map.getLayer(ADMIN1_GLOW_ID)) {
      map.setPaintProperty(
        ADMIN1_GLOW_ID,
        "line-color",
        isFilteredToFocused ? "#f59e0b" : isDark ? "#60a5fa" : "#3b82f6",
      );
    }
    if (map.getLayer(ADMIN1_INTERNAL_ID)) {
      map.setPaintProperty(
        ADMIN1_INTERNAL_ID,
        "line-color",
        isFilteredToFocused ? (isDark ? "#fbbf24" : "#ffffff") : isDark ? "#93c5fd" : "#ffffff",
      );
    }
  }, [map, isLoaded, focusedTarget, focusedVisitors, isFilteredToFocused, isolateMode, admin1, activeRegionId]);

  // 切换聚焦国家或返回全球时执行平滑视口缩放。
  useEffect(() => {
    if (!map || !isLoaded) return;
    const nextKey = focusedTarget?.featureKey ?? null;
    if (prevFocusedKeyRef.current === nextKey) return;
    prevFocusedKeyRef.current = nextKey;

    if (focusedTarget) {
      map.fitBounds(focusedTarget.bounds, {
        padding: { top: 32, bottom: 72, left: 32, right: 48 },
        duration: 650,
        maxZoom: 6.4,
      });
    } else {
      map.flyTo({
        center: GLOBAL_CENTER,
        zoom: GLOBAL_ZOOM,
        duration: 550,
      });
    }
  }, [map, isLoaded, focusedTarget]);

  return null;
}

export function VisitorGeoMap({ items, totalVisitors, activeCountry, onSelectCountry }: VisitorGeoMapProps) {
  const activeUpper = activeCountry?.trim().toUpperCase();
  const [focusedKey, setFocusedKey] = useState<string | null>(() => {
    if (!activeUpper) return null;
    return lookupCountryByAlpha2(activeUpper)?.numericId ?? null;
  });
  const [isolateMode, setIsolateMode] = useState<IsolateMode>("solo");
  const [labelMode, setLabelMode] = useState<LabelMode>("admin1");
  const [mapZoom, setMapZoom] = useState<number>(GLOBAL_ZOOM);
  const [hoverCountry, setHoverCountry] = useState<HoverCountryPreview | null>(null);
  const [hoveredRegion, setHoveredRegion] = useState<Admin1RegionProps | null>(null);
  const [pinnedRegion, setPinnedRegion] = useState<Admin1RegionProps | null>(null);
  const [hoveredCity, setHoveredCity] = useState<HoveredCityPreview | null>(null);

  const [detailLoading, setDetailLoading] = useState(false);
  const [admin1, setAdmin1] = useState<Admin1Bundle | null>(null);
  const [hydrology, setHydrology] = useState<CountryHydrology | null>(null);
  const [cities, setCities] = useState<CityPoint[]>([]);

  const prevActiveUpperRef = useRef<string | undefined>(activeUpper);

  // 当外部国家排行卡片或筛选标签变化时同步地图聚焦状态。
  useEffect(() => {
    if (prevActiveUpperRef.current === activeUpper) return;
    const prevCode = prevActiveUpperRef.current;
    prevActiveUpperRef.current = activeUpper;

    if (activeUpper) {
      const geo = lookupCountryByAlpha2(activeUpper);
      if (geo && FOCUS_TARGET_BY_KEY.has(geo.numericId)) {
        setFocusedKey(geo.numericId);
        setIsolateMode("solo");
      }
      return;
    }

    if (prevCode) {
      const prevGeo = lookupCountryByAlpha2(prevCode);
      setFocusedKey((curr) => (prevGeo && curr === prevGeo.numericId ? null : curr));
    }
  }, [activeUpper]);

  const focusedTarget = useMemo(
    () => (focusedKey ? (FOCUS_TARGET_BY_KEY.get(focusedKey) ?? null) : null),
    [focusedKey],
  );

  // 按需懒加载聚焦国家的省/州行政边界、境内水系湖泊与核心城市数据。
  useEffect(() => {
    setHoveredRegion(null);
    setPinnedRegion(null);
    setHoveredCity(null);

    if (!focusedTarget) {
      setAdmin1(null);
      setHydrology(null);
      setCities([]);
      setDetailLoading(false);
      return;
    }

    let cancelled = false;
    const soloNumericIds = getSoloTerritoryKeys(focusedTarget.featureKey);
    const hasSubRegions = Boolean(focusedTarget.code && hasAdmin1Support(focusedTarget.code));
    setLabelMode((curr) => {
      if (curr === "off") return "off";
      return hasSubRegions ? "admin1" : "cities";
    });
    setDetailLoading(true);

    void Promise.all([
      focusedTarget.code ? loadAdmin1Bundle(focusedTarget.code) : Promise.resolve(null),
      loadCountryHydrology(soloNumericIds),
      focusedTarget.code ? loadCountryCities(focusedTarget.code) : Promise.resolve([]),
    ])
      .then(([a1, hydro, cityList]) => {
        if (cancelled) return;
        setAdmin1(a1);
        setHydrology(hydro);
        setCities(cityList);
      })
      .finally(() => {
        if (!cancelled) setDetailLoading(false);
      });

    return () => {
      cancelled = true;
    };
  }, [focusedTarget]);

  const handleBackToGlobal = useCallback(() => {
    setFocusedKey(null);
    setHoverCountry(null);
    setHoveredRegion(null);
    setPinnedRegion(null);
    setHoveredCity(null);
  }, []);

  const handleFocusFeature = useCallback((featureKey: string) => {
    if (!FOCUS_TARGET_BY_KEY.has(featureKey)) return;
    setFocusedKey(featureKey);
    setHoverCountry(null);
  }, []);

  const handlePinRegion = useCallback((region: Admin1RegionProps | null) => {
    if (!region) {
      setPinnedRegion(null);
      return;
    }
    setPinnedRegion((prev) => (prev?.id === region.id ? null : region));
  }, []);

  // 聚焦单个国家版图时支持按 Escape 返回全球视图。
  useEffect(() => {
    if (!focusedKey) return;
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === "Escape") {
        handleBackToGlobal();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [focusedKey, handleBackToGlobal]);

  const soloKeySet = useMemo(
    () => new Set(focusedTarget ? getSoloTerritoryKeys(focusedTarget.featureKey) : []),
    [focusedTarget],
  );

  const { points, visitorsByKey, choroplethGeoJSON } = useMemo(() => {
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
        ratio: 0,
      });
    }

    resolved.sort((a, b) => b.visitors - a.visitors);
    const maxV = Math.max(1, ...resolved.map((r) => r.visitors));
    for (const r of resolved) {
      r.ratio = r.visitors / maxV;
    }

    const focusedPrimaryVisitors = focusedTarget
      ? (byNumeric.get(focusedTarget.featureKey)?.visitors ?? 0)
      : 0;
    const focusedPrimarySelected = Boolean(
      activeUpper && focusedTarget?.code && focusedTarget.code === activeUpper,
    );

    const fc: FeatureCollection<Geometry, CountryFeatureProps> = {
      type: "FeatureCollection",
      features: BASE_WORLD_GEOJSON.features.map((f) => {
        const key = f.properties.featureKey;
        const hit = byNumeric.get(key);
        const ownVisitors = hit?.visitors ?? 0;
        const isInSolo = soloKeySet.has(key);
        const effectiveVisitors = isInSolo && ownVisitors === 0 ? focusedPrimaryVisitors : ownVisitors;
        const code = hit?.code ?? f.properties.code;
        const isSelected = Boolean(activeUpper && code === activeUpper) || (isInSolo && focusedPrimarySelected);
        return {
          ...f,
          properties: {
            ...f.properties,
            code,
            visitors: effectiveVisitors,
            ratio: effectiveVisitors > 0 ? effectiveVisitors / maxV : 0,
            selected: isSelected ? 1 : 0,
            focused: isInSolo ? 1 : 0,
          },
        };
      }),
    };

    const countMap = new Map<string, number>();
    for (const [k, v] of byNumeric) {
      countMap.set(k, v.visitors);
    }

    return { points: resolved, visitorsByKey: countMap, choroplethGeoJSON: fc };
  }, [items, totalVisitors, activeUpper, focusedTarget, soloKeySet]);

  const focusedVisitors = useMemo(() => {
    if (!focusedTarget) return 0;
    let sum = 0;
    for (const key of getSoloTerritoryKeys(focusedTarget.featureKey)) {
      sum += visitorsByKey.get(key) ?? 0;
    }
    return sum;
  }, [focusedTarget, visitorsByKey]);

  const focusedSharePct = totalVisitors > 0 ? (focusedVisitors / totalVisitors) * 100 : 0;
  const isFilteredToFocused = Boolean(focusedTarget?.code && activeUpper === focusedTarget.code);
  const citiesGeoJSON = useMemo(() => buildCitiesGeoJSON(cities), [cities]);

  const activeRegion = hoveredRegion ?? pinnedRegion;
  const activeRegionId = activeRegion?.id ?? "";

  // 根据缩放层级对过密省/州标签（如美国东北部小州、港澳等）做空间避让，放大后自动补全显示。
  const visibleAdmin1Labels = useMemo(() => {
    if (!focusedTarget || !admin1 || labelMode !== "admin1") return [];
    const bounds = focusedTarget.bounds;
    const minDistDeg =
      mapZoom >= 5.2
        ? 0.35
        : mapZoom >= 4.2
          ? 1.0
          : focusedTarget.code === "CN"
            ? 1.15
            : focusedTarget.code === "US"
              ? 1.95
              : 1.5;

    const picked: Admin1RegionProps[] = [];
    for (const feat of admin1.regions.features) {
      const p = feat.properties;
      if (!p.shortName) continue;
      // 仅标注当前主领土包围盒内的行政区（例如美国主陆聚焦时避免阿拉斯加/夏威夷标签溢出）。
      if (
        p.lng < bounds[0][0] - 2 ||
        p.lng > bounds[1][0] + 2 ||
        p.lat < bounds[0][1] - 2 ||
        p.lat > bounds[1][1] + 2
      ) {
        continue;
      }
      if (picked.some((k) => Math.hypot(k.lng - p.lng, k.lat - p.lat) < minDistDeg)) {
        continue;
      }
      picked.push(p);
    }
    return picked;
  }, [focusedTarget, admin1, labelMode, mapZoom]);

  const visibleCityLabels = useMemo(() => {
    if (!focusedTarget || labelMode !== "cities") return [];
    const bounds = focusedTarget.bounds;
    const minDistDeg = mapZoom >= 5.0 ? 0.45 : mapZoom >= 4.0 ? 1.2 : 2.3;
    const picked: CityPoint[] = [];
    for (const c of cities) {
      if (
        c.lng < bounds[0][0] - 2 ||
        c.lng > bounds[1][0] + 2 ||
        c.lat < bounds[0][1] - 2 ||
        c.lat > bounds[1][1] + 2
      ) {
        continue;
      }
      if (!c.isCapital && picked.some((p) => Math.hypot(p.lng - c.lng, p.lat - c.lat) < minDistDeg)) {
        continue;
      }
      picked.push(c);
    }
    return picked;
  }, [focusedTarget, cities, labelMode, mapZoom]);

  // 底部快捷切换列表：优先包含当前有流量的 Top 国家，并补充中/美/日/英常用详图国家。
  const quickTargets = useMemo(() => {
    const keys: string[] = [];
    for (const pt of points.slice(0, 4)) {
      if (!keys.includes(pt.geo.numericId)) keys.push(pt.geo.numericId);
    }
    for (const fallback of ["156", "840", "392", "826"]) {
      if (keys.length >= 4) break;
      if (!keys.includes(fallback)) keys.push(fallback);
    }
    return keys
      .map((k) => FOCUS_TARGET_BY_KEY.get(k))
      .filter((t): t is CountryFocusTarget => Boolean(t));
  }, [points]);

  const hasSubRegions = Boolean(admin1 && admin1.regionCount > 0);

  return (
    <Widget>
      <Widget.Header className="flex-wrap gap-2 py-2.5">
        <div className="flex flex-wrap items-center gap-2">
          {focusedTarget ? (
            <>
              <Button size="sm" variant="secondary" onPress={handleBackToGlobal}>
                <ChevronLeftIcon className="h-3.5 w-3.5" />
                <span>返回全球</span>
              </Button>
              <Widget.Title>
                {focusedTarget.name}
                {focusedTarget.code ? ` (${focusedTarget.code})` : ""}
              </Widget.Title>
              <Chip size="sm" variant="soft" color={focusedVisitors > 0 ? "accent" : "default"}>
                <Chip.Label className="tabular-nums">
                  {formatExactNumber(focusedVisitors)} 访客
                  {focusedVisitors > 0 ? ` · ${formatPercent(focusedSharePct, 1)}` : ""}
                </Chip.Label>
              </Chip>
              {hasSubRegions && (
                <Chip size="sm" variant="soft" color="default">
                  <Chip.Label className="tabular-nums">{admin1?.regionCount} 个一级行政区</Chip.Label>
                </Chip>
              )}
              {detailLoading && <Spinner size="sm" color="accent" aria-label="加载行政区划详图" />}
              {isFilteredToFocused && (
                <Chip size="sm" variant="soft" color="warning">
                  <Chip.Label>整页已筛选</Chip.Label>
                </Chip>
              )}
            </>
          ) : (
            <>
              <Widget.Title>全球访客分布</Widget.Title>
              <Chip size="sm" variant="soft" color={points.length > 0 ? "accent" : "default"}>
                <Chip.Label className="tabular-nums">
                  {points.length > 0 ? `${points.length} 个国家/地区有访客` : "暂无定位访客"}
                </Chip.Label>
              </Chip>
              {activeUpper && (
                <Chip size="sm" variant="soft" color="warning">
                  <Chip.Label>已筛选：{activeUpper}</Chip.Label>
                </Chip>
              )}
            </>
          )}
        </div>

        {focusedTarget ? (
          <div className="flex flex-wrap items-center gap-2">
            <ToggleButtonGroup
              aria-label="切换地名标注层级"
              size="sm"
              selectionMode="single"
              disallowEmptySelection
              selectedKeys={new Set([labelMode])}
              onSelectionChange={(keys) => {
                const next = [...keys][0];
                if (next === "admin1" || next === "cities" || next === "off") {
                  setLabelMode(next);
                }
              }}
            >
              {hasSubRegions && <ToggleButton id="admin1">省/州名</ToggleButton>}
              <ToggleButton id="cities">主要城市</ToggleButton>
              <ToggleButton id="off">隐藏标注</ToggleButton>
            </ToggleButtonGroup>

            <ToggleButtonGroup
              aria-label="切换版图显示模式"
              size="sm"
              selectionMode="single"
              disallowEmptySelection
              selectedKeys={new Set([isolateMode])}
              onSelectionChange={(keys) => {
                const next = [...keys][0];
                if (next === "solo" || next === "context") {
                  setIsolateMode(next);
                }
              }}
            >
              <ToggleButton id="solo">单独版图</ToggleButton>
              <ToggleButton id="context">叠加周边</ToggleButton>
            </ToggleButtonGroup>
          </div>
        ) : (
          <Widget.Legend className="hidden sm:flex">
            <Widget.LegendItem color="#93c5fd">低</Widget.LegendItem>
            <Widget.LegendItem color="#3b82f6">中</Widget.LegendItem>
            <Widget.LegendItem color="#1d4ed8">高</Widget.LegendItem>
          </Widget.Legend>
        )}
      </Widget.Header>

      <Widget.Content style={{ padding: 0 }}>
        <div className="relative h-[430px] w-full">
          <GeoMap
            aria-label={
              focusedTarget ? `${focusedTarget.name}行政区划与城市详图` : "全球访客地理分布矢量地图"
            }
            workerUrl={maplibreWorkerUrl}
            styles={{ light: LIGHT_MAP_STYLE, dark: DARK_MAP_STYLE }}
            center={GLOBAL_CENTER}
            zoom={GLOBAL_ZOOM}
            minZoom={0.8}
            maxZoom={8}
            dragRotate={false}
            pitchWithRotate={false}
            attributionControl={false}
            className="h-full w-full"
          >
            <VisitorMapController
              geojson={choroplethGeoJSON}
              focusedTarget={focusedTarget}
              focusedVisitors={focusedVisitors}
              isFilteredToFocused={isFilteredToFocused}
              isolateMode={isolateMode}
              admin1={admin1}
              hydrology={hydrology}
              citiesGeoJSON={citiesGeoJSON}
              activeRegionId={activeRegionId}
              onFocusFeature={handleFocusFeature}
              onHoverCountry={setHoverCountry}
              onHoverRegion={setHoveredRegion}
              onPinRegion={handlePinRegion}
              onHoverCity={setHoveredCity}
              onZoomSettled={setMapZoom}
            />

            {/* 全球模式展示国家级访客气泡；进入单国详图后隐藏气泡避免遮挡内部省/州边界与地名。 */}
            {!focusedTarget &&
              points.map((pt) => {
                const isSelected = activeUpper === pt.geo.code;
                const sizePx = Math.round(22 + pt.ratio * 14);
                return (
                  <GeoMap.Marker
                    key={pt.geo.code}
                    longitude={pt.geo.lng}
                    latitude={pt.geo.lat}
                    aria-label={`${pt.geo.name} ${formatExactNumber(pt.visitors)} 位访客`}
                    onClick={(ev) => {
                      ev.stopPropagation();
                      handleFocusFeature(pt.geo.numericId);
                    }}
                  >
                    <GeoMap.MarkerContent>
                      <span
                        style={{ width: sizePx, height: sizePx }}
                        className={`flex items-center justify-center rounded-full text-[11px] font-semibold text-white shadow-md ring-2 transition-transform hover:scale-110 tabular-nums ${
                          isSelected
                            ? "bg-amber-500 ring-amber-200 dark:ring-amber-300"
                            : "bg-blue-600/90 ring-white/80 dark:bg-blue-500/90 dark:ring-slate-900/80"
                        }`}
                      >
                        {formatShortNumber(pt.visitors)}
                      </span>
                    </GeoMap.MarkerContent>
                    <GeoMap.MarkerTooltip>
                      <span className="tabular-nums">
                        {pt.geo.name} ({pt.geo.code}) · {formatExactNumber(pt.visitors)} 访客 (
                        {formatPercent(pt.sharePct, 1)}) · 点击展开行政详图
                      </span>
                    </GeoMap.MarkerTooltip>
                  </GeoMap.Marker>
                );
              })}

            {/* 单国详图：省/州行政区名称标注（零外部 glyphs 字体依赖，自动适配浅深色描边）。 */}
            {visibleAdmin1Labels.map((reg) => {
              const isActive = reg.id === activeRegionId;
              return (
                <GeoMap.Marker
                  key={`reg-${reg.id}`}
                  longitude={reg.lng}
                  latitude={reg.lat}
                  className="pointer-events-none"
                >
                  <GeoMap.MarkerContent className="pointer-events-none">
                    <span
                      className={`pointer-events-none select-none whitespace-nowrap text-[10px] font-medium leading-none tracking-tight ${
                        isActive
                          ? "font-semibold text-blue-950 dark:text-white"
                          : "text-slate-800/90 dark:text-slate-100/90"
                      }`}
                      style={{
                        textShadow:
                          "0 0 3px var(--color-surface, #fff), 0 0 5px var(--color-surface, #fff), 0 1px 2px rgba(0,0,0,0.22)",
                      }}
                    >
                      {reg.shortName}
                    </span>
                  </GeoMap.MarkerContent>
                </GeoMap.Marker>
              );
            })}

            {/* 单国详图：首都与核心城市名称标注。 */}
            {visibleCityLabels.map((city) => (
              <GeoMap.Marker
                key={`city-${city.nameZh}-${city.lng}`}
                longitude={city.lng}
                latitude={city.lat}
                offset={[0, -10]}
                className="pointer-events-none"
              >
                <GeoMap.MarkerContent className="pointer-events-none">
                  <span
                    className={`pointer-events-none select-none whitespace-nowrap rounded px-1 py-0.5 text-[10px] leading-none shadow-xs ${
                      city.isCapital
                        ? "bg-red-600/90 font-semibold text-white dark:bg-red-500/90"
                        : "bg-surface/85 font-medium text-foreground ring-1 ring-separator/60 backdrop-blur-xs"
                    }`}
                  >
                    {city.isCapital ? `★ ${city.nameZh}` : city.nameZh}
                  </span>
                </GeoMap.MarkerContent>
              </GeoMap.Marker>
            ))}

            <GeoMap.Controls position="bottom-right">
              <GeoMap.ZoomControl zoomInLabel="放大地图" zoomOutLabel="缩小地图" />
              <GeoMap.FullscreenControl label="全屏查看地图" />
            </GeoMap.Controls>
          </GeoMap>

          {/* 底部悬浮交互栏：全球模式展示悬停国家与快捷入口，详图模式实时展示当前悬停省/州或城市与整页筛选动作。 */}
          <div className="pointer-events-none absolute inset-x-3 bottom-3 z-10 flex flex-wrap items-end justify-between gap-2 pr-14">
            <Surface
              variant="secondary"
              className="pointer-events-auto flex flex-wrap items-center gap-2 rounded-xl border border-separator/70 bg-surface/90 px-3 py-2 text-xs shadow-sm backdrop-blur-md"
            >
              {focusedTarget ? (
                <>
                  <div className="flex items-center gap-1.5 font-medium text-foreground">
                    <GlobeIcon className="h-3.5 w-3.5 text-accent" />
                    {hoveredCity ? (
                      <span>
                        {hoveredCity.isCapital ? "首都：" : "城市："}
                        {hoveredCity.nameZh}
                        {hoveredCity.nameEn && hoveredCity.nameEn !== hoveredCity.nameZh
                          ? ` (${hoveredCity.nameEn})`
                          : ""}
                      </span>
                    ) : activeRegion ? (
                      <span>
                        {activeRegion.name}
                        {activeRegion.capital ? ` · 省会：${activeRegion.capital}` : ""}
                        {!activeRegion.capital && activeRegion.nameEn && activeRegion.nameEn !== activeRegion.name
                          ? ` (${activeRegion.nameEn})`
                          : ""}
                      </span>
                    ) : (
                      <span>
                        {focusedTarget.name}
                        {focusedTarget.code ? ` · ${focusedTarget.code}` : ""}
                      </span>
                    )}
                  </div>
                  <span className="text-muted tabular-nums">
                    {focusedVisitors > 0
                      ? `${formatExactNumber(focusedVisitors)} 访客 (${formatPercent(focusedSharePct, 1)})`
                      : "当前时间范围暂无访客"}
                  </span>
                  {focusedTarget.code && (
                    <Button
                      size="sm"
                      variant={isFilteredToFocused ? "secondary" : "primary"}
                      onPress={() => onSelectCountry(focusedTarget.code)}
                    >
                      <FilterIcon className="h-3.5 w-3.5" />
                      <span>{isFilteredToFocused ? "取消国家筛选" : "按此国家筛选整页"}</span>
                    </Button>
                  )}
                  <div className="hidden items-center gap-1 border-l border-separator/70 pl-2 sm:flex">
                    <span className="text-muted">切换详图：</span>
                    {quickTargets
                      .filter((t) => t.featureKey !== focusedTarget.featureKey)
                      .slice(0, 3)
                      .map((target) => (
                        <Button
                          key={target.featureKey}
                          size="sm"
                          variant="ghost"
                          onPress={() => handleFocusFeature(target.featureKey)}
                        >
                          {target.name}
                        </Button>
                      ))}
                  </div>
                </>
              ) : (
                <>
                  <div className="flex items-center gap-1.5 text-muted">
                    <GlobeIcon className="h-3.5 w-3.5 text-accent" />
                    {hoverCountry ? (
                      <span className="text-foreground tabular-nums">
                        {hoverCountry.name}
                        {hoverCountry.code ? ` (${hoverCountry.code})` : ""}
                        {hoverCountry.visitors > 0
                          ? ` · ${formatExactNumber(hoverCountry.visitors)} 访客`
                          : ""}
                        <span className="text-muted"> · 点击展开省/州行政详图</span>
                      </span>
                    ) : (
                      <span>点击地图上任意国家展开省/州行政详图</span>
                    )}
                  </div>
                  <div className="hidden items-center gap-1 border-l border-separator/70 pl-2 sm:flex">
                    {quickTargets.map((target) => (
                      <Button
                        key={target.featureKey}
                        size="sm"
                        variant="ghost"
                        onPress={() => handleFocusFeature(target.featureKey)}
                      >
                        {target.name}
                      </Button>
                    ))}
                  </div>
                </>
              )}
            </Surface>
          </div>
        </div>
      </Widget.Content>
    </Widget>
  );
}

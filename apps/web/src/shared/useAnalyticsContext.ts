import { useCallback, useEffect, useMemo, useState } from "react";

import { buildDateWindow, type CustomDateRange, type DateRangePreset } from "./dateRange";

const VALID_DATE_PRESETS = new Set<DateRangePreset>([
  "today",
  "24h",
  "7d",
  "30d",
  "90d",
  "this_month",
  "this_year",
  "all_time",
  "custom",
]);

const ISO_DATE_RE = /^\d{4}-\d{2}-\d{2}$/;

export interface ParsedAnalyticsSearch {
  datePreset: DateRangePreset;
  customDateRange: CustomDateRange | null;
  urlTimezone: string | null;
  hasExplicitRange: boolean;
}

export interface TimezoneResolutionInput {
  urlTimezone: string | null;
  userTimezone: string | null;
  siteTimezone?: string;
  systemDefaultTimezone?: string;
  browserTimezone?: string;
}

export function isValidTimezone(raw?: string | null): boolean {
  const candidate = raw?.trim();
  if (!candidate) return false;
  try {
    new Intl.DateTimeFormat("en-US", { timeZone: candidate });
    return true;
  } catch {
    return false;
  }
}

export function detectBrowserTimezone(): string {
  try {
    const detected = Intl.DateTimeFormat().resolvedOptions().timeZone;
    if (isValidTimezone(detected)) {
      return detected;
    }
  } catch {
    // 忽略受限运行环境的 Intl 读取异常。
  }
  return "UTC";
}

// 解析 URL 查询参数中的分析上下文（range / start / end / tz），非法参数安全回落默认值。
export function parseAnalyticsSearch(search: string): ParsedAnalyticsSearch {
  const params = new URLSearchParams(search);
  const rawRange = params.get("range")?.trim() ?? "";
  const rawStart = params.get("start")?.trim() ?? "";
  const rawEnd = params.get("end")?.trim() ?? "";
  const rawTZ = params.get("tz")?.trim() ?? "";

  let datePreset: DateRangePreset = "7d";
  let customDateRange: CustomDateRange | null = null;
  let hasExplicitRange = false;

  if (rawRange && VALID_DATE_PRESETS.has(rawRange as DateRangePreset)) {
    if (rawRange === "custom") {
      if (ISO_DATE_RE.test(rawStart) && ISO_DATE_RE.test(rawEnd) && rawStart <= rawEnd) {
        datePreset = "custom";
        customDateRange = { startDate: rawStart, endDate: rawEnd };
        hasExplicitRange = true;
      }
    } else {
      datePreset = rawRange as DateRangePreset;
      hasExplicitRange = true;
    }
  }

  const urlTimezone = isValidTimezone(rawTZ) ? rawTZ : null;
  return {
    datePreset,
    customDateRange,
    urlTimezone,
    hasExplicitRange,
  };
}

// 按显式优先级求解生效时区，避免硬编码初始值短路服务端 default_timezone 或站点主报表时区。
// 优先级：用户手动切换 > URL ?tz= > 当前站点 report_timezone > 平台 default_timezone > 浏览器时区 > UTC。
export function resolveEffectiveTimezone(input: TimezoneResolutionInput): string {
  const candidates = [
    input.userTimezone,
    input.urlTimezone,
    input.siteTimezone,
    input.systemDefaultTimezone,
    input.browserTimezone,
  ];
  for (const cand of candidates) {
    if (isValidTimezone(cand)) {
      return cand!.trim();
    }
  }
  return "UTC";
}

export function serializeAnalyticsSearch(
  currentSearch: string,
  state: {
    datePreset: DateRangePreset;
    customDateRange: CustomDateRange | null;
    timezone: string;
    hasExplicitRange: boolean;
    hasExplicitTimezone: boolean;
  },
): string {
  const params = new URLSearchParams(currentSearch);

  if (state.datePreset === "custom" && state.customDateRange) {
    params.set("range", "custom");
    params.set("start", state.customDateRange.startDate);
    params.set("end", state.customDateRange.endDate);
  } else {
    params.delete("start");
    params.delete("end");
    if (state.hasExplicitRange || state.datePreset !== "7d") {
      params.set("range", state.datePreset);
    } else {
      params.delete("range");
    }
  }

  if (state.hasExplicitTimezone && isValidTimezone(state.timezone)) {
    params.set("tz", state.timezone);
  } else {
    params.delete("tz");
  }

  const encoded = params.toString();
  return encoded ? `?${encoded}` : "";
}

export interface UseAnalyticsContextOptions {
  siteTimezone?: string;
  systemDefaultTimezone?: string;
  enabled: boolean;
}

export function useAnalyticsContext({ siteTimezone, systemDefaultTimezone, enabled }: UseAnalyticsContextOptions) {
  const initial = useMemo(() => parseAnalyticsSearch(window.location.search), []);
  const browserTimezone = useMemo(() => detectBrowserTimezone(), []);

  const [datePreset, setDatePresetState] = useState<DateRangePreset>(initial.datePreset);
  const [customDateRange, setCustomDateRangeState] = useState<CustomDateRange | null>(initial.customDateRange);
  const [urlTimezone, setUrlTimezone] = useState<string | null>(initial.urlTimezone);
  const [userTimezone, setUserTimezone] = useState<string | null>(null);
  const [hasExplicitRange, setHasExplicitRange] = useState<boolean>(initial.hasExplicitRange);

  const timezone = useMemo(
    () =>
      resolveEffectiveTimezone({
        urlTimezone,
        userTimezone,
        siteTimezone,
        systemDefaultTimezone,
        browserTimezone,
      }),
    [urlTimezone, userTimezone, siteTimezone, systemDefaultTimezone, browserTimezone],
  );

  const hasExplicitTimezone = Boolean(userTimezone || urlTimezone);

  const setDatePreset = useCallback((next: DateRangePreset) => {
    setHasExplicitRange(true);
    setDatePresetState(next);
  }, []);

  const setCustomDateRange = useCallback((next: CustomDateRange | null) => {
    setHasExplicitRange(true);
    setCustomDateRangeState(next);
  }, []);

  const setTimezone = useCallback((next: string) => {
    const trimmed = next.trim();
    if (!isValidTimezone(trimmed)) return;
    setUserTimezone(trimmed);
  }, []);

  useEffect(() => {
    if (!enabled) return;
    const onPopState = () => {
      const parsed = parseAnalyticsSearch(window.location.search);
      setDatePresetState(parsed.datePreset);
      setCustomDateRangeState(parsed.customDateRange);
      setUrlTimezone(parsed.urlTimezone);
      setUserTimezone(null);
      setHasExplicitRange(parsed.hasExplicitRange);
    };
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, [enabled]);

  useEffect(() => {
    if (!enabled) return;
    const nextSearch = serializeAnalyticsSearch(window.location.search, {
      datePreset,
      customDateRange,
      timezone,
      hasExplicitRange,
      hasExplicitTimezone,
    });
    if (nextSearch !== window.location.search) {
      window.history.replaceState({}, "", `${window.location.pathname}${nextSearch}${window.location.hash}`);
    }
  }, [enabled, datePreset, customDateRange, timezone, hasExplicitRange, hasExplicitTimezone]);

  const buildUrlWithContext = useCallback(
    (targetPath: string): string => {
      const nextSearch = serializeAnalyticsSearch(window.location.search, {
        datePreset,
        customDateRange,
        timezone,
        hasExplicitRange,
        hasExplicitTimezone,
      });
      return `${targetPath}${nextSearch}`;
    },
    [datePreset, customDateRange, timezone, hasExplicitRange, hasExplicitTimezone],
  );

  const windowBounds = useMemo(
    () => buildDateWindow(datePreset, timezone, new Date(), customDateRange),
    [datePreset, timezone, customDateRange],
  );

  return {
    datePreset,
    setDatePreset,
    customDateRange,
    setCustomDateRange,
    timezone,
    setTimezone,
    windowBounds,
    buildUrlWithContext,
  };
}

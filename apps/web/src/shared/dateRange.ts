export type DateRangePreset =
  | "today"
  | "24h"
  | "7d"
  | "30d"
  | "90d"
  | "this_month"
  | "this_year"
  | "all_time"
  | "custom";

export interface CustomDateRange {
  startDate: string; // YYYY-MM-DD
  endDate: string; // YYYY-MM-DD (inclusive)
}

export const DATE_RANGE_OPTIONS: { id: DateRangePreset; label: string }[] = [
  { id: "today", label: "今日" },
  { id: "24h", label: "最近 24 小时" },
  { id: "7d", label: "最近 7 天" },
  { id: "30d", label: "最近 30 天" },
  { id: "90d", label: "最近 90 天" },
  { id: "this_month", label: "本月" },
  { id: "this_year", label: "今年" },
  { id: "all_time", label: "全部时间" },
  { id: "custom", label: "自定义范围" },
];

export const TIMEZONE_OPTIONS = [
  { id: "Asia/Shanghai", label: "Asia/Shanghai (UTC+8)" },
  { id: "Asia/Tokyo", label: "Asia/Tokyo (UTC+9)" },
  { id: "Asia/Kolkata", label: "Asia/Kolkata (UTC+5:30)" },
  { id: "Asia/Kathmandu", label: "Asia/Kathmandu (UTC+5:45)" },
  { id: "Europe/London", label: "Europe/London (UK)" },
  { id: "America/New_York", label: "America/New_York (ET)" },
  { id: "UTC", label: "UTC (UTC+0)" },
] as const;

interface ZonedParts {
  year: number;
  month: number;
  day: number;
  hour: number;
  minute: number;
  second: number;
}

const formatterCache = new Map<string, Intl.DateTimeFormat>();

function getDateTimePartsFormatter(timeZone: string): Intl.DateTimeFormat {
  let fmt = formatterCache.get(timeZone);
  if (!fmt) {
    fmt = new Intl.DateTimeFormat("en-CA", {
      timeZone,
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit",
      hourCycle: "h23",
    });
    formatterCache.set(timeZone, fmt);
  }
  return fmt;
}

// 校验并返回合法 IANA 时区标识，异常时安全回退至 UTC。
export function normalizeTimezone(timeZone?: string): string {
  const candidate = timeZone?.trim();
  if (!candidate) return "UTC";
  try {
    getDateTimePartsFormatter(candidate);
    return candidate;
  } catch {
    return "UTC";
  }
}

function getZonedParts(date: Date, timeZone: string): ZonedParts {
  const fmt = getDateTimePartsFormatter(normalizeTimezone(timeZone));
  const map: Record<string, string> = {};
  for (const part of fmt.formatToParts(date)) {
    if (part.type !== "literal") {
      map[part.type] = part.value;
    }
  }
  const hour = Number(map.hour);
  return {
    year: Number(map.year),
    month: Number(map.month),
    day: Number(map.day),
    hour: hour === 24 ? 0 : hour,
    minute: Number(map.minute),
    second: Number(map.second),
  };
}

function pad2(n: number): string {
  return String(n).padStart(2, "0");
}

function shiftCivilDate(year: number, month: number, day: number, deltaDays: number): { year: number; month: number; day: number } {
  const shifted = new Date(Date.UTC(year, month - 1, day + deltaDays));
  return {
    year: shifted.getUTCFullYear(),
    month: shifted.getUTCMonth() + 1,
    day: shifted.getUTCDate(),
  };
}

// 将指定 IANA 时区的自然日零点（YYYY-MM-DD 00:00:00）求解为精确 UTC 毫秒，
// 两轮偏移收敛可精确对齐夏令时（23h/25h 切换日）与半小时偏移（如 Asia/Kolkata）。
export function zonedMidnightToUTC(year: number, month: number, day: number, timeZone: string): number {
  const tz = normalizeTimezone(timeZone);
  const targetAsUTC = Date.UTC(year, month - 1, day, 0, 0, 0);
  let guess = targetAsUTC;
  for (let i = 0; i < 2; i++) {
    const p = getZonedParts(new Date(guess), tz);
    const guessLocalAsUTC = Date.UTC(p.year, p.month - 1, p.day, p.hour, p.minute, p.second);
    const diff = guessLocalAsUTC - targetAsUTC;
    if (diff === 0) break;
    guess -= diff;
  }
  return guess;
}

function parseCivilDate(ymd?: string): { year: number; month: number; day: number } | null {
  if (!ymd) return null;
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(ymd.trim());
  if (!match) return null;
  const year = Number(match[1]);
  const month = Number(match[2]);
  const day = Number(match[3]);
  if (month < 1 || month > 12 || day < 1 || day > 31) return null;
  return { year, month, day };
}

// 生成默认近 7 天自定义自然日范围（按目标 IANA 时区对齐）。
export function defaultCustomDateRange(timezone = "Asia/Shanghai", now: Date = new Date()): CustomDateRange {
  const tz = normalizeTimezone(timezone);
  const today = getZonedParts(now, tz);
  const start = shiftCivilDate(today.year, today.month, today.day, -6);
  return {
    startDate: `${start.year}-${pad2(start.month)}-${pad2(start.day)}`,
    endDate: `${today.year}-${pad2(today.month)}-${pad2(today.day)}`,
  };
}

// 按所选 IANA 时区构造严格对齐自然日/整点边界的半开时间窗 [startAt, endAt)。
export function buildDateWindow(
  preset: DateRangePreset,
  timezone = "Asia/Shanghai",
  now: Date = new Date(),
  customRange?: CustomDateRange | null,
): { startAt: string; endAt: string } {
  if (preset === "24h") {
    const endMs = Math.ceil(now.getTime() / (3600 * 1000)) * 3600 * 1000;
    const startMs = endMs - 24 * 3600 * 1000;
    return {
      startAt: new Date(startMs).toISOString(),
      endAt: new Date(endMs).toISOString(),
    };
  }

  const tz = normalizeTimezone(timezone);
  if (preset === "custom" && customRange) {
    const parsedStart = parseCivilDate(customRange.startDate);
    const parsedEnd = parseCivilDate(customRange.endDate);
    if (parsedStart && parsedEnd) {
      const startMs = zonedMidnightToUTC(parsedStart.year, parsedStart.month, parsedStart.day, tz);
      const endNext = shiftCivilDate(parsedEnd.year, parsedEnd.month, parsedEnd.day, 1);
      const endMs = zonedMidnightToUTC(endNext.year, endNext.month, endNext.day, tz);
      if (endMs > startMs) {
        return {
          startAt: new Date(startMs).toISOString(),
          endAt: new Date(endMs).toISOString(),
        };
      }
    }
  }

  const today = getZonedParts(now, tz);
  const tomorrow = shiftCivilDate(today.year, today.month, today.day, 1);
  const endMs = zonedMidnightToUTC(tomorrow.year, tomorrow.month, tomorrow.day, tz);

  if (preset === "all_time") {
    return {
      startAt: "1970-01-01T00:00:00.000Z",
      endAt: new Date(endMs).toISOString(),
    };
  }

  let startDate: { year: number; month: number; day: number };
  switch (preset) {
    case "today":
      startDate = { year: today.year, month: today.month, day: today.day };
      break;
    case "this_month":
      startDate = { year: today.year, month: today.month, day: 1 };
      break;
    case "this_year":
      startDate = { year: today.year, month: 1, day: 1 };
      break;
    case "30d":
      startDate = shiftCivilDate(today.year, today.month, today.day, -29);
      break;
    case "90d":
      startDate = shiftCivilDate(today.year, today.month, today.day, -89);
      break;
    default:
      startDate = shiftCivilDate(today.year, today.month, today.day, -6);
      break;
  }

  const startMs = zonedMidnightToUTC(startDate.year, startDate.month, startDate.day, tz);
  return {
    startAt: new Date(startMs).toISOString(),
    endAt: new Date(endMs).toISOString(),
  };
}

// 构造紧邻当前窗口之前、跨度完全一致的环比对比时间窗 [start - span, start)。
export function buildPreviousDateWindow(startAt: string, endAt: string): { startAt: string; endAt: string } {
  const start = parseValidDate(startAt);
  const end = parseValidDate(endAt);
  if (!start || !end || end.getTime() <= start.getTime()) {
    return { startAt, endAt };
  }
  const spanMs = end.getTime() - start.getTime();
  return {
    startAt: new Date(start.getTime() - spanMs).toISOString(),
    endAt: start.toISOString(),
  };
}

export interface TrendDelta {
  pct: number;
  direction: "up" | "down" | "neutral";
  label: string;
}

// 计算当前期与上期的环比涨跌幅（支持 0 基线与反向指标情绪翻转，如跳出率下降视为正向）。
export function computeTrendDelta(current: number, previous: number, invertSentiment = false): TrendDelta {
  if (!Number.isFinite(current) || !Number.isFinite(previous)) {
    return { pct: 0, direction: "neutral", label: "0%" };
  }
  if (previous === 0) {
    if (current === 0) {
      return { pct: 0, direction: "neutral", label: "0%" };
    }
    const rawPct = current > 0 ? 100 : -100;
    const isPositive = invertSentiment ? rawPct < 0 : rawPct > 0;
    return {
      pct: rawPct,
      direction: isPositive ? "up" : "down",
      label: rawPct > 0 ? "+100%" : "-100%",
    };
  }
  const rawPct = Math.round(((current - previous) / Math.abs(previous)) * 100);
  if (rawPct === 0) {
    return { pct: 0, direction: "neutral", label: "0%" };
  }
  const isPositive = invertSentiment ? rawPct < 0 : rawPct > 0;
  return {
    pct: rawPct,
    direction: isPositive ? "up" : "down",
    label: `${rawPct > 0 ? "+" : ""}${rawPct}%`,
  };
}

function parseValidDate(input?: string | Date | null): Date | null {
  if (!input) return null;
  const d = input instanceof Date ? input : new Date(input);
  return Number.isNaN(d.getTime()) ? null : d;
}

// 统一零填充日期格式：YYYY-MM-DD（支持指定报表时区，默认使用浏览器本地时区）。
export function formatDate(input?: string | Date | null, timezone?: string): string {
  const d = parseValidDate(input);
  if (!d) return "—";
  if (timezone) {
    const p = getZonedParts(d, timezone);
    return `${p.year}-${pad2(p.month)}-${pad2(p.day)}`;
  }
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`;
}

// 统一零填充日期时间格式：YYYY-MM-DD HH:mm:ss（24 小时制，配合 tabular-nums 等宽对齐）。
export function formatDateTime(input?: string | Date | null, timezone?: string): string {
  const d = parseValidDate(input);
  if (!d) return "—";
  if (timezone) {
    const p = getZonedParts(d, timezone);
    return `${p.year}-${pad2(p.month)}-${pad2(p.day)} ${pad2(p.hour)}:${pad2(p.minute)}:${pad2(p.second)}`;
  }
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`;
}

// 紧凑月日时间格式：MM-DD HH:mm（可选秒），用于访问流与短链命中明细。
export function formatShortDateTime(input?: string | Date | null, timezone?: string, withSeconds = true): string {
  const d = parseValidDate(input);
  if (!d) return "—";
  let month: number;
  let day: number;
  let hour: number;
  let minute: number;
  let second: number;
  if (timezone) {
    const p = getZonedParts(d, timezone);
    ({ month, day, hour, minute, second } = p);
  } else {
    month = d.getMonth() + 1;
    day = d.getDate();
    hour = d.getHours();
    minute = d.getMinutes();
    second = d.getSeconds();
  }
  const timePart = withSeconds ? `${pad2(hour)}:${pad2(minute)}:${pad2(second)}` : `${pad2(hour)}:${pad2(minute)}`;
  return `${pad2(month)}-${pad2(day)} ${timePart}`;
}

// 生成人类可读的时间窗区间标签（如 2026-12-09 – 2026-12-15 或 2025-11-16 – 2026-12-16 · 全部时间）。
export function formatDateWindowLabel(
  preset: DateRangePreset,
  startAt: string,
  endAt: string,
  timezone = "Asia/Shanghai",
  summarySince?: string,
): string {
  const start = parseValidDate(startAt);
  const end = parseValidDate(endAt);
  if (!start || !end) return "—";
  const tz = normalizeTimezone(timezone);
  if (preset === "all_time") {
    const inclusiveEnd = new Date(Math.max(0, end.getTime() - 1000));
    const endLabel = formatDate(inclusiveEnd, tz);
    if (summarySince && summarySince.trim() !== "") {
      return `${summarySince.trim()} – ${endLabel}`;
    }
    return `开站至今 – ${endLabel}`;
  }
  if (preset === "24h") {
    return `${formatShortDateTime(start, tz, false)} – ${formatShortDateTime(end, tz, false)}`;
  }
  const startLabel = formatDate(start, tz);
  // 半开区间上界减 1 秒得到包含式自然日终点。
  const inclusiveEnd = new Date(Math.max(start.getTime(), end.getTime() - 1000));
  const endLabel = formatDate(inclusiveEnd, tz);
  if (startLabel === endLabel) {
    return startLabel;
  }
  return `${startLabel} – ${endLabel}`;
}

// 相对时间展示：刚刚 / N 秒前 / N 分钟前 / N 小时前 / N 天前 / YYYY-MM-DD。
export function formatRelativeTime(iso: string, nowMs: number = Date.now(), timezone?: string): string {
  const d = parseValidDate(iso);
  if (!d) return "—";
  const diffSec = Math.floor((nowMs - d.getTime()) / 1000);
  if (diffSec < 10) return "刚刚";
  if (diffSec < 60) return `${diffSec} 秒前`;
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)} 分钟前`;
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)} 小时前`;
  const days = Math.floor(diffSec / 86400);
  if (days < 7) return `${days} 天前`;
  return formatDate(d, timezone);
}

const exactIntFormatter = new Intl.NumberFormat("en-US", { maximumFractionDigits: 0 });

// 确定性千分位精确整数格式（跨环境一致，避免浏览器区域差异）。
export function formatExactNumber(value: number): string {
  if (!Number.isFinite(value)) return "0";
  return exactIntFormatter.format(Math.round(value));
}

function stripTrailingZeroDecimal(s: string): string {
  return s.endsWith(".0") ? s.slice(0, -2) : s;
}

// 紧凑大数字格式（< 10k 保留千分位整数，>= 10k 自动进位为 k / M / B 并去除冗余 .0）。
export function formatShortNumber(value: number): string {
  if (!Number.isFinite(value)) return "0";
  const sign = value < 0 ? "-" : "";
  const abs = Math.abs(value);
  if (abs < 10_000) {
    return `${sign}${formatExactNumber(abs)}`;
  }
  if (abs < 999_950) {
    return `${sign}${stripTrailingZeroDecimal((abs / 1_000).toFixed(1))}k`;
  }
  if (abs < 999_950_000) {
    return `${sign}${stripTrailingZeroDecimal((abs / 1_000_000).toFixed(1))}M`;
  }
  return `${sign}${stripTrailingZeroDecimal((abs / 1_000_000_000).toFixed(1))}B`;
}

// 百分比格式：默认整数，支持指定小数位并自动剥离冗余 .0。
export function formatPercent(value: number, decimals = 0): string {
  if (!Number.isFinite(value)) return "0%";
  const clamped = Math.max(0, Math.min(100, value));
  if (decimals <= 0) {
    return `${Math.round(clamped)}%`;
  }
  return `${stripTrailingZeroDecimal(clamped.toFixed(decimals))}%`;
}

// 停留时长格式：0s / 45s / 3m / 3m 12s / 2h 15m / 1d 4h。
export function formatDurationSeconds(totalSeconds: number): string {
  if (!Number.isFinite(totalSeconds) || totalSeconds <= 0) return "0s";
  const sec = Math.round(totalSeconds);
  if (sec < 60) return `${sec}s`;
  const mins = Math.floor(sec / 60);
  const remSec = sec % 60;
  if (mins < 60) {
    return remSec === 0 ? `${mins}m` : `${mins}m ${remSec}s`;
  }
  const hours = Math.floor(mins / 60);
  const remMins = mins % 60;
  if (hours < 24) {
    return remMins === 0 ? `${hours}h` : `${hours}h ${remMins}m`;
  }
  const days = Math.floor(hours / 24);
  const remHours = hours % 24;
  return remHours === 0 ? `${days}d` : `${days}d ${remHours}h`;
}

// 字节体积格式：B / KB / MB / GB。
export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
  if (bytes < 1024) return `${Math.round(bytes)} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let val = bytes / 1024;
  let idx = 0;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${stripTrailingZeroDecimal(val.toFixed(1))} ${units[idx]}`;
}

// Core Web Vitals 统一指标展示（CLS 三位小数，毫秒指标千分位取整）。
export function formatVitalValue(metric: string, val?: number): string {
  if (typeof val !== "number" || !Number.isFinite(val)) return "—";
  if (metric.toUpperCase() === "CLS") return val.toFixed(3);
  return `${formatExactNumber(Math.round(val))} ms`;
}

// 趋势图 X 轴标签格式化：日粒度展示 MM-DD，小时粒度展示 HH:mm。
export function formatChartAxisLabel(bucket: string): string {
  if (!bucket) return "";
  if (bucket.includes("T") && bucket.length >= 16) {
    return bucket.slice(11, 16);
  }
  if (bucket.length >= 10) {
    return bucket.slice(5, 10);
  }
  return bucket;
}

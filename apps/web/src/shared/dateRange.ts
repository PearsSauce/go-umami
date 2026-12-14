export type DateRangePreset = "24h" | "7d" | "30d" | "90d";

export const DATE_RANGE_OPTIONS: { id: DateRangePreset; label: string }[] = [
  { id: "24h", label: "最近 24 小时" },
  { id: "7d", label: "最近 7 天" },
  { id: "30d", label: "最近 30 天" },
  { id: "90d", label: "最近 90 天" },
];

export const TIMEZONE_OPTIONS = [
  { id: "Asia/Shanghai", label: "Asia/Shanghai (UTC+8)" },
  { id: "America/New_York", label: "America/New_York" },
  { id: "Europe/London", label: "Europe/London" },
  { id: "Asia/Kolkata", label: "Asia/Kolkata (+05:30)" },
  { id: "UTC", label: "UTC" },
] as const;

// 构造严格对齐站点自然日边界的时间窗，使默认 7 天 / 30 天查询命中主时区位图直读路径。
export function buildDateWindow(preset: DateRangePreset): { startAt: string; endAt: string } {
  const now = new Date();
  if (preset === "24h") {
    const end = new Date(Math.ceil(now.getTime() / (3600 * 1000)) * 3600 * 1000);
    const start = new Date(end.getTime() - 24 * 3600 * 1000);
    return { startAt: start.toISOString(), endAt: end.toISOString() };
  }
  const days = preset === "7d" ? 8 : preset === "30d" ? 30 : 90;
  const shOffsetMs = 8 * 3600 * 1000;
  const shNow = new Date(now.getTime() + shOffsetMs);
  const shTomorrowMidnightUTC =
    Date.UTC(shNow.getUTCFullYear(), shNow.getUTCMonth(), shNow.getUTCDate() + 1) - shOffsetMs;
  const shStartUTC = shTomorrowMidnightUTC - days * 24 * 3600 * 1000;
  return {
    startAt: new Date(shStartUTC).toISOString(),
    endAt: new Date(shTomorrowMidnightUTC).toISOString(),
  };
}

export function formatShortNumber(value: number): string {
  if (value >= 1_000_000) return `${(value / 1_000_000).toFixed(1)}M`;
  if (value >= 10_000) return `${(value / 1_000).toFixed(1)}k`;
  return value.toLocaleString();
}

export function formatDurationSeconds(totalSeconds: number): string {
  const sec = Math.max(0, Math.round(totalSeconds));
  if (sec < 60) return `${sec}s`;
  const mins = Math.floor(sec / 60);
  const rem = sec % 60;
  if (mins < 60) return `${mins}m ${rem}s`;
  const hours = Math.floor(mins / 60);
  return `${hours}h ${mins % 60}m`;
}

export function formatRelativeTime(iso: string): string {
  const diffSec = Math.max(0, Math.floor((Date.now() - new Date(iso).getTime()) / 1000));
  if (diffSec < 60) return `${diffSec} 秒前`;
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)} 分钟前`;
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)} 小时前`;
  return new Date(iso).toLocaleDateString();
}

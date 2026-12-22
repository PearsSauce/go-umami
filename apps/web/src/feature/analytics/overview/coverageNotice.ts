import type { OverviewStats } from "../../../shared/api/types";
import { formatDateTime } from "../../../shared/dateRange";

type Coverage = Pick<
  OverviewStats,
  "detail_coverage" | "detail_available_since" | "history_gap" | "timezone" | "timezone_fallback"
>;

export function formatCoverageNotice(stats: Coverage | null | undefined, timezone: string, filtered: boolean) {
  if (!stats) return "";
  const parts: string[] = [];
  if (stats.history_gap) parts.push("部分历史数据已无法恢复，统计结果仅包含可核实的数据。");
  if (stats.detail_coverage === "summary_only" || stats.detail_coverage === "partial") {
    parts.push(stats.detail_coverage === "summary_only" ? "所选时段已无访问明细。" : "所选时段的访问明细不完整。");
    const zone = timezone || stats.timezone;
    if (stats.detail_available_since) {
      parts.push(`自 ${formatDateTime(stats.detail_available_since, zone)}（${zone}）起保留完整明细。`);
    }
    if (filtered) parts.push("筛选结果仅覆盖可用数据，不能代表整个时段。");
    else if (stats.detail_coverage === "partial") parts.push("排行和地图仅基于保留的明细。");
  }
  if (stats.timezone_fallback) parts.push(`归档汇总按站点主时区（${stats.timezone}）显示。`);
  return parts.join("");
}

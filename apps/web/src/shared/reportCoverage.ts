import type { AttributionItem, AttributionResponse, ReportCoverage } from "./apiClient";
import { formatPercent } from "./dateRange";

export function hasHistoryGap(result: ReportCoverage | null): boolean {
  return result?.coverage === "history_gap";
}

export function channelLabel(item: AttributionItem): string {
  if (item.source_status === "unknown") return "来源未知";
  if (item.source_status === "direct" || (!item.source_status && item.channel === "(direct)")) return "直接访问";
  return item.channel;
}

export function attributionCsvRows(result: AttributionResponse) {
  if (hasHistoryGap(result)) return [];
  const coverage = result.lookback_coverage === "history_gap" ? "历史数据不完整" :
    result.lookback_coverage === "full" ? "完整" : "未提供";
  return result.items.map((item) => [
    channelLabel(item),
    item.conversions,
    formatPercent(item.share, 1),
    item.source_status ?? "",
    coverage,
    result.detail_available_since ?? "",
  ]);
}

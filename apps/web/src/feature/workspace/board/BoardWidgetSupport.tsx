import { EmptyState, ProgressBar } from "@heroui/react";

import type { BoardWidgetConfig, MetricItem } from "../../../shared/apiClient";
import { formatExactNumber } from "../../../shared/dateRange";

export const COL_SPAN_CLASS: Record<number, string> = {
  1: "lg:col-span-1",
  2: "lg:col-span-2",
  3: "lg:col-span-3",
  4: "lg:col-span-4",
  5: "lg:col-span-5",
  6: "lg:col-span-6",
  7: "lg:col-span-7",
  8: "lg:col-span-8",
  9: "lg:col-span-9",
  10: "lg:col-span-10",
  11: "lg:col-span-11",
  12: "lg:col-span-12",
};

export const DEFAULT_PRESET_WIDGETS: BoardWidgetConfig[] = [
  { id: "w_kpi", type: "kpi_stats", title: "核心概览指标", col_span: 8, row_span: 1 },
  { id: "w_rt", type: "realtime_active", title: "当前在线访客", col_span: 4, row_span: 1 },
  { id: "w_ts", type: "pv_uv_timeseries", title: "PV / 精确 UV 趋势图", col_span: 8, row_span: 1 },
  { id: "w_pages", type: "top_pages", title: "热门页面", col_span: 4, row_span: 1 },
  { id: "w_geo", type: "top_countries", title: "全球访客分布地图", col_span: 12, row_span: 1 },
  { id: "w_vitals", type: "web_vitals", title: "Core Web Vitals", col_span: 6, row_span: 1 },
  { id: "w_ref", type: "top_referrers", title: "来源域名排行", col_span: 6, row_span: 1 },
];

export const METRIC_WIDGET_DIMENSION: Record<string, string> = {
  top_pages: "url_path",
  top_referrers: "referrer_domain",
  top_browsers: "browser",
  top_os: "os",
  top_devices: "device",
  top_utm: "utm_source",
  custom_events: "event_name",
};

export const CATALOG_CATEGORIES: { id: string; label: string }[] = [
  { id: "all", label: "全部组件" },
  { id: "overview", label: "概览与趋势" },
  { id: "dimensions", label: "流量维度与地图" },
  { id: "reports", label: "高级报表" },
  { id: "experience", label: "体验监控" },
];

export function MetricRankList({
  items,
  emptyText,
  formatLabel,
}: {
  items: MetricItem[];
  emptyText: string;
  formatLabel?: (value: string) => string;
}) {
  if (items.length === 0) {
    return <EmptyState className="py-6 text-center text-xs text-muted">{emptyText}</EmptyState>;
  }
  const maxVal = Math.max(1, ...items.map((i) => i.visitors));
  return (
    <div className="flex flex-col gap-2 text-xs tabular-nums">
      {items.slice(0, 6).map((m) => {
        const label = formatLabel ? formatLabel(m.value) : m.value || "(未知)";
        const pct = Math.max(4, Math.round((m.visitors / maxVal) * 100));
        return (
          <div key={`${m.value}-${m.country ?? ""}`} className="flex flex-col gap-1">
            <div className="flex items-center justify-between gap-2">
              <span className="truncate text-foreground">{label}</span>
              <span className="shrink-0 font-semibold text-foreground">{formatExactNumber(m.visitors)}</span>
            </div>
            <ProgressBar aria-label={`${label} 访客占比`} value={pct} color="accent" size="sm">
              <ProgressBar.Track className="h-1">
                <ProgressBar.Fill />
              </ProgressBar.Track>
            </ProgressBar>
          </div>
        );
      })}
    </div>
  );
}

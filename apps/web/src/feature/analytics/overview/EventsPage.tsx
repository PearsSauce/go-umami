import { Chip } from "@heroui/react";
import { useCallback, useEffect, useMemo, useState } from "react";

import {
  type EventDetailItem,
  fetchOverviewEvents,
  fetchOverviewMetrics,
  type MetricItem,
  type WebsiteItem,
} from "../../../shared/apiClient";
import { buildDateWindow, DATE_RANGE_OPTIONS, type DateRangePreset } from "../../../shared/dateRange";

export interface EventsPageProps {
  token: string;
  website: WebsiteItem;
  datePreset: DateRangePreset;
  onDatePresetChange: (preset: DateRangePreset) => void;
}

export function EventsPage({ token, website, datePreset, onDatePresetChange }: EventsPageProps) {
  const [events, setEvents] = useState<EventDetailItem[]>([]);
  const [topEvents, setTopEvents] = useState<MetricItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const windowBounds = useMemo(() => buildDateWindow(datePreset), [datePreset]);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const [evs, met] = await Promise.all([
        fetchOverviewEvents(token, website.ID, { ...windowBounds, limit: 60 }),
        fetchOverviewMetrics(token, website.ID, { ...windowBounds, dimension: "event_name", limit: 12 }),
      ]);
      setEvents(evs.items);
      setTopEvents(met.items.filter((m) => m.value.trim() !== ""));
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载事件明细失败");
    } finally {
      setLoading(false);
    }
  }, [token, website.ID, windowBounds]);

  useEffect(() => {
    void load();
  }, [load]);

  const maxEventCount = Math.max(1, ...topEvents.map((e) => e.pageviews));

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-foreground">事件</h1>
          <p className="mt-0.5 text-xs text-muted">{website.Name} · 页面访问与自定义埋点事件流水</p>
        </div>
        <select
          aria-label="选择统计时间范围"
          value={datePreset}
          onChange={(e) => onDatePresetChange(e.target.value as DateRangePreset)}
          className="umami-select"
        >
          {DATE_RANGE_OPTIONS.map((opt) => (
            <option key={opt.id} value={opt.id}>
              {opt.label}
            </option>
          ))}
        </select>
      </div>

      {error && (
        <div className="rounded-xl border border-danger/30 bg-danger/10 px-4 py-3 text-xs text-danger">{error}</div>
      )}

      {topEvents.length > 0 && (
        <div className="umami-card p-5">
          <div className="mb-3 flex items-center justify-between">
            <h2 className="text-sm font-semibold text-foreground">自定义事件排行</h2>
            <span className="text-xs text-muted">触发次数 / 访客</span>
          </div>
          <div className="flex flex-col gap-1.5">
            {topEvents.map((item) => (
              <div
                key={item.value}
                className="relative flex h-8 items-center justify-between overflow-hidden rounded-md px-3 text-[13px]"
              >
                <div
                  className="pointer-events-none absolute inset-y-0 left-0 rounded-md"
                  style={{
                    width: `${Math.max(4, Math.round((item.pageviews / maxEventCount) * 100))}%`,
                    backgroundColor: "var(--umami-bar-fill)",
                  }}
                />
                <span className="relative z-10 font-mono text-xs font-medium text-foreground">{item.value}</span>
                <span className="relative z-10 text-xs tabular-nums text-muted">
                  <strong className="text-foreground">{item.pageviews}</strong> 次 · {item.visitors} 访客
                </span>
              </div>
            ))}
          </div>
        </div>
      )}

      <div className="umami-card overflow-hidden">
        <div className="overflow-x-auto">
          <table className="w-full border-collapse text-left text-[13px]">
            <thead>
              <tr className="border-b border-border text-xs text-muted">
                <th className="px-5 py-3.5 font-medium">类型</th>
                <th className="px-5 py-3.5 font-medium">路径 / 事件名称</th>
                <th className="px-5 py-3.5 font-medium">来源</th>
                <th className="px-5 py-3.5 font-medium">环境</th>
                <th className="px-5 py-3.5 text-right font-medium">时间</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-border/70">
              {events.map((ev) => (
                <tr key={ev.event_id} className="hover:bg-surface-secondary/60">
                  <td className="px-5 py-3">
                    <Chip color={ev.event_type === 2 ? "accent" : "default"} variant="soft" size="sm">
                      <Chip.Label>{ev.event_type === 2 ? "事件" : "浏览"}</Chip.Label>
                    </Chip>
                  </td>
                  <td className="px-5 py-3">
                    <div className="font-medium text-foreground">{ev.event_name || ev.url_path}</div>
                    {ev.event_name && <div className="text-xs text-muted">{ev.url_path}</div>}
                  </td>
                  <td className="px-5 py-3 text-xs text-muted">{ev.referrer_domain || "(直接访问)"}</td>
                  <td className="px-5 py-3 text-xs text-muted">
                    {[ev.browser, ev.os, ev.device].filter(Boolean).join(" · ") || "—"}
                  </td>
                  <td className="px-5 py-3 text-right text-xs text-muted tabular-nums">
                    {new Date(ev.created_at).toLocaleString()}
                  </td>
                </tr>
              ))}
              {!loading && events.length === 0 && (
                <tr>
                  <td colSpan={5} className="py-14 text-center text-xs text-muted">
                    当前时间范围内暂无事件记录
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  );
}

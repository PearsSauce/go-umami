import { Button } from "@heroui/react";
import { useCallback, useEffect, useMemo, useState } from "react";

import {
  type ActiveVisitorsResponse,
  type EventDetailItem,
  fetchActiveVisitors,
  fetchOverviewEvents,
  fetchOverviewMetrics,
  type MetricItem,
  type WebsiteItem,
} from "../../../shared/apiClient";
import { buildDateWindow, formatRelativeTime } from "../../../shared/dateRange";
import { RefreshIcon } from "../../../shared/icons";

export interface RealtimePageProps {
  token: string;
  website: WebsiteItem;
}

export function RealtimePage({ token, website }: RealtimePageProps) {
  const [active, setActive] = useState<ActiveVisitorsResponse | null>(null);
  const [events, setEvents] = useState<EventDetailItem[]>([]);
  const [topPages, setTopPages] = useState<MetricItem[]>([]);
  const [autoRefresh, setAutoRefresh] = useState(true);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const win = buildDateWindow("24h");
      const [act, evs, pages] = await Promise.all([
        fetchActiveVisitors(token, website.ID),
        fetchOverviewEvents(token, website.ID, { ...win, limit: 30 }),
        fetchOverviewMetrics(token, website.ID, { ...win, dimension: "url_path", limit: 10 }),
      ]);
      setActive(act);
      setEvents(evs.items);
      setTopPages(pages.items);
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载实时数据失败");
    } finally {
      setLoading(false);
    }
  }, [token, website.ID]);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    if (!autoRefresh) return;
    const id = window.setInterval(() => void load(), 15000);
    return () => window.clearInterval(id);
  }, [autoRefresh, load]);

  const pageviews24h = useMemo(() => events.filter((e) => e.event_type === 1).length, [events]);
  const customEvents24h = useMemo(() => events.filter((e) => e.event_type !== 1).length, [events]);

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-foreground">实时</h1>
          <p className="mt-0.5 text-xs text-muted">{website.Name} · 近 30 分钟实时在线与最新访问流</p>
        </div>
        <div className="flex items-center gap-2">
          <Button
            size="sm"
            variant={autoRefresh ? "primary" : "secondary"}
            onPress={() => setAutoRefresh((v) => !v)}
          >
            {autoRefresh ? "自动刷新：开启" : "自动刷新：暂停"}
          </Button>
          <Button size="sm" variant="secondary" isDisabled={loading} onPress={() => void load()} aria-label="立即刷新">
            <RefreshIcon className={`h-4 w-4 ${loading ? "animate-spin" : ""}`} />
          </Button>
        </div>
      </div>

      {error && (
        <div className="rounded-xl border border-danger/30 bg-danger/10 px-4 py-3 text-xs text-danger">{error}</div>
      )}

      <section className="umami-card grid grid-cols-1 divide-y divide-border sm:grid-cols-3 sm:divide-x sm:divide-y-0">
        <div className="flex flex-col gap-1 px-6 py-5">
          <span className="inline-flex items-center gap-1.5 text-xs font-medium text-muted">
            <span className="h-2 w-2 rounded-full bg-emerald-500" />
            当前在线访客（近 {active?.window_minutes ?? 30} 分钟）
          </span>
          <span className="text-3xl font-bold tracking-tight text-foreground tabular-nums">
            {active?.visitors ?? 0}
          </span>
        </div>
        <div className="flex flex-col gap-1 px-6 py-5">
          <span className="text-xs font-medium text-muted">近期页面浏览</span>
          <span className="text-3xl font-bold tracking-tight text-foreground tabular-nums">{pageviews24h}</span>
        </div>
        <div className="flex flex-col gap-1 px-6 py-5">
          <span className="text-xs font-medium text-muted">近期自定义事件</span>
          <span className="text-3xl font-bold tracking-tight text-foreground tabular-nums">{customEvents24h}</span>
        </div>
      </section>

      <div className="grid grid-cols-1 gap-5 lg:grid-cols-3">
        <div className="umami-card overflow-hidden lg:col-span-2">
          <div className="border-b border-border px-5 py-3.5 text-sm font-semibold text-foreground">
            最新动态
          </div>
          <div className="divide-y divide-border/70">
            {events.map((ev) => (
              <div key={ev.event_id} className="flex items-center justify-between gap-3 px-5 py-3 text-[13px]">
                <div className="flex min-w-0 items-center gap-2.5">
                  <span
                    className={`h-2 w-2 shrink-0 rounded-full ${
                      ev.event_type === 2 ? "bg-amber-500" : "bg-accent"
                    }`}
                  />
                  <div className="min-w-0">
                    <div className="truncate font-medium text-foreground">
                      {ev.event_name ? `触发事件 ${ev.event_name}` : ev.url_path}
                    </div>
                    <div className="truncate text-xs text-muted">
                      {ev.url_path} · {ev.browser || "未知浏览器"} · {ev.os || "未知系统"}
                    </div>
                  </div>
                </div>
                <span className="shrink-0 text-xs text-muted tabular-nums">
                  {formatRelativeTime(ev.created_at)}
                </span>
              </div>
            ))}
            {events.length === 0 && (
              <div className="py-14 text-center text-xs text-muted">近 24 小时暂无实时访问动态</div>
            )}
          </div>
        </div>

        <div className="umami-card overflow-hidden">
          <div className="flex items-center justify-between border-b border-border px-5 py-3.5">
            <span className="text-sm font-semibold text-foreground">热门页面（24h）</span>
            <span className="text-xs text-muted">访客</span>
          </div>
          <div className="flex flex-col gap-1 p-3">
            {topPages.map((p) => (
              <div key={p.value} className="flex items-center justify-between rounded-md px-2.5 py-2 text-[13px]">
                <span className="truncate text-foreground">{p.value}</span>
                <span className="ml-3 shrink-0 font-semibold text-foreground tabular-nums">{p.visitors}</span>
              </div>
            ))}
            {topPages.length === 0 && (
              <div className="py-12 text-center text-xs text-muted">暂无活跃页面</div>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}

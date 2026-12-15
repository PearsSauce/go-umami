import { KPI } from "@heroui-pro/react/kpi";
import { KPIGroup } from "@heroui-pro/react/kpi-group";
import { Timeline } from "@heroui-pro/react/timeline";
import {
  Alert,
  Button,
  Card,
  Chip,
  EmptyState,
  Label,
  ProgressBar,
  Spinner,
  Switch,
  Tooltip,
} from "@heroui/react";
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
import { buildDateWindow, formatExactNumber, formatRelativeTime } from "../../../shared/dateRange";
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
      const win = buildDateWindow("24h", website.ReportTimezone || "Asia/Shanghai");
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
  const maxPageVisitors = Math.max(1, ...topPages.map((p) => p.visitors));

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-foreground">实时</h1>
          <p className="mt-0.5 text-xs text-muted">{website.Name} · 近 30 分钟实时在线与最新访问流</p>
        </div>
        <div className="flex items-center gap-3">
          <Switch isSelected={autoRefresh} onChange={setAutoRefresh} size="sm">
            <Switch.Content className="flex items-center gap-2">
              <Switch.Control>
                <Switch.Thumb />
              </Switch.Control>
              <Label className="text-xs text-muted">自动刷新</Label>
            </Switch.Content>
          </Switch>

          <Tooltip delay={0}>
            <Button
              isIconOnly
              size="sm"
              variant="secondary"
              isDisabled={loading}
              onPress={() => void load()}
              aria-label="立即刷新"
            >
              {loading ? <Spinner size="sm" color="current" /> : <RefreshIcon className="h-4 w-4" />}
            </Button>
            <Tooltip.Content>
              <p>立即刷新实时流</p>
            </Tooltip.Content>
          </Tooltip>
        </div>
      </div>

      {error && (
        <Alert status="danger">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>{error}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      <KPIGroup aria-label="实时访问核心指标">
        <KPI>
          <KPI.Header>
            <span className="h-2 w-2 rounded-full bg-emerald-500" />
            <KPI.Title>当前在线访客（近 {active?.window_minutes ?? 30} 分钟）</KPI.Title>
          </KPI.Header>
          <KPI.Content>
            <KPI.Value value={active?.visitors ?? 0} className="tabular-nums">
              {() => formatExactNumber(active?.visitors ?? 0)}
            </KPI.Value>
          </KPI.Content>
        </KPI>
        <KPIGroup.Separator />
        <KPI>
          <KPI.Header>
            <KPI.Title>近期页面浏览</KPI.Title>
          </KPI.Header>
          <KPI.Content>
            <KPI.Value value={pageviews24h} className="tabular-nums">
              {() => formatExactNumber(pageviews24h)}
            </KPI.Value>
          </KPI.Content>
        </KPI>
        <KPIGroup.Separator />
        <KPI>
          <KPI.Header>
            <KPI.Title>近期自定义事件</KPI.Title>
          </KPI.Header>
          <KPI.Content>
            <KPI.Value value={customEvents24h} className="tabular-nums">
              {() => formatExactNumber(customEvents24h)}
            </KPI.Value>
          </KPI.Content>
        </KPI>
      </KPIGroup>

      <div className="grid grid-cols-1 gap-5 lg:grid-cols-3">
        <Card className="overflow-hidden p-0 lg:col-span-2">
          <Card.Header className="border-b border-border/70 px-5 py-3.5">
            <Card.Title className="text-sm">最新动态</Card.Title>
          </Card.Header>
          <Card.Content className="p-5">
            {events.length > 0 ? (
              <Timeline size="sm" density="compact" aria-label="实时访问时间线">
                {events.map((ev, idx) => {
                  const status = ev.event_type === 2 ? "warning" : idx === 0 ? "current" : "success";
                  return (
                    <Timeline.Item key={ev.event_id} status={status}>
                      <Timeline.Marker>
                        <span className="h-1.5 w-1.5 rounded-full bg-current" />
                      </Timeline.Marker>
                      <Timeline.Content>
                        <div className="flex items-start justify-between gap-3 text-[13px]">
                          <div className="flex min-w-0 flex-col gap-1">
                            <div className="flex flex-wrap items-center gap-2">
                              <Chip size="sm" variant="soft" color={ev.event_type === 2 ? "warning" : "accent"}>
                                <Chip.Label>{ev.event_type === 2 ? "事件" : "浏览"}</Chip.Label>
                              </Chip>
                              <span className="truncate font-medium text-foreground">
                                {ev.event_name ? `触发事件 ${ev.event_name}` : ev.url_path}
                              </span>
                            </div>
                            <div className="truncate text-xs text-muted">
                              {ev.url_path} · {ev.browser || "未知浏览器"} · {ev.os || "未知系统"}
                            </div>
                          </div>
                          <span className="shrink-0 pt-0.5 text-xs text-muted tabular-nums">
                            {formatRelativeTime(ev.created_at, Date.now(), website.ReportTimezone || "Asia/Shanghai")}
                          </span>
                        </div>
                      </Timeline.Content>
                    </Timeline.Item>
                  );
                })}
              </Timeline>
            ) : (
              <EmptyState className="py-12 text-center text-xs text-muted">
                近 24 小时暂无实时访问动态
              </EmptyState>
            )}
          </Card.Content>
        </Card>

        <Card className="overflow-hidden p-0">
          <Card.Header className="flex flex-row items-center justify-between border-b border-border/70 px-5 py-3.5">
            <Card.Title className="text-sm">热门页面（24h）</Card.Title>
            <span className="text-xs text-muted">访客</span>
          </Card.Header>
          <Card.Content className="flex flex-col gap-3 p-4">
            {topPages.map((p) => (
              <div key={p.value} className="flex flex-col gap-1.5 text-[13px]">
                <div className="flex items-center justify-between gap-3">
                  <span className="truncate text-foreground">{p.value}</span>
                  <span className="shrink-0 font-semibold text-foreground tabular-nums">
                    {formatExactNumber(p.visitors)}
                  </span>
                </div>
                <ProgressBar
                  aria-label={`${p.value} 访客占比`}
                  value={Math.max(4, Math.round((p.visitors / maxPageVisitors) * 100))}
                  color="accent"
                  size="sm"
                >
                  <ProgressBar.Track className="h-1">
                    <ProgressBar.Fill />
                  </ProgressBar.Track>
                </ProgressBar>
              </div>
            ))}
            {topPages.length === 0 && (
              <EmptyState className="py-12 text-center text-xs text-muted">暂无活跃页面</EmptyState>
            )}
          </Card.Content>
        </Card>
      </div>
    </div>
  );
}

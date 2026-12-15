import { BarChart } from "@heroui-pro/react/bar-chart";
import { ChartTooltip } from "@heroui-pro/react/chart-tooltip";
import { KPI } from "@heroui-pro/react/kpi";
import { KPIGroup } from "@heroui-pro/react/kpi-group";
import { Timeline } from "@heroui-pro/react/timeline";
import {
  Alert,
  Button,
  Card,
  Chip,
  EmptyState,
  ProgressBar,
  Spinner,
  Switch,
  ToggleButton,
  ToggleButtonGroup,
  Tooltip,
} from "@heroui/react";
import { Suspense, lazy, useCallback, useEffect, useMemo, useState } from "react";

import {
  type ActiveVisitorsResponse,
  type EventDetailItem,
  fetchActiveVisitors,
  fetchOverviewEvents,
  fetchOverviewMetrics,
  type MetricItem,
  type OverviewFilterParams,
  type WebsiteItem,
} from "../../../shared/apiClient";
import { lookupCountryByAlpha2 } from "../../../shared/countryGeo";
import { formatExactNumber, formatRelativeTime } from "../../../shared/dateRange";
import { CloseIcon, RefreshIcon } from "../../../shared/icons";
import { SessionJourneyDrawer } from "./SessionJourneyDrawer";

const VisitorGeoMap = lazy(() =>
  import("../../../shared/VisitorGeoMap").then((m) => ({ default: m.VisitorGeoMap })),
);

export interface RealtimePageProps {
  token: string;
  website: WebsiteItem;
}

type RealtimeGeoFilterKey = "country" | "region" | "city";
type RealtimeWindow = "30m" | "1h" | "24h";

const REALTIME_WINDOW_META: Record<RealtimeWindow, { label: string; minutes: number; bucketMinutes: number; buckets: number }> = {
  "30m": { label: "近 30 分钟", minutes: 30, bucketMinutes: 1, buckets: 30 },
  "1h": { label: "近 1 小时", minutes: 60, bucketMinutes: 2, buckets: 30 },
  "24h": { label: "近 24 小时", minutes: 24 * 60, bucketMinutes: 60, buckets: 24 },
};

interface PulseTooltipEntry {
  color?: string;
  dataKey?: string | number;
  fill?: string;
  name?: string;
  value?: number | string;
}

function PulseTooltipContent({
  active,
  label,
  payload,
}: {
  active?: boolean;
  label?: string | number;
  payload?: readonly PulseTooltipEntry[];
}) {
  if (!active || !payload?.length) return null;
  return (
    <ChartTooltip active={active} indicator="dot">
      <ChartTooltip.Header>{String(label ?? "")}</ChartTooltip.Header>
      {payload.map((entry, idx) => (
        <ChartTooltip.Item key={`${String(entry.dataKey ?? idx)}-${idx}`}>
          <ChartTooltip.Indicator color={entry.color || entry.fill} />
          <ChartTooltip.Label>{entry.name ?? String(entry.dataKey ?? "")}</ChartTooltip.Label>
          <ChartTooltip.Value>{formatExactNumber(Number(entry.value ?? 0))}</ChartTooltip.Value>
        </ChartTooltip.Item>
      ))}
    </ChartTooltip>
  );
}

function buildRealtimeRange(win: RealtimeWindow, nowMs: number): { startAt: string; endAt: string } {
  const spanMs = REALTIME_WINDOW_META[win].minutes * 60 * 1000;
  return {
    startAt: new Date(nowMs - spanMs).toISOString(),
    endAt: new Date(nowMs + 1000).toISOString(),
  };
}

function formatBucketClock(ms: number, timeZone: string): string {
  try {
    return new Intl.DateTimeFormat("zh-CN", {
      timeZone,
      hour: "2-digit",
      minute: "2-digit",
      hour12: false,
    }).format(new Date(ms));
  } catch {
    const d = new Date(ms);
    return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
  }
}

function formatEventLocation(ev: EventDetailItem): string {
  const countryCode = ev.country?.trim().toUpperCase() ?? "";
  const countryGeo = countryCode ? lookupCountryByAlpha2(countryCode) : null;
  const countryName = countryGeo?.name ?? countryCode;
  const region = ev.region?.trim() ?? "";
  const city = ev.city?.trim() ?? "";

  if (countryCode === "CN") {
    if (region && city && region !== city) return `${region} · ${city}`;
    if (city) return city;
    if (region) return region;
    return "中国";
  }

  const parts: string[] = [];
  if (countryName) parts.push(countryName);
  if (region && region !== countryName) parts.push(region);
  if (city && city !== region) parts.push(city);
  return parts.join(" · ");
}

export function RealtimePage({ token, website }: RealtimePageProps) {
  const [windowMode, setWindowMode] = useState<RealtimeWindow>("24h");
  const [active, setActive] = useState<ActiveVisitorsResponse | null>(null);
  const [events, setEvents] = useState<EventDetailItem[]>([]);
  const [topPages, setTopPages] = useState<MetricItem[]>([]);
  const [countryItems, setCountryItems] = useState<MetricItem[]>([]);
  const [regionItems, setRegionItems] = useState<MetricItem[]>([]);
  const [cityItems, setCityItems] = useState<MetricItem[]>([]);
  const [geoFilters, setGeoFilters] = useState<Pick<OverviewFilterParams, RealtimeGeoFilterKey>>({});
  const [autoRefresh, setAutoRefresh] = useState(true);
  const [lastUpdatedMs, setLastUpdatedMs] = useState<number>(() => Date.now());
  const [inspectEvent, setInspectEvent] = useState<EventDetailItem | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const activeTZ = website.ReportTimezone || "Asia/Shanghai";

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    const nowMs = Date.now();
    try {
      const win = buildRealtimeRange(windowMode, nowMs);
      const [act, evs, pages, countries, regions, cities] = await Promise.all([
        fetchActiveVisitors(token, website.ID),
        fetchOverviewEvents(token, website.ID, { ...win, limit: 200, filters: geoFilters }),
        fetchOverviewMetrics(token, website.ID, { ...win, dimension: "url_path", limit: 10, filters: geoFilters }),
        fetchOverviewMetrics(token, website.ID, { ...win, dimension: "country", limit: 60 }),
        fetchOverviewMetrics(token, website.ID, { ...win, dimension: "region", limit: 80 }),
        fetchOverviewMetrics(token, website.ID, { ...win, dimension: "city", limit: 80 }),
      ]);
      setActive(act);
      setEvents(evs.items);
      setTopPages(pages.items);
      setCountryItems(countries.items);
      setRegionItems(regions.items);
      setCityItems(cities.items);
      setLastUpdatedMs(nowMs);
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载实时数据失败");
    } finally {
      setLoading(false);
    }
  }, [token, website.ID, windowMode, geoFilters]);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    if (!autoRefresh) return;
    const id = window.setInterval(() => void load(), 15000);
    return () => window.clearInterval(id);
  }, [autoRefresh, load]);

  const toggleGeoFilter = useCallback((key: RealtimeGeoFilterKey, value: string) => {
    const clean = value.trim();
    if (!clean || clean === "(direct)") return;
    setGeoFilters((prev) => {
      if (prev[key] === clean) {
        const next = { ...prev };
        delete next[key];
        return next;
      }
      return { [key]: clean };
    });
  }, []);

  const clearGeoFilters = useCallback(() => setGeoFilters({}), []);

  const pageviewsInWin = useMemo(() => events.filter((e) => e.event_type === 1).length, [events]);
  const customEventsInWin = useMemo(() => events.filter((e) => e.event_type !== 1).length, [events]);
  const maxPageVisitors = Math.max(1, ...topPages.map((p) => p.visitors));
  const geoTotalVisitors = useMemo(
    () => Math.max(1, countryItems.reduce((acc, c) => acc + c.visitors, 0) || (active?.visitors ?? 1)),
    [countryItems, active?.visitors],
  );

  const pulseChartData = useMemo<Record<string, string | number>[]>(() => {
    const meta = REALTIME_WINDOW_META[windowMode];
    const bucketMs = meta.bucketMinutes * 60 * 1000;
    const endAligned = Math.ceil(lastUpdatedMs / bucketMs) * bucketMs;
    const startAligned = endAligned - meta.buckets * bucketMs;
    const rows = Array.from({ length: meta.buckets }, (_, idx) => ({
      bucketStart: startAligned + idx * bucketMs,
      label: formatBucketClock(startAligned + idx * bucketMs, activeTZ),
      pageviews: 0,
      events: 0,
    }));
    for (const ev of events) {
      const ts = new Date(ev.created_at).getTime();
      if (!Number.isFinite(ts) || ts < startAligned || ts >= endAligned) continue;
      const idx = Math.min(meta.buckets - 1, Math.max(0, Math.floor((ts - startAligned) / bucketMs)));
      if (ev.event_type === 2) {
        rows[idx].events += 1;
      } else {
        rows[idx].pageviews += 1;
      }
    }
    return rows.map((r) => ({
      label: r.label,
      pageviews: r.pageviews,
      events: r.events,
    }));
  }, [events, windowMode, lastUpdatedMs, activeTZ]);

  const journeyRange = useMemo(() => buildRealtimeRange("24h", lastUpdatedMs), [lastUpdatedMs]);

  const activeFilterEntries = useMemo(() => {
    const entries: { key: RealtimeGeoFilterKey; label: string; value: string }[] = [];
    if (geoFilters.country) {
      const geo = lookupCountryByAlpha2(geoFilters.country);
      entries.push({
        key: "country",
        label: "国家 / 地区",
        value: geo ? `${geo.name} (${geo.code})` : geoFilters.country,
      });
    }
    if (geoFilters.region) {
      entries.push({ key: "region", label: "省 / 州", value: geoFilters.region });
    }
    if (geoFilters.city) {
      entries.push({ key: "city", label: "城市", value: geoFilters.city });
    }
    return entries;
  }, [geoFilters]);

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-foreground">实时</h1>
          <p className="mt-0.5 text-xs text-muted">
            {website.Name} · {REALTIME_WINDOW_META[windowMode].label}脉搏分布、3D 航线与最新访问流
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <ToggleButtonGroup
            aria-label="选择实时观测窗口"
            size="sm"
            selectionMode="single"
            disallowEmptySelection
            selectedKeys={new Set([windowMode])}
            onSelectionChange={(keys) => {
              const first = [...keys][0];
              if (first === "30m" || first === "1h" || first === "24h") {
                setWindowMode(first);
              }
            }}
          >
            <ToggleButton id="30m">近 30 分钟</ToggleButton>
            <ToggleButton id="1h">近 1 小时</ToggleButton>
            <ToggleButton id="24h">近 24 小时</ToggleButton>
          </ToggleButtonGroup>

          <Switch isSelected={autoRefresh} onChange={setAutoRefresh} size="sm">
            <Switch.Content className="flex items-center gap-2 text-xs text-muted">
              <Switch.Control>
                <Switch.Thumb />
              </Switch.Control>
              15s 自动刷新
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
            <KPI.Title>窗口内页面浏览</KPI.Title>
          </KPI.Header>
          <KPI.Content>
            <KPI.Value value={pageviewsInWin} className="tabular-nums">
              {() => formatExactNumber(pageviewsInWin)}
            </KPI.Value>
          </KPI.Content>
        </KPI>
        <KPIGroup.Separator />
        <KPI>
          <KPI.Header>
            <KPI.Title>窗口内自定义事件</KPI.Title>
          </KPI.Header>
          <KPI.Content>
            <KPI.Value value={customEventsInWin} className="tabular-nums">
              {() => formatExactNumber(customEventsInWin)}
            </KPI.Value>
          </KPI.Content>
        </KPI>
      </KPIGroup>

      <Card>
        <Card.Header className="flex flex-wrap items-center justify-between gap-2 pb-2">
          <div>
            <Card.Title className="text-sm">实时访问脉搏（{REALTIME_WINDOW_META[windowMode].label}）</Card.Title>
            <Card.Description>按时间分桶实时统计页面浏览与自定义事件活跃频次</Card.Description>
          </div>
          <div className="flex items-center gap-4 text-xs text-muted">
            <span className="inline-flex items-center gap-1.5">
              <span className="h-2.5 w-2.5 rounded-sm" style={{ backgroundColor: "var(--umami-chart-uv)" }} />
              <span className="text-foreground">页面浏览</span>
            </span>
            <span className="inline-flex items-center gap-1.5">
              <span className="h-2.5 w-2.5 rounded-sm bg-amber-500" />
              <span className="text-foreground">自定义事件</span>
            </span>
          </div>
        </Card.Header>
        <Card.Content className="pt-1">
          <BarChart
            aria-label="实时访问脉搏柱状图"
            data={pulseChartData}
            height={160}
            margin={{ top: 6, right: 8, left: 0, bottom: 0 }}
          >
            <BarChart.Grid strokeDasharray="3 3" vertical={false} />
            <BarChart.XAxis dataKey="label" interval="preserveStartEnd" minTickGap={28} />
            <BarChart.YAxis width={34} allowDecimals={false} />
            <BarChart.Tooltip
              content={(props) => (
                <PulseTooltipContent
                  active={props.active}
                  label={props.label}
                  payload={props.payload as readonly PulseTooltipEntry[] | undefined}
                />
              )}
            />
            <BarChart.Bar
              dataKey="pageviews"
              name="页面浏览"
              stackId="pulse"
              fill="var(--umami-chart-uv)"
              radius={[3, 3, 0, 0]}
              maxBarSize={18}
            />
            <BarChart.Bar
              dataKey="events"
              name="自定义事件"
              stackId="pulse"
              fill="#f59e0b"
              radius={[3, 3, 0, 0]}
              maxBarSize={18}
            />
          </BarChart>
        </Card.Content>
      </Card>

      {activeFilterEntries.length > 0 && (
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs text-muted">实时流地理筛选：</span>
          {activeFilterEntries.map((entry) => (
            <Chip key={entry.key} size="sm" variant="soft" color="warning">
              <Chip.Label>
                {entry.label}：{entry.value}
              </Chip.Label>
            </Chip>
          ))}
          <Button size="sm" variant="ghost" onPress={clearGeoFilters}>
            <CloseIcon className="h-3.5 w-3.5" />
            <span>清除筛选</span>
          </Button>
        </div>
      )}

      <Suspense
        fallback={
          <Card>
            <Card.Content>
              <EmptyState className="flex h-[340px] flex-col items-center justify-center gap-2.5 text-xs text-muted">
                <Spinner size="md" color="accent" aria-label="加载实时 3D 航线地球" />
                <span>正在加载实时 3D 航线地球...</span>
              </EmptyState>
            </Card.Content>
          </Card>
        }
      >
        <VisitorGeoMap
          items={countryItems}
          regionItems={regionItems}
          cityItems={cityItems}
          totalVisitors={geoTotalVisitors}
          activeCountry={geoFilters.country}
          activeRegion={geoFilters.region}
          activeCity={geoFilters.city}
          defaultMode="world-3d"
          storageKey="umami_realtime_geo_mode"
          titlePrefix="实时"
          onSelectCountry={(code) => toggleGeoFilter("country", code)}
          onSelectRegion={(region) => toggleGeoFilter("region", region)}
          onSelectCity={(city) => toggleGeoFilter("city", city)}
        />
      </Suspense>

      <div className="grid grid-cols-1 gap-5 lg:grid-cols-3">
        <Card className="overflow-hidden p-0 lg:col-span-2">
          <Card.Header className="flex flex-row items-center justify-between border-b border-border/70 px-5 py-3.5">
            <Card.Title className="text-sm">最新动态</Card.Title>
            <span className="text-xs text-muted tabular-nums">
              最近 {Math.min(30, events.length)} / {events.length} 条
            </span>
          </Card.Header>
          <Card.Content className="p-5">
            {events.length > 0 ? (
              <Timeline size="sm" density="compact" aria-label="实时访问时间线">
                {events.slice(0, 30).map((ev, idx) => {
                  const status = ev.event_type === 2 ? "warning" : idx === 0 ? "current" : "success";
                  const locationLabel = formatEventLocation(ev);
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
                              {locationLabel && (
                                <Chip size="sm" variant="soft" color="default">
                                  <Chip.Label>{locationLabel}</Chip.Label>
                                </Chip>
                              )}
                            </div>
                            <div className="truncate text-xs text-muted">
                              {ev.url_path} · {ev.browser || "未知浏览器"} · {ev.os || "未知系统"}
                            </div>
                          </div>
                          <div className="flex shrink-0 items-center gap-2">
                            <span className="text-xs text-muted tabular-nums">
                              {formatRelativeTime(ev.created_at, lastUpdatedMs, activeTZ)}
                            </span>
                            {ev.visit_id && (
                              <Button
                                size="sm"
                                variant="ghost"
                                onPress={() => setInspectEvent(ev)}
                                className="h-6 min-w-0 px-1.5 text-xs"
                              >
                                轨迹
                              </Button>
                            )}
                          </div>
                        </div>
                      </Timeline.Content>
                    </Timeline.Item>
                  );
                })}
              </Timeline>
            ) : (
              <EmptyState className="py-12 text-center text-xs text-muted">
                {activeFilterEntries.length > 0
                  ? `当前地理筛选条件下暂无${REALTIME_WINDOW_META[windowMode].label}动态`
                  : `${REALTIME_WINDOW_META[windowMode].label}暂无实时访问动态`}
              </EmptyState>
            )}
          </Card.Content>
        </Card>

        <Card className="overflow-hidden p-0">
          <Card.Header className="flex flex-row items-center justify-between border-b border-border/70 px-5 py-3.5">
            <Card.Title className="text-sm">热门页面（{REALTIME_WINDOW_META[windowMode].label}）</Card.Title>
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

      <SessionJourneyDrawer
        isOpen={Boolean(inspectEvent)}
        onClose={() => setInspectEvent(null)}
        token={token}
        websiteId={website.ID}
        visitId={inspectEvent?.visit_id ?? ""}
        sessionSeq={inspectEvent?.session_seq}
        startAt={journeyRange.startAt}
        endAt={journeyRange.endAt}
        timezone={activeTZ}
        highlightEventId={inspectEvent?.event_id}
      />
    </div>
  );
}

import { KPI } from "@heroui-pro/react/kpi";
import { KPIGroup } from "@heroui-pro/react/kpi-group";
import { TrendChip } from "@heroui-pro/react/trend-chip";
import {
  Alert,
  Button,
  Card,
  Chip,
  EmptyState,
  Link,
  ListBox,
  ProgressBar,
  Select,
  Skeleton,
  Spinner,
  Surface,
  Tabs,
  Tag,
  TagGroup,
  Tooltip,
} from "@heroui/react";
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";

import {
  type ActiveVisitorsResponse,
  type AnnotationItem,
  fetchActiveVisitors,
  fetchOverviewMetrics,
  fetchOverviewStats,
  fetchOverviewTimeSeries,
  fetchWebsiteLifetime,
  listAnnotations,
  listSegments,
  type MetricItem,
  type OverviewFilterParams,
  type OverviewStats,
  type SegmentItem,
  type SiteLifetimeTotals,
  type TimeSeriesPoint,
  type WebsiteItem,
} from "../../../shared/apiClient";
import { formatRegionDisplayName, formatRegionShortName } from "../../../shared/chinaRegions";
import { lookupCountryByAlpha2 } from "../../../shared/countryGeo";
import { downloadCsv } from "../../../shared/csvExport";
import {
  buildDateWindow,
  buildPreviousDateWindow,
  computeTrendDelta,
  type CustomDateRange,
  type DateRangePreset,
  formatDate,
  formatDateWindowLabel,
  formatDurationSeconds,
  formatExactNumber,
  formatPercent,
  formatShortNumber,
  TIMEZONE_OPTIONS,
} from "../../../shared/dateRange";
import { DateRangeSelector } from "../../../shared/DateRangeSelector";
import { DownloadIcon, ExpandIcon, GlobeIcon, RefreshIcon } from "../../../shared/icons";
import { MapSkeleton, OverviewKpiSkeleton } from "../../../shared/PageSkeletons";
import { TrafficBarChart } from "../../../shared/TrafficBarChart";
import { MetricsDetailDrawer } from "./MetricsDetailDrawer";

// MapLibre 离线世界地图独立延迟拆包，避免进入首屏主壳体积预算。
const VisitorGeoMap = lazy(() =>
  import("../../../shared/VisitorGeoMap").then((m) => ({ default: m.VisitorGeoMap })),
);

export interface WebsiteOverviewPageProps {
  token: string;
  website: WebsiteItem;
  datePreset: DateRangePreset;
  onDatePresetChange: (preset: DateRangePreset) => void;
  customDateRange: CustomDateRange | null;
  onCustomDateRangeChange: (range: CustomDateRange) => void;
  timezone: string;
  onTimezoneChange: (tz: string) => void;
  onOpenSettings: () => void;
}

type FilterKey = keyof OverviewFilterParams;

const FILTER_LABELS: Record<FilterKey, string> = {
  url_path: "页面路径",
  event_name: "事件",
  referrer_domain: "来源域名",
  utm_source: "UTM 来源",
  browser: "浏览器",
  os: "操作系统",
  device: "设备",
  country: "国家/地区",
  region: "省/州",
  city: "城市",
  referrer_neq: "排除来源",
  url_regex: "路径正则",
};

interface KpiTrendBadgeProps {
  current: number;
  previous: number | undefined;
  previousLabel: string;
  invertSentiment?: boolean;
}

function KpiTrendBadge({ current, previous, previousLabel, invertSentiment = false }: KpiTrendBadgeProps) {
  if (previous === undefined) return null;
  const delta = computeTrendDelta(current, previous, invertSentiment);
  const needsCustomArrow = invertSentiment && delta.direction !== "neutral";
  return (
    <Tooltip delay={0}>
      <span className="inline-flex">
        <TrendChip trend={delta.direction} variant="soft" size="sm" className="tabular-nums">
          {needsCustomArrow && (
            <TrendChip.Indicator>
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
                {delta.pct < 0 ? <path d="M12 5v14m5-5-5 5-5-5" /> : <path d="M12 19V5m-5 5 5-5 5 5" />}
              </svg>
            </TrendChip.Indicator>
          )}
          {delta.label}
        </TrendChip>
      </span>
      <Tooltip.Content>
        <p>较上期变化（上期：{previousLabel}）</p>
      </Tooltip.Content>
    </Tooltip>
  );
}

function segmentToFilters(seg: SegmentItem): OverviewFilterParams {
  const next: OverviewFilterParams = {};
  for (const rule of seg.parameters?.filters ?? []) {
    const val = rule.value?.trim();
    if (!val) continue;
    if (rule.op === "eq") {
      if (
        rule.column === "url_path" ||
        rule.column === "referrer_domain" ||
        rule.column === "utm_source" ||
        rule.column === "browser" ||
        rule.column === "os" ||
        rule.column === "device" ||
        rule.column === "country" ||
        rule.column === "region" ||
        rule.column === "city" ||
        rule.column === "event_name"
      ) {
        next[rule.column] = val;
      }
    } else if (rule.op === "neq" && rule.column === "referrer_domain") {
      next.referrer_neq = val;
    } else if (rule.op === "regex" && rule.column === "url_path") {
      next.url_regex = val;
    }
  }
  return next;
}

interface BreakdownTab {
  key: FilterKey;
  label: string;
}

interface MetricBreakdownCardProps {
  tabs: BreakdownTab[];
  activeTab: FilterKey;
  onTabChange: (key: FilterKey) => void;
  items: MetricItem[];
  totalVisitors: number;
  loading: boolean;
  activeFilterValue?: string;
  onSelectValue: (key: FilterKey, value: string) => void;
  onOpenDetail: (key: FilterKey, label: string) => void;
}

// 采用 HeroUI Tabs + Indicator 与 ProgressBar 构成的维度占比卡片，点击任意项可下钻筛选整页。
function MetricBreakdownCard({
  tabs,
  activeTab,
  onTabChange,
  items,
  totalVisitors,
  loading,
  activeFilterValue,
  onSelectValue,
  onOpenDetail,
}: MetricBreakdownCardProps) {
  const maxVal = Math.max(1, ...items.map((i) => i.visitors));
  const denom = Math.max(1, totalVisitors, maxVal);
  const activeTabLabel = tabs.find((t) => t.key === activeTab)?.label ?? FILTER_LABELS[activeTab];

  const renderRows = () => {
    if (loading && items.length === 0) {
      return (
        <div className="flex flex-col gap-3 py-2" role="status" aria-label="正在加载维度数据">
          {Array.from({ length: 6 }).map((_, idx) => (
            <div key={idx} className="flex flex-col gap-1.5 px-2">
              <div className="flex items-center justify-between gap-2">
                <Skeleton className="h-3.5 w-36 rounded-md" />
                <Skeleton className="h-3.5 w-14 rounded-md" />
              </div>
              <Skeleton className="h-1.5 w-full rounded-full" />
            </div>
          ))}
        </div>
      );
    }
    if (items.length === 0) {
      return (
        <EmptyState className="flex h-48 items-center justify-center text-xs text-muted">
          暂无数据
        </EmptyState>
      );
    }
    return (
      <div className="flex flex-col gap-1.5">
        {items.slice(0, 8).map((item) => {
          const rawVal = item.value;
          const isFallbackDirect = rawVal === "" || rawVal === "(direct)";
          const countryGeo = !isFallbackDirect && activeTab === "country" ? lookupCountryByAlpha2(rawVal) : null;
          const displayLabel = isFallbackDirect
            ? activeTab === "referrer_domain"
              ? "(直接访问)"
              : "(未知)"
            : countryGeo
              ? `${countryGeo.name} (${countryGeo.code})`
              : activeTab === "region"
                ? formatRegionDisplayName(rawVal, item.country)
                : rawVal;
          const barPct = Math.max(3, Math.round((item.visitors / maxVal) * 100));
          const pctLabel = formatPercent((item.visitors / denom) * 100);
          const isFiltered = activeFilterValue !== undefined && activeFilterValue === rawVal;
          const clickable = !isFallbackDirect;

          const geoContext =
            !isFallbackDirect && activeTab === "city"
              ? [item.region ? formatRegionShortName(item.region, item.country) : "", item.country]
                  .filter(Boolean)
                  .join(" · ")
              : !isFallbackDirect && activeTab === "region"
                ? (item.country ?? "")
                : "";

          return (
            <Button
              key={`${activeTab}-${item.country ?? ""}-${item.region ?? ""}-${rawVal}`}
              fullWidth
              variant={isFiltered ? "secondary" : "ghost"}
              isDisabled={!clickable}
              onPress={() => clickable && onSelectValue(activeTab, rawVal)}
              className={`h-auto flex-col items-stretch gap-1.5 rounded-xl px-3 py-2 text-left ${
                isFiltered ? "ring-1 ring-accent" : ""
              }`}
            >
              <div className="flex w-full items-center justify-between gap-2 text-[13px]">
                <span className="flex min-w-0 items-baseline gap-1.5 truncate font-normal text-foreground">
                  <span className="truncate">{displayLabel}</span>
                  {geoContext && <span className="shrink-0 text-[11px] text-muted">{geoContext}</span>}
                </span>
                <span className="flex shrink-0 items-center gap-2.5 tabular-nums">
                  <span className="font-semibold text-foreground" title={formatExactNumber(item.visitors)}>
                    {formatShortNumber(item.visitors)}
                  </span>
                  <span className="w-10 text-right text-xs text-muted">{pctLabel}</span>
                </span>
              </div>
              <ProgressBar aria-label={`${displayLabel} 访客占比`} value={barPct} color="accent" size="sm">
                <ProgressBar.Track className="h-1">
                  <ProgressBar.Fill />
                </ProgressBar.Track>
              </ProgressBar>
            </Button>
          );
        })}
      </div>
    );
  };

  return (
    <Card className="flex flex-col overflow-hidden p-0">
      <Tabs
        variant="secondary"
        selectedKey={activeTab}
        onSelectionChange={(k) => onTabChange(String(k) as FilterKey)}
        className="flex flex-1 flex-col"
      >
        <div className="flex items-center justify-between gap-2 border-b border-border/70 px-4 py-2.5">
          <Tabs.ListContainer className="w-fit">
            <Tabs.List aria-label="维度切换" className="w-fit">
              {tabs.map((tab) => (
                <Tabs.Tab key={tab.key} id={tab.key} className="whitespace-nowrap px-3 text-[13px]">
                  {tab.label}
                  <Tabs.Indicator />
                </Tabs.Tab>
              ))}
            </Tabs.List>
          </Tabs.ListContainer>
          <div className="flex shrink-0 items-center gap-1.5">
            {loading && items.length > 0 && <Spinner size="sm" color="accent" aria-label="刷新维度" />}
            <span className="text-xs font-medium text-muted">访客</span>
            <Tooltip delay={0}>
              <Button
                isIconOnly
                size="sm"
                variant="ghost"
                aria-label={`查看全部${activeTabLabel}明细`}
                onPress={() => onOpenDetail(activeTab, activeTabLabel)}
                className="h-7 w-7 min-w-0"
              >
                <ExpandIcon className="h-3.5 w-3.5" />
              </Button>
              <Tooltip.Content>
                <p>查看全部{activeTabLabel}明细</p>
              </Tooltip.Content>
            </Tooltip>
          </div>
        </div>

        <Tabs.Panel id={activeTab} className="flex-1 p-3">
          {renderRows()}
        </Tabs.Panel>

        {items.length > 0 && (
          <div className="flex items-center justify-end border-t border-border/60 px-3 py-1.5">
            <Button
              size="sm"
              variant="ghost"
              onPress={() => onOpenDetail(activeTab, activeTabLabel)}
              className="h-7 px-2 text-xs text-muted"
            >
              查看全部{activeTabLabel}明细 →
            </Button>
          </div>
        )}
      </Tabs>
    </Card>
  );
}

export function WebsiteOverviewPage({
  token,
  website,
  datePreset,
  onDatePresetChange,
  customDateRange,
  onCustomDateRangeChange,
  timezone,
  onTimezoneChange,
  onOpenSettings,
}: WebsiteOverviewPageProps) {
  const [filters, setFilters] = useState<OverviewFilterParams>({});
  const [selectedSegmentId, setSelectedSegmentId] = useState<string>("");
  const [segments, setSegments] = useState<SegmentItem[]>([]);
  const [detailDrawer, setDetailDrawer] = useState<{ key: FilterKey; label: string } | null>(null);

  const [pagesTab, setPagesTab] = useState<FilterKey>("url_path");
  const [sourceTab, setSourceTab] = useState<FilterKey>("referrer_domain");
  const [envTab, setEnvTab] = useState<FilterKey>("browser");
  const [geoTab, setGeoTab] = useState<FilterKey>("country");

  const pagesTabRef = useRef<FilterKey>(pagesTab);
  const sourceTabRef = useRef<FilterKey>(sourceTab);
  const envTabRef = useRef<FilterKey>(envTab);
  pagesTabRef.current = pagesTab;
  sourceTabRef.current = sourceTab;
  envTabRef.current = envTab;

  const cardSeqRef = useRef({ pages: 0, source: 0, env: 0 });
  const [pagesLoading, setPagesLoading] = useState(false);
  const [sourceLoading, setSourceLoading] = useState(false);
  const [envLoading, setEnvLoading] = useState(false);

  const [stats, setStats] = useState<OverviewStats | null>(null);
  const [prevStats, setPrevStats] = useState<OverviewStats | null>(null);
  const [lifetime, setLifetime] = useState<SiteLifetimeTotals | null>(null);
  const [series, setSeries] = useState<TimeSeriesPoint[]>([]);
  const [active, setActive] = useState<ActiveVisitorsResponse | null>(null);
  const [annotations, setAnnotations] = useState<AnnotationItem[]>([]);

  const [pagesItems, setPagesItems] = useState<MetricItem[]>([]);
  const [sourceItems, setSourceItems] = useState<MetricItem[]>([]);
  const [envItems, setEnvItems] = useState<MetricItem[]>([]);
  const [countryItems, setCountryItems] = useState<MetricItem[]>([]);
  const [regionItems, setRegionItems] = useState<MetricItem[]>([]);
  const [cityItems, setCityItems] = useState<MetricItem[]>([]);

  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const isAllTime = datePreset === "all_time";
  const rangeParam: "all" | undefined = isAllTime ? "all" : undefined;

  const windowBounds = useMemo(
    () => buildDateWindow(datePreset, timezone, new Date(), customDateRange),
    [datePreset, timezone, customDateRange],
  );
  const prevWindowBounds = useMemo(
    () => buildPreviousDateWindow(windowBounds.startAt, windowBounds.endAt),
    [windowBounds.startAt, windowBounds.endAt],
  );
  const windowLabel = useMemo(
    () =>
      formatDateWindowLabel(
        datePreset,
        windowBounds.startAt,
        windowBounds.endAt,
        timezone,
        stats?.summary_since || lifetime?.first_day,
      ),
    [datePreset, windowBounds.startAt, windowBounds.endAt, timezone, stats?.summary_since, lifetime?.first_day],
  );

  useEffect(() => {
    setFilters((prev) => (Object.keys(prev).length === 0 ? prev : {}));
    setSelectedSegmentId("");
  }, [website.ID]);

  useEffect(() => {
    let cancelled = false;
    void listSegments(token, website.ID)
      .then((res) => {
        if (!cancelled) setSegments(res.items);
      })
      .catch(() => {
        if (!cancelled) setSegments([]);
      });
    return () => {
      cancelled = true;
    };
  }, [token, website.ID]);

  // 整页概览加载仅响应站点、时间窗、时区与筛选变化；单张维度卡片内切换 Tab 走独立局部请求，杜绝全页重刷。
  const loadOverview = useCallback(async () => {
    setLoading(true);
    setError(null);
    const curPagesTab = pagesTabRef.current;
    const curSourceTab = sourceTabRef.current;
    const curEnvTab = envTabRef.current;
    try {
      const [st, prevSt, lt, ts, act, anns, pMet, sMet, eMet, cMet, rMet, ciMet] = await Promise.all([
        fetchOverviewStats(token, website.ID, { ...windowBounds, range: rangeParam, tz: timezone, filters }),
        isAllTime
          ? Promise.resolve(null)
          : fetchOverviewStats(token, website.ID, { ...prevWindowBounds, tz: timezone, filters }).catch(() => null),
        fetchWebsiteLifetime(token, website.ID).catch(() => null),
        fetchOverviewTimeSeries(token, website.ID, { ...windowBounds, range: rangeParam, tz: timezone, filters }),
        fetchActiveVisitors(token, website.ID),
        listAnnotations(token, website.ID).catch(() => ({ items: [] as AnnotationItem[] })),
        fetchOverviewMetrics(token, website.ID, { ...windowBounds, range: rangeParam, dimension: curPagesTab, limit: 10, filters }),
        fetchOverviewMetrics(token, website.ID, { ...windowBounds, range: rangeParam, dimension: curSourceTab, limit: 10, filters }),
        fetchOverviewMetrics(token, website.ID, { ...windowBounds, range: rangeParam, dimension: curEnvTab, limit: 10, filters }),
        fetchOverviewMetrics(token, website.ID, { ...windowBounds, range: rangeParam, dimension: "country", limit: 60, filters }),
        fetchOverviewMetrics(token, website.ID, { ...windowBounds, range: rangeParam, dimension: "region", limit: 60, filters }),
        fetchOverviewMetrics(token, website.ID, { ...windowBounds, range: rangeParam, dimension: "city", limit: 60, filters }),
      ]);
      setStats(st);
      setPrevStats(prevSt);
      setLifetime(lt);
      setSeries(ts.series);
      setActive(act);
      setAnnotations(anns.items);
      if (pagesTabRef.current === curPagesTab) setPagesItems(pMet.items);
      if (sourceTabRef.current === curSourceTab) setSourceItems(sMet.items);
      if (envTabRef.current === curEnvTab) setEnvItems(eMet.items);
      setCountryItems(cMet.items);
      setRegionItems(rMet.items);
      setCityItems(ciMet.items);
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载站点概览数据失败");
    } finally {
      setLoading(false);
    }
  }, [token, website.ID, windowBounds, prevWindowBounds, isAllTime, rangeParam, timezone, filters]);

  useEffect(() => {
    void loadOverview();
  }, [loadOverview]);

  const refreshCardMetric = useCallback(
    async (
      slot: "pages" | "source" | "env",
      dim: FilterKey,
      setter: (items: MetricItem[]) => void,
      setCardBusy: (busy: boolean) => void,
    ) => {
      const seq = ++cardSeqRef.current[slot];
      setCardBusy(true);
      try {
        const res = await fetchOverviewMetrics(token, website.ID, {
          ...windowBounds,
          range: rangeParam,
          dimension: dim,
          limit: 10,
          filters,
        });
        if (cardSeqRef.current[slot] === seq) {
          setter(res.items);
        }
      } catch (err) {
        if (cardSeqRef.current[slot] === seq) {
          setError(err instanceof Error ? err.message : "切换维度数据失败");
        }
      } finally {
        if (cardSeqRef.current[slot] === seq) {
          setCardBusy(false);
        }
      }
    },
    [token, website.ID, windowBounds, rangeParam, filters],
  );

  const toggleFilter = (key: FilterKey, value: string) => {
    setSelectedSegmentId("");
    setFilters((prev) => {
      const next = { ...prev };
      if (next[key] === value) {
        delete next[key];
      } else {
        next[key] = value;
      }
      return next;
    });
  };

  const handleSelectSegment = (segId: string) => {
    if (!segId || segId === "__none__") {
      setSelectedSegmentId("");
      setFilters({});
      return;
    }
    const found = segments.find((s) => s.id === segId);
    if (!found) return;
    setSelectedSegmentId(found.id);
    setFilters(segmentToFilters(found));
  };

  const handleExportOverviewCsv = () => {
    const rows = series.map((pt) => [pt.date, pt.visitors, pt.pageviews]);
    downloadCsv(
      `${website.Name}-overview-${datePreset}.csv`,
      ["日期", "精确访客数", "浏览量"],
      rows,
      `已导出 ${rows.length} 天趋势数据`,
    );
  };

  const activeFilterEntries = Object.entries(filters).filter(([, v]) => Boolean(v)) as [FilterKey, string][];

  // 访问次数、跳出率与平均停留时长由后端按 visit_id 精确聚合返回，筛选态与高流量站点均零失真。
  const sessionMetrics = useMemo(() => {
    const visits = stats?.visits ?? 0;
    const bounces = stats?.bounces ?? 0;
    const totalDurationSec = stats?.total_duration_sec ?? 0;
    return {
      visits,
      bounceRate: visits > 0 ? Math.round((bounces / visits) * 100) : 0,
      avgDurationSec: visits > 0 ? Math.round(totalDurationSec / visits) : 0,
    };
  }, [stats?.visits, stats?.bounces, stats?.total_duration_sec]);

  const prevSessionMetrics = useMemo(() => {
    if (!prevStats) return null;
    const visits = prevStats.visits ?? 0;
    const bounces = prevStats.bounces ?? 0;
    const totalDurationSec = prevStats.total_duration_sec ?? 0;
    return {
      visits,
      bounceRate: visits > 0 ? Math.round((bounces / visits) * 100) : 0,
      avgDurationSec: visits > 0 ? Math.round(totalDurationSec / visits) : 0,
    };
  }, [prevStats]);

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-4 lg:flex-row lg:items-center lg:justify-between">
        <div className="flex min-w-0 items-center gap-3">
          <Surface
            variant="default"
            className="flex h-11 w-11 shrink-0 items-center justify-center rounded-2xl text-foreground shadow-sm ring-1 ring-border/60"
          >
            <GlobeIcon className="h-5 w-5" />
          </Surface>
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2.5">
              <h1 className="text-xl font-semibold tracking-tight text-foreground">{website.Name}</h1>
              <Chip size="sm" variant="soft" color="success">
                <span className="h-1.5 w-1.5 rounded-full bg-success" />
                <Chip.Label className="tabular-nums">{formatExactNumber(active?.visitors ?? 0)} 人在线</Chip.Label>
              </Chip>
              {lifetime && (lifetime.pageviews > 0 || lifetime.visitors > 0) && (
                <Tooltip delay={0}>
                  <Button
                    size="sm"
                    variant="secondary"
                    onPress={() => onDatePresetChange("all_time")}
                    className="h-6 min-w-0 gap-1.5 rounded-full px-2.5 text-[11px] font-medium text-muted tabular-nums"
                  >
                    <span>开站累计</span>
                    <span className="font-semibold text-foreground">{formatShortNumber(lifetime.pageviews)} PV</span>
                    <span>·</span>
                    <span className="font-semibold text-foreground">{formatShortNumber(lifetime.visitors)} UV</span>
                  </Button>
                  <Tooltip.Content>
                    <p>
                      开站至今总浏览量 {formatExactNumber(lifetime.pageviews)} · 精确总访客{" "}
                      {formatExactNumber(lifetime.visitors)}
                      {lifetime.first_day ? `（自 ${lifetime.first_day} 起）` : ""}
                    </p>
                  </Tooltip.Content>
                </Tooltip>
              )}
            </div>
            <div className="mt-0.5 flex items-center gap-3 text-xs text-muted">
              <span>{website.Domain}</span>
              {website.ShareID ? (
                <Link
                  href={`/share/${website.ShareID}`}
                  target="_blank"
                  rel="noreferrer"
                  className="text-xs text-accent"
                >
                  公开分享页
                  <Link.Icon />
                </Link>
              ) : (
                <Button size="sm" variant="ghost" onPress={onOpenSettings} className="h-6 min-w-0 px-1.5 text-xs text-muted">
                  开启公开分享
                </Button>
              )}
            </div>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Chip size="sm" variant="soft" color="default" className="hidden sm:inline-flex">
            <Chip.Label className="font-mono text-[11px] tabular-nums">{windowLabel}</Chip.Label>
          </Chip>

          {segments.length > 0 && (
            <Select
              aria-label="套用已保存分段"
              variant="secondary"
              value={selectedSegmentId || "__none__"}
              onChange={(k) => k != null && handleSelectSegment(String(k))}
              className="w-40"
            >
              <Select.Trigger>
                <Select.Value />
                <Select.Indicator />
              </Select.Trigger>
              <Select.Popover>
                <ListBox>
                  <ListBox.Item id="__none__" textValue="全部访客（无分段）">
                    全部访客
                    <ListBox.ItemIndicator />
                  </ListBox.Item>
                  {segments.map((seg) => (
                    <ListBox.Item key={seg.id} id={seg.id} textValue={seg.name}>
                      {seg.name}
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                  ))}
                </ListBox>
              </Select.Popover>
            </Select>
          )}

          <DateRangeSelector
            preset={datePreset}
            onPresetChange={onDatePresetChange}
            customRange={customDateRange}
            onCustomRangeChange={onCustomDateRangeChange}
            timezone={timezone}
          />

          <Select
            aria-label="选择报表时区"
            variant="secondary"
            value={timezone}
            onChange={(k) => k != null && onTimezoneChange(String(k))}
            className="w-52"
          >
            <Select.Trigger>
              <Select.Value />
              <Select.Indicator />
            </Select.Trigger>
            <Select.Popover>
              <ListBox>
                {TIMEZONE_OPTIONS.map((tz) => (
                  <ListBox.Item key={tz.id} id={tz.id} textValue={tz.label}>
                    {tz.label}
                    <ListBox.ItemIndicator />
                  </ListBox.Item>
                ))}
              </ListBox>
            </Select.Popover>
          </Select>

          <Tooltip delay={0}>
            <Button
              isIconOnly
              size="sm"
              variant="secondary"
              isDisabled={series.length === 0}
              onPress={handleExportOverviewCsv}
              aria-label="导出趋势 CSV"
            >
              <DownloadIcon className="h-4 w-4" />
            </Button>
            <Tooltip.Content>
              <p>导出当前趋势 CSV</p>
            </Tooltip.Content>
          </Tooltip>

          <Tooltip delay={0}>
            <Button
              isIconOnly
              size="sm"
              variant="secondary"
              isDisabled={loading}
              onPress={() => void loadOverview()}
              aria-label="刷新数据"
            >
              {loading ? <Spinner size="sm" color="current" /> : <RefreshIcon className="h-4 w-4" />}
            </Button>
            <Tooltip.Content>
              <p>刷新概览数据</p>
            </Tooltip.Content>
          </Tooltip>
        </div>
      </div>

      {/* HeroUI TagGroup 可移除交互下钻筛选标签 */}
      {activeFilterEntries.length > 0 && (
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs text-muted">筛选条件：</span>
          <TagGroup
            aria-label="已选筛选条件"
            size="sm"
            onRemove={(keys) => {
              setFilters((prev) => {
                const next = { ...prev };
                for (const key of keys) {
                  delete next[String(key) as FilterKey];
                }
                return next;
              });
            }}
          >
            <TagGroup.List>
              {activeFilterEntries.map(([k, val]) => {
                const countryGeo = k === "country" ? lookupCountryByAlpha2(val) : null;
                const displayVal = countryGeo
                  ? `${countryGeo.name} (${countryGeo.code})`
                  : k === "region"
                    ? formatRegionDisplayName(val)
                    : val;
                return (
                  <Tag key={k} id={k} textValue={`${FILTER_LABELS[k]}: ${displayVal}`}>
                    {FILTER_LABELS[k]}: {displayVal}
                  </Tag>
                );
              })}
            </TagGroup.List>
          </TagGroup>
          <Button
            size="sm"
            variant="ghost"
            onPress={() => {
              setSelectedSegmentId("");
              setFilters({});
            }}
            className="h-7 px-2 text-xs text-muted"
          >
            清除全部
          </Button>
        </div>
      )}

      {error && (
        <Alert status="danger">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>{error}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      {stats && (stats.detail_coverage === "partial" || stats.detail_coverage === "summary_only") && (
        <Alert status="accent">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description className="text-xs leading-relaxed">
              {stats.detail_coverage === "summary_only"
                ? `所选区间的详细访问记录已按数据保留策略归档，当前完整展示总体 PV、精确 UV 与 6 项核心指标${
                    stats.detail_available_since
                      ? `；维度排行、地图与会话明细自 ${formatDate(stats.detail_available_since, timezone)} 起可用`
                      : ""
                  }。`
                : `所选区间包含已归档历史：上方 KPI 与趋势图覆盖完整周期${
                    stats.detail_available_since
                      ? `，下方维度排行、地理地图与会话明细统计自 ${formatDate(stats.detail_available_since, timezone)} 起`
                      : ""
                  }。`}
              {stats.timezone_fallback ? ` 已自动按站点主时区（${stats.timezone}）呈现归档汇总。` : ""}
            </Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      {loading && !stats ? (
        <OverviewKpiSkeleton count={5} />
      ) : (
        <KPIGroup aria-label="站点核心指标">
        <KPI>
          <KPI.Header>
            <KPI.Title>浏览量</KPI.Title>
          </KPI.Header>
          <KPI.Content className="flex flex-wrap items-center gap-2">
            <KPI.Value value={stats?.pageviews ?? 0} className="tabular-nums">
              {() => (
                <span title={formatExactNumber(stats?.pageviews ?? 0)}>
                  {formatShortNumber(stats?.pageviews ?? 0)}
                </span>
              )}
            </KPI.Value>
            <KpiTrendBadge
              current={stats?.pageviews ?? 0}
              previous={prevStats?.pageviews}
              previousLabel={formatExactNumber(prevStats?.pageviews ?? 0)}
            />
          </KPI.Content>
        </KPI>
        <KPIGroup.Separator />
        <KPI>
          <KPI.Header>
            <KPI.Title>访问次数</KPI.Title>
          </KPI.Header>
          <KPI.Content className="flex flex-wrap items-center gap-2">
            <KPI.Value value={sessionMetrics.visits} className="tabular-nums">
              {() => (
                <span title={formatExactNumber(sessionMetrics.visits)}>
                  {formatShortNumber(sessionMetrics.visits)}
                </span>
              )}
            </KPI.Value>
            <KpiTrendBadge
              current={sessionMetrics.visits}
              previous={prevSessionMetrics?.visits}
              previousLabel={formatExactNumber(prevSessionMetrics?.visits ?? 0)}
            />
          </KPI.Content>
        </KPI>
        <KPIGroup.Separator />
        <KPI>
          <KPI.Header>
            <KPI.Title>访客</KPI.Title>
          </KPI.Header>
          <KPI.Content className="flex flex-wrap items-center gap-2">
            <KPI.Value value={stats?.visitors ?? 0} className="tabular-nums">
              {() => (
                <span title={formatExactNumber(stats?.visitors ?? 0)}>
                  {formatShortNumber(stats?.visitors ?? 0)}
                </span>
              )}
            </KPI.Value>
            <KpiTrendBadge
              current={stats?.visitors ?? 0}
              previous={prevStats?.visitors}
              previousLabel={formatExactNumber(prevStats?.visitors ?? 0)}
            />
          </KPI.Content>
        </KPI>
        <KPIGroup.Separator />
        <KPI>
          <KPI.Header>
            <KPI.Title>跳出率</KPI.Title>
          </KPI.Header>
          <KPI.Content className="flex flex-wrap items-center gap-2">
            <KPI.Value value={sessionMetrics.bounceRate} className="tabular-nums">
              {() => formatPercent(sessionMetrics.bounceRate)}
            </KPI.Value>
            <KpiTrendBadge
              current={sessionMetrics.bounceRate}
              previous={prevSessionMetrics?.bounceRate}
              previousLabel={formatPercent(prevSessionMetrics?.bounceRate ?? 0)}
              invertSentiment
            />
          </KPI.Content>
        </KPI>
        <KPIGroup.Separator />
        <KPI>
          <KPI.Header>
            <KPI.Title>平均访问时长</KPI.Title>
          </KPI.Header>
          <KPI.Content className="flex flex-wrap items-center gap-2">
            <KPI.Value value={sessionMetrics.avgDurationSec} className="tabular-nums">
              {() => formatDurationSeconds(sessionMetrics.avgDurationSec)}
            </KPI.Value>
            <KpiTrendBadge
              current={sessionMetrics.avgDurationSec}
              previous={prevSessionMetrics?.avgDurationSec}
              previousLabel={formatDurationSeconds(prevSessionMetrics?.avgDurationSec ?? 0)}
            />
          </KPI.Content>
        </KPI>
      </KPIGroup>
      )}

      <TrafficBarChart series={series} annotations={annotations} loading={loading} />

      <section className="grid grid-cols-1 gap-5 lg:grid-cols-2">
        <MetricBreakdownCard
          tabs={[
            { key: "url_path", label: "页面" },
            { key: "event_name", label: "事件" },
          ]}
          activeTab={pagesTab}
          onTabChange={(tab) => {
            setPagesTab(tab);
            pagesTabRef.current = tab;
            void refreshCardMetric("pages", tab, setPagesItems, setPagesLoading);
          }}
          items={pagesItems}
          totalVisitors={stats?.visitors ?? 0}
          loading={loading || pagesLoading}
          activeFilterValue={filters[pagesTab]}
          onSelectValue={toggleFilter}
          onOpenDetail={(key, label) => setDetailDrawer({ key, label })}
        />

        <MetricBreakdownCard
          tabs={[
            { key: "referrer_domain", label: "来源" },
            { key: "utm_source", label: "UTM 渠道" },
          ]}
          activeTab={sourceTab}
          onTabChange={(tab) => {
            setSourceTab(tab);
            sourceTabRef.current = tab;
            void refreshCardMetric("source", tab, setSourceItems, setSourceLoading);
          }}
          items={sourceItems}
          totalVisitors={stats?.visitors ?? 0}
          loading={loading || sourceLoading}
          activeFilterValue={filters[sourceTab]}
          onSelectValue={toggleFilter}
          onOpenDetail={(key, label) => setDetailDrawer({ key, label })}
        />

        <MetricBreakdownCard
          tabs={[
            { key: "browser", label: "浏览器" },
            { key: "os", label: "操作系统" },
            { key: "device", label: "设备" },
          ]}
          activeTab={envTab}
          onTabChange={(tab) => {
            setEnvTab(tab);
            envTabRef.current = tab;
            void refreshCardMetric("env", tab, setEnvItems, setEnvLoading);
          }}
          items={envItems}
          totalVisitors={stats?.visitors ?? 0}
          loading={loading || envLoading}
          activeFilterValue={filters[envTab]}
          onSelectValue={toggleFilter}
          onOpenDetail={(key, label) => setDetailDrawer({ key, label })}
        />

        <MetricBreakdownCard
          tabs={[
            { key: "country", label: "国家 / 地区" },
            { key: "region", label: "省 / 州" },
            { key: "city", label: "城市" },
          ]}
          activeTab={geoTab}
          onTabChange={(tab) => setGeoTab(tab)}
          items={(geoTab === "country" ? countryItems : geoTab === "region" ? regionItems : cityItems).slice(0, 10)}
          totalVisitors={stats?.visitors ?? 0}
          loading={loading}
          activeFilterValue={filters[geoTab]}
          onSelectValue={toggleFilter}
          onOpenDetail={(key, label) => setDetailDrawer({ key, label })}
        />
      </section>

      <Suspense fallback={<MapSkeleton />}>
        <VisitorGeoMap
          items={countryItems}
          regionItems={regionItems}
          cityItems={cityItems}
          totalVisitors={stats?.visitors ?? 0}
          activeCountry={filters.country}
          activeRegion={filters.region}
          activeCity={filters.city}
          onSelectCountry={(code) => toggleFilter("country", code)}
          onSelectRegion={(region) => toggleFilter("region", region)}
          onSelectCity={(city) => toggleFilter("city", city)}
        />
      </Suspense>

      <MetricsDetailDrawer
        isOpen={Boolean(detailDrawer)}
        onClose={() => setDetailDrawer(null)}
        token={token}
        websiteId={website.ID}
        websiteName={website.Name}
        dimension={detailDrawer?.key ?? "url_path"}
        dimensionLabel={detailDrawer?.label ?? "页面"}
        startAt={windowBounds.startAt}
        endAt={windowBounds.endAt}
        filters={filters}
        totalVisitors={stats?.visitors ?? 0}
        activeFilterValue={detailDrawer ? filters[detailDrawer.key] : undefined}
        onSelectValue={(val) => {
          if (detailDrawer) {
            toggleFilter(detailDrawer.key, val);
          }
        }}
      />
    </div>
  );
}

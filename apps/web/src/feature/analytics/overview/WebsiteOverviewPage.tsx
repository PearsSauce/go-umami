import { KPI } from "@heroui-pro/react/kpi";
import { KPIGroup } from "@heroui-pro/react/kpi-group";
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
  listAnnotations,
  type MetricItem,
  type OverviewFilterParams,
  type OverviewStats,
  type TimeSeriesPoint,
  type WebsiteItem,
} from "../../../shared/apiClient";
import { lookupCountryByAlpha2 } from "../../../shared/countryGeo";
import {
  buildDateWindow,
  DATE_RANGE_OPTIONS,
  type DateRangePreset,
  formatDateWindowLabel,
  formatDurationSeconds,
  formatExactNumber,
  formatPercent,
  formatShortNumber,
  TIMEZONE_OPTIONS,
} from "../../../shared/dateRange";
import { GlobeIcon, RefreshIcon } from "../../../shared/icons";
import { TrafficBarChart } from "../../../shared/TrafficBarChart";

// MapLibre 离线世界地图独立延迟拆包，避免进入首屏主壳体积预算。
const VisitorGeoMap = lazy(() =>
  import("../../../shared/VisitorGeoMap").then((m) => ({ default: m.VisitorGeoMap })),
);

export interface WebsiteOverviewPageProps {
  token: string;
  website: WebsiteItem;
  datePreset: DateRangePreset;
  onDatePresetChange: (preset: DateRangePreset) => void;
  timezone: string;
  onTimezoneChange: (tz: string) => void;
  onOpenSettings: () => void;
}

type FilterKey = keyof Pick<
  OverviewFilterParams,
  "url_path" | "event_name" | "referrer_domain" | "utm_source" | "browser" | "os" | "device" | "country" | "region" | "city"
>;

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
};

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
}: MetricBreakdownCardProps) {
  const maxVal = Math.max(1, ...items.map((i) => i.visitors));
  const denom = Math.max(1, totalVisitors, maxVal);

  const renderRows = () => {
    if (loading && items.length === 0) {
      return (
        <EmptyState className="flex h-48 flex-col items-center justify-center gap-2 text-xs text-muted">
          <Spinner size="sm" color="accent" aria-label="加载维度数据" />
          <span>加载中...</span>
        </EmptyState>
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
              : rawVal;
          const barPct = Math.max(3, Math.round((item.visitors / maxVal) * 100));
          const pctLabel = formatPercent((item.visitors / denom) * 100);
          const isFiltered = activeFilterValue !== undefined && activeFilterValue === rawVal;
          const clickable = !isFallbackDirect;

          const geoContext =
            !isFallbackDirect && activeTab === "city"
              ? [item.region, item.country].filter(Boolean).join(" · ")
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
          </div>
        </div>

        <Tabs.Panel id={activeTab} className="flex-1 p-3">
          {renderRows()}
        </Tabs.Panel>
      </Tabs>
    </Card>
  );
}

export function WebsiteOverviewPage({
  token,
  website,
  datePreset,
  onDatePresetChange,
  timezone,
  onTimezoneChange,
  onOpenSettings,
}: WebsiteOverviewPageProps) {
  const [filters, setFilters] = useState<OverviewFilterParams>({});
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

  const windowBounds = useMemo(() => buildDateWindow(datePreset, timezone), [datePreset, timezone]);
  const windowLabel = useMemo(
    () => formatDateWindowLabel(datePreset, windowBounds.startAt, windowBounds.endAt, timezone),
    [datePreset, windowBounds.startAt, windowBounds.endAt, timezone],
  );

  useEffect(() => {
    setFilters((prev) => (Object.keys(prev).length === 0 ? prev : {}));
  }, [website.ID]);

  // 整页概览加载仅响应站点、时间窗、时区与筛选变化；单张维度卡片内切换 Tab 走独立局部请求，杜绝全页重刷。
  const loadOverview = useCallback(async () => {
    setLoading(true);
    setError(null);
    const curPagesTab = pagesTabRef.current;
    const curSourceTab = sourceTabRef.current;
    const curEnvTab = envTabRef.current;
    try {
      const [st, ts, act, anns, pMet, sMet, eMet, cMet, rMet, ciMet] = await Promise.all([
        fetchOverviewStats(token, website.ID, { ...windowBounds, tz: timezone, filters }),
        fetchOverviewTimeSeries(token, website.ID, { ...windowBounds, tz: timezone, filters }),
        fetchActiveVisitors(token, website.ID),
        listAnnotations(token, website.ID).catch(() => ({ items: [] as AnnotationItem[] })),
        fetchOverviewMetrics(token, website.ID, { ...windowBounds, dimension: curPagesTab, limit: 10, filters }),
        fetchOverviewMetrics(token, website.ID, { ...windowBounds, dimension: curSourceTab, limit: 10, filters }),
        fetchOverviewMetrics(token, website.ID, { ...windowBounds, dimension: curEnvTab, limit: 10, filters }),
        fetchOverviewMetrics(token, website.ID, { ...windowBounds, dimension: "country", limit: 60, filters }),
        fetchOverviewMetrics(token, website.ID, { ...windowBounds, dimension: "region", limit: 60, filters }),
        fetchOverviewMetrics(token, website.ID, { ...windowBounds, dimension: "city", limit: 60, filters }),
      ]);
      setStats(st);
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
  }, [token, website.ID, windowBounds, timezone, filters]);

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
    [token, website.ID, windowBounds, filters],
  );

  const toggleFilter = (key: FilterKey, value: string) => {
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

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-4 md:flex-row md:items-center md:justify-between">
        <div className="flex flex-wrap items-center gap-3">
          <Surface
            variant="default"
            className="flex h-11 w-11 items-center justify-center rounded-2xl text-foreground shadow-sm ring-1 ring-border/60"
          >
            <GlobeIcon className="h-5 w-5" />
          </Surface>
          <div>
            <div className="flex flex-wrap items-center gap-2.5">
              <h1 className="text-xl font-semibold tracking-tight text-foreground">{website.Name}</h1>
              <Chip size="sm" variant="soft" color="success">
                <span className="h-1.5 w-1.5 rounded-full bg-emerald-500" />
                <Chip.Label className="tabular-nums">{formatExactNumber(active?.visitors ?? 0)} 人在线</Chip.Label>
              </Chip>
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

          <Select
            aria-label="选择统计时间范围"
            variant="secondary"
            value={datePreset}
            onChange={(k) => k != null && onDatePresetChange(String(k) as DateRangePreset)}
            className="w-36"
          >
            <Select.Trigger>
              <Select.Value />
              <Select.Indicator />
            </Select.Trigger>
            <Select.Popover>
              <ListBox>
                {DATE_RANGE_OPTIONS.map((opt) => (
                  <ListBox.Item key={opt.id} id={opt.id} textValue={opt.label}>
                    {opt.label}
                    <ListBox.ItemIndicator />
                  </ListBox.Item>
                ))}
              </ListBox>
            </Select.Popover>
          </Select>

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
                const displayVal = countryGeo ? `${countryGeo.name} (${countryGeo.code})` : val;
                return (
                  <Tag key={k} id={k} textValue={`${FILTER_LABELS[k]}: ${displayVal}`}>
                    {FILTER_LABELS[k]}: {displayVal}
                  </Tag>
                );
              })}
            </TagGroup.List>
          </TagGroup>
          <Button size="sm" variant="ghost" onPress={() => setFilters({})} className="h-7 px-2 text-xs text-muted">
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

      <KPIGroup aria-label="站点核心指标">
        <KPI>
          <KPI.Header>
            <KPI.Title>浏览量</KPI.Title>
          </KPI.Header>
          <KPI.Content>
            <KPI.Value value={stats?.pageviews ?? 0} className="tabular-nums">
              {() => (
                <span title={formatExactNumber(stats?.pageviews ?? 0)}>
                  {formatShortNumber(stats?.pageviews ?? 0)}
                </span>
              )}
            </KPI.Value>
          </KPI.Content>
        </KPI>
        <KPIGroup.Separator />
        <KPI>
          <KPI.Header>
            <KPI.Title>访问次数</KPI.Title>
          </KPI.Header>
          <KPI.Content>
            <KPI.Value value={sessionMetrics.visits} className="tabular-nums">
              {() => (
                <span title={formatExactNumber(sessionMetrics.visits)}>
                  {formatShortNumber(sessionMetrics.visits)}
                </span>
              )}
            </KPI.Value>
          </KPI.Content>
        </KPI>
        <KPIGroup.Separator />
        <KPI>
          <KPI.Header>
            <KPI.Title>访客</KPI.Title>
          </KPI.Header>
          <KPI.Content>
            <KPI.Value value={stats?.visitors ?? 0} className="tabular-nums">
              {() => (
                <span title={formatExactNumber(stats?.visitors ?? 0)}>
                  {formatShortNumber(stats?.visitors ?? 0)}
                </span>
              )}
            </KPI.Value>
          </KPI.Content>
        </KPI>
        <KPIGroup.Separator />
        <KPI>
          <KPI.Header>
            <KPI.Title>跳出率</KPI.Title>
          </KPI.Header>
          <KPI.Content>
            <KPI.Value value={sessionMetrics.bounceRate} className="tabular-nums">
              {() => formatPercent(sessionMetrics.bounceRate)}
            </KPI.Value>
          </KPI.Content>
        </KPI>
        <KPIGroup.Separator />
        <KPI>
          <KPI.Header>
            <KPI.Title>平均访问时长</KPI.Title>
          </KPI.Header>
          <KPI.Content>
            <KPI.Value value={sessionMetrics.avgDurationSec} className="tabular-nums">
              {() => formatDurationSeconds(sessionMetrics.avgDurationSec)}
            </KPI.Value>
          </KPI.Content>
        </KPI>
      </KPIGroup>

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
        />
      </section>

      <Suspense
        fallback={
          <Card>
            <Card.Content>
              <EmptyState className="flex h-[340px] flex-col items-center justify-center gap-2.5 text-xs text-muted">
                <Spinner size="md" color="accent" aria-label="加载全球访客地图" />
                <span>正在加载全球访客分布地图...</span>
              </EmptyState>
            </Card.Content>
          </Card>
        }
      >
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
    </div>
  );
}

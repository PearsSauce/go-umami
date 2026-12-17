import { KPI } from "@heroui-pro/react/kpi";
import { KPIGroup } from "@heroui-pro/react/kpi-group";
import { Navbar } from "@heroui-pro/react/navbar";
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
  Tooltip,
} from "@heroui/react";
import { Suspense, lazy, useCallback, useEffect, useMemo, useState } from "react";

import {
  DEFAULT_PUBLIC_SITE_SETTINGS,
  fetchSharedOverview,
  type MetricItem,
  type PublicSiteSettings,
  type SharedOverviewResponse,
} from "../../../shared/apiClient";
import { formatRegionDisplayName, formatRegionShortName } from "../../../shared/chinaRegions";
import { copyToClipboard } from "../../../shared/clipboard";
import { lookupCountryByAlpha2 } from "../../../shared/countryGeo";
import {
  buildDateWindow,
  DATE_RANGE_OPTIONS,
  type DateRangePreset,
  formatDate,
  formatDateWindowLabel,
  formatExactNumber,
  formatPercent,
  formatShortNumber,
  TIMEZONE_OPTIONS,
} from "../../../shared/dateRange";
import { CloseIcon, CopyIcon, GlobeIcon, RefreshIcon } from "../../../shared/icons";
import { MapSkeleton, PageViewSkeleton } from "../../../shared/PageSkeletons";
import { BrandLogo, ComplianceFooter } from "../../../shared/SiteBrand";
import type { ThemeMode } from "../../../shared/theme";
import { ThemeSwitcher } from "../../../shared/ThemeSwitcher";
import { TrafficBarChart } from "../../../shared/TrafficBarChart";

const VisitorGeoMap = lazy(() =>
  import("../../../shared/VisitorGeoMap").then((m) => ({ default: m.VisitorGeoMap })),
);

export interface SharePublicPageProps {
  slug: string;
  dark: boolean;
  themeMode: ThemeMode;
  siteSettings?: PublicSiteSettings;
  onThemeModeChange: (mode: ThemeMode) => void;
}

type ShareGeoTab = "country" | "region" | "city";

interface ShareGeoFilters {
  country?: string;
  region?: string;
  city?: string;
}

function formatGeoRowLabel(tab: ShareGeoTab, item: MetricItem): string {
  if (!item.value || item.value === "(direct)") return "(未知)";
  if (tab === "country") {
    const geo = lookupCountryByAlpha2(item.value);
    return geo ? `${geo.name} (${geo.code})` : item.value;
  }
  if (tab === "region") {
    return formatRegionDisplayName(item.value, item.country);
  }
  if (tab === "city" && item.region && item.region !== item.value) {
    const regionLabel = formatRegionShortName(item.region, item.country);
    return regionLabel && regionLabel !== item.value ? `${item.value} · ${regionLabel}` : item.value;
  }
  return item.value;
}

export function SharePublicPage({
  slug,
  dark: _dark,
  themeMode,
  siteSettings = DEFAULT_PUBLIC_SITE_SETTINGS,
  onThemeModeChange,
}: SharePublicPageProps) {
  const siteName = siteSettings.site_name?.trim() || "Umami";
  const [datePreset, setDatePreset] = useState<DateRangePreset>("7d");
  const [timezone, setTimezone] = useState<string>("");
  const [geoTab, setGeoTab] = useState<ShareGeoTab>("country");
  const [geoFilters, setGeoFilters] = useState<ShareGeoFilters>({});
  const [data, setData] = useState<SharedOverviewResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const activeTZ = timezone || data?.stats.timezone || "Asia/Shanghai";
  const isAllTime = datePreset === "all_time";
  const windowBounds = useMemo(() => buildDateWindow(datePreset, activeTZ), [datePreset, activeTZ]);
  const windowLabel = useMemo(
    () =>
      formatDateWindowLabel(
        datePreset,
        windowBounds.startAt,
        windowBounds.endAt,
        activeTZ,
        data?.stats.summary_since || data?.lifetime?.first_day,
      ),
    [datePreset, windowBounds.startAt, windowBounds.endAt, activeTZ, data?.stats.summary_since, data?.lifetime?.first_day],
  );

  const loadShare = useCallback(
    async (tz: string) => {
      setLoading(true);
      setError(null);
      try {
        const res = await fetchSharedOverview(slug, {
          ...windowBounds,
          range: isAllTime ? "all" : undefined,
          tz: tz || undefined,
          country: geoFilters.country,
          region: geoFilters.region,
          city: geoFilters.city,
        });
        setData(res);
        if (!tz && res.stats.timezone) {
          setTimezone(res.stats.timezone);
        }
      } catch (err) {
        setData(null);
        setError(err instanceof Error ? err.message : "分享链接不可用或已关闭");
      } finally {
        setLoading(false);
      }
    },
    [slug, windowBounds, isAllTime, geoFilters],
  );

  useEffect(() => {
    void loadShare(timezone);
  }, [timezone, loadShare]);

  useEffect(() => {
    document.title = data ? `${data.website.name} · 公开统计 - ${siteName}` : `公开统计 - ${siteName}`;
  }, [data, siteName]);

  const toggleGeoFilter = useCallback((key: ShareGeoTab, value: string) => {
    const clean = value.trim();
    if (!clean || clean === "(direct)") return;
    setGeoFilters((prev) => {
      if (prev[key] === clean) {
        const next = { ...prev };
        delete next[key];
        return next;
      }
      // 切换不同地理维度筛选时替换前一项，避免国家与跨国城市互斥导致空视图。
      return { [key]: clean };
    });
  }, []);

  const clearGeoFilters = useCallback(() => setGeoFilters({}), []);

  const countries = useMemo(() => data?.countries ?? [], [data?.countries]);
  const regions = useMemo(() => data?.regions ?? [], [data?.regions]);
  const cities = useMemo(() => data?.cities ?? [], [data?.cities]);

  const activeGeoItems = useMemo(() => {
    const src = geoTab === "country" ? countries : geoTab === "region" ? regions : cities;
    return src.slice(0, 10);
  }, [geoTab, countries, regions, cities]);

  const maxPageVisitors = Math.max(1, ...(data?.top_pages.map((p) => p.visitors) ?? [1]));
  const maxGeoVisitors = Math.max(1, ...activeGeoItems.map((g) => g.visitors));
  const totalVisitors = Math.max(1, data?.stats.visitors ?? 1);
  // 当查询窗跨过明细保留水位时，明细排行占比使用保留期内的现存访客数作分母，避免历史总访客稀释比例。
  const breakdownVisitorBase = Math.max(
    1,
    data?.stats.detail_coverage && data.stats.detail_coverage !== "full" && data.detail_visitors
      ? data.detail_visitors
      : totalVisitors,
  );
  const geoTotalVisitors = useMemo(
    () => Math.max(1, countries.reduce((acc, c) => acc + c.visitors, 0) || breakdownVisitorBase),
    [countries, breakdownVisitorBase],
  );

  const publicTotalsEndpoint = useMemo(() => {
    const base =
      siteSettings.site_url?.trim().replace(/\/+$/, "") ||
      (typeof window !== "undefined" ? window.location.origin : "");
    return `${base}/api/share/${encodeURIComponent(slug)}/totals`;
  }, [siteSettings.site_url, slug]);

  const handleCopyTotalsEndpoint = async () => {
    await copyToClipboard(publicTotalsEndpoint, "公开总 PV/UV 只读接口地址已复制");
  };

  const activeFilterEntries = useMemo(() => {
    const entries: { key: ShareGeoTab; label: string; value: string }[] = [];
    if (geoFilters.country) {
      const geo = lookupCountryByAlpha2(geoFilters.country);
      entries.push({
        key: "country",
        label: "国家 / 地区",
        value: geo ? `${geo.name} (${geo.code})` : geoFilters.country,
      });
    }
    if (geoFilters.region) {
      entries.push({ key: "region", label: "省 / 州", value: formatRegionDisplayName(geoFilters.region) });
    }
    if (geoFilters.city) {
      entries.push({ key: "city", label: "城市", value: geoFilters.city });
    }
    return entries;
  }, [geoFilters]);

  return (
    <div className="min-h-screen bg-background text-foreground">
      <Navbar position="static" maxWidth="xl" height="3.5rem" className="border-b border-border/70 bg-surface">
        <Navbar.Header className="mx-auto w-full max-w-[1280px] px-5 sm:px-8">
          <Navbar.Brand>
            <Link href="/" className="flex items-center gap-2.5 text-foreground no-underline">
              <BrandLogo logoUrl={siteSettings.site_logo_url} siteName={siteName} className="h-6 w-6" />
              <span className="text-[16px] font-semibold tracking-tight">{siteName}</span>
            </Link>
          </Navbar.Brand>
          <Navbar.Spacer />
          <Navbar.Content className="gap-2">
            <ThemeSwitcher mode={themeMode} onChange={onThemeModeChange} variant="ghost" placement="bottom end" />

            <Button size="sm" variant="secondary" onPress={() => { window.location.href = "/"; }}>
              登录控制台
            </Button>
          </Navbar.Content>
        </Navbar.Header>
      </Navbar>

      <main className="mx-auto flex max-w-[1280px] flex-col gap-6 px-5 py-8 sm:px-8">
        {error ? (
          <Card>
            <Card.Content>
              <EmptyState className="flex flex-col items-center gap-2 py-16 text-center">
                <div className="text-base font-semibold text-foreground">分享页面不可访问</div>
                <p className="text-xs text-muted">{error}</p>
              </EmptyState>
            </Card.Content>
          </Card>
        ) : !data && loading ? (
          <PageViewSkeleton />
        ) : data ? (
          <>
            <div className="flex flex-col gap-4 md:flex-row md:items-center md:justify-between">
              <div className="flex items-center gap-3">
                <Surface
                  variant="default"
                  className="flex h-10 w-10 items-center justify-center rounded-xl text-foreground shadow-sm ring-1 ring-border/60"
                >
                  <GlobeIcon className="h-5 w-5" />
                </Surface>
                <div>
                  <div className="flex flex-wrap items-center gap-2.5">
                    <h1 className="text-xl font-semibold tracking-tight text-foreground">{data.website.name}</h1>
                    <Chip size="sm" variant="soft" color="success">
                      <span className="h-1.5 w-1.5 rounded-full bg-success" />
                      <Chip.Label className="tabular-nums">{formatExactNumber(data.active_visitors)} 人在线</Chip.Label>
                    </Chip>
                    {data.lifetime && (data.lifetime.pageviews > 0 || data.lifetime.visitors > 0) && (
                      <Tooltip delay={0}>
                        <Button
                          size="sm"
                          variant="secondary"
                          onPress={() => setDatePreset("all_time")}
                          className="h-6 min-w-0 gap-1.5 rounded-full px-2.5 text-[11px] font-medium text-muted tabular-nums"
                        >
                          <span>开站累计</span>
                          <span className="font-semibold text-foreground">{formatShortNumber(data.lifetime.pageviews)} PV</span>
                          <span>·</span>
                          <span className="font-semibold text-foreground">{formatShortNumber(data.lifetime.visitors)} UV</span>
                        </Button>
                        <Tooltip.Content>
                          <p>
                            开站至今总浏览量 {formatExactNumber(data.lifetime.pageviews)} · 精确总访客{" "}
                            {formatExactNumber(data.lifetime.visitors)}
                            {data.lifetime.first_day ? `（自 ${data.lifetime.first_day} 起）` : ""}
                          </p>
                        </Tooltip.Content>
                      </Tooltip>
                    )}
                  </div>
                  <div className="mt-0.5 flex flex-wrap items-center gap-2 text-xs text-muted">
                    <span>{data.website.domain}</span>
                    <Tooltip delay={0}>
                      <Button
                        size="sm"
                        variant="ghost"
                        onPress={() => void handleCopyTotalsEndpoint()}
                        className="h-6 min-w-0 gap-1 px-1.5 text-[11px] text-muted"
                      >
                        <CopyIcon className="h-3 w-3" />
                        <span>复制总计 JSON 接口</span>
                      </Button>
                      <Tooltip.Content>
                        <p>复制公开总 PV/UV JSON 接口：{publicTotalsEndpoint}</p>
                      </Tooltip.Content>
                    </Tooltip>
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
                  onChange={(k) => k != null && setDatePreset(String(k) as DateRangePreset)}
                  className="w-36"
                >
                  <Select.Trigger>
                    <Select.Value />
                    <Select.Indicator />
                  </Select.Trigger>
                  <Select.Popover>
                    <ListBox>
                      {DATE_RANGE_OPTIONS.filter((opt) => opt.id !== "custom").map((opt) => (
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
                  value={activeTZ}
                  onChange={(k) => k != null && setTimezone(String(k))}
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
                    onPress={() => void loadShare(activeTZ)}
                    aria-label="刷新公开数据"
                  >
                    {loading ? <Spinner size="sm" color="current" /> : <RefreshIcon className="h-4 w-4" />}
                  </Button>
                  <Tooltip.Content>
                    <p>刷新公开统计</p>
                  </Tooltip.Content>
                </Tooltip>
              </div>
            </div>

            {activeFilterEntries.length > 0 && (
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-xs text-muted">地理筛选：</span>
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

            {(data.stats.detail_coverage === "partial" || data.stats.detail_coverage === "summary_only") && (
              <Alert status="accent">
                <Alert.Indicator />
                <Alert.Content>
                  <Alert.Description className="text-xs leading-relaxed">
                    {data.stats.detail_coverage === "summary_only"
                      ? `所选区间的详细访问记录已按数据保留策略归档，当前完整展示总体 PV 与精确 UV 汇总${
                          data.stats.detail_available_since
                            ? `；页面排行与地理分布自 ${formatDate(data.stats.detail_available_since, activeTZ)} 起可用`
                            : ""
                        }。`
                      : `所选区间包含已归档历史：上方总体指标与趋势图覆盖完整周期${
                          data.stats.detail_available_since
                            ? `，下方页面排行与地理地图基于 ${formatDate(data.stats.detail_available_since, activeTZ)} 起的保留明细统计`
                            : ""
                        }。`}
                  </Alert.Description>
                </Alert.Content>
              </Alert>
            )}

            <KPIGroup aria-label="公开分享统计指标">
              <KPI>
                <KPI.Header>
                  <KPI.Title>浏览量</KPI.Title>
                </KPI.Header>
                <KPI.Content>
                  <KPI.Value value={data.stats.pageviews} className="tabular-nums">
                    {() => (
                      <span title={formatExactNumber(data.stats.pageviews)}>
                        {formatShortNumber(data.stats.pageviews)}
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
                  <KPI.Value value={data.stats.visitors} className="tabular-nums">
                    {() => (
                      <span title={formatExactNumber(data.stats.visitors)}>
                        {formatShortNumber(data.stats.visitors)}
                      </span>
                    )}
                  </KPI.Value>
                </KPI.Content>
              </KPI>
              <KPIGroup.Separator />
              <KPI>
                <KPI.Header>
                  <KPI.Title>事件</KPI.Title>
                </KPI.Header>
                <KPI.Content>
                  <KPI.Value value={data.stats.events} className="tabular-nums">
                    {() => (
                      <span title={formatExactNumber(data.stats.events)}>
                        {formatShortNumber(data.stats.events)}
                      </span>
                    )}
                  </KPI.Value>
                </KPI.Content>
              </KPI>
              <KPIGroup.Separator />
              <KPI>
                <KPI.Header>
                  <KPI.Title>当前在线</KPI.Title>
                </KPI.Header>
                <KPI.Content>
                  <KPI.Value value={data.active_visitors} className="text-success tabular-nums">
                    {() => formatExactNumber(data.active_visitors)}
                  </KPI.Value>
                </KPI.Content>
              </KPI>
            </KPIGroup>

            <TrafficBarChart series={data.series} loading={loading} />

            <div className="grid grid-cols-1 gap-5 lg:grid-cols-2">
              <Card className="overflow-hidden p-0">
                <Card.Header className="flex flex-row items-center justify-between border-b border-border/70 px-5 py-3.5">
                  <Card.Title className="text-sm">页面</Card.Title>
                  <span className="text-xs font-medium text-muted">访客</span>
                </Card.Header>
                <Card.Content className="flex flex-col gap-3 p-4">
                  {data.top_pages.map((item) => {
                    const pctLabel = formatPercent((item.visitors / breakdownVisitorBase) * 100);
                    const barW = Math.max(3, Math.round((item.visitors / maxPageVisitors) * 100));
                    return (
                      <div key={item.value} className="flex flex-col gap-1.5 text-[13px]">
                        <div className="flex items-center justify-between gap-3">
                          <span className="truncate text-foreground">{item.value}</span>
                          <span className="flex items-center gap-3 tabular-nums">
                            <span className="font-semibold text-foreground" title={formatExactNumber(item.visitors)}>
                              {formatShortNumber(item.visitors)}
                            </span>
                            <span className="w-10 text-right text-xs text-muted">{pctLabel}</span>
                          </span>
                        </div>
                        <ProgressBar aria-label={`${item.value} 访客占比`} value={barW} color="accent" size="sm">
                          <ProgressBar.Track className="h-1">
                            <ProgressBar.Fill />
                          </ProgressBar.Track>
                        </ProgressBar>
                      </div>
                    );
                  })}
                  {data.top_pages.length === 0 && (
                    <EmptyState className="py-10 text-center text-xs text-muted">当前统计窗口暂无页面记录</EmptyState>
                  )}
                </Card.Content>
              </Card>

              <Card className="flex flex-col overflow-hidden p-0">
                <Tabs
                  variant="secondary"
                  selectedKey={geoTab}
                  onSelectionChange={(key) => setGeoTab(String(key) as ShareGeoTab)}
                  className="flex flex-1 flex-col"
                >
                  <div className="flex items-center justify-between gap-2 border-b border-border/70 px-4 py-2.5">
                    <Tabs.ListContainer className="w-fit">
                      <Tabs.List aria-label="公开地理维度切换" className="w-fit">
                        <Tabs.Tab id="country" className="whitespace-nowrap px-3 text-[13px]">
                          国家 / 地区
                          <Tabs.Indicator />
                        </Tabs.Tab>
                        <Tabs.Tab id="region" className="whitespace-nowrap px-3 text-[13px]">
                          省 / 州
                          <Tabs.Indicator />
                        </Tabs.Tab>
                        <Tabs.Tab id="city" className="whitespace-nowrap px-3 text-[13px]">
                          城市
                          <Tabs.Indicator />
                        </Tabs.Tab>
                      </Tabs.List>
                    </Tabs.ListContainer>
                    <span className="shrink-0 text-xs font-medium text-muted">访客</span>
                  </div>

                  <Tabs.Panel id={geoTab} className="flex flex-1 flex-col gap-2.5 p-3">
                    {activeGeoItems.map((item) => {
                      const isUnknown = !item.value || item.value === "(direct)";
                      const isSelected = !isUnknown && geoFilters[geoTab] === item.value;
                      const label = formatGeoRowLabel(geoTab, item);
                      const pctLabel = formatPercent((item.visitors / geoTotalVisitors) * 100);
                      const barW = Math.max(3, Math.round((item.visitors / maxGeoVisitors) * 100));
                      return (
                        <Button
                          key={`${geoTab}-${item.value}-${item.country ?? ""}-${item.region ?? ""}`}
                          variant="ghost"
                          isDisabled={isUnknown}
                          onPress={() => toggleGeoFilter(geoTab, item.value)}
                          className={`h-auto w-full flex-col items-stretch gap-1.5 rounded-lg px-2 py-1.5 text-left ${
                            isSelected ? "bg-accent/10 ring-1 ring-accent/40" : ""
                          }`}
                        >
                          <div className="flex w-full items-center justify-between gap-3 text-[13px]">
                            <span className="truncate font-normal text-foreground">{label}</span>
                            <span className="flex shrink-0 items-center gap-3 tabular-nums">
                              <span className="font-semibold text-foreground" title={formatExactNumber(item.visitors)}>
                                {formatShortNumber(item.visitors)}
                              </span>
                              <span className="w-10 text-right text-xs text-muted">{pctLabel}</span>
                            </span>
                          </div>
                          <ProgressBar aria-label={`${label} 访客占比`} value={barW} color="accent" size="sm">
                            <ProgressBar.Track className="h-1">
                              <ProgressBar.Fill />
                            </ProgressBar.Track>
                          </ProgressBar>
                        </Button>
                      );
                    })}
                    {activeGeoItems.length === 0 && (
                      <EmptyState className="py-10 text-center text-xs text-muted">当前统计窗口暂无地理分布数据</EmptyState>
                    )}
                  </Tabs.Panel>
                </Tabs>
              </Card>
            </div>

            <Suspense fallback={<MapSkeleton />}>
              <VisitorGeoMap
                items={countries}
                regionItems={regions}
                cityItems={cities}
                totalVisitors={geoTotalVisitors}
                activeCountry={geoFilters.country}
                activeRegion={geoFilters.region}
                activeCity={geoFilters.city}
                defaultMode="world-2d"
                storageKey="umami_share_geo_mode"
                onSelectCountry={(code) => toggleGeoFilter("country", code)}
                onSelectRegion={(region) => toggleGeoFilter("region", region)}
                onSelectCity={(city) => toggleGeoFilter("city", city)}
              />
            </Suspense>
          </>
        ) : null}
      </main>
      <ComplianceFooter siteSettings={siteSettings} className="mx-auto max-w-[1280px] border-t border-border/50 px-5 py-6 sm:px-8" />
    </div>
  );
}

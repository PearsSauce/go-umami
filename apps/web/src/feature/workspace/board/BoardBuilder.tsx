import { KPI } from "@heroui-pro/react/kpi";
import { KPIGroup } from "@heroui-pro/react/kpi-group";
import { Widget } from "@heroui-pro/react/widget";
import {
  Alert,
  Button,
  Card,
  Chip,
  EmptyState,
  Form,
  Input,
  Label,
  ListBox,
  Modal,
  ProgressBar,
  Select,
  Skeleton,
  Spinner,
  Surface,
  Tabs,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  Tooltip,
  toast,
} from "@heroui/react";
import { type FormEvent, lazy, Suspense, useCallback, useEffect, useMemo, useState } from "react";

import {
  type ActiveVisitorsResponse,
  type AnnotationItem,
  type AttributionResponse,
  type BoardWidgetConfig,
  type BoardWidgetSpec,
  createWorkspaceBoard,
  deleteWorkspaceBoard,
  type ErrorIssueItem,
  fetchActiveVisitors,
  fetchHeatmapData,
  fetchOverviewMetrics,
  fetchOverviewStats,
  fetchOverviewTimeSeries,
  fetchRetentionReport,
  fetchVitalsReport,
  type FunnelResponse,
  type HeatmapQueryResponse,
  listAnnotations,
  listErrorIssues,
  listReplaySessions,
  listWorkspaceBoards,
  type MetricItem,
  type OverviewStats,
  type ReplaySessionItem,
  type RetentionResponse,
  runAttributionReport,
  runFunnelReport,
  type TimeSeriesPoint,
  updateWorkspaceBoard,
  type VitalsReportResponse,
  type WebsiteItem,
  type WorkspaceBoardItem,
} from "../../../shared/apiClient";
import { ConfirmDialog } from "../../../shared/ConfirmDialog";
import { lookupCountryByAlpha2 } from "../../../shared/countryGeo";
import {
  type CustomDateRange,
  type DateRangePreset,
  formatDurationSeconds,
  formatExactNumber,
  formatPercent,
  formatShortDateTime,
  formatShortNumber,
  formatVitalValue,
} from "../../../shared/dateRange";
import { DateRangeSelector } from "../../../shared/DateRangeSelector";
import { EditIcon, PlusIcon } from "../../../shared/icons";
import { BoardGridSkeleton, ChartSkeleton, MapSkeleton } from "../../../shared/PageSkeletons";
import { TrafficBarChart } from "../../../shared/TrafficBarChart";

const VisitorGeoMap = lazy(() =>
  import("../../../shared/VisitorGeoMap").then((m) => ({ default: m.VisitorGeoMap })),
);

export interface BoardBuilderProps {
  token: string;
  websites: WebsiteItem[];
  selectedWebsiteId: string;
  onSelectWebsite: (websiteId: string) => void;
  datePreset: DateRangePreset;
  onDatePresetChange: (preset: DateRangePreset) => void;
  customDateRange: CustomDateRange | null;
  onCustomDateRangeChange: (range: CustomDateRange) => void;
  startAt: string;
  endAt: string;
  timezone: string;
  onOpenReports?: (websiteId: string) => void;
}

const COL_SPAN_CLASS: Record<number, string> = {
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

const DEFAULT_PRESET_WIDGETS: BoardWidgetConfig[] = [
  { id: "w_kpi", type: "kpi_stats", title: "核心概览指标", col_span: 8, row_span: 1 },
  { id: "w_rt", type: "realtime_active", title: "当前在线访客", col_span: 4, row_span: 1 },
  { id: "w_ts", type: "pv_uv_timeseries", title: "PV / 精确 UV 趋势图", col_span: 8, row_span: 1 },
  { id: "w_pages", type: "top_pages", title: "热门页面", col_span: 4, row_span: 1 },
  { id: "w_geo", type: "top_countries", title: "全球访客分布地图", col_span: 12, row_span: 1 },
  { id: "w_vitals", type: "web_vitals", title: "Core Web Vitals", col_span: 6, row_span: 1 },
  { id: "w_ref", type: "top_referrers", title: "来源域名排行", col_span: 6, row_span: 1 },
];

const METRIC_WIDGET_DIMENSION: Record<string, string> = {
  top_pages: "url_path",
  top_referrers: "referrer_domain",
  top_browsers: "browser",
  top_os: "os",
  top_devices: "device",
  top_utm: "utm_source",
  custom_events: "event_name",
};

const CATALOG_CATEGORIES: { id: string; label: string }[] = [
  { id: "all", label: "全部组件" },
  { id: "overview", label: "概览与趋势" },
  { id: "dimensions", label: "流量维度与地图" },
  { id: "reports", label: "高级报表" },
  { id: "experience", label: "体验监控" },
];

function MetricRankList({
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

export function BoardBuilder({
  token,
  websites,
  selectedWebsiteId,
  onSelectWebsite,
  datePreset,
  onDatePresetChange,
  customDateRange,
  onCustomDateRangeChange,
  startAt,
  endAt,
  timezone,
  onOpenReports,
}: BoardBuilderProps) {
  const [boards, setBoards] = useState<WorkspaceBoardItem[]>([]);
  const [catalog, setCatalog] = useState<BoardWidgetSpec[]>([]);
  const [selectedBoardId, setSelectedBoardId] = useState<string>("");
  const [editMode, setEditMode] = useState(false);
  const [catalogCategory, setCatalogCategory] = useState<string>("all");
  const [createOpen, setCreateOpen] = useState(false);
  const [renameOpen, setRenameOpen] = useState(false);

  const [newBoardName, setNewBoardName] = useState("");
  const [newBoardDesc, setNewBoardDesc] = useState("");
  const [boardsLoading, setBoardsLoading] = useState(false);
  const [feedsLoading, setFeedsLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [deletingBoard, setDeletingBoard] = useState<WorkspaceBoardItem | null>(null);
  const [removingWidget, setRemovingWidget] = useState<BoardWidgetConfig | null>(null);

  // 地理组件视图切换（每张地理组件默认 2D/3D 地图，可按需切回排行列表）。
  const [geoViewByWidget, setGeoViewByWidget] = useState<Record<string, "map" | "list">>({});

  // 按当前激活看板所含组件按需加载的数据槽位。
  const [stats, setStats] = useState<OverviewStats | null>(null);
  const [series, setSeries] = useState<TimeSeriesPoint[]>([]);
  const [annotations, setAnnotations] = useState<AnnotationItem[]>([]);
  const [active, setActive] = useState<ActiveVisitorsResponse | null>(null);
  const [metricsByDim, setMetricsByDim] = useState<Record<string, MetricItem[]>>({});
  const [countryItems, setCountryItems] = useState<MetricItem[]>([]);
  const [regionItems, setRegionItems] = useState<MetricItem[]>([]);
  const [cityItems, setCityItems] = useState<MetricItem[]>([]);
  const [issues, setIssues] = useState<ErrorIssueItem[]>([]);
  const [vitals, setVitals] = useState<VitalsReportResponse | null>(null);
  const [replays, setReplays] = useState<ReplaySessionItem[]>([]);
  const [heatmap, setHeatmap] = useState<HeatmapQueryResponse | null>(null);
  const [funnel, setFunnel] = useState<FunnelResponse | null>(null);
  const [retention, setRetention] = useState<RetentionResponse | null>(null);
  const [attribution, setAttribution] = useState<AttributionResponse | null>(null);

  const loadBoards = useCallback(async () => {
    if (!selectedWebsiteId) {
      setBoards([]);
      return;
    }
    setBoardsLoading(true);
    try {
      const res = await listWorkspaceBoards(token, selectedWebsiteId);
      setBoards(res.items);
      setCatalog(res.catalog);
      setSelectedBoardId((prev) => {
        if (prev && res.items.some((b) => b.id === prev)) return prev;
        return res.items[0]?.id ?? "";
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载看板失败");
    } finally {
      setBoardsLoading(false);
    }
  }, [token, selectedWebsiteId]);

  useEffect(() => {
    void loadBoards();
  }, [loadBoards]);

  const activeBoard = boards.find((b) => b.id === selectedBoardId) ?? null;

  const activeWidgetTypesKey = useMemo(() => {
    if (!activeBoard) return "";
    return [...new Set(activeBoard.widgets.map((w) => w.type))].sort().join(",");
  }, [activeBoard]);

  // 仅针对当前激活看板真实包含的组件类型并发拉取数据，避免无效全量轮询。
  const loadLiveFeeds = useCallback(async () => {
    if (!selectedWebsiteId || !activeWidgetTypesKey) return;
    const types = new Set(activeWidgetTypesKey.split(","));
    setFeedsLoading(true);

    const tasks: Promise<void>[] = [];

    if (types.has("kpi_stats") || types.has("top_countries")) {
      tasks.push(
        fetchOverviewStats(token, selectedWebsiteId, { startAt, endAt, tz: timezone })
          .then(setStats)
          .catch(() => {}),
      );
    }
    if (types.has("pv_uv_timeseries")) {
      tasks.push(
        fetchOverviewTimeSeries(token, selectedWebsiteId, { startAt, endAt, tz: timezone })
          .then((res) => setSeries(res.series))
          .catch(() => {}),
      );
      tasks.push(
        listAnnotations(token, selectedWebsiteId)
          .then((res) => setAnnotations(res.items))
          .catch(() => {}),
      );
    }
    if (types.has("realtime_active")) {
      tasks.push(
        fetchActiveVisitors(token, selectedWebsiteId)
          .then(setActive)
          .catch(() => {}),
      );
    }
    for (const [widgetType, dim] of Object.entries(METRIC_WIDGET_DIMENSION)) {
      if (types.has(widgetType)) {
        tasks.push(
          fetchOverviewMetrics(token, selectedWebsiteId, { startAt, endAt, dimension: dim, limit: 10 })
            .then((res) => setMetricsByDim((prev) => ({ ...prev, [dim]: res.items })))
            .catch(() => {}),
        );
      }
    }
    if (types.has("top_countries")) {
      tasks.push(
        fetchOverviewMetrics(token, selectedWebsiteId, { startAt, endAt, dimension: "country", limit: 60 })
          .then((res) => setCountryItems(res.items))
          .catch(() => {}),
      );
      tasks.push(
        fetchOverviewMetrics(token, selectedWebsiteId, { startAt, endAt, dimension: "region", limit: 60 })
          .then((res) => setRegionItems(res.items))
          .catch(() => {}),
      );
      tasks.push(
        fetchOverviewMetrics(token, selectedWebsiteId, { startAt, endAt, dimension: "city", limit: 60 })
          .then((res) => setCityItems(res.items))
          .catch(() => {}),
      );
    }
    if (types.has("error_issues")) {
      tasks.push(
        listErrorIssues(token, selectedWebsiteId, "open")
          .then((res) => setIssues(res.items))
          .catch(() => {}),
      );
    }
    if (types.has("web_vitals")) {
      tasks.push(
        fetchVitalsReport(token, selectedWebsiteId)
          .then(setVitals)
          .catch(() => {}),
      );
    }
    if (types.has("replay_sessions")) {
      tasks.push(
        listReplaySessions(token, selectedWebsiteId)
          .then((res) => setReplays(res.items))
          .catch(() => {}),
      );
    }
    if (types.has("heatmap_clicks")) {
      tasks.push(
        fetchHeatmapData(token, selectedWebsiteId)
          .then(setHeatmap)
          .catch(() => {}),
      );
    }
    if (types.has("funnel_summary")) {
      tasks.push(
        runFunnelReport(token, selectedWebsiteId, {
          start_at: startAt,
          end_at: endAt,
          window_minutes: 10080,
          steps: [
            { type: "path", value: "/" },
            { type: "path", value: "/pricing" },
          ],
        })
          .then(setFunnel)
          .catch(() => {}),
      );
    }
    if (types.has("retention_cohort")) {
      tasks.push(
        fetchRetentionReport(token, selectedWebsiteId, { startAt, endAt, tz: timezone, maxDays: 7 })
          .then(setRetention)
          .catch(() => {}),
      );
    }
    if (types.has("attribution_model")) {
      tasks.push(
        runAttributionReport(token, selectedWebsiteId, {
          start_at: startAt,
          end_at: endAt,
          model: "last_touch",
          channel: "referrer_domain",
          goal_type: "path",
          goal_value: "/pricing",
          lookback_days: 30,
        })
          .then(setAttribution)
          .catch(() => {}),
      );
    }

    await Promise.allSettled(tasks);
    setFeedsLoading(false);
  }, [token, selectedWebsiteId, activeWidgetTypesKey, startAt, endAt, timezone]);

  useEffect(() => {
    void loadLiveFeeds();
  }, [loadLiveFeeds]);

  const filteredCatalog = useMemo(() => {
    if (catalogCategory === "all") return catalog;
    return catalog.filter((spec) => spec.category === catalogCategory);
  }, [catalog, catalogCategory]);

  const handleCreateBoard = async (e: FormEvent) => {
    e.preventDefault();
    if (!selectedWebsiteId || !newBoardName.trim()) return;
    setBusy(true);
    setError(null);
    try {
      const created = await createWorkspaceBoard(token, selectedWebsiteId, {
        name: newBoardName.trim(),
        description: newBoardDesc.trim(),
        widgets: DEFAULT_PRESET_WIDGETS,
      });
      setBoards((prev) => [created, ...prev]);
      setSelectedBoardId(created.id);
      setNewBoardName("");
      setNewBoardDesc("");
      setCreateOpen(false);
      toast.success(`已创建看板「${created.name}」`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "创建看板失败");
    } finally {
      setBusy(false);
    }
  };

  const handleRenameBoard = async (e: FormEvent) => {
    e.preventDefault();
    if (!activeBoard || !newBoardName.trim()) return;
    setBusy(true);
    setError(null);
    try {
      const updated = await updateWorkspaceBoard(token, selectedWebsiteId, activeBoard.id, {
        name: newBoardName.trim(),
        description: newBoardDesc.trim(),
      });
      setBoards((prev) => prev.map((b) => (b.id === updated.id ? updated : b)));
      setRenameOpen(false);
      toast.success(`已更新看板「${updated.name}」`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "更新看板信息失败");
    } finally {
      setBusy(false);
    }
  };

  const persistWidgets = async (board: WorkspaceBoardItem, nextWidgets: BoardWidgetConfig[]) => {
    setBusy(true);
    setError(null);
    try {
      const updated = await updateWorkspaceBoard(token, selectedWebsiteId, board.id, { widgets: nextWidgets });
      setBoards((prev) => prev.map((b) => (b.id === updated.id ? updated : b)));
    } catch (err) {
      setError(err instanceof Error ? err.message : "保存看板布局失败");
    } finally {
      setBusy(false);
    }
  };

  const handleAddWidget = (spec: BoardWidgetSpec) => {
    if (!activeBoard || activeBoard.widgets.length >= 18) return;
    const defaultSpan = spec.type === "top_countries" ? 12 : spec.default_col_span;
    const next: BoardWidgetConfig[] = [
      ...activeBoard.widgets,
      {
        id: `w_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 5)}`,
        type: spec.type,
        title: spec.label,
        col_span: defaultSpan,
        row_span: 1,
      },
    ];
    void persistWidgets(activeBoard, next);
  };

  const handleResizeWidget = (widgetId: string, colSpan: number) => {
    if (!activeBoard) return;
    void persistWidgets(
      activeBoard,
      activeBoard.widgets.map((w) => (w.id === widgetId ? { ...w, col_span: colSpan } : w)),
    );
  };

  const handleMoveWidget = (idx: number, delta: -1 | 1) => {
    if (!activeBoard) return;
    const target = idx + delta;
    if (target < 0 || target >= activeBoard.widgets.length) return;
    const next = [...activeBoard.widgets];
    const [moved] = next.splice(idx, 1);
    next.splice(target, 0, moved);
    void persistWidgets(activeBoard, next);
  };

  const confirmRemoveWidget = async () => {
    if (!activeBoard || !removingWidget) return;
    const target = removingWidget;
    await persistWidgets(
      activeBoard,
      activeBoard.widgets.filter((w) => w.id !== target.id),
    );
    setRemovingWidget(null);
    toast.success(`已移除组件「${target.title}」`);
  };

  const confirmDeleteBoard = async () => {
    if (!deletingBoard) return;
    const target = deletingBoard;
    setBusy(true);
    setError(null);
    try {
      await deleteWorkspaceBoard(token, selectedWebsiteId, target.id);
      setBoards((prev) => prev.filter((b) => b.id !== target.id));
      if (selectedBoardId === target.id) setSelectedBoardId("");
      setDeletingBoard(null);
      toast.success(`已删除看板「${target.name}」`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "删除看板失败");
    } finally {
      setBusy(false);
    }
  };

  const renderWidgetBody = (w: BoardWidgetConfig) => {
    switch (w.type) {
      case "kpi_stats":
        if (feedsLoading && !stats) {
          return (
            <div className="grid grid-cols-3 gap-4 py-2">
              <Skeleton className="h-14 rounded-xl" />
              <Skeleton className="h-14 rounded-xl" />
              <Skeleton className="h-14 rounded-xl" />
            </div>
          );
        }
        return (
          <KPIGroup aria-label="核心概览指标">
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
                <KPI.Title>事件</KPI.Title>
              </KPI.Header>
              <KPI.Content>
                <KPI.Value value={stats?.events ?? 0} className="tabular-nums">
                  {() => (
                    <span title={formatExactNumber(stats?.events ?? 0)}>
                      {formatShortNumber(stats?.events ?? 0)}
                    </span>
                  )}
                </KPI.Value>
              </KPI.Content>
            </KPI>
          </KPIGroup>
        );

      case "pv_uv_timeseries":
        return (
          <TrafficBarChart
            series={series}
            annotations={annotations}
            loading={feedsLoading}
            embedded
            height={230}
          />
        );

      case "realtime_active":
        return (
          <Surface variant="secondary" className="flex items-center justify-between rounded-xl p-4 tabular-nums">
            <Chip size="sm" variant="soft" color={(active?.visitors ?? 0) > 0 ? "success" : "default"}>
              <span
                className={`h-1.5 w-1.5 rounded-full ${
                  (active?.visitors ?? 0) > 0 ? "bg-emerald-500" : "bg-default-400"
                }`}
              />
              <Chip.Label>近 {active?.window_minutes ?? 30} 分钟在线</Chip.Label>
            </Chip>
            {feedsLoading && !active ? (
              <Skeleton className="h-8 w-14 rounded-lg" />
            ) : (
              <span className="text-2xl font-bold text-foreground">{formatExactNumber(active?.visitors ?? 0)}</span>
            )}
          </Surface>
        );

      case "top_countries": {
        const viewMode = geoViewByWidget[w.id] ?? "map";
        return (
          <div className="flex flex-col gap-3">
            <div className="flex items-center justify-between gap-2">
              <span className="text-xs text-muted">
                {countryItems.length > 0
                  ? `已定位 ${countryItems.length} 个国家/地区 · ${regionItems.length} 个省/州`
                  : "当前时间窗暂无地理定位数据"}
              </span>
              <ToggleButtonGroup
                aria-label="切换地理组件形态"
                size="sm"
                selectionMode="single"
                disallowEmptySelection
                selectedKeys={new Set([viewMode])}
                onSelectionChange={(keys) => {
                  const first = [...keys][0];
                  if (first === "map" || first === "list") {
                    setGeoViewByWidget((prev) => ({ ...prev, [w.id]: first }));
                  }
                }}
              >
                <ToggleButton id="map">2D/3D 地图</ToggleButton>
                <ToggleButton id="list">排行列表</ToggleButton>
              </ToggleButtonGroup>
            </div>
            {viewMode === "map" ? (
              <Suspense fallback={<MapSkeleton height={330} />}>
                <VisitorGeoMap
                  items={countryItems}
                  regionItems={regionItems}
                  cityItems={cityItems}
                  totalVisitors={stats?.visitors ?? countryItems.reduce((acc, c) => acc + c.visitors, 0)}
                  defaultMode="world-2d"
                  storageKey={`umami_board_geo_${w.id}`}
                  embedded
                  onSelectCountry={() => {}}
                />
              </Suspense>
            ) : (
              <MetricRankList
                items={countryItems}
                emptyText="暂无国家/地区访问数据"
                formatLabel={(val) => {
                  const geo = lookupCountryByAlpha2(val);
                  return geo ? `${geo.name} (${geo.code})` : val || "(未知)";
                }}
              />
            )}
          </div>
        );
      }

      case "top_pages":
      case "top_referrers":
      case "top_browsers":
      case "top_os":
      case "top_devices":
      case "top_utm":
      case "custom_events": {
        const dim = METRIC_WIDGET_DIMENSION[w.type];
        const list = metricsByDim[dim] ?? [];
        if (feedsLoading && list.length === 0) {
          return (
            <div className="flex flex-col gap-2.5 py-1">
              {Array.from({ length: 4 }).map((_, i) => (
                <Skeleton key={i} className="h-6 w-full rounded-md" />
              ))}
            </div>
          );
        }
        return (
          <MetricRankList
            items={list}
            emptyText="当前时间范围内暂无统计数据"
            formatLabel={(v) => (v === "" || v === "(direct)" ? (w.type === "top_referrers" ? "(直接访问)" : "(未知)") : v)}
          />
        );
      }

      case "error_issues":
        return (
          <div className="flex flex-col gap-1.5 text-xs">
            {issues.slice(0, 4).map((iss) => (
              <Surface key={iss.id} variant="secondary" className="flex items-center justify-between gap-2 rounded-xl px-3 py-2">
                <span className="truncate font-mono text-foreground">
                  {iss.name}: {iss.message}
                </span>
                <Chip size="sm" variant="soft" color="danger">
                  <Chip.Label className="tabular-nums">{iss.occurrences}</Chip.Label>
                </Chip>
              </Surface>
            ))}
            {issues.length === 0 && <EmptyState className="py-4 text-center text-xs text-muted">当前无待处理错误</EmptyState>}
          </div>
        );

      case "web_vitals":
        return (
          <div className="grid grid-cols-3 gap-2.5 text-xs tabular-nums">
            {(vitals?.metrics ?? []).slice(0, 3).map((m) => (
              <Surface key={m.metric_name} variant="secondary" className="rounded-xl p-3">
                <div className="text-[11px] text-muted">{m.metric_name} P75</div>
                <div className="mt-1 text-base font-bold text-foreground">
                  {formatVitalValue(m.metric_name, m.p75)}
                </div>
              </Surface>
            ))}
            {(vitals?.metrics.length ?? 0) === 0 && (
              <EmptyState className="col-span-3 py-4 text-center text-xs text-muted">暂无性能指标样本</EmptyState>
            )}
          </div>
        );

      case "replay_sessions":
        return (
          <div className="flex flex-col gap-1.5 text-xs tabular-nums">
            {replays.slice(0, 4).map((rep) => (
              <Surface key={rep.session_id} variant="secondary" className="flex items-center justify-between gap-2 rounded-xl px-3 py-2">
                <div className="min-w-0">
                  <div className="truncate font-mono text-foreground">{rep.entry_url || "/"}</div>
                  <div className="text-[11px] text-muted">{formatShortDateTime(rep.started_at)}</div>
                </div>
                <Chip size="sm" variant="soft">
                  <Chip.Label>{formatDurationSeconds(Math.round(rep.duration_ms / 1000))}</Chip.Label>
                </Chip>
              </Surface>
            ))}
            {replays.length === 0 && <EmptyState className="py-4 text-center text-xs text-muted">暂无录屏会话</EmptyState>}
          </div>
        );

      case "heatmap_clicks":
        return (
          <Surface variant="secondary" className="flex flex-col gap-2 rounded-xl p-4 text-xs">
            <div className="flex items-center justify-between">
              <span className="text-muted">热图采集路径</span>
              <span className="font-mono font-medium text-foreground">{heatmap?.url_path || "/"}</span>
            </div>
            <div className="flex items-center justify-between tabular-nums">
              <span className="text-muted">累计点击热点数</span>
              <span className="text-base font-bold text-foreground">
                {formatExactNumber(heatmap?.total_clicks ?? 0)}
              </span>
            </div>
            <div className="flex items-center justify-between tabular-nums">
              <span className="text-muted">已覆盖页面数</span>
              <span className="font-medium text-foreground">{heatmap?.available_urls.length ?? 0} 个页面</span>
            </div>
          </Surface>
        );

      case "funnel_summary":
        return (
          <div className="flex flex-col gap-2.5 text-xs">
            {(funnel?.steps ?? []).map((st) => (
              <div key={st.step} className="flex flex-col gap-1">
                <div className="flex items-center justify-between gap-2 tabular-nums">
                  <span className="truncate font-mono text-foreground">
                    {st.step}. {st.value}
                  </span>
                  <span className="text-muted">
                    <strong className="text-foreground">{formatExactNumber(st.visitors)}</strong> ·{" "}
                    {formatPercent(st.overall_conversion_rate)}
                  </span>
                </div>
                <ProgressBar aria-label={`步骤 ${st.step} 转化率`} value={Math.min(100, Math.round(st.overall_conversion_rate))} color="accent" size="sm">
                  <ProgressBar.Track className="h-1">
                    <ProgressBar.Fill />
                  </ProgressBar.Track>
                </ProgressBar>
              </div>
            ))}
            {(!funnel || funnel.steps.length === 0) && (
              <EmptyState className="py-4 text-center text-xs text-muted">暂无漏斗转化数据</EmptyState>
            )}
            {onOpenReports && selectedWebsiteId && (
              <Button size="sm" variant="ghost" onPress={() => onOpenReports(selectedWebsiteId)} className="self-end text-xs">
                在高级报表中配置步骤 →
              </Button>
            )}
          </div>
        );

      case "retention_cohort": {
        const rows = (retention?.rows ?? []).filter((r) => r.cohort_size > 0).slice(-4);
        return (
          <div className="flex flex-col gap-2 text-xs tabular-nums">
            {rows.map((r) => {
              const d1 = r.retention.find((c) => c.day_offset === 1)?.rate ?? 0;
              const d7 = r.retention.find((c) => c.day_offset === 6)?.rate ?? 0;
              return (
                <Surface key={r.date} variant="secondary" className="flex items-center justify-between rounded-xl px-3 py-2">
                  <span className="font-mono text-foreground">{r.date}</span>
                  <span className="text-muted">队列 {r.cohort_size}</span>
                  <span>次日 {formatPercent(d1)}</span>
                  <span>第 7 日 {formatPercent(d7)}</span>
                </Surface>
              );
            })}
            {rows.length === 0 && <EmptyState className="py-4 text-center text-xs text-muted">暂无留存队列数据</EmptyState>}
            {onOpenReports && selectedWebsiteId && (
              <Button size="sm" variant="ghost" onPress={() => onOpenReports(selectedWebsiteId)} className="self-end text-xs">
                查看完整留存热力表 →
              </Button>
            )}
          </div>
        );
      }

      case "attribution_model":
        return (
          <div className="flex flex-col gap-2 text-xs tabular-nums">
            {(attribution?.items ?? []).slice(0, 5).map((item) => (
              <div key={item.channel} className="flex items-center justify-between gap-2">
                <span className="truncate text-foreground">{item.channel || "(直接访问)"}</span>
                <span className="shrink-0 text-muted">
                  <strong className="text-foreground">{formatExactNumber(item.conversions)}</strong> ({formatPercent(item.share)})
                </span>
              </div>
            ))}
            {(attribution?.items.length ?? 0) === 0 && (
              <EmptyState className="py-4 text-center text-xs text-muted">暂无归因转化记录</EmptyState>
            )}
            {onOpenReports && selectedWebsiteId && (
              <Button size="sm" variant="ghost" onPress={() => onOpenReports(selectedWebsiteId)} className="self-end text-xs">
                切换归因模型 →
              </Button>
            )}
          </div>
        );

      default:
        return (
          <ChartSkeleton height={140} embedded />
        );
    }
  };

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-foreground">看板</h1>
          <p className="mt-0.5 text-xs text-muted">
            自由编排 PV/UV 趋势图、2D/3D 访客地理地图与 18 类核心指标组件
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {websites.length > 0 && (
            <Select
              aria-label="选择网站"
              variant="secondary"
              value={selectedWebsiteId}
              onChange={(k) => k != null && onSelectWebsite(String(k))}
              className="w-44"
            >
              <Select.Trigger>
                <Select.Value />
                <Select.Indicator />
              </Select.Trigger>
              <Select.Popover>
                <ListBox>
                  {websites.map((w) => (
                    <ListBox.Item key={w.ID} id={w.ID} textValue={w.Name}>
                      {w.Name}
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
          {activeBoard && (
            <Button size="sm" variant={editMode ? "primary" : "secondary"} onPress={() => setEditMode((v) => !v)}>
              {editMode ? "完成编辑" : "编辑组件"}
            </Button>
          )}
          <Button
            size="sm"
            variant="primary"
            isDisabled={!selectedWebsiteId}
            onPress={() => {
              setNewBoardName("");
              setNewBoardDesc("");
              setCreateOpen(true);
            }}
            className="h-9 px-3.5"
          >
            <PlusIcon className="h-4 w-4" />
            <span>新建看板</span>
          </Button>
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

      {boards.length > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-3">
          <Tabs
            variant="secondary"
            selectedKey={selectedBoardId}
            onSelectionChange={(k) => setSelectedBoardId(String(k))}
          >
            <Tabs.ListContainer className="w-fit">
              <Tabs.List aria-label="选择看板" className="w-fit">
                {boards.map((b) => (
                  <Tabs.Tab key={b.id} id={b.id} className="whitespace-nowrap px-3">
                    {b.name}
                    <Tabs.Indicator />
                  </Tabs.Tab>
                ))}
              </Tabs.List>
            </Tabs.ListContainer>
          </Tabs>

          {activeBoard && editMode && (
            <div className="flex items-center gap-2">
              <Button
                size="sm"
                variant="secondary"
                isDisabled={busy}
                onPress={() => {
                  setNewBoardName(activeBoard.name);
                  setNewBoardDesc(activeBoard.description || "");
                  setRenameOpen(true);
                }}
              >
                <EditIcon className="h-3.5 w-3.5" />
                <span>编辑信息</span>
              </Button>
              <Button size="sm" variant="danger-soft" isDisabled={busy} onPress={() => setDeletingBoard(activeBoard)}>
                删除此看板
              </Button>
            </div>
          )}
        </div>
      )}

      {activeBoard && editMode && (
        <Card>
          <Card.Header className="flex flex-row flex-wrap items-center justify-between gap-2">
            <div>
              <Card.Title className="text-xs">添加组件（{activeBoard.widgets.length} / 18）</Card.Title>
              <Card.Description>点击目录项追加至看板网格，支持 PV/UV 趋势图与 2D/3D 访客地图</Card.Description>
            </div>
            <ToggleButtonGroup
              aria-label="筛选组件分类"
              size="sm"
              selectionMode="single"
              disallowEmptySelection
              selectedKeys={new Set([catalogCategory])}
              onSelectionChange={(keys) => {
                const first = [...keys][0];
                if (first) setCatalogCategory(String(first));
              }}
            >
              {CATALOG_CATEGORIES.map((cat) => (
                <ToggleButton key={cat.id} id={cat.id}>
                  {cat.label}
                </ToggleButton>
              ))}
            </ToggleButtonGroup>
          </Card.Header>
          <Card.Content className="flex flex-wrap gap-2">
            {filteredCatalog.map((spec) => (
              <Button
                key={spec.type}
                size="sm"
                variant="secondary"
                isDisabled={busy || activeBoard.widgets.length >= 18}
                onPress={() => handleAddWidget(spec)}
              >
                + {spec.label}
              </Button>
            ))}
          </Card.Content>
        </Card>
      )}

      {boardsLoading && boards.length === 0 ? (
        <BoardGridSkeleton />
      ) : activeBoard ? (
        <div className="grid grid-cols-1 gap-5 lg:grid-cols-12">
          {activeBoard.widgets.map((w, idx) => (
            <Widget key={w.id} className={COL_SPAN_CLASS[w.col_span] ?? "lg:col-span-6"}>
              <Widget.Header className="flex-wrap gap-2 py-2">
                <div className="flex min-w-0 items-center gap-2">
                  <Widget.Title className="truncate">{w.title}</Widget.Title>
                  <Widget.Description className="hidden shrink-0 sm:inline">{w.col_span} 列</Widget.Description>
                </div>
                {editMode && (
                  <div className="flex flex-wrap items-center gap-1.5">
                    <ToggleButtonGroup
                      aria-label={`调整 ${w.title} 列宽`}
                      size="sm"
                      selectionMode="single"
                      disallowEmptySelection
                      isDisabled={busy}
                      selectedKeys={new Set([String(w.col_span)])}
                      onSelectionChange={(keys) => {
                        const first = [...keys][0];
                        if (first) handleResizeWidget(w.id, Number(first));
                      }}
                    >
                      <ToggleButton id="4">4列</ToggleButton>
                      <ToggleButton id="6">6列</ToggleButton>
                      <ToggleButton id="8">8列</ToggleButton>
                      <ToggleButton id="12">12列</ToggleButton>
                    </ToggleButtonGroup>
                    <Tooltip delay={0}>
                      <Button
                        size="sm"
                        variant="ghost"
                        aria-label={`将组件 ${w.title} 向前移动`}
                        isDisabled={busy || idx === 0}
                        onPress={() => handleMoveWidget(idx, -1)}
                        className="min-w-0 px-2 text-xs"
                      >
                        ←
                      </Button>
                      <Tooltip.Content>
                        <p>向前移动</p>
                      </Tooltip.Content>
                    </Tooltip>
                    <Tooltip delay={0}>
                      <Button
                        size="sm"
                        variant="ghost"
                        aria-label={`将组件 ${w.title} 向后移动`}
                        isDisabled={busy || idx === activeBoard.widgets.length - 1}
                        onPress={() => handleMoveWidget(idx, 1)}
                        className="min-w-0 px-2 text-xs"
                      >
                        →
                      </Button>
                      <Tooltip.Content>
                        <p>向后移动</p>
                      </Tooltip.Content>
                    </Tooltip>
                    <Button
                      size="sm"
                      variant="danger-soft"
                      isDisabled={busy}
                      onPress={() => setRemovingWidget(w)}
                      className="min-w-0 px-2 text-xs"
                    >
                      移除
                    </Button>
                  </div>
                )}
              </Widget.Header>
              <Widget.Content>{renderWidgetBody(w)}</Widget.Content>
            </Widget>
          ))}
        </div>
      ) : (
        <Card>
          <Card.Content>
            <EmptyState className="flex flex-col items-center gap-2 py-16 text-center">
              <div className="text-sm font-medium text-foreground">还没有自定义看板</div>
              <p className="text-xs text-muted">新建看板即可组合展示 PV/UV 趋势图、2D/3D 访客地理地图与实时指标。</p>
              {selectedWebsiteId && (
                <Button size="sm" variant="primary" onPress={() => setCreateOpen(true)} className="mt-2">
                  新建看板
                </Button>
              )}
            </EmptyState>
          </Card.Content>
        </Card>
      )}

      <Modal.Backdrop isOpen={createOpen} onOpenChange={setCreateOpen}>
        <Modal.Container size="md">
          <Modal.Dialog>
            <Modal.CloseTrigger />
            <Modal.Header>
              <Modal.Heading>新建看板</Modal.Heading>
              <p className="mt-1 text-xs text-muted">默认内置 KPI、实时在线、趋势图、热门页面与 2D/3D 全球访客地图</p>
            </Modal.Header>
            <Form onSubmit={(e) => void handleCreateBoard(e)}>
              <Modal.Body className="flex flex-col gap-4">
                <TextField fullWidth variant="secondary" value={newBoardName} onChange={setNewBoardName} isRequired>
                  <Label>看板名称</Label>
                  <Input placeholder="例如：核心增长总览" />
                </TextField>

                <TextField fullWidth variant="secondary" value={newBoardDesc} onChange={setNewBoardDesc}>
                  <Label>说明（可选）</Label>
                  <Input placeholder="简要说明看板用途" />
                </TextField>
              </Modal.Body>
              <Modal.Footer>
                <Button type="button" size="sm" variant="secondary" onPress={() => setCreateOpen(false)}>
                  取消
                </Button>
                <Button type="submit" size="sm" variant="primary" isDisabled={busy}>
                  {busy && <Spinner size="sm" color="current" />}
                  <span>{busy ? "创建中..." : "创建"}</span>
                </Button>
              </Modal.Footer>
            </Form>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>

      <Modal.Backdrop isOpen={renameOpen} onOpenChange={setRenameOpen}>
        <Modal.Container size="md">
          <Modal.Dialog>
            <Modal.CloseTrigger />
            <Modal.Header>
              <Modal.Heading>编辑看板信息</Modal.Heading>
            </Modal.Header>
            <Form onSubmit={(e) => void handleRenameBoard(e)}>
              <Modal.Body className="flex flex-col gap-4">
                <TextField fullWidth variant="secondary" value={newBoardName} onChange={setNewBoardName} isRequired>
                  <Label>看板名称</Label>
                  <Input placeholder="例如：核心增长总览" />
                </TextField>

                <TextField fullWidth variant="secondary" value={newBoardDesc} onChange={setNewBoardDesc}>
                  <Label>说明（可选）</Label>
                  <Input placeholder="简要说明看板用途" />
                </TextField>
              </Modal.Body>
              <Modal.Footer>
                <Button type="button" size="sm" variant="secondary" onPress={() => setRenameOpen(false)}>
                  取消
                </Button>
                <Button type="submit" size="sm" variant="primary" isDisabled={busy}>
                  {busy && <Spinner size="sm" color="current" />}
                  <span>{busy ? "保存中..." : "保存"}</span>
                </Button>
              </Modal.Footer>
            </Form>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>

      <ConfirmDialog
        isOpen={Boolean(deletingBoard)}
        title="确认删除自定义看板"
        description={
          deletingBoard
            ? `确定要永久删除看板「${deletingBoard.name}」及其全部 ${deletingBoard.widgets.length} 个组件配置吗？此操作不可撤销。`
            : ""
        }
        confirmLabel="确认删除"
        isPending={busy}
        onConfirm={confirmDeleteBoard}
        onClose={() => setDeletingBoard(null)}
      />

      <ConfirmDialog
        isOpen={Boolean(removingWidget)}
        title="确认移除看板组件"
        description={
          removingWidget ? `确定要从当前看板中移除组件「${removingWidget.title}」吗？` : ""
        }
        confirmLabel="确认移除"
        status="warning"
        isPending={busy}
        onConfirm={confirmRemoveWidget}
        onClose={() => setRemovingWidget(null)}
      />
    </div>
  );
}

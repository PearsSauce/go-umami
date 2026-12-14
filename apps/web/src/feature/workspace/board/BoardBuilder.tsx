import { Button, Card, Chip } from "@heroui/react";
import { useCallback, useEffect, useState } from "react";

import {
  type ActiveVisitorsResponse,
  type BoardWidgetConfig,
  type BoardWidgetSpec,
  createWorkspaceBoard,
  deleteWorkspaceBoard,
  type ErrorIssueItem,
  fetchActiveVisitors,
  fetchOverviewMetrics,
  fetchOverviewStats,
  fetchVitalsReport,
  listErrorIssues,
  listWorkspaceBoards,
  type MetricItem,
  type OverviewStats,
  updateWorkspaceBoard,
  type VitalsReportResponse,
  type WorkspaceBoardItem,
} from "../../../shared/apiClient";

export interface BoardBuilderProps {
  token: string;
  websiteId: string;
  websiteName: string;
  startAt: string;
  endAt: string;
  timezone: string;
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
  { id: "w_kpi", type: "kpi_stats", title: "核心概览 KPI（UV / PV / 事件）", col_span: 8, row_span: 1 },
  { id: "w_rt", type: "realtime_active", title: "近 30 分钟实时活跃访客", col_span: 4, row_span: 1 },
  { id: "w_pages", type: "top_pages", title: "热门页面路径排行", col_span: 6, row_span: 1 },
  { id: "w_vitals", type: "web_vitals", title: "Core Web Vitals 健康分位", col_span: 6, row_span: 1 },
];

export function BoardBuilder({ token, websiteId, websiteName, startAt, endAt, timezone }: BoardBuilderProps) {
  const [boards, setBoards] = useState<WorkspaceBoardItem[]>([]);
  const [catalog, setCatalog] = useState<BoardWidgetSpec[]>([]);
  const [selectedBoardId, setSelectedBoardId] = useState<string>("");
  const [newBoardName, setNewBoardName] = useState("核心增长与体验总览");
  const [newBoardDesc, setNewBoardDesc] = useState("聚合精确 UV、热门页面、前端错误与 CWV 性能分位");
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  // 实时组件数据源快照
  const [stats, setStats] = useState<OverviewStats | null>(null);
  const [active, setActive] = useState<ActiveVisitorsResponse | null>(null);
  const [topPages, setTopPages] = useState<MetricItem[]>([]);
  const [topReferrers, setTopReferrers] = useState<MetricItem[]>([]);
  const [issues, setIssues] = useState<ErrorIssueItem[]>([]);
  const [vitals, setVitals] = useState<VitalsReportResponse | null>(null);

  const loadBoards = useCallback(async () => {
    if (!websiteId) return;
    try {
      const res = await listWorkspaceBoards(token, websiteId);
      setBoards(res.items);
      setCatalog(res.catalog);
      setSelectedBoardId((prev) => {
        if (prev && res.items.some((b) => b.id === prev)) return prev;
        return res.items[0]?.id ?? "";
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载自定义看板失败");
    }
  }, [token, websiteId]);

  const loadLiveFeeds = useCallback(async () => {
    if (!websiteId) return;
    const [sRes, aRes, pRes, rRes, eRes, vRes] = await Promise.allSettled([
      fetchOverviewStats(token, websiteId, { startAt, endAt, tz: timezone }),
      fetchActiveVisitors(token, websiteId),
      fetchOverviewMetrics(token, websiteId, { startAt, endAt, dimension: "url_path" }),
      fetchOverviewMetrics(token, websiteId, { startAt, endAt, dimension: "referrer_domain" }),
      listErrorIssues(token, websiteId, "open"),
      fetchVitalsReport(token, websiteId),
    ]);
    if (sRes.status === "fulfilled") setStats(sRes.value);
    if (aRes.status === "fulfilled") setActive(aRes.value);
    if (pRes.status === "fulfilled") setTopPages(pRes.value.items);
    if (rRes.status === "fulfilled") setTopReferrers(rRes.value.items);
    if (eRes.status === "fulfilled") setIssues(eRes.value.items);
    if (vRes.status === "fulfilled") setVitals(vRes.value);
  }, [token, websiteId, startAt, endAt, timezone]);

  useEffect(() => {
    void loadBoards();
  }, [loadBoards]);

  useEffect(() => {
    void loadLiveFeeds();
  }, [loadLiveFeeds]);

  const activeBoard = boards.find((b) => b.id === selectedBoardId) ?? null;

  const handleCreateBoard = async () => {
    setBusy(true);
    setError(null);
    try {
      const created = await createWorkspaceBoard(token, websiteId, {
        name: newBoardName,
        description: newBoardDesc,
        widgets: DEFAULT_PRESET_WIDGETS,
      });
      setBoards((prev) => [created, ...prev]);
      setSelectedBoardId(created.id);
      setNotice(`已创建自定义看板「${created.name}」（预置 ${created.widgets.length} 个实时组件）。`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "创建自定义看板失败");
    } finally {
      setBusy(false);
    }
  };

  const persistWidgets = async (board: WorkspaceBoardItem, nextWidgets: BoardWidgetConfig[], msg: string) => {
    setBusy(true);
    setError(null);
    try {
      const updated = await updateWorkspaceBoard(token, websiteId, board.id, { widgets: nextWidgets });
      setBoards((prev) => prev.map((b) => (b.id === updated.id ? updated : b)));
      setNotice(msg);
    } catch (err) {
      setError(err instanceof Error ? err.message : "保存看板布局失败");
    } finally {
      setBusy(false);
    }
  };

  const handleAddWidget = (spec: BoardWidgetSpec) => {
    if (!activeBoard) return;
    if (activeBoard.widgets.length >= 18) {
      setError("单张看板最多配置 18 个组件。");
      return;
    }
    const next: BoardWidgetConfig[] = [
      ...activeBoard.widgets,
      {
        id: `w_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 5)}`,
        type: spec.type,
        title: spec.label,
        col_span: spec.default_col_span,
        row_span: 1,
      },
    ];
    void persistWidgets(activeBoard, next, `已添加组件「${spec.label}」并持久化至数据库。`);
  };

  const handleResizeWidget = (widgetId: string, colSpan: number) => {
    if (!activeBoard) return;
    const next = activeBoard.widgets.map((w) => (w.id === widgetId ? { ...w, col_span: colSpan } : w));
    void persistWidgets(activeBoard, next, `已调整组件宽度为 ${colSpan} / 12 列。`);
  };

  const handleMoveWidget = (idx: number, delta: -1 | 1) => {
    if (!activeBoard) return;
    const target = idx + delta;
    if (target < 0 || target >= activeBoard.widgets.length) return;
    const next = [...activeBoard.widgets];
    const [moved] = next.splice(idx, 1);
    next.splice(target, 0, moved);
    void persistWidgets(activeBoard, next, `已重排组件「${moved.title}」顺序。`);
  };

  const handleRemoveWidget = (widgetId: string) => {
    if (!activeBoard) return;
    const next = activeBoard.widgets.filter((w) => w.id !== widgetId);
    void persistWidgets(activeBoard, next, "已移除组件并保存看板布局。");
  };

  const handleDeleteBoard = async (board: WorkspaceBoardItem) => {
    setBusy(true);
    setError(null);
    try {
      await deleteWorkspaceBoard(token, websiteId, board.id);
      setBoards((prev) => prev.filter((b) => b.id !== board.id));
      if (selectedBoardId === board.id) {
        setSelectedBoardId("");
      }
      setNotice(`已删除自定义看板「${board.name}」。`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "删除看板失败");
    } finally {
      setBusy(false);
    }
  };

  const renderWidgetBody = (w: BoardWidgetConfig) => {
    switch (w.type) {
      case "kpi_stats":
        return (
          <div className="grid grid-cols-3 gap-2 font-mono tabular-nums">
            <div className="rounded-lg border border-border bg-black/20 p-2.5">
              <div className="text-[11px] text-muted">精确 UV</div>
              <div className="text-lg font-bold text-foreground">{stats?.visitors ?? 0}</div>
            </div>
            <div className="rounded-lg border border-border bg-black/20 p-2.5">
              <div className="text-[11px] text-muted">浏览量 PV</div>
              <div className="text-lg font-bold text-foreground">{stats?.pageviews ?? 0}</div>
            </div>
            <div className="rounded-lg border border-border bg-black/20 p-2.5">
              <div className="text-[11px] text-muted">自定义事件</div>
              <div className="text-lg font-bold text-foreground">{stats?.events ?? 0}</div>
            </div>
          </div>
        );
      case "realtime_active":
        return (
          <div className="flex items-baseline justify-between rounded-lg border border-border bg-black/20 p-3 font-mono tabular-nums">
            <span className="text-xs text-muted">近 {active?.window_minutes ?? 30} 分钟活跃</span>
            <span className="text-2xl font-bold text-success">{active?.visitors ?? 0}</span>
          </div>
        );
      case "top_pages":
        return (
          <div className="flex flex-col gap-1.5 font-mono text-xs tabular-nums">
            {topPages.slice(0, 5).map((m) => (
              <div key={m.value} className="flex items-center justify-between gap-2">
                <span className="truncate text-foreground">{m.value}</span>
                <span className="text-muted">
                  UV {m.visitors} · PV {m.pageviews}
                </span>
              </div>
            ))}
            {topPages.length === 0 && <div className="text-muted">暂无页面排行数据</div>}
          </div>
        );
      case "top_referrers":
        return (
          <div className="flex flex-col gap-1.5 font-mono text-xs tabular-nums">
            {topReferrers.slice(0, 5).map((m) => (
              <div key={m.value} className="flex items-center justify-between gap-2">
                <span className="truncate text-foreground">{m.value || "(direct)"}</span>
                <span className="text-muted">UV {m.visitors}</span>
              </div>
            ))}
            {topReferrers.length === 0 && <div className="text-muted">暂无来源域名数据</div>}
          </div>
        );
      case "error_issues":
        return (
          <div className="flex flex-col gap-1.5 text-xs">
            {issues.slice(0, 4).map((iss) => (
              <div key={iss.id} className="flex items-center justify-between gap-2 rounded bg-black/20 px-2.5 py-1.5">
                <span className="truncate font-mono text-foreground">
                  {iss.name}: {iss.message}
                </span>
                <span className="shrink-0 font-mono tabular-nums text-danger">{iss.occurrences} 次</span>
              </div>
            ))}
            {issues.length === 0 && <div className="text-muted">当前无待处理前端错误</div>}
          </div>
        );
      case "web_vitals":
        return (
          <div className="grid grid-cols-3 gap-2 font-mono text-xs tabular-nums">
            {(vitals?.metrics ?? []).slice(0, 3).map((m) => (
              <div key={m.metric_name} className="rounded-lg border border-border bg-black/20 p-2">
                <div className="text-[11px] text-muted">{m.metric_name} P75</div>
                <div className="font-semibold text-foreground">
                  {m.metric_name === "CLS" ? m.p75.toFixed(3) : `${Math.round(m.p75)} ms`}
                </div>
              </div>
            ))}
            {(vitals?.metrics.length ?? 0) === 0 && <div className="col-span-3 text-muted">暂无 Web Vitals 样本</div>}
          </div>
        );
      default:
        return (
          <div className="rounded-lg border border-dashed border-border bg-black/15 p-3 text-xs text-muted">
            已挂载组件类型 <code className="font-mono text-foreground">{w.type}</code>（12 列栅格宽 {w.col_span} 列，已同步持久化）。
          </div>
        );
    }
  };

  return (
    <div className="flex flex-col gap-5">
      <Card className="border border-border">
        <Card.Header>
          <Card.Title className="text-base">自定义看板（18 组件目录 · 12 列网格）：{websiteName}</Card.Title>
          <Card.Description>
            支持自由编排 18 类受控分析组件（概览、维度、高级报表、体验可观测）、动态调宽与排序，并实时渲染当前站点数据。
          </Card.Description>
        </Card.Header>
        <Card.Content className="flex flex-col gap-3">
          <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
            <label className="flex flex-col gap-1 text-xs text-muted">
              新建看板名称
              <input
                value={newBoardName}
                onChange={(e) => setNewBoardName(e.target.value)}
                className="rounded-lg border border-border bg-surface px-3 py-2 text-xs text-foreground"
              />
            </label>
            <label className="flex flex-col gap-1 text-xs text-muted md:col-span-2">
              看板用途说明
              <input
                value={newBoardDesc}
                onChange={(e) => setNewBoardDesc(e.target.value)}
                className="rounded-lg border border-border bg-surface px-3 py-2 text-xs text-foreground"
              />
            </label>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleCreateBoard()}>
              创建新看板（预置 4 组件）
            </Button>
            {boards.map((b) => (
              <Button
                key={b.id}
                size="sm"
                variant={b.id === selectedBoardId ? "primary" : "secondary"}
                onPress={() => setSelectedBoardId(b.id)}
              >
                {b.name}（{b.widgets.length}）
              </Button>
            ))}
          </div>
        </Card.Content>
      </Card>

      {notice && (
        <div className="rounded-xl border border-accent/40 bg-accent/10 px-4 py-2.5 text-xs text-foreground">
          {notice}
        </div>
      )}
      {error && (
        <div className="rounded-xl border border-danger/40 bg-danger/10 px-4 py-2.5 text-xs text-danger">{error}</div>
      )}

      {activeBoard ? (
        <>
          <Card className="border border-border">
            <Card.Header className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
              <div>
                <div className="flex items-center gap-2">
                  <Card.Title className="text-base">{activeBoard.name}</Card.Title>
                  <Chip color="accent" variant="soft" size="sm">
                    <Chip.Label>{activeBoard.widgets.length} / 18 组件</Chip.Label>
                  </Chip>
                </div>
                <Card.Description>{activeBoard.description || "点击下方 18 组件目录将组件追加到当前看板网格。"}</Card.Description>
              </div>
              <Button size="sm" variant="tertiary" isDisabled={busy} onPress={() => void handleDeleteBoard(activeBoard)}>
                删除此看板
              </Button>
            </Card.Header>
            <Card.Content className="flex flex-col gap-2">
              <div className="text-xs text-muted">18 类组件目录（点击添加）：</div>
              <div className="flex flex-wrap gap-1.5">
                {catalog.map((spec) => (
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
              </div>
            </Card.Content>
          </Card>

          <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
            {activeBoard.widgets.map((w, idx) => (
              <Card key={w.id} className={`border border-border ${COL_SPAN_CLASS[w.col_span] ?? "lg:col-span-6"}`}>
                <Card.Header className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
                  <Card.Title className="text-sm">{w.title}</Card.Title>
                  <div className="flex flex-wrap items-center gap-1">
                    {([4, 6, 12] as const).map((span) => (
                      <Button
                        key={span}
                        size="sm"
                        variant={w.col_span === span ? "primary" : "tertiary"}
                        isDisabled={busy}
                        onPress={() => handleResizeWidget(w.id, span)}
                      >
                        {span}列
                      </Button>
                    ))}
                    <Button size="sm" variant="tertiary" isDisabled={busy || idx === 0} onPress={() => handleMoveWidget(idx, -1)}>
                      ←
                    </Button>
                    <Button
                      size="sm"
                      variant="tertiary"
                      isDisabled={busy || idx === activeBoard.widgets.length - 1}
                      onPress={() => handleMoveWidget(idx, 1)}
                    >
                      →
                    </Button>
                    <Button size="sm" variant="tertiary" isDisabled={busy} onPress={() => handleRemoveWidget(w.id)}>
                      移除
                    </Button>
                  </div>
                </Card.Header>
                <Card.Content>{renderWidgetBody(w)}</Card.Content>
              </Card>
            ))}
          </div>
        </>
      ) : (
        <div className="rounded-xl border border-dashed border-border py-10 text-center text-xs text-muted">
          当前站点暂无自定义看板，点击上方「创建新看板（预置 4 组件）」体验 18 类组件自由编排。
        </div>
      )}
    </div>
  );
}

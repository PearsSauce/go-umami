import { Button } from "@heroui/react";
import { type FormEvent, useCallback, useEffect, useState } from "react";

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
  type WebsiteItem,
  type WorkspaceBoardItem,
} from "../../../shared/apiClient";
import { CloseIcon, PlusIcon } from "../../../shared/icons";

export interface BoardBuilderProps {
  token: string;
  websites: WebsiteItem[];
  selectedWebsiteId: string;
  onSelectWebsite: (websiteId: string) => void;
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
  { id: "w_kpi", type: "kpi_stats", title: "核心概览指标", col_span: 8, row_span: 1 },
  { id: "w_rt", type: "realtime_active", title: "当前在线访客", col_span: 4, row_span: 1 },
  { id: "w_pages", type: "top_pages", title: "热门页面", col_span: 6, row_span: 1 },
  { id: "w_vitals", type: "web_vitals", title: "Core Web Vitals", col_span: 6, row_span: 1 },
];

export function BoardBuilder({
  token,
  websites,
  selectedWebsiteId,
  onSelectWebsite,
  startAt,
  endAt,
  timezone,
}: BoardBuilderProps) {
  const [boards, setBoards] = useState<WorkspaceBoardItem[]>([]);
  const [catalog, setCatalog] = useState<BoardWidgetSpec[]>([]);
  const [selectedBoardId, setSelectedBoardId] = useState<string>("");
  const [editMode, setEditMode] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);

  const [newBoardName, setNewBoardName] = useState("");
  const [newBoardDesc, setNewBoardDesc] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [stats, setStats] = useState<OverviewStats | null>(null);
  const [active, setActive] = useState<ActiveVisitorsResponse | null>(null);
  const [topPages, setTopPages] = useState<MetricItem[]>([]);
  const [topReferrers, setTopReferrers] = useState<MetricItem[]>([]);
  const [issues, setIssues] = useState<ErrorIssueItem[]>([]);
  const [vitals, setVitals] = useState<VitalsReportResponse | null>(null);

  const loadBoards = useCallback(async () => {
    if (!selectedWebsiteId) {
      setBoards([]);
      return;
    }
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
    }
  }, [token, selectedWebsiteId]);

  const loadLiveFeeds = useCallback(async () => {
    if (!selectedWebsiteId) return;
    const [sRes, aRes, pRes, rRes, eRes, vRes] = await Promise.allSettled([
      fetchOverviewStats(token, selectedWebsiteId, { startAt, endAt, tz: timezone }),
      fetchActiveVisitors(token, selectedWebsiteId),
      fetchOverviewMetrics(token, selectedWebsiteId, { startAt, endAt, dimension: "url_path" }),
      fetchOverviewMetrics(token, selectedWebsiteId, { startAt, endAt, dimension: "referrer_domain" }),
      listErrorIssues(token, selectedWebsiteId, "open"),
      fetchVitalsReport(token, selectedWebsiteId),
    ]);
    if (sRes.status === "fulfilled") setStats(sRes.value);
    if (aRes.status === "fulfilled") setActive(aRes.value);
    if (pRes.status === "fulfilled") setTopPages(pRes.value.items);
    if (rRes.status === "fulfilled") setTopReferrers(rRes.value.items);
    if (eRes.status === "fulfilled") setIssues(eRes.value.items);
    if (vRes.status === "fulfilled") setVitals(vRes.value);
  }, [token, selectedWebsiteId, startAt, endAt, timezone]);

  useEffect(() => {
    void loadBoards();
  }, [loadBoards]);

  useEffect(() => {
    void loadLiveFeeds();
  }, [loadLiveFeeds]);

  const activeBoard = boards.find((b) => b.id === selectedBoardId) ?? null;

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
    } catch (err) {
      setError(err instanceof Error ? err.message : "创建看板失败");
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

  const handleRemoveWidget = (widgetId: string) => {
    if (!activeBoard) return;
    void persistWidgets(
      activeBoard,
      activeBoard.widgets.filter((w) => w.id !== widgetId),
    );
  };

  const handleDeleteBoard = async (board: WorkspaceBoardItem) => {
    setBusy(true);
    setError(null);
    try {
      await deleteWorkspaceBoard(token, selectedWebsiteId, board.id);
      setBoards((prev) => prev.filter((b) => b.id !== board.id));
      if (selectedBoardId === board.id) setSelectedBoardId("");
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
          <div className="grid grid-cols-3 gap-3 tabular-nums">
            <div className="rounded-lg bg-surface-secondary p-3">
              <div className="text-xs text-muted">访客</div>
              <div className="mt-1 text-xl font-bold text-foreground">{(stats?.visitors ?? 0).toLocaleString()}</div>
            </div>
            <div className="rounded-lg bg-surface-secondary p-3">
              <div className="text-xs text-muted">浏览量</div>
              <div className="mt-1 text-xl font-bold text-foreground">{(stats?.pageviews ?? 0).toLocaleString()}</div>
            </div>
            <div className="rounded-lg bg-surface-secondary p-3">
              <div className="text-xs text-muted">事件</div>
              <div className="mt-1 text-xl font-bold text-foreground">{(stats?.events ?? 0).toLocaleString()}</div>
            </div>
          </div>
        );
      case "realtime_active":
        return (
          <div className="flex items-center justify-between rounded-lg bg-surface-secondary p-4 tabular-nums">
            <span className="inline-flex items-center gap-2 text-xs text-muted">
              <span className="h-2 w-2 rounded-full bg-emerald-500" />
              近 {active?.window_minutes ?? 30} 分钟在线
            </span>
            <span className="text-2xl font-bold text-foreground">{active?.visitors ?? 0}</span>
          </div>
        );
      case "top_pages":
        return (
          <div className="flex flex-col gap-1.5 text-[13px] tabular-nums">
            {topPages.slice(0, 5).map((m) => (
              <div key={m.value} className="flex items-center justify-between gap-2 rounded px-2 py-1 hover:bg-surface-secondary">
                <span className="truncate text-foreground">{m.value}</span>
                <span className="shrink-0 font-semibold text-foreground">{m.visitors}</span>
              </div>
            ))}
            {topPages.length === 0 && <div className="py-4 text-center text-xs text-muted">暂无页面数据</div>}
          </div>
        );
      case "top_referrers":
        return (
          <div className="flex flex-col gap-1.5 text-[13px] tabular-nums">
            {topReferrers.slice(0, 5).map((m) => (
              <div key={m.value} className="flex items-center justify-between gap-2 rounded px-2 py-1 hover:bg-surface-secondary">
                <span className="truncate text-foreground">{m.value || "(直接访问)"}</span>
                <span className="shrink-0 font-semibold text-foreground">{m.visitors}</span>
              </div>
            ))}
            {topReferrers.length === 0 && <div className="py-4 text-center text-xs text-muted">暂无来源数据</div>}
          </div>
        );
      case "error_issues":
        return (
          <div className="flex flex-col gap-1.5 text-xs">
            {issues.slice(0, 4).map((iss) => (
              <div key={iss.id} className="flex items-center justify-between gap-2 rounded-lg bg-surface-secondary px-3 py-2">
                <span className="truncate font-mono text-foreground">
                  {iss.name}: {iss.message}
                </span>
                <span className="shrink-0 font-semibold text-danger tabular-nums">{iss.occurrences}</span>
              </div>
            ))}
            {issues.length === 0 && <div className="py-4 text-center text-xs text-muted">当前无待处理错误</div>}
          </div>
        );
      case "web_vitals":
        return (
          <div className="grid grid-cols-3 gap-2.5 text-xs tabular-nums">
            {(vitals?.metrics ?? []).slice(0, 3).map((m) => (
              <div key={m.metric_name} className="rounded-lg bg-surface-secondary p-3">
                <div className="text-[11px] text-muted">{m.metric_name} P75</div>
                <div className="mt-1 text-base font-bold text-foreground">
                  {m.metric_name === "CLS" ? m.p75.toFixed(3) : `${Math.round(m.p75)} ms`}
                </div>
              </div>
            ))}
            {(vitals?.metrics.length ?? 0) === 0 && (
              <div className="col-span-3 py-4 text-center text-xs text-muted">暂无性能指标样本</div>
            )}
          </div>
        );
      default:
        return (
          <div className="rounded-lg bg-surface-secondary px-3 py-4 text-center text-xs text-muted">
            组件已就绪（{w.title}）
          </div>
        );
    }
  };

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-foreground">看板</h1>
          <p className="mt-0.5 text-xs text-muted">按业务场景自由编排关键指标与实时监控视图</p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {websites.length > 0 && (
            <select
              aria-label="选择网站"
              value={selectedWebsiteId}
              onChange={(e) => onSelectWebsite(e.target.value)}
              className="umami-select"
            >
              {websites.map((w) => (
                <option key={w.ID} value={w.ID}>
                  {w.Name}
                </option>
              ))}
            </select>
          )}
          {activeBoard && (
            <Button size="sm" variant={editMode ? "primary" : "secondary"} onPress={() => setEditMode((v) => !v)}>
              {editMode ? "完成编辑" : "编辑组件"}
            </Button>
          )}
          <Button
            size="sm"
            variant="primary"
            isDisabled={!selectedWebsiteId}
            onPress={() => setCreateOpen(true)}
            className="h-9 px-3.5"
          >
            <PlusIcon className="h-4 w-4" />
            <span>新建看板</span>
          </Button>
        </div>
      </div>

      {error && (
        <div className="rounded-xl border border-danger/35 bg-danger/10 px-4 py-2.5 text-xs text-danger">{error}</div>
      )}

      {boards.length > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-3">
          <div className="flex flex-wrap items-center gap-1.5">
            {boards.map((b) => (
              <button
                key={b.id}
                type="button"
                onClick={() => setSelectedBoardId(b.id)}
                className={`cursor-pointer rounded-lg px-3 py-1.5 text-[13px] font-medium ${
                  b.id === selectedBoardId
                    ? "bg-[var(--umami-sidebar-active)] text-foreground"
                    : "text-muted hover:text-foreground"
                }`}
              >
                {b.name}
              </button>
            ))}
          </div>
          {activeBoard && editMode && (
            <Button size="sm" variant="tertiary" isDisabled={busy} onPress={() => void handleDeleteBoard(activeBoard)}>
              删除此看板
            </Button>
          )}
        </div>
      )}

      {/* 组件库选择器（仅编辑模式展开） */}
      {activeBoard && editMode && (
        <div className="umami-card flex flex-col gap-3 p-4">
          <div className="flex items-center justify-between text-xs">
            <span className="font-medium text-foreground">添加组件（{activeBoard.widgets.length} / 18）</span>
            <span className="text-muted">点击添加到看板底部</span>
          </div>
          <div className="flex flex-wrap gap-1.5">
            {catalog.map((spec) => (
              <Button
                key={spec.type}
                size="sm"
                variant="secondary"
                isDisabled={busy || activeBoard.widgets.length >= 18}
                onPress={() => handleAddWidget(spec)}
                className="h-7 px-2.5 text-xs"
              >
                + {spec.label}
              </Button>
            ))}
          </div>
        </div>
      )}

      {activeBoard ? (
        <div className="grid grid-cols-1 gap-5 lg:grid-cols-12">
          {activeBoard.widgets.map((w, idx) => (
            <div key={w.id} className={`umami-card flex flex-col p-5 ${COL_SPAN_CLASS[w.col_span] ?? "lg:col-span-6"}`}>
              <div className="mb-3.5 flex items-center justify-between gap-2">
                <h3 className="text-sm font-semibold text-foreground">{w.title}</h3>
                {editMode && (
                  <div className="flex items-center gap-1">
                    {([4, 6, 12] as const).map((span) => (
                      <Button
                        key={span}
                        size="sm"
                        variant={w.col_span === span ? "primary" : "tertiary"}
                        isDisabled={busy}
                        onPress={() => handleResizeWidget(w.id, span)}
                        className="h-6 min-w-0 px-1.5 text-[11px]"
                      >
                        {span}列
                      </Button>
                    ))}
                    <Button
                      size="sm"
                      variant="tertiary"
                      isDisabled={busy || idx === 0}
                      onPress={() => handleMoveWidget(idx, -1)}
                      className="h-6 min-w-0 px-1.5 text-[11px]"
                    >
                      ←
                    </Button>
                    <Button
                      size="sm"
                      variant="tertiary"
                      isDisabled={busy || idx === activeBoard.widgets.length - 1}
                      onPress={() => handleMoveWidget(idx, 1)}
                      className="h-6 min-w-0 px-1.5 text-[11px]"
                    >
                      →
                    </Button>
                    <Button
                      size="sm"
                      variant="tertiary"
                      isDisabled={busy}
                      onPress={() => handleRemoveWidget(w.id)}
                      className="h-6 min-w-0 px-1.5 text-[11px]"
                    >
                      移除
                    </Button>
                  </div>
                )}
              </div>
              {renderWidgetBody(w)}
            </div>
          ))}
        </div>
      ) : (
        <div className="umami-card flex flex-col items-center gap-2 py-16 text-center">
          <div className="text-sm font-medium text-foreground">还没有自定义看板</div>
          <p className="text-xs text-muted">新建看板以组合展示访客指标、热门页面、错误趋势与性能分位。</p>
          {selectedWebsiteId && (
            <Button size="sm" variant="primary" onPress={() => setCreateOpen(true)} className="mt-2">
              新建看板
            </Button>
          )}
        </div>
      )}

      {/* 新建看板弹窗 */}
      {createOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/45 p-4">
          <div className="umami-card w-full max-w-md p-6 shadow-xl">
            <div className="mb-4 flex items-center justify-between">
              <h2 className="text-base font-semibold text-foreground">新建看板</h2>
              <button
                type="button"
                aria-label="关闭弹窗"
                onClick={() => setCreateOpen(false)}
                className="cursor-pointer rounded-md p-1 text-muted hover:bg-surface-secondary hover:text-foreground"
              >
                <CloseIcon className="h-4 w-4" />
              </button>
            </div>
            <form onSubmit={(e) => void handleCreateBoard(e)} className="flex flex-col gap-4">
              <div className="flex flex-col gap-1.5">
                <label className="text-xs font-medium text-foreground">看板名称</label>
                <input
                  required
                  value={newBoardName}
                  onChange={(e) => setNewBoardName(e.target.value)}
                  placeholder="例如：核心增长总览"
                  className="umami-input w-full"
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <label className="text-xs font-medium text-foreground">说明（可选）</label>
                <input
                  value={newBoardDesc}
                  onChange={(e) => setNewBoardDesc(e.target.value)}
                  placeholder="简要说明看板用途"
                  className="umami-input w-full"
                />
              </div>
              <div className="mt-2 flex justify-end gap-2">
                <Button type="button" size="sm" variant="secondary" onPress={() => setCreateOpen(false)}>
                  取消
                </Button>
                <Button type="submit" size="sm" variant="primary" isDisabled={busy}>
                  {busy ? "创建中..." : "创建"}
                </Button>
              </div>
            </form>
          </div>
        </div>
      )}
    </div>
  );
}

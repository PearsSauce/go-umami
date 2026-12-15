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
  Select,
  Spinner,
  Surface,
  Tabs,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  Tooltip,
  toast,
} from "@heroui/react";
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
import { ConfirmDialog } from "../../../shared/ConfirmDialog";
import { formatExactNumber, formatVitalValue } from "../../../shared/dateRange";
import { PlusIcon } from "../../../shared/icons";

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
  const [deletingBoard, setDeletingBoard] = useState<WorkspaceBoardItem | null>(null);
  const [removingWidget, setRemovingWidget] = useState<BoardWidgetConfig | null>(null);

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
      toast.success(`已创建看板「${created.name}」`);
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
        return (
          <KPIGroup aria-label="核心概览指标">
            <KPI>
              <KPI.Header>
                <KPI.Title>访客</KPI.Title>
              </KPI.Header>
              <KPI.Content>
                <KPI.Value value={stats?.visitors ?? 0} className="tabular-nums">
                  {() => formatExactNumber(stats?.visitors ?? 0)}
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
                  {() => formatExactNumber(stats?.pageviews ?? 0)}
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
                  {() => formatExactNumber(stats?.events ?? 0)}
                </KPI.Value>
              </KPI.Content>
            </KPI>
          </KPIGroup>
        );
      case "realtime_active":
        return (
          <Surface variant="secondary" className="flex items-center justify-between rounded-xl p-4 tabular-nums">
            <Chip size="sm" variant="soft" color="success">
              <span className="h-1.5 w-1.5 rounded-full bg-emerald-500" />
              <Chip.Label>近 {active?.window_minutes ?? 30} 分钟在线</Chip.Label>
            </Chip>
            <span className="text-2xl font-bold text-foreground">{formatExactNumber(active?.visitors ?? 0)}</span>
          </Surface>
        );
      case "top_pages":
        return (
          <div className="flex flex-col gap-1.5 text-[13px] tabular-nums">
            {topPages.slice(0, 5).map((m) => (
              <div key={m.value} className="flex items-center justify-between gap-2 rounded-lg px-2 py-1">
                <span className="truncate text-foreground">{m.value}</span>
                <span className="shrink-0 font-semibold text-foreground">{m.visitors}</span>
              </div>
            ))}
            {topPages.length === 0 && <EmptyState className="py-4 text-center text-xs text-muted">暂无页面数据</EmptyState>}
          </div>
        );
      case "top_referrers":
        return (
          <div className="flex flex-col gap-1.5 text-[13px] tabular-nums">
            {topReferrers.slice(0, 5).map((m) => (
              <div key={m.value} className="flex items-center justify-between gap-2 rounded-lg px-2 py-1">
                <span className="truncate text-foreground">{m.value || "(直接访问)"}</span>
                <span className="shrink-0 font-semibold text-foreground">{m.visitors}</span>
              </div>
            ))}
            {topReferrers.length === 0 && (
              <EmptyState className="py-4 text-center text-xs text-muted">暂无来源数据</EmptyState>
            )}
          </div>
        );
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
      default:
        return (
          <Surface variant="secondary" className="rounded-xl px-3 py-4 text-center text-xs text-muted">
            组件已就绪（{w.title}）
          </Surface>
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
            <Select
              aria-label="选择网站"
              variant="secondary"
              value={selectedWebsiteId}
              onChange={(k) => k != null && onSelectWebsite(String(k))}
              className="w-48"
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
            <Button size="sm" variant="danger-soft" isDisabled={busy} onPress={() => setDeletingBoard(activeBoard)}>
              删除此看板
            </Button>
          )}
        </div>
      )}

      {activeBoard && editMode && (
        <Card>
          <Card.Header className="flex flex-row items-center justify-between">
            <Card.Title className="text-xs">添加组件（{activeBoard.widgets.length} / 18）</Card.Title>
            <span className="text-xs text-muted">点击添加到看板底部</span>
          </Card.Header>
          <Card.Content className="flex flex-wrap gap-2">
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
          </Card.Content>
        </Card>
      )}

      {activeBoard ? (
        <div className="grid grid-cols-1 gap-5 lg:grid-cols-12">
          {activeBoard.widgets.map((w, idx) => (
            <Widget key={w.id} className={COL_SPAN_CLASS[w.col_span] ?? "lg:col-span-6"}>
              <Widget.Header className="py-2">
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
              <p className="text-xs text-muted">新建看板以组合展示访客指标、热门页面、错误趋势与性能分位。</p>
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

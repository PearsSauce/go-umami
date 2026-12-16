import { ActionBar } from "@heroui-pro/react/action-bar";
import { CodeBlock } from "@heroui-pro/react/code-block";
import { KPI } from "@heroui-pro/react/kpi";
import { KPIGroup } from "@heroui-pro/react/kpi-group";
import { RadialChart } from "@heroui-pro/react/radial-chart";
import { Resizable } from "@heroui-pro/react/resizable";
import { Timeline } from "@heroui-pro/react/timeline";
import {
  Alert,
  Button,
  Card,
  Checkbox,
  Chip,
  EmptyState,
  Modal,
  ScrollShadow,
  SearchField,
  Spinner,
  Surface,
  Table,
  Tabs,
  ToggleButton,
  ToggleButtonGroup,
  Tooltip,
  toast,
} from "@heroui/react";
import { useCallback, useEffect, useMemo, useState } from "react";

import {
  type ErrorEventItem,
  type ErrorIssueItem,
  fetchVitalsReport,
  listErrorEvents,
  listErrorIssues,
  postErrorReport,
  postVitalsReport,
  updateErrorIssueStatus,
  type VitalsReportResponse,
} from "../../../shared/apiClient";
import {
  formatDateTime,
  formatExactNumber,
  formatPercent,
  formatVitalValue,
} from "../../../shared/dateRange";
import { CodeIcon, RefreshIcon } from "../../../shared/icons";

export interface ExperienceWorkbenchProps {
  token: string;
  websiteId: string;
  websiteName: string;
  demoMode?: boolean;
  siteUrl?: string;
}

function ratingChipColor(rating: "good" | "needs-improvement" | "poor"): "success" | "warning" | "danger" {
  if (rating === "good") return "success";
  if (rating === "needs-improvement") return "warning";
  return "danger";
}

function ratingStrokeColor(rating: "good" | "needs-improvement" | "poor"): string {
  if (rating === "good") return "#10b981";
  if (rating === "needs-improvement") return "#f59e0b";
  return "#ef4444";
}

function ratingLabel(rating: "good" | "needs-improvement" | "poor"): string {
  if (rating === "good") return "良好";
  if (rating === "needs-improvement") return "待优化";
  return "较差";
}

function issueStatusColor(status: "open" | "resolved" | "ignored"): "danger" | "success" | "default" {
  if (status === "open") return "danger";
  if (status === "resolved") return "success";
  return "default";
}

function issueStatusLabel(status: "open" | "resolved" | "ignored"): string {
  if (status === "open") return "待处理";
  if (status === "resolved") return "已解决";
  return "已忽略";
}

export function ExperienceWorkbench({
  token,
  websiteId,
  websiteName,
  demoMode = false,
  siteUrl = "",
}: ExperienceWorkbenchProps) {
  const [activeTab, setActiveTab] = useState<"errors" | "vitals">("errors");
  const [guideOpen, setGuideOpen] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [isDesktop, setIsDesktop] = useState<boolean>(() =>
    typeof window !== "undefined" ? window.matchMedia("(min-width: 1024px)").matches : true,
  );
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const scriptBase = useMemo(() => {
    const origin = typeof window !== "undefined" ? window.location.origin : "";
    return (siteUrl || origin).replace(/\/+$/, "");
  }, [siteUrl]);

  const trackingSnippet = useMemo(
    () =>
      `<script defer src="${scriptBase}/script.js" data-website-id="${websiteId}" data-release="web@1.0.0"></script>`,
    [scriptBase, websiteId],
  );

  const manualErrorSnippet = `// 捕获业务异常后主动上报（script.js 已默认自动监听 window.error 与 unhandledrejection）
window.umami?.captureError(err, { module: "checkout" });`;

  const [issueFilter, setIssueFilter] = useState<"all" | "open" | "resolved" | "ignored">("all");
  const [issues, setIssues] = useState<ErrorIssueItem[]>([]);
  const [errorsLoaded, setErrorsLoaded] = useState(false);
  const [selectedIssueId, setSelectedIssueId] = useState<string>("");
  const [checkedIssueIds, setCheckedIssueIds] = useState<Set<string>>(() => new Set());
  const [issueEvents, setIssueEvents] = useState<ErrorEventItem[]>([]);

  const [vitalsReport, setVitalsReport] = useState<VitalsReportResponse | null>(null);
  const [vitalsPathFilter, setVitalsPathFilter] = useState<string>("");
  const [debouncedVitalsPath, setDebouncedVitalsPath] = useState<string>("");

  useEffect(() => {
    setIssues([]);
    setErrorsLoaded(false);
    setVitalsReport(null);
  }, [websiteId]);

  useEffect(() => {
    const timer = window.setTimeout(() => setDebouncedVitalsPath(vitalsPathFilter), 280);
    return () => window.clearTimeout(timer);
  }, [vitalsPathFilter]);

  useEffect(() => {
    const mq = window.matchMedia("(min-width: 1024px)");
    const onChange = (ev: MediaQueryListEvent) => setIsDesktop(ev.matches);
    setIsDesktop(mq.matches);
    mq.addEventListener("change", onChange);
    return () => mq.removeEventListener("change", onChange);
  }, []);

  const loadErrors = useCallback(async () => {
    if (!websiteId) return;
    try {
      const res = await listErrorIssues(token, websiteId, issueFilter);
      setIssues(res.items);
      setErrorsLoaded(true);
      setCheckedIssueIds((prev) => {
        if (prev.size === 0) return prev;
        const valid = new Set(res.items.map((item) => item.id));
        const next = new Set<string>();
        for (const id of prev) {
          if (valid.has(id)) next.add(id);
        }
        return next;
      });
      setSelectedIssueId((prev) => {
        if (prev && res.items.some((i) => i.id === prev)) return prev;
        return res.items[0]?.id ?? "";
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载错误列表失败");
    }
  }, [token, websiteId, issueFilter]);

  const loadIssueEvents = useCallback(
    async (issueId: string) => {
      if (!websiteId || !issueId) {
        setIssueEvents([]);
        return;
      }
      try {
        const res = await listErrorEvents(token, websiteId, issueId);
        setIssueEvents(res.items);
      } catch (err) {
        setError(err instanceof Error ? err.message : "加载堆栈明细失败");
      }
    },
    [token, websiteId],
  );

  const loadVitals = useCallback(async () => {
    if (!websiteId) return;
    try {
      const res = await fetchVitalsReport(token, websiteId, debouncedVitalsPath || undefined);
      setVitalsReport(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载性能指标失败");
    }
  }, [token, websiteId, debouncedVitalsPath]);

  // 按当前激活子视图按需懒加载，避免首次打开体验分析即同时拉取错误堆栈与性能指标。
  useEffect(() => {
    if (activeTab === "errors") {
      void loadErrors();
    }
  }, [activeTab, loadErrors]);

  useEffect(() => {
    if (activeTab === "errors" && selectedIssueId) {
      void loadIssueEvents(selectedIssueId);
    } else if (!selectedIssueId) {
      setIssueEvents([]);
    }
  }, [activeTab, selectedIssueId, loadIssueEvents]);

  useEffect(() => {
    if (activeTab === "vitals") {
      void loadVitals();
    }
  }, [activeTab, loadVitals]);

  const handleRefresh = useCallback(async () => {
    setRefreshing(true);
    setError(null);
    try {
      if (activeTab === "errors") {
        await loadErrors();
        if (selectedIssueId) {
          await loadIssueEvents(selectedIssueId);
        }
      } else {
        await loadVitals();
      }
    } finally {
      setRefreshing(false);
    }
  }, [activeTab, loadErrors, loadIssueEvents, loadVitals, selectedIssueId]);

  const handleSeedErrors = async () => {
    if (!demoMode || !websiteId) return;
    setBusy(true);
    setError(null);
    try {
      await postErrorReport({
        website: websiteId,
        url: "/checkout?order=901283",
        name: "TypeError",
        message: "Cannot read properties of undefined (reading 'amount')",
        stack:
          "TypeError: Cannot read properties of undefined\n    at submitOrder (https://cdn.example.com/assets/checkout-a1b2c3d4.js?v=1:42:18)",
        release: "web@3.5.1",
        environment: "production",
        browser: "Chrome 144",
        os: "macOS",
        device: "desktop",
      });
      await postErrorReport({
        website: websiteId,
        url: "/pricing",
        name: "RangeError",
        message: "Invalid currency code provided: XYZ",
        stack:
          "RangeError: Invalid currency code\n    at formatPrice (https://cdn.example.com/assets/pricing-88aa99bb.js:18:11)",
        release: "web@3.5.1",
        environment: "production",
        browser: "Firefox 136",
        os: "Linux",
        device: "desktop",
      });
      window.setTimeout(() => {
        toast.success("演示错误样本已写入");
        void loadErrors();
        setBusy(false);
      }, 800);
    } catch (err) {
      setError(err instanceof Error ? err.message : "生成错误样本失败");
      setBusy(false);
    }
  };

  const handleUpdateIssueStatus = async (issueId: string, status: "open" | "resolved" | "ignored") => {
    if (!websiteId) return;
    setBusy(true);
    setError(null);
    try {
      const updated = await updateErrorIssueStatus(token, websiteId, issueId, status);
      setIssues((prev) => prev.map((it) => (it.id === updated.id ? { ...it, status: updated.status } : it)));
    } catch (err) {
      setError(err instanceof Error ? err.message : "更新状态失败");
    } finally {
      setBusy(false);
    }
  };

  const toggleIssueChecked = (issueId: string, checked: boolean) => {
    setCheckedIssueIds((prev) => {
      const next = new Set(prev);
      if (checked) {
        next.add(issueId);
      } else {
        next.delete(issueId);
      }
      return next;
    });
  };

  const toggleAllIssuesChecked = (checked: boolean) => {
    if (!checked) {
      setCheckedIssueIds(new Set());
      return;
    }
    setCheckedIssueIds(new Set(issues.map((it) => it.id)));
  };

  const handleBatchIssueStatus = async (status: "open" | "resolved" | "ignored") => {
    if (!websiteId || checkedIssueIds.size === 0) return;
    setBusy(true);
    setError(null);
    try {
      const targetIds = [...checkedIssueIds];
      const results = await Promise.all(targetIds.map((id) => updateErrorIssueStatus(token, websiteId, id, status)));
      const statusMap = new Map(results.map((r) => [r.id, r.status]));
      setIssues((prev) => prev.map((it) => (statusMap.has(it.id) ? { ...it, status: statusMap.get(it.id)! } : it)));
      setCheckedIssueIds(new Set());
      toast.success(`已批量将 ${results.length} 项错误更新为「${issueStatusLabel(status)}」`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "批量更新错误状态失败");
    } finally {
      setBusy(false);
    }
  };

  const handleSeedVitals = async () => {
    if (!demoMode || !websiteId) return;
    setBusy(true);
    setError(null);
    try {
      await postVitalsReport({
        website: websiteId,
        device: "desktop",
        browser: "Chrome 144",
        metrics: [
          { url: "/pricing", metric: "LCP", value: 1850 },
          { url: "/pricing", metric: "INP", value: 140 },
          { url: "/pricing", metric: "CLS", value: 0.04 },
          { url: "/pricing", metric: "FCP", value: 1120 },
          { url: "/pricing", metric: "TTFB", value: 310 },
          { url: "/docs/getting-started", metric: "LCP", value: 4320 },
          { url: "/docs/getting-started", metric: "INP", value: 280 },
          { url: "/docs/getting-started", metric: "CLS", value: 0.19 },
        ],
      });
      window.setTimeout(() => {
        toast.success("演示性能指标样本已写入");
        void loadVitals();
        setBusy(false);
      }, 800);
    } catch (err) {
      setError(err instanceof Error ? err.message : "生成性能样本失败");
      setBusy(false);
    }
  };

  const selectedIssue = issues.find((i) => i.id === selectedIssueId) ?? null;

  const allIssuesChecked = issues.length > 0 && checkedIssueIds.size === issues.length;
  const someIssuesChecked = checkedIssueIds.size > 0 && checkedIssueIds.size < issues.length;

  const errorListCard = (
    <Card className="flex h-full flex-col overflow-hidden p-0">
      <Card.Header className="flex flex-col gap-3 border-b border-border/70 p-4">
        <div className="flex items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            {issues.length > 0 && (
              <Checkbox
                aria-label="全选当前错误问题"
                isSelected={allIssuesChecked}
                isIndeterminate={someIssuesChecked}
                onChange={toggleAllIssuesChecked}
              >
                <Checkbox.Content>
                  <Checkbox.Control>
                    <Checkbox.Indicator />
                  </Checkbox.Control>
                </Checkbox.Content>
              </Checkbox>
            )}
            <Card.Title className="text-sm">错误聚合</Card.Title>
          </div>
          <div className="flex items-center gap-1.5">
            {demoMode && (
              <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => void handleSeedErrors()}>
                {busy && <Spinner size="sm" color="current" />}
                <span>载入样本</span>
              </Button>
            )}
            <Tooltip delay={0}>
              <Button
                isIconOnly
                size="sm"
                variant="secondary"
                isDisabled={refreshing}
                aria-label="刷新错误列表"
                onPress={() => void handleRefresh()}
              >
                <RefreshIcon className={`h-3.5 w-3.5 ${refreshing ? "animate-spin" : ""}`} />
              </Button>
              <Tooltip.Content>
                <p>刷新错误列表</p>
              </Tooltip.Content>
            </Tooltip>
          </div>
        </div>
        <ToggleButtonGroup
          fullWidth
          size="sm"
          selectionMode="single"
          disallowEmptySelection
          selectedKeys={new Set([issueFilter])}
          onSelectionChange={(keys) => {
            const first = [...keys][0];
            if (first) setIssueFilter(String(first) as "all" | "open" | "resolved" | "ignored");
          }}
        >
          {(["all", "open", "resolved", "ignored"] as const).map((st) => (
            <ToggleButton key={st} id={st}>
              {st === "all" ? "全部" : issueStatusLabel(st)}
            </ToggleButton>
          ))}
        </ToggleButtonGroup>
      </Card.Header>
      <Card.Content className="flex min-h-0 flex-1 flex-col p-0">
        <ScrollShadow className="flex flex-1 flex-col gap-1 overflow-y-auto p-2.5">
        {issues.map((issue) => {
          const active = issue.id === selectedIssueId;
          const isChecked = checkedIssueIds.has(issue.id);
          return (
            <div key={issue.id} className="flex items-start gap-2">
              <div className="pt-2.5 pl-1">
                <Checkbox
                  aria-label={`选择错误 ${issue.name}`}
                  isSelected={isChecked}
                  onChange={(checked) => toggleIssueChecked(issue.id, checked)}
                >
                  <Checkbox.Content>
                    <Checkbox.Control>
                      <Checkbox.Indicator />
                    </Checkbox.Control>
                  </Checkbox.Content>
                </Checkbox>
              </div>
              <Button
                fullWidth
                variant={active ? "secondary" : "ghost"}
                onPress={() => setSelectedIssueId(issue.id)}
                className="h-auto min-w-0 flex-1 flex-col items-stretch gap-1 px-3 py-2.5 text-left text-xs"
              >
                <div className="flex items-center justify-between gap-2">
                  <span className="truncate font-mono font-semibold text-foreground">{issue.name}</span>
                  <Chip color={issueStatusColor(issue.status)} variant="soft" size="sm">
                    <Chip.Label>{issueStatusLabel(issue.status)}</Chip.Label>
                  </Chip>
                </div>
                <span className="line-clamp-2 text-[11px] font-normal text-muted">{issue.message}</span>
                <div className="flex items-center justify-between text-[11px] font-normal text-muted tabular-nums">
                  <span className="truncate">{issue.last_url_path}</span>
                  <span>{issue.occurrences} 次</span>
                </div>
              </Button>
            </div>
          );
        })}
        {issues.length === 0 && (
          <EmptyState className="flex flex-col items-center gap-2 px-4 py-12 text-center text-xs text-muted">
            <span className="font-medium text-foreground">暂无前端错误记录</span>
            <span>站点引入 script.js 后会自动捕获未处理异常与 Promise 拒绝，并按堆栈指纹聚合。</span>
            <Button size="sm" variant="secondary" className="mt-1" onPress={() => setGuideOpen(true)}>
              <CodeIcon className="h-3.5 w-3.5" />
              <span>查看接入代码</span>
            </Button>
          </EmptyState>
        )}
        </ScrollShadow>
      </Card.Content>
    </Card>
  );

  const errorDetailCard = (
    <Card className="flex h-full flex-col">
      {selectedIssue ? (
        <>
          <Card.Header className="flex flex-row flex-wrap items-start justify-between gap-3">
            <div className="min-w-0">
              <Card.Title className="font-mono text-sm">{selectedIssue.name}</Card.Title>
              <Card.Description>{selectedIssue.message}</Card.Description>
            </div>
            <div className="flex items-center gap-1.5">
              {selectedIssue.status !== "resolved" && (
                <Button
                  size="sm"
                  variant="primary"
                  isDisabled={busy}
                  onPress={() => void handleUpdateIssueStatus(selectedIssue.id, "resolved")}
                >
                  标记解决
                </Button>
              )}
              {selectedIssue.status !== "ignored" && (
                <Button
                  size="sm"
                  variant="secondary"
                  isDisabled={busy}
                  onPress={() => void handleUpdateIssueStatus(selectedIssue.id, "ignored")}
                >
                  忽略
                </Button>
              )}
              {selectedIssue.status !== "open" && (
                <Button
                  size="sm"
                  variant="secondary"
                  isDisabled={busy}
                  onPress={() => void handleUpdateIssueStatus(selectedIssue.id, "open")}
                >
                  重新打开
                </Button>
              )}
            </div>
          </Card.Header>

          <Card.Content className="flex min-h-0 flex-1 flex-col p-0">
            <ScrollShadow className="flex flex-1 flex-col gap-4 overflow-y-auto p-4">
            <KPIGroup aria-label="错误影响指标">
              <KPI>
                <KPI.Header>
                  <KPI.Title>发生次数</KPI.Title>
                </KPI.Header>
                <KPI.Content>
                  <KPI.Value value={selectedIssue.occurrences} className="tabular-nums">
                    {() => formatExactNumber(selectedIssue.occurrences)}
                  </KPI.Value>
                </KPI.Content>
              </KPI>
              <KPIGroup.Separator />
              <KPI>
                <KPI.Header>
                  <KPI.Title>影响会话</KPI.Title>
                </KPI.Header>
                <KPI.Content>
                  <KPI.Value value={selectedIssue.affected_sessions} className="tabular-nums">
                    {() => formatExactNumber(selectedIssue.affected_sessions)}
                  </KPI.Value>
                </KPI.Content>
              </KPI>
              <KPIGroup.Separator />
              <KPI>
                <KPI.Header>
                  <KPI.Title>最近版本</KPI.Title>
                </KPI.Header>
                <KPI.Content>
                  <KPI.Value value={0}>
                    {() => (
                      <span className="block truncate font-mono text-sm font-semibold leading-snug">
                        {selectedIssue.last_release || "—"}
                      </span>
                    )}
                  </KPI.Value>
                </KPI.Content>
              </KPI>
            </KPIGroup>

            <CodeBlock className="my-0">
              <CodeBlock.Header>
                <span className="text-xs font-medium text-muted">归一化堆栈</span>
                <CodeBlock.CopyButton
                  code={selectedIssue.normalized_stack || "(无堆栈信息)"}
                  aria-label="复制归一化堆栈"
                />
              </CodeBlock.Header>
              <CodeBlock.Code
                code={selectedIssue.normalized_stack || "(无堆栈信息)"}
                language={selectedIssue.normalized_stack ? "javascript" : "plaintext"}
              />
            </CodeBlock>

            <div>
              <div className="mb-2 text-xs font-medium text-muted">近期上报样本（{issueEvents.length}）</div>
              <Surface variant="default" className="rounded-xl p-4 ring-1 ring-border/70">
                {issueEvents.length > 0 ? (
                  <Timeline size="sm" density="compact" aria-label="错误上报时间线">
                    {issueEvents.slice(0, 6).map((ev, idx) => (
                      <Timeline.Item key={ev.id} status={idx === 0 ? "danger" : "muted"}>
                        <Timeline.Marker>
                          <span className="h-1.5 w-1.5 rounded-full bg-current" />
                        </Timeline.Marker>
                        <Timeline.Content>
                          <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                            <span className="truncate font-mono text-foreground">{ev.url_path}</span>
                            <span className="text-muted tabular-nums">
                              {[ev.browser, ev.os, ev.release].filter(Boolean).join(" · ")} ·{" "}
                              {formatDateTime(ev.occurred_at)}
                            </span>
                          </div>
                        </Timeline.Content>
                      </Timeline.Item>
                    ))}
                  </Timeline>
                ) : (
                  <EmptyState className="py-6 text-center text-xs text-muted">暂无近期错误上报明细</EmptyState>
                )}
              </Surface>
            </div>
            </ScrollShadow>
          </Card.Content>
        </>
      ) : (
        <Card.Content>
          <EmptyState className="flex min-h-[260px] items-center justify-center text-xs text-muted">
            选择左侧错误问题查看堆栈与影响范围
          </EmptyState>
        </Card.Content>
      )}
    </Card>
  );

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-foreground">体验分析</h1>
          <p className="mt-0.5 text-xs text-muted">
            {websiteName} · 经 script.js 真实采集前端异常堆栈与 Core Web Vitals 性能分位
          </p>
        </div>
        <div className="flex items-center gap-2">
          <Button size="sm" variant="secondary" onPress={() => setGuideOpen(true)}>
            <CodeIcon className="h-3.5 w-3.5" />
            <span>接入说明</span>
          </Button>
          <Button size="sm" variant="secondary" isDisabled={refreshing} onPress={() => void handleRefresh()}>
            <RefreshIcon className={`h-3.5 w-3.5 ${refreshing ? "animate-spin" : ""}`} />
            <span>刷新</span>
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

      <Tabs
        selectedKey={activeTab}
        onSelectionChange={(k) => setActiveTab(String(k) as "errors" | "vitals")}
        className="w-full"
      >
        <Tabs.ListContainer>
          <Tabs.List aria-label="体验分析子视图">
            <Tabs.Tab id="errors">
              {errorsLoaded ? `错误监控（${issues.length}）` : "错误监控"}
              <Tabs.Indicator />
            </Tabs.Tab>
            <Tabs.Tab id="vitals">
              {vitalsReport ? `性能指标（${vitalsReport.total_samples}）` : "性能指标"}
              <Tabs.Indicator />
            </Tabs.Tab>
          </Tabs.List>
        </Tabs.ListContainer>

        {/* 1. 错误监控 */}
        <Tabs.Panel id="errors" className="pt-5">
          {isDesktop ? (
            <div className="h-[600px]">
              <Resizable autoSaveId="umami-experience-errors-split" orientation="horizontal">
                <Resizable.Panel id="error-list" defaultSize={34} minSize={24} maxSize={50} className="pr-2.5">
                  {errorListCard}
                </Resizable.Panel>
                <Resizable.Handle type="drag" aria-label="拖拽调整错误列表与堆栈详情宽度" />
                <Resizable.Panel id="error-detail" defaultSize={66} minSize={50} className="pl-2.5">
                  {errorDetailCard}
                </Resizable.Panel>
              </Resizable>
            </div>
          ) : (
            <div className="flex flex-col gap-5">
              {errorListCard}
              {errorDetailCard}
            </div>
          )}
        </Tabs.Panel>

        {/* 4. 性能指标 */}
        <Tabs.Panel id="vitals" className="pt-5">
          <div className="flex flex-col gap-5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <SearchField
                aria-label="按页面路径筛选"
                variant="secondary"
                value={vitalsPathFilter}
                onChange={setVitalsPathFilter}
                className="w-64"
              >
                <SearchField.Group>
                  <SearchField.SearchIcon />
                  <SearchField.Input placeholder="按路径筛选，如 /pricing" />
                  <SearchField.ClearButton />
                </SearchField.Group>
              </SearchField>
              <div className="flex items-center gap-2">
                {demoMode && (
                  <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => void handleSeedVitals()}>
                    {busy && <Spinner size="sm" color="current" />}
                    <span>载入样本</span>
                  </Button>
                )}
              </div>
            </div>

            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-5">
              {(vitalsReport?.metrics ?? []).map((m) => {
                const gaugeColor = ratingStrokeColor(m.p75_rating);
                const gaugeData = [{ name: m.metric_name, value: Math.max(0, Math.min(100, m.good_rate)), fill: gaugeColor }];
                return (
                  <Card key={m.metric_name} className="tabular-nums">
                    <Card.Content className="flex flex-col gap-2 py-4">
                      <div className="flex items-center justify-between">
                        <span className="text-xs font-semibold text-muted">{m.metric_name}</span>
                        <Chip color={ratingChipColor(m.p75_rating)} variant="soft" size="sm">
                          <Chip.Label>{ratingLabel(m.p75_rating)}</Chip.Label>
                        </Chip>
                      </div>

                      <div className="relative mx-auto h-[96px] w-[96px]">
                        <RadialChart
                          aria-label={`${m.metric_name} 达标率`}
                          data={gaugeData}
                          height={96}
                          innerRadius="68%"
                          outerRadius="96%"
                          barSize={8}
                          startAngle={90}
                          endAngle={-270}
                        >
                          <RadialChart.AngleAxis type="number" domain={[0, 100]} angleAxisId={0} tick={false} />
                          <RadialChart.Bar background dataKey="value" cornerRadius={6} isAnimationActive={false} />
                        </RadialChart>
                        <div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center">
                          <span className="text-sm font-bold text-foreground">{formatPercent(m.good_rate, 0)}</span>
                          <span className="text-[10px] text-muted">达标率</span>
                        </div>
                      </div>

                      <div className="text-center text-xl font-bold tracking-tight text-foreground">
                        {formatVitalValue(m.metric_name, m.p75)}
                        <span className="ml-1 text-[11px] font-normal text-muted">P75</span>
                      </div>
                      <div className="flex flex-col gap-0.5 text-[11px] text-muted">
                        <div className="flex items-center justify-between gap-2">
                          <span>P50</span>
                          <span className="whitespace-nowrap text-foreground">
                            {formatVitalValue(m.metric_name, m.p50)}
                          </span>
                        </div>
                        <div className="flex items-center justify-between gap-2">
                          <span>P95</span>
                          <span className="whitespace-nowrap text-foreground">
                            {formatVitalValue(m.metric_name, m.p95)}
                          </span>
                        </div>
                      </div>
                      <div className="border-t border-border/60 pt-1.5 text-center text-[11px] text-muted">
                        {formatExactNumber(m.samples)} 样本
                      </div>
                    </Card.Content>
                  </Card>
                );
              })}
              {(vitalsReport?.metrics.length ?? 0) === 0 && (
                <Card className="col-span-full">
                  <Card.Content>
                    <EmptyState className="flex flex-col items-center gap-2 py-12 text-center text-xs text-muted">
                      <span className="font-medium text-foreground">暂无 Core Web Vitals 性能样本</span>
                      <span>
                        站点嵌入 script.js 后，访客浏览并切出或关闭页面时会自动上报真实 LCP、INP、CLS、FCP 与 TTFB。
                      </span>
                      <Button size="sm" variant="secondary" className="mt-1" onPress={() => setGuideOpen(true)}>
                        <CodeIcon className="h-3.5 w-3.5" />
                        <span>查看接入代码</span>
                      </Button>
                    </EmptyState>
                  </Card.Content>
                </Card>
              )}
            </div>

            {vitalsReport && vitalsReport.paths.length > 0 && (
              <Table>
                <Table.ScrollContainer>
                  <Table.Content aria-label="按页面性能分位（P75）" className="text-xs tabular-nums">
                    <Table.Header>
                      <Table.Column isRowHeader>页面路径</Table.Column>
                      <Table.Column className="text-right">样本数</Table.Column>
                      <Table.Column className="text-right">LCP</Table.Column>
                      <Table.Column className="text-right">INP</Table.Column>
                      <Table.Column className="text-right">CLS</Table.Column>
                      <Table.Column className="text-right">FCP</Table.Column>
                      <Table.Column className="text-right">TTFB</Table.Column>
                    </Table.Header>
                    <Table.Body>
                      {vitalsReport.paths.map((row) => (
                        <Table.Row key={row.url_path} id={row.url_path}>
                          <Table.Cell className="font-mono text-foreground">{row.url_path}</Table.Cell>
                          <Table.Cell className="text-right text-muted">{formatExactNumber(row.samples)}</Table.Cell>
                          <Table.Cell className="text-right text-foreground">
                            {formatVitalValue("LCP", row.lcp_p75)}
                          </Table.Cell>
                          <Table.Cell className="text-right text-foreground">
                            {formatVitalValue("INP", row.inp_p75)}
                          </Table.Cell>
                          <Table.Cell className="text-right text-foreground">
                            {formatVitalValue("CLS", row.cls_p75)}
                          </Table.Cell>
                          <Table.Cell className="text-right text-foreground">
                            {formatVitalValue("FCP", row.fcp_p75)}
                          </Table.Cell>
                          <Table.Cell className="text-right text-foreground">
                            {formatVitalValue("TTFB", row.ttfb_p75)}
                          </Table.Cell>
                        </Table.Row>
                      ))}
                    </Table.Body>
                  </Table.Content>
                </Table.ScrollContainer>
              </Table>
            )}
          </div>
        </Tabs.Panel>
      </Tabs>
      <ActionBar isOpen={checkedIssueIds.size > 0} aria-label="错误问题批量操作栏">
        <ActionBar.Prefix>
          <Chip size="sm" variant="soft" color="accent">
            <Chip.Label className="tabular-nums">已选 {checkedIssueIds.size} 项</Chip.Label>
          </Chip>
        </ActionBar.Prefix>
        <ActionBar.Content>
          <Button
            size="sm"
            variant="primary"
            isDisabled={busy}
            onPress={() => void handleBatchIssueStatus("resolved")}
          >
            批量标记解决
          </Button>
          <Button
            size="sm"
            variant="secondary"
            isDisabled={busy}
            onPress={() => void handleBatchIssueStatus("ignored")}
          >
            批量忽略
          </Button>
          <Button
            size="sm"
            variant="secondary"
            isDisabled={busy}
            onPress={() => void handleBatchIssueStatus("open")}
          >
            批量重新打开
          </Button>
        </ActionBar.Content>
        <ActionBar.Suffix>
          <Button size="sm" variant="ghost" isDisabled={busy} onPress={() => setCheckedIssueIds(new Set())}>
            取消选择
          </Button>
        </ActionBar.Suffix>
      </ActionBar>

      <Modal.Backdrop isOpen={guideOpen} onOpenChange={setGuideOpen}>
        <Modal.Container size="lg">
          <Modal.Dialog>
            <Modal.CloseTrigger />
            <Modal.Header>
              <Modal.Heading>体验分析真实采集接入说明</Modal.Heading>
              <p className="mt-1 text-xs text-muted">
                同一份轻量脚本 <code className="font-mono">script.js</code> 默认启用页面访问、前端错误监控与 Core Web
                Vitals 采集，已接入站点无需额外安装 SDK。
              </p>
            </Modal.Header>
            <Modal.Body className="flex flex-col gap-4">
              <CodeBlock className="my-0">
                <CodeBlock.Header>
                  <span className="text-xs font-medium text-muted">嵌入 &lt;head&gt;（自动采集错误与性能）</span>
                  <CodeBlock.CopyButton code={trackingSnippet} aria-label="复制体验分析采集脚本" />
                </CodeBlock.Header>
                <CodeBlock.Code code={trackingSnippet} language="html" />
              </CodeBlock>
              <CodeBlock className="my-0">
                <CodeBlock.Header>
                  <span className="text-xs font-medium text-muted">可选：手动上报业务捕获异常</span>
                  <CodeBlock.CopyButton code={manualErrorSnippet} aria-label="复制手动错误上报代码" />
                </CodeBlock.Header>
                <CodeBlock.Code code={manualErrorSnippet} language="javascript" />
              </CodeBlock>
              <Surface variant="secondary" className="rounded-xl px-4 py-3 text-xs text-muted">
                <p className="font-medium text-foreground">可选脚本属性</p>
                <ul className="mt-1.5 list-disc space-y-1 pl-4">
                  <li>
                    <code className="font-mono text-foreground">data-release</code>：关联发布版本号（如{" "}
                    <code className="font-mono">web@1.0.0</code>），用于错误回归追踪。
                  </li>
                  <li>
                    <code className="font-mono text-foreground">data-track-errors="false"</code>：按需关闭自动前端异常上报。
                  </li>
                  <li>
                    <code className="font-mono text-foreground">data-track-vitals="false"</code>：按需关闭 Core Web Vitals
                    性能上报。
                  </li>
                </ul>
              </Surface>
            </Modal.Body>
            <Modal.Footer>
              <Button size="sm" variant="primary" onPress={() => setGuideOpen(false)}>
                完成
              </Button>
            </Modal.Footer>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </div>
  );
}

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
  ListBox,
  SearchField,
  Select,
  Spinner,
  Surface,
  Table,
  Tabs,
  ToggleButton,
  ToggleButtonGroup,
  toast,
} from "@heroui/react";
import { useCallback, useEffect, useRef, useState } from "react";
import rrwebPlayer from "rrweb-player";
import rrwebPlayerCss from "rrweb-player/dist/style.css?inline";

import {
  type ErrorEventItem,
  type ErrorIssueItem,
  fetchHeatmapData,
  fetchHeatmapSnapshotHtml,
  fetchReplayChunkEvents,
  fetchVitalsReport,
  type HeatmapQueryResponse,
  listErrorEvents,
  listErrorIssues,
  listReplayChunks,
  listReplaySessions,
  postErrorReport,
  postRecordPayload,
  postVitalsReport,
  type ReplaySessionItem,
  updateErrorIssueStatus,
  type VitalsReportResponse,
} from "../../../shared/apiClient";
import {
  formatBytes,
  formatDateTime,
  formatExactNumber,
  formatPercent,
  formatVitalValue,
} from "../../../shared/dateRange";
import { HEATMAP_SCENARIOS, sanitizeHeatmapHtml } from "./heatmapEngine";
import {
  buildSyntheticReplayWithXSS,
  type RrwebEventLike,
  sanitizeReplayEvents,
  type SanitizeStats,
} from "./replaySanitizer";

export interface ExperienceWorkbenchProps {
  token: string;
  websiteId: string;
  websiteName: string;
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

export function ExperienceWorkbench({ token, websiteId, websiteName }: ExperienceWorkbenchProps) {
  const [activeTab, setActiveTab] = useState<"replay" | "heatmap" | "errors" | "vitals">("replay");
  const [isDesktop, setIsDesktop] = useState<boolean>(() =>
    typeof window !== "undefined" ? window.matchMedia("(min-width: 1024px)").matches : true,
  );
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const [sessions, setSessions] = useState<ReplaySessionItem[]>([]);
  const [selectedSessionId, setSelectedSessionId] = useState<string>("");
  const [sanitizedEvents, setSanitizedEvents] = useState<RrwebEventLike[]>([]);
  const [sanitizeStats, setSanitizeStats] = useState<SanitizeStats | null>(null);
  const [chunkCountLoaded, setChunkCountLoaded] = useState<number>(0);
  const playerHostRef = useRef<HTMLDivElement | null>(null);

  const [heatmapURL, setHeatmapURL] = useState<string>("/pricing");
  const [heatmapData, setHeatmapData] = useState<HeatmapQueryResponse | null>(null);
  const [cleanSnapshotHtml, setCleanSnapshotHtml] = useState<string>("");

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
    setHeatmapData(null);
    setCleanSnapshotHtml("");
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

  const loadReplays = useCallback(async () => {
    if (!websiteId) return;
    try {
      const res = await listReplaySessions(token, websiteId);
      setSessions(res.items);
      setSelectedSessionId((prev) => {
        if (prev && res.items.some((s) => s.session_id === prev)) return prev;
        return res.items[0]?.session_id ?? "";
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载录屏列表失败");
    }
  }, [token, websiteId]);

  const loadReplayPlayback = useCallback(
    async (sessionId: string) => {
      if (!websiteId || !sessionId) {
        setSanitizedEvents([]);
        setSanitizeStats(null);
        setChunkCountLoaded(0);
        return;
      }
      try {
        const chunksRes = await listReplayChunks(token, websiteId, sessionId);
        const allRaw: RrwebEventLike[] = [];
        for (const ch of chunksRes.items) {
          const evs = await fetchReplayChunkEvents<RrwebEventLike>(token, websiteId, sessionId, ch.id);
          allRaw.push(...evs);
        }
        const cleaned = sanitizeReplayEvents(allRaw);
        setSanitizedEvents(cleaned.events);
        setSanitizeStats(cleaned.stats);
        setChunkCountLoaded(chunksRes.items.length);
      } catch (err) {
        setError(err instanceof Error ? err.message : "加载录屏回放失败");
      }
    },
    [token, websiteId],
  );

  const loadHeatmap = useCallback(
    async (targetPath?: string) => {
      if (!websiteId) return;
      try {
        const res = await fetchHeatmapData(token, websiteId, targetPath ?? heatmapURL);
        setHeatmapData(res);
        if (res.url_path && res.url_path !== heatmapURL) {
          setHeatmapURL(res.url_path);
        }
        if (res.snapshot) {
          const rawHtml = await fetchHeatmapSnapshotHtml(token, websiteId, res.url_path);
          const cleaned = sanitizeHeatmapHtml(rawHtml);
          setCleanSnapshotHtml(cleaned.html);
        } else {
          setCleanSnapshotHtml("");
        }
      } catch (err) {
        setError(err instanceof Error ? err.message : "加载热图数据失败");
      }
    },
    [token, websiteId, heatmapURL],
  );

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

  // 按当前激活子视图按需懒加载，避免首次打开体验分析即同时拉取录屏分片、热图快照、错误堆栈与性能指标。
  useEffect(() => {
    if (activeTab === "replay") {
      void loadReplays();
    }
  }, [activeTab, loadReplays]);

  useEffect(() => {
    if (activeTab === "replay" && selectedSessionId) {
      void loadReplayPlayback(selectedSessionId);
    }
  }, [activeTab, selectedSessionId, loadReplayPlayback]);

  useEffect(() => {
    if (activeTab === "heatmap") {
      void loadHeatmap();
    }
  }, [activeTab, loadHeatmap]);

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

  // Shadow DOM 隔离挂载 rrweb-player 并严格卸载内部 iframe 防止内存泄漏。
  useEffect(() => {
    const host = playerHostRef.current;
    if (!host || sanitizedEvents.length < 2) return;

    const shadow = host.shadowRoot ?? host.attachShadow({ mode: "open" });
    shadow.innerHTML = "";

    const styleEl = document.createElement("style");
    styleEl.textContent = `${rrwebPlayerCss}
.rr-player { margin: 0 auto; border-radius: 10px; overflow: hidden; background: var(--umami-rr-bg, #ffffff) !important; border: 1px solid var(--umami-rr-border, #e2e8f0); box-shadow: none !important; }
.rr-player .rr-controller { background: var(--umami-rr-bg, #ffffff) !important; color: var(--umami-rr-fg, #0f172a) !important; border-top: 1px solid var(--umami-rr-border, #e2e8f0); }
.rr-player .rr-timeline__time { color: var(--umami-rr-muted, #475569) !important; }
.rr-player .rr-progress { background: var(--umami-rr-track, #e2e8f0) !important; border-top-color: var(--umami-rr-bg, #ffffff) !important; border-bottom-color: var(--umami-rr-bg, #ffffff) !important; }
.rr-player .rr-progress__step { background: color-mix(in oklch, var(--accent, #2563eb) 38%, transparent) !important; }
.rr-player .rr-progress__handler { background: var(--accent, #2563eb) !important; }
.rr-player .rr-controller__btns button { color: var(--umami-rr-fg, #0f172a) !important; }
.rr-player .rr-controller__btns button:hover { background: var(--umami-rr-track, #e2e8f0) !important; }
.rr-player .rr-controller__btns button.active { background: var(--accent, #2563eb) !important; color: #ffffff !important; }
.rr-player .rr-controller__btns svg { fill: currentColor; }
.rr-player .switch .label { color: var(--umami-rr-muted, #475569) !important; }`;
    shadow.appendChild(styleEl);

    const target = document.createElement("div");
    shadow.appendChild(target);

    const player = new rrwebPlayer({
      target,
      props: {
        events: sanitizedEvents as never,
        width: 640,
        height: 360,
        autoPlay: false,
        showController: true,
        UNSAFE_replayCanvas: false,
      },
    });

    return () => {
      try {
        player.pause();
        const replayer = player.getReplayer();
        if (replayer && typeof replayer.destroy === "function") {
          replayer.destroy();
        }
      } catch {
        // 清理期不阻断强制卸载。
      }
      shadow.querySelectorAll("iframe").forEach((frame) => {
        frame.src = "about:blank";
        frame.remove();
      });
      shadow.innerHTML = "";
    };
  }, [sanitizedEvents]);

  const handleSeedReplay = async () => {
    if (!websiteId) return;
    setBusy(true);
    setError(null);
    try {
      const stream = buildSyntheticReplayWithXSS();
      const res = await postRecordPayload({
        website: websiteId,
        kind: "replay",
        chunk_index: 0,
        url: "/pricing",
        started_at: stream[0].timestamp,
        ended_at: stream[stream.length - 1].timestamp,
        events: stream,
      });
      window.setTimeout(() => {
        toast.success("演示录屏样本已生成");
        void loadReplays().then(() => {
          if (res.session_id) setSelectedSessionId(res.session_id);
        });
        setBusy(false);
      }, 900);
    } catch (err) {
      setError(err instanceof Error ? err.message : "生成演示录屏失败");
      setBusy(false);
    }
  };

  const handleSeedHeatmap = async () => {
    if (!websiteId) return;
    setBusy(true);
    setError(null);
    try {
      const landing = HEATMAP_SCENARIOS[0];
      await postRecordPayload({
        website: websiteId,
        kind: "snapshot",
        snapshot: {
          url: "/pricing",
          pageW: landing.pageW,
          pageH: landing.pageH,
          viewportW: 1280,
          viewportH: 720,
          html: landing.rawHtml,
        },
      });
      await postRecordPayload({
        website: websiteId,
        kind: "heatmap",
        events: [
          {
            ts: Date.now(),
            url: "/pricing",
            pageW: landing.pageW,
            pageH: landing.pageH,
            viewportW: 1280,
            viewportH: 720,
            rx: 0.16,
            ry: 0.18,
            selector: "#primary-cta",
            elRelX: 0.5,
            elRelY: 0.5,
          },
          {
            ts: Date.now() + 20,
            url: "/pricing",
            pageW: landing.pageW,
            pageH: landing.pageH,
            viewportW: 1280,
            viewportH: 720,
            rx: 0.16,
            ry: 0.18,
            selector: "#primary-cta",
            elRelX: 0.52,
            elRelY: 0.48,
          },
          {
            ts: Date.now() + 40,
            url: "/pricing",
            pageW: landing.pageW,
            pageH: landing.pageH,
            viewportW: 1280,
            viewportH: 720,
            rx: 0.5,
            ry: 0.37,
            selector: ".grid>div:nth-of-type(2)",
            elRelX: 0.5,
            elRelY: 0.45,
          },
        ],
      });
      window.setTimeout(() => {
        toast.success("演示热图快照与点击数据已生成");
        void loadHeatmap("/pricing");
        setBusy(false);
      }, 900);
    } catch (err) {
      setError(err instanceof Error ? err.message : "生成演示热图失败");
      setBusy(false);
    }
  };

  const handleSeedErrors = async () => {
    if (!websiteId) return;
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
    if (!websiteId) return;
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

  const replayListCard = (
    <Card className="flex h-full flex-col overflow-hidden p-0">
      <Card.Header className="flex flex-row items-center justify-between border-b border-border/70 px-4 py-3">
        <Card.Title className="text-sm">录屏会话</Card.Title>
        <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => void handleSeedReplay()}>
          {busy && <Spinner size="sm" color="current" />}
          <span>载入样本</span>
        </Button>
      </Card.Header>
      <Card.Content className="flex flex-1 flex-col gap-1 overflow-y-auto p-2.5">
        {sessions.map((s) => {
          const active = s.session_id === selectedSessionId;
          return (
            <Button
              key={s.session_id}
              fullWidth
              variant={active ? "secondary" : "ghost"}
              onPress={() => setSelectedSessionId(s.session_id)}
              className="h-auto flex-col items-stretch gap-1 px-3 py-2.5 text-left text-xs"
            >
              <div className="flex items-center justify-between gap-2">
                <span className="truncate font-medium text-foreground">{s.entry_url}</span>
                <span className="shrink-0 text-[11px] text-muted tabular-nums">{s.chunk_count} 分片</span>
              </div>
              <span className="font-mono text-[11px] text-muted tabular-nums">
                {s.session_id.slice(0, 8)} · {formatExactNumber(s.event_count)} 事件 · {formatBytes(s.total_bytes)}
              </span>
            </Button>
          );
        })}
        {sessions.length === 0 && (
          <EmptyState className="py-12 text-center text-xs text-muted">暂无录屏会话</EmptyState>
        )}
      </Card.Content>
    </Card>
  );

  const replayPlayerCard = (
    <Card className="flex h-full flex-col">
      <Card.Header>
        <Card.Title className="text-sm">会话回放播放器</Card.Title>
        <Card.Description>
          已启用隔离沙箱渲染与脚本净化保护{sanitizeStats ? ` · ${chunkCountLoaded} 个分片已加载` : ""}
        </Card.Description>
      </Card.Header>
      <Card.Content className="flex-1 overflow-y-auto">
        {sanitizedEvents.length >= 2 ? (
          <Surface
            variant="secondary"
            className="flex min-h-[390px] w-full items-center justify-center overflow-x-auto rounded-xl p-3"
          >
            <div ref={playerHostRef} className="w-full" />
          </Surface>
        ) : (
          <EmptyState className="flex min-h-[300px] items-center justify-center rounded-xl border border-dashed border-border text-xs text-muted">
            选择左侧录屏会话以启动回放
          </EmptyState>
        )}
      </Card.Content>
    </Card>
  );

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
          <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => void handleSeedErrors()}>
            {busy && <Spinner size="sm" color="current" />}
            <span>载入样本</span>
          </Button>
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
      <Card.Content className="flex flex-1 flex-col gap-1 overflow-y-auto p-2.5">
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
          <EmptyState className="py-12 text-center text-xs text-muted">暂无错误记录</EmptyState>
        )}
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

          <Card.Content className="flex flex-1 flex-col gap-4 overflow-y-auto">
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
      <div>
        <h1 className="text-xl font-semibold tracking-tight text-foreground">体验分析</h1>
        <p className="mt-0.5 text-xs text-muted">{websiteName} · 会话录屏回放、点击热图、前端错误与 Core Web Vitals</p>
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
        onSelectionChange={(k) => setActiveTab(String(k) as "replay" | "heatmap" | "errors" | "vitals")}
        className="w-full"
      >
        <Tabs.ListContainer>
          <Tabs.List aria-label="体验分析子视图">
            <Tabs.Tab id="replay">
              会话录屏（{sessions.length}）
              <Tabs.Indicator />
            </Tabs.Tab>
            <Tabs.Tab id="heatmap">
              {heatmapData ? `点击热图（${heatmapData.total_clicks}）` : "点击热图"}
              <Tabs.Indicator />
            </Tabs.Tab>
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

        {/* 1. 会话录屏 */}
        <Tabs.Panel id="replay" className="pt-5">
          {isDesktop ? (
            <div className="h-[540px]">
              <Resizable autoSaveId="umami-experience-replay-split" orientation="horizontal">
                <Resizable.Panel id="replay-list" defaultSize={32} minSize={22} maxSize={48} className="pr-2.5">
                  {replayListCard}
                </Resizable.Panel>
                <Resizable.Handle type="drag" aria-label="拖拽调整录屏列表与播放器宽度" />
                <Resizable.Panel id="replay-player" defaultSize={68} minSize={52} className="pl-2.5">
                  {replayPlayerCard}
                </Resizable.Panel>
              </Resizable>
            </div>
          ) : (
            <div className="flex flex-col gap-5">
              {replayListCard}
              {replayPlayerCard}
            </div>
          )}
        </Tabs.Panel>

        {/* 2. 点击热图 */}
        <Tabs.Panel id="heatmap" className="pt-5">
          <Card>
            <Card.Header className="flex flex-row flex-wrap items-center justify-between gap-3">
              <div className="flex flex-wrap items-center gap-3">
                <Card.Title className="text-sm">页面点击热图</Card.Title>
                {heatmapData && heatmapData.available_urls.length > 0 && (
                  <Select
                    aria-label="选择热图页面路径"
                    variant="secondary"
                    value={heatmapData.url_path}
                    onChange={(k) => k != null && void loadHeatmap(String(k))}
                    className="w-48"
                  >
                    <Select.Trigger>
                      <Select.Value />
                      <Select.Indicator />
                    </Select.Trigger>
                    <Select.Popover>
                      <ListBox>
                        {heatmapData.available_urls.map((u) => (
                          <ListBox.Item key={u} id={u} textValue={u}>
                            {u}
                            <ListBox.ItemIndicator />
                          </ListBox.Item>
                        ))}
                      </ListBox>
                    </Select.Popover>
                  </Select>
                )}
              </div>
              <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => void handleSeedHeatmap()}>
                {busy && <Spinner size="sm" color="current" />}
                <span>载入样本</span>
              </Button>
            </Card.Header>

            <Card.Content>
              {cleanSnapshotHtml ? (
                <Surface
                  variant="secondary"
                  className="relative mx-auto w-full max-w-[820px] overflow-hidden rounded-xl ring-1 ring-border/70"
                >
                  <div className="relative h-[440px] w-full">
                    <iframe
                      title="热图沙箱画布"
                      sandbox=""
                      srcDoc={cleanSnapshotHtml}
                      className="h-full w-full border-0 bg-white"
                    />
                    <div className="pointer-events-none absolute inset-0">
                      {heatmapData?.points.map((pt, idx) => (
                        <div
                          key={`${pt.rx}-${pt.ry}-${idx}`}
                          title={`${pt.selector || "页面坐标"} · ${pt.clicks} 次点击`}
                          style={{ left: `${pt.rx * 100}%`, top: `${pt.ry * 100}%` }}
                          className="absolute -translate-x-1/2 -translate-y-1/2"
                        >
                          <div className="flex h-10 w-10 items-center justify-center rounded-full bg-red-500/60 font-mono text-[11px] font-bold text-white shadow-[0_0_22px_rgba(239,68,68,0.8)] ring-2 ring-red-400/70">
                            {pt.clicks}
                          </div>
                        </div>
                      ))}
                    </div>
                  </div>
                </Surface>
              ) : (
                <EmptyState className="flex min-h-[260px] items-center justify-center rounded-xl border border-dashed border-border text-xs text-muted">
                  当前页面暂无热图快照数据
                </EmptyState>
              )}
            </Card.Content>
          </Card>
        </Tabs.Panel>

        {/* 3. 错误监控 */}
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
              <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => void handleSeedVitals()}>
                {busy && <Spinner size="sm" color="current" />}
                <span>载入样本</span>
              </Button>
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
                    <EmptyState className="py-12 text-center text-xs text-muted">
                      暂无 Core Web Vitals 性能指标样本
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
    </div>
  );
}

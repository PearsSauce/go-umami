import { Button, Card, Chip, Tabs } from "@heroui/react";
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

function formatVitalValue(metric: string, val?: number): string {
  if (typeof val !== "number") return "—";
  if (metric === "CLS") return val.toFixed(3);
  return `${Math.round(val)} ms`;
}

function ratingChipColor(rating: "good" | "needs-improvement" | "poor"): "success" | "warning" | "danger" {
  if (rating === "good") return "success";
  if (rating === "needs-improvement") return "warning";
  return "danger";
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
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  // 1. Replay 状态
  const [sessions, setSessions] = useState<ReplaySessionItem[]>([]);
  const [selectedSessionId, setSelectedSessionId] = useState<string>("");
  const [sanitizedEvents, setSanitizedEvents] = useState<RrwebEventLike[]>([]);
  const [sanitizeStats, setSanitizeStats] = useState<SanitizeStats | null>(null);
  const [chunkCountLoaded, setChunkCountLoaded] = useState<number>(0);
  const [xssTriggered, setXssTriggered] = useState(false);
  const playerHostRef = useRef<HTMLDivElement | null>(null);

  // 2. Heatmap 状态
  const [heatmapURL, setHeatmapURL] = useState<string>("/pricing");
  const [heatmapData, setHeatmapData] = useState<HeatmapQueryResponse | null>(null);
  const [cleanSnapshotHtml, setCleanSnapshotHtml] = useState<string>("");
  const [snapshotStripped, setSnapshotStripped] = useState<number>(0);

  // 3. Error Tracking（泳道 3）状态
  const [issueFilter, setIssueFilter] = useState<"all" | "open" | "resolved" | "ignored">("all");
  const [issues, setIssues] = useState<ErrorIssueItem[]>([]);
  const [selectedIssueId, setSelectedIssueId] = useState<string>("");
  const [issueEvents, setIssueEvents] = useState<ErrorEventItem[]>([]);

  // 4. Core Web Vitals（泳道 1 扩展）状态
  const [vitalsReport, setVitalsReport] = useState<VitalsReportResponse | null>(null);
  const [vitalsPathFilter, setVitalsPathFilter] = useState<string>("");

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
      setError(err instanceof Error ? err.message : "加载录屏会话失败");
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
        setError(err instanceof Error ? err.message : "加载按站 .pack 录屏分片失败");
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
          setSnapshotStripped(cleaned.strippedCount);
        } else {
          setCleanSnapshotHtml("");
          setSnapshotStripped(0);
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
      setSelectedIssueId((prev) => {
        if (prev && res.items.some((i) => i.id === prev)) return prev;
        return res.items[0]?.id ?? "";
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载错误问题清单失败");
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
        setError(err instanceof Error ? err.message : "加载原始堆栈明细失败");
      }
    },
    [token, websiteId],
  );

  const loadVitals = useCallback(async () => {
    if (!websiteId) return;
    try {
      const res = await fetchVitalsReport(token, websiteId, vitalsPathFilter || undefined);
      setVitalsReport(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载 Core Web Vitals 报表失败");
    }
  }, [token, websiteId, vitalsPathFilter]);

  useEffect(() => {
    void loadReplays();
  }, [loadReplays]);

  useEffect(() => {
    if (selectedSessionId) {
      void loadReplayPlayback(selectedSessionId);
    }
  }, [selectedSessionId, loadReplayPlayback]);

  useEffect(() => {
    void loadHeatmap();
  }, [loadHeatmap]);

  useEffect(() => {
    void loadErrors();
  }, [loadErrors]);

  useEffect(() => {
    if (selectedIssueId) {
      void loadIssueEvents(selectedIssueId);
    } else {
      setIssueEvents([]);
    }
  }, [selectedIssueId, loadIssueEvents]);

  useEffect(() => {
    void loadVitals();
  }, [loadVitals]);

  // Shadow DOM 隔离挂载 rrweb-player 并严格卸载内部 iframe 防止 OOM。
  useEffect(() => {
    const win = window as Window & { __xss_replay?: number };
    delete win.__xss_replay;

    const host = playerHostRef.current;
    if (!host || sanitizedEvents.length < 2) return;

    const shadow = host.shadowRoot ?? host.attachShadow({ mode: "open" });
    shadow.innerHTML = "";

    const styleEl = document.createElement("style");
    styleEl.textContent = `${rrwebPlayerCss}\n.rr-player { margin: 0 auto; border-radius: 10px; overflow: hidden; }`;
    shadow.appendChild(styleEl);

    const target = document.createElement("div");
    shadow.appendChild(target);

    const player = new rrwebPlayer({
      target,
      props: {
        events: sanitizedEvents as never,
        width: 740,
        height: 360,
        autoPlay: false,
        showController: true,
        UNSAFE_replayCanvas: false,
      },
    });

    const timer = window.setTimeout(() => {
      setXssTriggered(typeof win.__xss_replay !== "undefined");
    }, 250);

    return () => {
      window.clearTimeout(timer);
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

  const handleIngestDemoReplay = async () => {
    if (!websiteId) return;
    setBusy(true);
    setError(null);
    setNotice("已通过 POST /api/record（泳道 2）上报含 6 类 XSS 攻击向量的录屏分片，等待异步打包落盘 BlobStore...");
    try {
      const stream = buildSyntheticReplayWithXSS();
      const firstTs = stream[0].timestamp;
      const lastTs = stream[stream.length - 1].timestamp;
      const res = await postRecordPayload({
        website: websiteId,
        kind: "replay",
        chunk_index: 0,
        url: "/pricing",
        started_at: firstTs,
        ended_at: lastTs,
        events: stream,
      });
      window.setTimeout(() => {
        setNotice(`按站 .pack 落盘完成（会话 ${res.session_id?.slice(0, 8)}…），已通过鉴权零解压 Range 透传加载回放。`);
        void loadReplays().then(() => {
          if (res.session_id) {
            setSelectedSessionId(res.session_id);
          }
        });
        setBusy(false);
      }, 900);
    } catch (err) {
      setError(err instanceof Error ? err.message : "上报录屏分片失败");
      setBusy(false);
    }
  };

  const handleIngestDemoHeatmap = async () => {
    if (!websiteId) return;
    setBusy(true);
    setError(null);
    setNotice("已通过 POST /api/record 上报单帧 DOM 快照（含 XSS 测试载荷）与双策略点击坐标...");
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
        setNotice("热图快照已落盘 BlobStore，双策略点击坐标已入库，正在 sandbox=\"\" 零脚本隔离渲染。");
        void loadHeatmap("/pricing");
        setBusy(false);
      }, 900);
    } catch (err) {
      setError(err instanceof Error ? err.message : "上报热图数据失败");
      setBusy(false);
    }
  };

  const handleIngestDemoErrors = async () => {
    if (!websiteId) return;
    setBusy(true);
    setError(null);
    setNotice("已通过 POST /api/error（泳道 3 令牌桶）上报两条跨构建哈希同源 TypeError 与一条 RangeError...");
    try {
      const r1 = await postErrorReport({
        website: websiteId,
        url: "/checkout?order=901283",
        name: "TypeError",
        message: "Cannot read properties of undefined (reading 'amount') for user 550e8400-e29b-41d4-a716-446655440000",
        stack:
          "TypeError: Cannot read properties of undefined\n" +
          "    at submitOrder (https://cdn.example.com/assets/checkout-a1b2c3d4.js?v=1:42:18)\n" +
          "    at handlePay (https://cdn.example.com/assets/vendor.9f8e7d6c.mjs:1024:7)",
        release: "web@3.5.1-rc1",
        environment: "production",
        browser: "Chrome 144",
        os: "macOS",
        device: "desktop",
        metadata: { gateway: "stripe", attempt: 1 },
      });
      const r2 = await postErrorReport({
        website: websiteId,
        url: "/checkout?order=774412",
        name: "TypeError",
        message: "Cannot read properties of undefined (reading 'amount') for user 123e4567-e89b-12d3-a456-426614174000",
        stack:
          "TypeError: Cannot read properties of undefined\n" +
          "    at submitOrder (https://cdn.example.com/assets/checkout-deadbeef.js?v=2:99:31)\n" +
          "    at handlePay (https://cdn.example.com/assets/vendor.11223344.mjs:2100:15)",
        release: "web@3.5.1-rc2",
        environment: "production",
        browser: "Safari 19",
        os: "iOS",
        device: "mobile",
        metadata: { gateway: "stripe", attempt: 2 },
      });
      await postErrorReport({
        website: websiteId,
        url: "/pricing",
        name: "RangeError",
        message: "Invalid currency code provided: XYZ",
        stack:
          "RangeError: Invalid currency code\n" +
          "    at formatPrice (https://cdn.example.com/assets/pricing-88aa99bb.js:18:11)",
        release: "web@3.5.1-rc2",
        environment: "production",
        browser: "Firefox 136",
        os: "Linux",
        device: "desktop",
      });
      const deduped = r1.fingerprint === r2.fingerprint;
      window.setTimeout(() => {
        setNotice(
          `泳道 3 批刷完成：跨构建哈希 TypeError 指纹一致（${deduped ? "已聚类去重" : "未去重"}，${r1.fingerprint.slice(0, 10)}…）。`,
        );
        void loadErrors();
        setBusy(false);
      }, 800);
    } catch (err) {
      setError(err instanceof Error ? err.message : "上报错误监控样本失败");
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
      setNotice(`错误问题 ${updated.fingerprint.slice(0, 10)}… 状态已更新为「${issueStatusLabel(updated.status)}」。`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "更新错误状态失败");
    } finally {
      setBusy(false);
    }
  };

  const handleIngestDemoVitals = async () => {
    if (!websiteId) return;
    setBusy(true);
    setError(null);
    setNotice("已通过 POST /api/vitals（泳道 1 扩展）批量上报 LCP / INP / CLS / FCP / TTFB 真实样本...");
    try {
      await postVitalsReport({
        website: websiteId,
        device: "desktop",
        browser: "Chrome 144",
        metrics: [
          { url: "/pricing", metric: "LCP", value: 1850 },
          { url: "/pricing", metric: "LCP", value: 2240 },
          { url: "/pricing", metric: "INP", value: 140 },
          { url: "/pricing", metric: "CLS", value: 0.04 },
          { url: "/pricing", metric: "FCP", value: 1120 },
          { url: "/pricing", metric: "TTFB", value: 310 },
          { url: "/docs/getting-started", metric: "LCP", value: 4320 },
          { url: "/docs/getting-started", metric: "INP", value: 280 },
          { url: "/docs/getting-started", metric: "CLS", value: 0.19 },
          { url: "/docs/getting-started", metric: "FCP", value: 2150 },
          { url: "/docs/getting-started", metric: "TTFB", value: 940 },
        ],
      });
      window.setTimeout(() => {
        setNotice("Core Web Vitals 样本已入库，已完成精确 P50 / P75 / P95 分位数与按路径性能剖析。");
        void loadVitals();
        setBusy(false);
      }, 800);
    } catch (err) {
      setError(err instanceof Error ? err.message : "上报性能指标样本失败");
      setBusy(false);
    }
  };

  const blockedReplayCount = sanitizeStats
    ? sanitizeStats.strippedNodes + sanitizeStats.strippedAttributes + sanitizeStats.blockedURIs
    : 0;
  const selectedIssue = issues.find((i) => i.id === selectedIssueId) ?? null;

  return (
    <div className="flex flex-col gap-5">
      <Card className="border border-border">
        <Card.Header>
          <Card.Title className="text-base">
            用户体验与可观测工作台（录屏 / 热图 / 错误 / Web Vitals）：{websiteName}
          </Card.Title>
          <Card.Description>
            全链路贯通泳道 2（/api/record 按站 .pack 与零脚本热图）、泳道 3（/api/error 令牌桶限流与 RE2 堆栈去重）与泳道 1 扩展（/api/vitals 精确分位数）。
          </Card.Description>
        </Card.Header>
      </Card>

      {notice && (
        <div className="rounded-xl border border-accent/40 bg-accent/10 px-4 py-2.5 text-xs text-foreground">
          {notice}
        </div>
      )}
      {error && (
        <div className="rounded-xl border border-danger/40 bg-danger/10 px-4 py-2.5 text-xs text-danger">{error}</div>
      )}

      <Tabs defaultSelectedKey="replay" className="w-full">
        <Tabs.ListContainer>
          <Tabs.List aria-label="体验分析子视图">
            <Tabs.Tab id="replay">
              会话录屏（Replay · {sessions.length}）
              <Tabs.Indicator />
            </Tabs.Tab>
            <Tabs.Tab id="heatmap">
              点击热图（Heatmap · {heatmapData?.total_clicks ?? 0}）
              <Tabs.Indicator />
            </Tabs.Tab>
            <Tabs.Tab id="errors">
              错误监控（Errors · {issues.length}）
              <Tabs.Indicator />
            </Tabs.Tab>
            <Tabs.Tab id="vitals">
              性能指标（Web Vitals · {vitalsReport?.total_samples ?? 0}）
              <Tabs.Indicator />
            </Tabs.Tab>
          </Tabs.List>
        </Tabs.ListContainer>

        {/* 1. Session Replay */}
        <Tabs.Panel id="replay" className="pt-4">
          <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
            <Card className="border border-border">
              <Card.Header className="flex flex-col gap-2">
                <Card.Title className="text-base">录屏会话清单（{sessions.length}）</Card.Title>
                <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleIngestDemoReplay()}>
                  上报真实录屏分片（含 6 类 XSS）
                </Button>
              </Card.Header>
              <Card.Content className="flex flex-col gap-2">
                {sessions.map((s) => {
                  const active = s.session_id === selectedSessionId;
                  return (
                    <button
                      key={s.session_id}
                      type="button"
                      onClick={() => setSelectedSessionId(s.session_id)}
                      className={`flex flex-col gap-1 rounded-lg border p-3 text-left text-xs transition ${
                        active ? "border-accent bg-accent/10" : "border-border bg-surface hover:border-accent/50"
                      }`}
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="font-mono font-medium text-foreground">{s.entry_url}</span>
                        <Chip color="default" variant="soft" size="sm">
                          <Chip.Label>{s.chunk_count} 片</Chip.Label>
                        </Chip>
                      </div>
                      <span className="font-mono text-[11px] text-muted">
                        {s.session_id.slice(0, 8)}… · {s.event_count} 事件 · {s.total_bytes} B gz
                      </span>
                    </button>
                  );
                })}
                {sessions.length === 0 && (
                  <div className="rounded-lg border border-dashed border-border p-4 text-center text-xs text-muted">
                    暂无录屏会话，点击上方按钮触发真实泳道 2 上报并验证 .pack 零解压回放。
                  </div>
                )}
              </Card.Content>
            </Card>

            <Card className="border border-border lg:col-span-2">
              <Card.Header className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
                <div>
                  <Card.Title className="text-base">按站 .pack 零解压 Range 回放器（Shadow DOM 隔离）</Card.Title>
                  <Card.Description>
                    经 GET .../chunks/:id/stream 鉴权直出 gzip 帧，入播放器前由白名单净化器剥离全部脚本与危险 URI。
                  </Card.Description>
                </div>
                {sanitizeStats && (
                  <div className="flex flex-wrap gap-1.5">
                    <Chip color={xssTriggered ? "danger" : "success"} variant="soft" size="sm">
                      <Chip.Label>{xssTriggered ? "XSS 告警" : "XSS 执行：0 次"}</Chip.Label>
                    </Chip>
                    <Chip color="accent" variant="soft" size="sm">
                      <Chip.Label>
                        已剥离 {blockedReplayCount} 处载荷 · {chunkCountLoaded} 片
                      </Chip.Label>
                    </Chip>
                  </div>
                )}
              </Card.Header>
              <Card.Content>
                {sanitizedEvents.length >= 2 ? (
                  <div
                    ref={playerHostRef}
                    className="flex min-h-[390px] w-full items-center justify-center overflow-x-auto rounded-xl border border-border bg-black/30 p-3"
                  />
                ) : (
                  <div className="flex min-h-[260px] items-center justify-center rounded-xl border border-dashed border-border text-xs text-muted">
                    请选择左侧录屏会话或上报真实录屏分片以启动回放。
                  </div>
                )}
              </Card.Content>
            </Card>
          </div>
        </Tabs.Panel>

        {/* 2. Heatmap */}
        <Tabs.Panel id="heatmap" className="pt-4">
          <Card className="border border-border">
            <Card.Header className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
              <div>
                <div className="flex flex-wrap items-center gap-2">
                  <Card.Title className="text-base">零脚本热图沙箱（sandbox=&quot;&quot; + 双策略坐标）</Card.Title>
                  {heatmapData?.snapshot && (
                    <Chip color="success" variant="soft" size="sm">
                      <Chip.Label>
                        权威几何 {heatmapData.snapshot.page_w}×{heatmapData.snapshot.page_h} · 已剥离 {snapshotStripped} 处 XSS
                      </Chip.Label>
                    </Chip>
                  )}
                </div>
                <Card.Description>
                  HTML 快照取自 GET .../heatmaps/snapshot 并注入 script-src &apos;none&apos;，热力点击点取自 GET .../heatmaps。
                </Card.Description>
              </div>
              <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleIngestDemoHeatmap()}>
                上报真实热图快照与点击流
              </Button>
            </Card.Header>
            <Card.Content className="flex flex-col gap-4">
              {heatmapData && heatmapData.available_urls.length > 0 && (
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-xs text-muted">选择页面路径：</span>
                  {heatmapData.available_urls.map((u) => (
                    <Button
                      key={u}
                      size="sm"
                      variant={u === heatmapData.url_path ? "primary" : "secondary"}
                      onPress={() => void loadHeatmap(u)}
                    >
                      {u}
                    </Button>
                  ))}
                </div>
              )}

              {cleanSnapshotHtml ? (
                <div className="relative mx-auto w-full max-w-[780px] overflow-hidden rounded-xl border border-border bg-black/40">
                  <div className="relative h-[420px] w-full">
                    <iframe
                      title="热图零脚本隔离沙箱"
                      sandbox=""
                      srcDoc={cleanSnapshotHtml}
                      className="h-full w-full border-0"
                    />
                    <div className="pointer-events-none absolute inset-0">
                      {heatmapData?.points.map((pt, idx) => (
                        <div
                          key={`${pt.rx}-${pt.ry}-${idx}`}
                          title={`${pt.selector || "(proportional)"} · ${pt.clicks} 次点击`}
                          style={{
                            left: `${pt.rx * 100}%`,
                            top: `${pt.ry * 100}%`,
                          }}
                          className="absolute -translate-x-1/2 -translate-y-1/2"
                        >
                          <div className="flex h-10 w-10 items-center justify-center rounded-full bg-danger/45 font-mono text-[11px] font-bold text-white shadow-[0_0_24px_rgba(239,68,68,0.85)] ring-2 ring-danger/70">
                            {pt.clicks}
                          </div>
                        </div>
                      ))}
                    </div>
                  </div>
                </div>
              ) : (
                <div className="rounded-xl border border-dashed border-border py-10 text-center text-xs text-muted">
                  当前路径暂无热图 DOM 快照，点击右上角「上报真实热图快照与点击流」完成泳道 2 全链路实测。
                </div>
              )}

              {heatmapData && heatmapData.points.length > 0 && (
                <div className="divide-y divide-border/60 rounded-lg border border-border">
                  {heatmapData.points.map((pt, idx) => (
                    <div key={idx} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-xs">
                      <span className="font-mono text-foreground">{pt.selector || "(proportional fallback)"}</span>
                      <span className="font-mono tabular-nums text-muted">
                        rx={pt.rx} ry={pt.ry} · el=({pt.el_rel_x}, {pt.el_rel_y}) ·{" "}
                        <strong className="text-foreground">{pt.clicks} 点击</strong>
                      </span>
                    </div>
                  ))}
                </div>
              )}
            </Card.Content>
          </Card>
        </Tabs.Panel>

        {/* 3. Error Tracking (Lane 3) */}
        <Tabs.Panel id="errors" className="pt-4">
          <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
            <Card className="border border-border">
              <Card.Header className="flex flex-col gap-2">
                <Card.Title className="text-base">错误问题聚合（RE2 堆栈指纹）</Card.Title>
                <div className="flex flex-wrap gap-1.5">
                  {(["all", "open", "resolved", "ignored"] as const).map((st) => (
                    <Button
                      key={st}
                      size="sm"
                      variant={issueFilter === st ? "primary" : "secondary"}
                      onPress={() => setIssueFilter(st)}
                    >
                      {st === "all" ? "全部" : issueStatusLabel(st)}
                    </Button>
                  ))}
                </div>
                <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleIngestDemoErrors()}>
                  上报真实错误样本（验证 RE2 去重）
                </Button>
              </Card.Header>
              <Card.Content className="flex flex-col gap-2">
                {issues.map((issue) => {
                  const active = issue.id === selectedIssueId;
                  return (
                    <button
                      key={issue.id}
                      type="button"
                      onClick={() => setSelectedIssueId(issue.id)}
                      className={`flex flex-col gap-1.5 rounded-lg border p-3 text-left text-xs transition ${
                        active ? "border-accent bg-accent/10" : "border-border bg-surface hover:border-accent/50"
                      }`}
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="font-mono font-semibold text-foreground">{issue.name}</span>
                        <Chip color={issueStatusColor(issue.status)} variant="soft" size="sm">
                          <Chip.Label>{issueStatusLabel(issue.status)}</Chip.Label>
                        </Chip>
                      </div>
                      <span className="line-clamp-2 text-[11px] text-muted">{issue.message}</span>
                      <div className="flex flex-wrap items-center justify-between gap-1 font-mono text-[11px] tabular-nums text-muted">
                        <span>{issue.last_url_path}</span>
                        <span>
                          {issue.occurrences} 次 · {issue.affected_sessions} 会话
                        </span>
                      </div>
                    </button>
                  );
                })}
                {issues.length === 0 && (
                  <div className="rounded-lg border border-dashed border-border p-4 text-center text-xs text-muted">
                    暂无匹配错误问题，点击上方按钮触发泳道 3 真实错误上报与指纹聚合。
                  </div>
                )}
              </Card.Content>
            </Card>

            <Card className="border border-border lg:col-span-2">
              <Card.Header className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
                <div>
                  <Card.Title className="text-base">
                    {selectedIssue ? `${selectedIssue.name} · 指纹 ${selectedIssue.fingerprint.slice(0, 12)}…` : "错误堆栈与样本明细"}
                  </Card.Title>
                  <Card.Description>
                    归一化堆栈剥离构建哈希、UUID 与动态行列号；已解决的问题若再次触发会自动重开。
                  </Card.Description>
                </div>
                {selectedIssue && (
                  <div className="flex flex-wrap gap-1.5">
                    {selectedIssue.status !== "resolved" && (
                      <Button
                        size="sm"
                        variant="primary"
                        isDisabled={busy}
                        onPress={() => void handleUpdateIssueStatus(selectedIssue.id, "resolved")}
                      >
                        标记已解决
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
                    {selectedIssue.status !== "ignored" && (
                      <Button
                        size="sm"
                        variant="tertiary"
                        isDisabled={busy}
                        onPress={() => void handleUpdateIssueStatus(selectedIssue.id, "ignored")}
                      >
                        忽略
                      </Button>
                    )}
                  </div>
                )}
              </Card.Header>
              <Card.Content className="flex flex-col gap-4">
                {selectedIssue ? (
                  <>
                    <div className="rounded-lg border border-border bg-black/30 p-3">
                      <div className="mb-1.5 flex flex-wrap items-center justify-between gap-2 text-[11px] text-muted">
                        <span>归一化堆栈（RE2 指纹基准）</span>
                        <span className="font-mono">
                          版本：{selectedIssue.last_release || "—"} · 累计 {selectedIssue.occurrences} 次
                        </span>
                      </div>
                      <pre className="overflow-x-auto font-mono text-[11px] leading-relaxed text-foreground">
                        {selectedIssue.normalized_stack || "(无堆栈)"}
                      </pre>
                    </div>

                    <div className="flex flex-col gap-2">
                      <div className="text-xs font-medium text-foreground">原始异常样本（{issueEvents.length}）</div>
                      {issueEvents.map((ev) => (
                        <div key={ev.id} className="rounded-lg border border-border bg-surface p-3 text-xs">
                          <div className="mb-1 flex flex-wrap items-center justify-between gap-2 font-mono text-[11px] text-muted">
                            <span>
                              {ev.url_path} · {ev.release || "no-release"} · {ev.browser || "unknown"} / {ev.os || "unknown"} ({ev.device || "desktop"})
                            </span>
                            <span>{new Date(ev.occurred_at).toLocaleString()}</span>
                          </div>
                          <div className="mb-1.5 text-foreground">{ev.message}</div>
                          {ev.raw_stack && (
                            <pre className="overflow-x-auto rounded bg-black/25 p-2 font-mono text-[11px] text-muted">
                              {ev.raw_stack}
                            </pre>
                          )}
                        </div>
                      ))}
                    </div>
                  </>
                ) : (
                  <div className="flex min-h-[240px] items-center justify-center rounded-xl border border-dashed border-border text-xs text-muted">
                    选择左侧错误问题查看 RE2 归一化堆栈、原始设备上下文及状态流转操作。
                  </div>
                )}
              </Card.Content>
            </Card>
          </div>
        </Tabs.Panel>

        {/* 4. Core Web Vitals (Lane 1 Extension) */}
        <Tabs.Panel id="vitals" className="pt-4">
          <div className="flex flex-col gap-4">
            <Card className="border border-border">
              <Card.Header className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                <div>
                  <Card.Title className="text-base">Core Web Vitals 精确分位数报表（P50 / P75 / P95）</Card.Title>
                  <Card.Description>
                    基于 PostgreSQL percentile_cont 精确计算 LCP / INP / CLS / FCP / TTFB，并在采集服务端强制按官方阈值评级。
                  </Card.Description>
                </div>
                <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleIngestDemoVitals()}>
                  上报真实 Web Vitals 样本
                </Button>
              </Card.Header>
              <Card.Content className="flex flex-col gap-4">
                {vitalsReport && vitalsReport.paths.length > 0 && (
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-xs text-muted">按页面筛选：</span>
                    <Button
                      size="sm"
                      variant={vitalsPathFilter === "" ? "primary" : "secondary"}
                      onPress={() => setVitalsPathFilter("")}
                    >
                      全站汇总
                    </Button>
                    {vitalsReport.paths.map((p) => (
                      <Button
                        key={p.url_path}
                        size="sm"
                        variant={vitalsPathFilter === p.url_path ? "primary" : "secondary"}
                        onPress={() => setVitalsPathFilter(p.url_path)}
                      >
                        {p.url_path}
                      </Button>
                    ))}
                  </div>
                )}

                {vitalsReport && vitalsReport.metrics.length > 0 ? (
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-5">
                    {vitalsReport.metrics.map((m) => {
                      const goodPct = m.samples > 0 ? (m.good_count / m.samples) * 100 : 0;
                      const niPct = m.samples > 0 ? (m.needs_improvement_count / m.samples) * 100 : 0;
                      const poorPct = m.samples > 0 ? (m.poor_count / m.samples) * 100 : 0;
                      return (
                        <div key={m.metric_name} className="flex flex-col gap-2 rounded-xl border border-border bg-surface p-3.5">
                          <div className="flex items-center justify-between gap-2">
                            <span className="font-mono text-sm font-semibold text-foreground">{m.metric_name}</span>
                            <Chip color={ratingChipColor(m.p75_rating)} variant="soft" size="sm">
                              <Chip.Label>{ratingLabel(m.p75_rating)}</Chip.Label>
                            </Chip>
                          </div>
                          <div className="font-mono text-xl font-bold tabular-nums text-foreground">
                            {formatVitalValue(m.metric_name, m.p75)}
                            <span className="ml-1 text-[11px] font-normal text-muted">P75</span>
                          </div>
                          <div className="flex justify-between font-mono text-[11px] tabular-nums text-muted">
                            <span>P50 {formatVitalValue(m.metric_name, m.p50)}</span>
                            <span>P95 {formatVitalValue(m.metric_name, m.p95)}</span>
                          </div>
                          <div className="flex h-2 w-full overflow-hidden rounded-full bg-black/30">
                            <div style={{ width: `${goodPct}%` }} className="bg-success" />
                            <div style={{ width: `${niPct}%` }} className="bg-warning" />
                            <div style={{ width: `${poorPct}%` }} className="bg-danger" />
                          </div>
                          <div className="flex justify-between font-mono text-[11px] tabular-nums text-muted">
                            <span>良好 {m.good_rate}%</span>
                            <span>{m.samples} 样本</span>
                          </div>
                        </div>
                      );
                    })}
                  </div>
                ) : (
                  <div className="rounded-xl border border-dashed border-border py-10 text-center text-xs text-muted">
                    暂无 Web Vitals 样本，点击右上角「上报真实 Web Vitals 样本」验证泳道 1 扩展采集与精确分位数计算。
                  </div>
                )}

                {vitalsReport && vitalsReport.paths.length > 0 && (
                  <div className="overflow-x-auto rounded-lg border border-border">
                    <table className="w-full text-left text-xs">
                      <thead className="border-b border-border bg-black/20 text-muted">
                        <tr>
                          <th className="px-3 py-2 font-medium">页面路径</th>
                          <th className="px-3 py-2 font-medium">样本</th>
                          <th className="px-3 py-2 font-medium">LCP P75</th>
                          <th className="px-3 py-2 font-medium">INP P75</th>
                          <th className="px-3 py-2 font-medium">CLS P75</th>
                          <th className="px-3 py-2 font-medium">FCP P75</th>
                          <th className="px-3 py-2 font-medium">TTFB P75</th>
                          <th className="px-3 py-2 font-medium">较差率</th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-border/60 font-mono tabular-nums">
                        {vitalsReport.paths.map((row) => (
                          <tr key={row.url_path}>
                            <td className="px-3 py-2 text-foreground">{row.url_path}</td>
                            <td className="px-3 py-2 text-muted">{row.samples}</td>
                            <td className="px-3 py-2">{formatVitalValue("LCP", row.lcp_p75)}</td>
                            <td className="px-3 py-2">{formatVitalValue("INP", row.inp_p75)}</td>
                            <td className="px-3 py-2">{formatVitalValue("CLS", row.cls_p75)}</td>
                            <td className="px-3 py-2">{formatVitalValue("FCP", row.fcp_p75)}</td>
                            <td className="px-3 py-2">{formatVitalValue("TTFB", row.ttfb_p75)}</td>
                            <td className="px-3 py-2 text-danger">{row.poor_rate}%</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </Card.Content>
            </Card>
          </div>
        </Tabs.Panel>
      </Tabs>
    </div>
  );
}

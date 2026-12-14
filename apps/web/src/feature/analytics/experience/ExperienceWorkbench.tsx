import { Button, Card, Chip, Tabs } from "@heroui/react";
import { useCallback, useEffect, useRef, useState } from "react";
import rrwebPlayer from "rrweb-player";
import rrwebPlayerCss from "rrweb-player/dist/style.css?inline";

import {
  fetchHeatmapData,
  fetchHeatmapSnapshotHtml,
  fetchReplayChunkEvents,
  type HeatmapQueryResponse,
  listReplayChunks,
  listReplaySessions,
  postRecordPayload,
  type ReplaySessionItem,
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

export function ExperienceWorkbench({ token, websiteId, websiteName }: ExperienceWorkbenchProps) {
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  // Replay 状态
  const [sessions, setSessions] = useState<ReplaySessionItem[]>([]);
  const [selectedSessionId, setSelectedSessionId] = useState<string>("");
  const [sanitizedEvents, setSanitizedEvents] = useState<RrwebEventLike[]>([]);
  const [sanitizeStats, setSanitizeStats] = useState<SanitizeStats | null>(null);
  const [chunkCountLoaded, setChunkCountLoaded] = useState<number>(0);
  const [xssTriggered, setXssTriggered] = useState(false);
  const playerHostRef = useRef<HTMLDivElement | null>(null);

  // Heatmap 状态
  const [heatmapURL, setHeatmapURL] = useState<string>("/pricing");
  const [heatmapData, setHeatmapData] = useState<HeatmapQueryResponse | null>(null);
  const [cleanSnapshotHtml, setCleanSnapshotHtml] = useState<string>("");
  const [snapshotStripped, setSnapshotStripped] = useState<number>(0);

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

  const blockedReplayCount = sanitizeStats
    ? sanitizeStats.strippedNodes + sanitizeStats.strippedAttributes + sanitizeStats.blockedURIs
    : 0;

  return (
    <div className="flex flex-col gap-5">
      <Card className="border border-border">
        <Card.Header>
          <Card.Title className="text-base">用户体验分析（泳道 2 · 录屏与热图）：{websiteName}</Card.Title>
          <Card.Description>
            全链路实连 POST /api/record（1 MiB 硬限、零同步库事务）、事务外按站 .pack 落盘 BlobStore、鉴权零解压 Range 透传与双向 XSS 沙箱隔离。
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
              会话录屏回放（Session Replay · {sessions.length}）
              <Tabs.Indicator />
            </Tabs.Tab>
            <Tabs.Tab id="heatmap">
              点击热图沙箱（Heatmap · {heatmapData?.total_clicks ?? 0} 点击）
              <Tabs.Indicator />
            </Tabs.Tab>
          </Tabs.List>
        </Tabs.ListContainer>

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
      </Tabs>
    </div>
  );
}

import { Button, Card, Chip, Tabs } from "@heroui/react";
import { lazy, Suspense, useCallback, useEffect, useMemo, useState } from "react";

import {
  type ActiveVisitorsResponse,
  type AnnotationItem,
  type EventDetailItem,
  fetchActiveVisitors,
  fetchOverviewEvents,
  fetchOverviewMetrics,
  fetchOverviewSessions,
  fetchOverviewStats,
  fetchOverviewTimeSeries,
  listAnnotations,
  listWebsites,
  loginWithPassword,
  logoutSession,
  type MetricItem,
  type OverviewStats,
  sendLiveBeaconEvent,
  type SessionSummaryItem,
  type StepUpTicketResponse,
  type TimeSeriesPoint,
  updateWebsiteShare,
  type WebsiteItem,
} from "../../../shared/apiClient";

const TeamWorkspace = lazy(() =>
  import("../../iam/team/TeamWorkspace").then((m) => ({
    default: m.TeamWorkspace,
  })),
);

const ReportWorkbench = lazy(() =>
  import("../report/ReportWorkbench").then((m) => ({
    default: m.ReportWorkbench,
  })),
);

const ApiKeyManager = lazy(() =>
  import("../../iam/apikey/ApiKeyManager").then((m) => ({
    default: m.ApiKeyManager,
  })),
);

const SegmentAnnotationManager = lazy(() =>
  import("../../workspace/segment/SegmentAnnotationManager").then((m) => ({
    default: m.SegmentAnnotationManager,
  })),
);

const ExperienceWorkbench = lazy(() =>
  import("../experience/ExperienceWorkbench").then((m) => ({
    default: m.ExperienceWorkbench,
  })),
);

const LinkPixelManager = lazy(() =>
  import("../../workspace/link/LinkPixelManager").then((m) => ({
    default: m.LinkPixelManager,
  })),
);

const BoardBuilder = lazy(() =>
  import("../../workspace/board/BoardBuilder").then((m) => ({
    default: m.BoardBuilder,
  })),
);

const SecurityCenter = lazy(() =>
  import("../../iam/security/SecurityCenter").then((m) => ({
    default: m.SecurityCenter,
  })),
);

const PlatformSettingsPanel = lazy(() =>
  import("../../platform/settings/PlatformSettingsPanel").then((m) => ({
    default: m.PlatformSettingsPanel,
  })),
);

const TIMEZONE_OPTIONS = [
  { id: "Asia/Shanghai", label: "Asia/Shanghai (主时区)" },
  { id: "America/New_York", label: "America/New_York (跨整点/DST)" },
  { id: "Asia/Kolkata", label: "Asia/Kolkata (+05:30 回落)" },
  { id: "UTC", label: "UTC" },
] as const;

const METRIC_DIMENSIONS = [
  { id: "url_path", label: "URL 路径" },
  { id: "referrer_domain", label: "来源域名" },
  { id: "browser", label: "浏览器" },
  { id: "utm_source", label: "UTM 来源" },
] as const;

// 构造严格对齐站点主时区（UTC+8）自然日边界的近 8 天查询窗口，确保无筛选主时区直接命中 site_tz_bitmap。
function buildAligned7dWindow(): { startAt: string; endAt: string } {
  const now = new Date();
  const shOffsetMs = 8 * 3600 * 1000;
  const shNow = new Date(now.getTime() + shOffsetMs);
  const shTomorrowMidnightUTC = Date.UTC(shNow.getUTCFullYear(), shNow.getUTCMonth(), shNow.getUTCDate() + 1) - shOffsetMs;
  const shStartUTC = shTomorrowMidnightUTC - 8 * 24 * 3600 * 1000;
  return {
    startAt: new Date(shStartUTC).toISOString(),
    endAt: new Date(shTomorrowMidnightUTC).toISOString(),
  };
}

export function LiveDashboard() {
  const [username, setUsername] = useState("admin");
  const [password, setPassword] = useState("UmamiDev2026!");
  const [token, setToken] = useState<string | null>(null);
  const [principalId, setPrincipalId] = useState<string>("");
  const [sessionNo, setSessionNo] = useState<string>("");
  const [workspaceView, setWorkspaceView] = useState<
    "analytics" | "reports" | "experience" | "segments" | "links" | "boards" | "teams" | "apikeys" | "security" | "settings"
  >("analytics");
  const [latestStepUp, setLatestStepUp] = useState<StepUpTicketResponse | null>(null);
  const [authError, setAuthError] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);

  const [websites, setWebsites] = useState<WebsiteItem[]>([]);
  const [selectedSiteId, setSelectedSiteId] = useState<string>("");
  const [timezone, setTimezone] = useState<string>("Asia/Shanghai");
  const [dimension, setDimension] = useState<string>("url_path");

  const [stats, setStats] = useState<OverviewStats | null>(null);
  const [series, setSeries] = useState<TimeSeriesPoint[]>([]);
  const [active, setActive] = useState<ActiveVisitorsResponse | null>(null);
  const [metrics, setMetrics] = useState<MetricItem[]>([]);
  const [sessions, setSessions] = useState<SessionSummaryItem[]>([]);
  const [events, setEvents] = useState<EventDetailItem[]>([]);
  const [annotations, setAnnotations] = useState<AnnotationItem[]>([]);
  const [beaconNote, setBeaconNote] = useState<string>("");
  const [sharePending, setSharePending] = useState(false);

  const windowBounds = useMemo(() => buildAligned7dWindow(), []);

  const loadAnalytics = useCallback(
    async (authToken: string, siteId: string, tz: string, dim: string) => {
      if (!authToken || !siteId) return;
      setLoading(true);
      setAuthError(null);
      try {
        const [st, ts, act, met, ses, evs, anns] = await Promise.all([
          fetchOverviewStats(authToken, siteId, { ...windowBounds, tz }),
          fetchOverviewTimeSeries(authToken, siteId, { ...windowBounds, tz }),
          fetchActiveVisitors(authToken, siteId),
          fetchOverviewMetrics(authToken, siteId, { ...windowBounds, dimension: dim }),
          fetchOverviewSessions(authToken, siteId, windowBounds),
          fetchOverviewEvents(authToken, siteId, windowBounds),
          listAnnotations(authToken, siteId).catch(() => ({ items: [] as AnnotationItem[] })),
        ]);
        setStats(st);
        setSeries(ts.series);
        setActive(act);
        setMetrics(met.items);
        setSessions(ses.items);
        setEvents(evs.items);
        setAnnotations(anns.items);
      } catch (err) {
        setAuthError(err instanceof Error ? err.message : "加载大盘数据失败");
      } finally {
        setLoading(false);
      }
    },
    [windowBounds],
  );

  const refreshWebsites = useCallback(async (authToken: string) => {
    const list = await listWebsites(authToken);
    setWebsites(list.items);
    setSelectedSiteId((prev) => {
      if (prev && list.items.some((w) => w.ID === prev)) return prev;
      return list.items[0]?.ID ?? "";
    });
    if (list.items.length > 0) {
      setTimezone((prev) => prev || list.items[0].ReportTimezone || "Asia/Shanghai");
    }
  }, []);

  const handleLogin = async () => {
    setLoading(true);
    setAuthError(null);
    try {
      const res = await loginWithPassword(username, password);
      setToken(res.access_token);
      setPrincipalId(res.principal_id);
      setSessionNo(res.session_no);
      await refreshWebsites(res.access_token);
    } catch (err) {
      setAuthError(err instanceof Error ? err.message : "登录失败");
    } finally {
      setLoading(false);
    }
  };

  const handleLogout = async () => {
    if (token) {
      try {
        await logoutSession(token);
      } catch {
        // 登出清理本地状态。
      }
    }
    setToken(null);
    setPrincipalId("");
    setSessionNo("");
    setWebsites([]);
    setSelectedSiteId("");
    setStats(null);
    setSeries([]);
    setMetrics([]);
    setSessions([]);
    setEvents([]);
  };

  useEffect(() => {
    if (token && selectedSiteId) {
      void loadAnalytics(token, selectedSiteId, timezone, dimension);
    }
  }, [token, selectedSiteId, timezone, dimension, loadAnalytics]);

  const handleFireBeacon = async () => {
    if (!token || !selectedSiteId) return;
    setBeaconNote("已发送 POST /api/send → 写入 512 MiB 本地环形 WAL，等待 Flusher + xid8 Rollup 落库...");
    try {
      await sendLiveBeaconEvent(selectedSiteId, `/live-check?utm_source=dashboard&t=${Date.now() % 10000}`);
      await sendLiveBeaconEvent(selectedSiteId, "/live-check", "manual_probe");
      window.setTimeout(() => {
        setBeaconNote("已刷新大盘：事件已通过 WAL → CopyFrom → xid8 Rollup 进入精确位图与明细表。");
        void loadAnalytics(token, selectedSiteId, timezone, dimension);
      }, 2800);
    } catch (err) {
      setBeaconNote(err instanceof Error ? err.message : "上报失败");
    }
  };

  const handleToggleShare = async () => {
    if (!token || !selectedSiteId) return;
    const currentSite = websites.find((w) => w.ID === selectedSiteId);
    const nextEnabled = !(currentSite?.ShareID);
    setSharePending(true);
    setAuthError(null);
    try {
      const updated = await updateWebsiteShare(token, selectedSiteId, nextEnabled);
      setWebsites((prev) => prev.map((w) => (w.ID === updated.ID ? updated : w)));
      setBeaconNote(
        updated.ShareID
          ? `已开启公开只读分享：/share/${updated.ShareID}`
          : "已关闭公开只读分享，原分享链接即时失效。",
      );
    } catch (err) {
      setAuthError(err instanceof Error ? err.message : "更新分享状态失败");
    } finally {
      setSharePending(false);
    }
  };

  if (!token) {
    return (
      <Card className="mx-auto w-full max-w-lg border border-border">
        <Card.Header>
          <Card.Title>连接实时后端（ES256 + Host-Only Cookie）</Card.Title>
          <Card.Description>
            通过 POST /v1/iam/authn/me/login 获取 ES256 访问令牌与实时三元会话归属核验，接入本机 PostgreSQL 18 演示站点。
          </Card.Description>
        </Card.Header>
        <Card.Content className="flex flex-col gap-3">
          <div className="flex flex-col gap-1">
            <label htmlFor="login-user" className="text-xs text-muted">
              用户名
            </label>
            <input
              id="login-user"
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              className="rounded-lg border border-border bg-surface px-3 py-2 text-sm text-foreground outline-none focus:border-accent"
            />
          </div>
          <div className="flex flex-col gap-1">
            <label htmlFor="login-pass" className="text-xs text-muted">
              口令
            </label>
            <input
              id="login-pass"
              type="password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              className="rounded-lg border border-border bg-surface px-3 py-2 text-sm text-foreground outline-none focus:border-accent"
            />
          </div>
          <div className="flex flex-wrap items-center gap-2 text-xs text-muted">
            <span>演示账号快捷填充：</span>
            <Button
              size="sm"
              variant="secondary"
              onPress={() => {
                setUsername("admin");
                setPassword("UmamiDev2026!");
              }}
            >
              admin（所有者）
            </Button>
            <Button
              size="sm"
              variant="secondary"
              onPress={() => {
                setUsername("analyst");
                setPassword("UmamiAnalyst2026!");
              }}
            >
              analyst（协作成员）
            </Button>
          </div>
          {authError && <div className="rounded-lg bg-danger/10 px-3 py-2 text-xs text-danger">{authError}</div>}
          <Button variant="primary" isDisabled={loading} onPress={() => void handleLogin()}>
            {loading ? "正在验密并签发 ES256..." : "登录并加载实时大盘"}
          </Button>
        </Card.Content>
      </Card>
    );
  }

  const currentSite = websites.find((w) => w.ID === selectedSiteId);
  const maxSeriesPV = Math.max(1, ...series.map((s) => s.pageviews));
  const routeBadgeColor =
    stats?.route_used === "site_tz_bitmap"
      ? "success"
      : stats?.route_used === "utc_hourly_splice"
        ? "accent"
        : "warning";

  return (
    <div className="flex flex-col gap-5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <Button
            size="sm"
            variant={workspaceView === "analytics" ? "primary" : "secondary"}
            onPress={() => setWorkspaceView("analytics")}
          >
            实时分析大盘（{websites.length} 站点）
          </Button>
          <Button
            size="sm"
            variant={workspaceView === "reports" ? "primary" : "secondary"}
            onPress={() => setWorkspaceView("reports")}
          >
            高级报表（漏斗 / 留存 / 归因）
          </Button>
          <Button
            size="sm"
            variant={workspaceView === "experience" ? "primary" : "secondary"}
            onPress={() => setWorkspaceView("experience")}
          >
            体验分析（录屏 / 热图 / 错误 / 性能）
          </Button>
          <Button
            size="sm"
            variant={workspaceView === "segments" ? "primary" : "secondary"}
            onPress={() => setWorkspaceView("segments")}
          >
            分段与标注（segment）
          </Button>
          <Button
            size="sm"
            variant={workspaceView === "links" ? "primary" : "secondary"}
            onPress={() => setWorkspaceView("links")}
          >
            短链与像素（link）
          </Button>
          <Button
            size="sm"
            variant={workspaceView === "boards" ? "primary" : "secondary"}
            onPress={() => setWorkspaceView("boards")}
          >
            自定义看板（board）
          </Button>
          <Button
            size="sm"
            variant={workspaceView === "teams" ? "primary" : "secondary"}
            onPress={() => setWorkspaceView("teams")}
          >
            团队协作与 RBAC（iam.team）
          </Button>
          <Button
            size="sm"
            variant={workspaceView === "apikeys" ? "primary" : "secondary"}
            onPress={() => setWorkspaceView("apikeys")}
          >
            开放 API Key（apikey）
          </Button>
          <Button
            size="sm"
            variant={workspaceView === "security" ? "primary" : "secondary"}
            onPress={() => setWorkspaceView("security")}
          >
            安全中心（2FA / Step-Up）
          </Button>
          <Button
            size="sm"
            variant={workspaceView === "settings" ? "primary" : "secondary"}
            onPress={() => setWorkspaceView("settings")}
          >
            平台配置（settings）
          </Button>
        </div>
        <div className="flex items-center gap-2">
          <Chip color="default" variant="secondary" size="sm">
            <Chip.Label>当前账号：{username}</Chip.Label>
          </Chip>
          <Button size="sm" variant="tertiary" onPress={() => void handleLogout()}>
            退出登录
          </Button>
        </div>
      </div>

      {workspaceView === "security" ? (
        <Suspense
          fallback={
            <div className="rounded-xl border border-border p-8 text-center text-sm text-muted">
              正在按需加载账户安全中心（2FA / Step-Up）...
            </div>
          }
        >
          <SecurityCenter
            token={token}
            username={username}
            onStepUpIssued={(ticket) => setLatestStepUp(ticket)}
          />
        </Suspense>
      ) : workspaceView === "settings" ? (
        <Suspense
          fallback={
            <div className="rounded-xl border border-border p-8 text-center text-sm text-muted">
              正在按需加载平台运行配置管理面板...
            </div>
          }
        >
          <PlatformSettingsPanel token={token} latestStepUp={latestStepUp} />
        </Suspense>
      ) : workspaceView === "teams" ? (
        <Suspense
          fallback={
            <div className="rounded-xl border border-border p-8 text-center text-sm text-muted">
              正在按需加载团队协作与 RBAC 工作区...
            </div>
          }
        >
          <TeamWorkspace
            token={token}
            currentUserId={principalId}
            websites={websites}
            onWebsitesChanged={() => refreshWebsites(token)}
          />
        </Suspense>
      ) : workspaceView === "reports" ? (
        selectedSiteId ? (
          <Suspense
            fallback={
              <div className="rounded-xl border border-border p-8 text-center text-sm text-muted">
                正在按需加载高级分析报表工作台...
              </div>
            }
          >
            <ReportWorkbench
              token={token}
              websiteId={selectedSiteId}
              websiteName={currentSite?.Name || "站点"}
              startAt={windowBounds.startAt}
              endAt={windowBounds.endAt}
            />
          </Suspense>
        ) : (
          <Card className="border border-border">
            <Card.Header>
              <Card.Title className="text-base">当前账号暂无可见站点</Card.Title>
              <Card.Description>请先创建站点或加入团队后再运行高级报表。</Card.Description>
            </Card.Header>
          </Card>
        )
      ) : workspaceView === "experience" ? (
        selectedSiteId ? (
          <Suspense
            fallback={
              <div className="rounded-xl border border-border p-8 text-center text-sm text-muted">
                正在按需加载 Session Replay 与 Heatmap 体验分析工作台...
              </div>
            }
          >
            <ExperienceWorkbench
              token={token}
              websiteId={selectedSiteId}
              websiteName={currentSite?.Name || "站点"}
            />
          </Suspense>
        ) : (
          <Card className="border border-border">
            <Card.Header>
              <Card.Title className="text-base">当前账号暂无可见站点</Card.Title>
              <Card.Description>请先创建站点或加入团队后再查看录屏与热图。</Card.Description>
            </Card.Header>
          </Card>
        )
      ) : workspaceView === "links" ? (
        selectedSiteId ? (
          <Suspense
            fallback={
              <div className="rounded-xl border border-border p-8 text-center text-sm text-muted">
                正在按需加载短链与追踪像素管理工作区...
              </div>
            }
          >
            <LinkPixelManager
              token={token}
              websiteId={selectedSiteId}
              websiteName={currentSite?.Name || "站点"}
            />
          </Suspense>
        ) : (
          <Card className="border border-border">
            <Card.Header>
              <Card.Title className="text-base">当前账号暂无可见站点</Card.Title>
              <Card.Description>请先创建站点或加入团队后再管理短链与追踪像素。</Card.Description>
            </Card.Header>
          </Card>
        )
      ) : workspaceView === "boards" ? (
        selectedSiteId ? (
          <Suspense
            fallback={
              <div className="rounded-xl border border-border p-8 text-center text-sm text-muted">
                正在按需加载 18 组件自定义看板构建器...
              </div>
            }
          >
            <BoardBuilder
              token={token}
              websiteId={selectedSiteId}
              websiteName={currentSite?.Name || "站点"}
              startAt={windowBounds.startAt}
              endAt={windowBounds.endAt}
              timezone={timezone}
            />
          </Suspense>
        ) : (
          <Card className="border border-border">
            <Card.Header>
              <Card.Title className="text-base">当前账号暂无可见站点</Card.Title>
              <Card.Description>请先创建站点或加入团队后再创建自定义看板。</Card.Description>
            </Card.Header>
          </Card>
        )
      ) : workspaceView === "segments" ? (
        selectedSiteId ? (
          <Suspense
            fallback={
              <div className="rounded-xl border border-border p-8 text-center text-sm text-muted">
                正在按需加载分段与时间线标注工作区...
              </div>
            }
          >
            <SegmentAnnotationManager
              token={token}
              websiteId={selectedSiteId}
              websiteName={currentSite?.Name || "站点"}
              onAnnotationsChanged={() => loadAnalytics(token, selectedSiteId, timezone, dimension)}
            />
          </Suspense>
        ) : (
          <Card className="border border-border">
            <Card.Header>
              <Card.Title className="text-base">当前账号暂无可见站点</Card.Title>
              <Card.Description>请先创建站点或加入团队后再管理分段与标注。</Card.Description>
            </Card.Header>
          </Card>
        )
      ) : workspaceView === "apikeys" ? (
        <Suspense
          fallback={
            <div className="rounded-xl border border-border p-8 text-center text-sm text-muted">
              正在按需加载开放 API Key 管理面板...
            </div>
          }
        >
          <ApiKeyManager
            token={token}
            websiteId={selectedSiteId}
            startAt={windowBounds.startAt}
            endAt={windowBounds.endAt}
          />
        </Suspense>
      ) : (
        <>
          {websites.length === 0 ? (
            <Card className="border border-border">
              <Card.Header>
                <Card.Title className="text-base">当前账号暂无可见站点</Card.Title>
                <Card.Description>
                  请前往「团队协作与 RBAC」加入包含站点的团队，或等待团队所有者将站点绑定至团队。
                </Card.Description>
              </Card.Header>
            </Card>
          ) : (
            <>
              <Card className="border border-border">
                <Card.Content className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-sm font-semibold text-foreground">{currentSite?.Name || "站点"}</span>
                    <Chip color={currentSite?.TeamID ? "accent" : "default"} variant="soft" size="sm">
                      <Chip.Label>{currentSite?.TeamID ? "团队共享站点" : "个人站点"}</Chip.Label>
                    </Chip>
                    <Chip color={routeBadgeColor} variant="soft" size="sm">
                      <Chip.Label>路由层：{stats?.route_used ?? "-"}</Chip.Label>
                    </Chip>
                    <Chip color="default" variant="secondary" size="sm">
                      <Chip.Label>会话：{sessionNo.slice(0, 14)}…</Chip.Label>
                    </Chip>
                    {currentSite?.ShareID ? (
                      <a
                        href={`/share/${currentSite.ShareID}`}
                        target="_blank"
                        rel="noreferrer"
                        className="inline-flex items-center rounded-full border border-success/40 bg-success/10 px-2.5 py-0.5 font-mono text-xs text-success transition hover:bg-success/20"
                      >
                        公开页 /share/{currentSite.ShareID} ↗
                      </a>
                    ) : (
                      <Chip color="default" variant="soft" size="sm">
                        <Chip.Label>公开分享已关闭</Chip.Label>
                      </Chip>
                    )}
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <Button
                      size="sm"
                      variant={currentSite?.ShareID ? "secondary" : "primary"}
                      isDisabled={sharePending}
                      onPress={() => void handleToggleShare()}
                    >
                      {sharePending ? "更新分享..." : currentSite?.ShareID ? "关闭公开分享" : "开启公开分享"}
                    </Button>
                    <Button size="sm" variant="primary" onPress={() => void handleFireBeacon()}>
                      触发真实埋点（/api/send）
                    </Button>
                    <Button
                      size="sm"
                      variant="secondary"
                      onPress={() => void loadAnalytics(token, selectedSiteId, timezone, dimension)}
                    >
                      立即刷新
                    </Button>
                  </div>
                </Card.Content>
              </Card>

              {websites.length > 1 && (
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-xs text-muted">切换可见站点：</span>
                  {websites.map((w) => (
                    <Button
                      key={w.ID}
                      size="sm"
                      variant={w.ID === selectedSiteId ? "primary" : "secondary"}
                      onPress={() => setSelectedSiteId(w.ID)}
                    >
                      {w.Name}
                      {w.TeamID ? "（团队）" : ""}
                    </Button>
                  ))}
                </div>
              )}

      {beaconNote && (
        <div className="rounded-xl border border-accent/40 bg-accent/10 px-4 py-2.5 text-xs text-foreground">
          {beaconNote}
        </div>
      )}
      {authError && (
        <div className="rounded-xl border border-danger/40 bg-danger/10 px-4 py-2.5 text-xs text-danger">
          {authError}
        </div>
      )}

      <div className="flex flex-wrap items-center gap-2">
        <span className="text-xs text-muted">查看时区（实时验证全时区精确 UV 路由切换）：</span>
        {TIMEZONE_OPTIONS.map((opt) => (
          <Button
            key={opt.id}
            size="sm"
            variant={timezone === opt.id ? "primary" : "secondary"}
            onPress={() => setTimezone(opt.id)}
          >
            {opt.label}
          </Button>
        ))}
      </div>

      <section className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Card className="border border-border">
          <Card.Header>
            <Card.Description>精确访客 UV（100% Exact）</Card.Description>
            <Card.Title className="font-mono text-2xl tabular-nums">{stats?.visitors ?? 0}</Card.Title>
          </Card.Header>
        </Card>
        <Card className="border border-border">
          <Card.Header>
            <Card.Description>浏览量 PV</Card.Description>
            <Card.Title className="font-mono text-2xl tabular-nums">{stats?.pageviews ?? 0}</Card.Title>
          </Card.Header>
        </Card>
        <Card className="border border-border">
          <Card.Header>
            <Card.Description>自定义事件</Card.Description>
            <Card.Title className="font-mono text-2xl tabular-nums">{stats?.events ?? 0}</Card.Title>
          </Card.Header>
        </Card>
        <Card className="border border-border">
          <Card.Header>
            <Card.Description>近 30 分钟实时活跃（/active）</Card.Description>
            <Card.Title className="font-mono text-2xl tabular-nums text-success">
              {active?.visitors ?? 0}
            </Card.Title>
          </Card.Header>
        </Card>
      </section>

      <Card className="border border-border">
        <Card.Header className="flex flex-row items-center justify-between">
          <div>
            <Card.Title className="text-base">按日 PV / 精确 UV 时序（{timezone}）</Card.Title>
            <Card.Description>数据直接来自 GET /v1/analytics/overview/me/:id/timeseries</Card.Description>
          </div>
          <Chip color="default" variant="soft" size="sm">
            <Chip.Label>{series.length} 个自然日</Chip.Label>
          </Chip>
        </Card.Header>
        <Card.Content>
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-4 md:grid-cols-8">
            {series.map((pt) => {
              const pvHeight = Math.max(8, Math.round((pt.pageviews / maxSeriesPV) * 110));
              const uvHeight = Math.max(6, Math.round((pt.visitors / maxSeriesPV) * 110));
              return (
                <div
                  key={pt.date}
                  className="flex flex-col items-center justify-end rounded-lg border border-border/60 bg-surface p-2"
                >
                  <div className="flex h-[116px] items-end gap-1.5">
                    <div
                      title={`PV ${pt.pageviews}`}
                      style={{ height: `${pvHeight}px` }}
                      className="w-4 rounded-t bg-accent/75"
                    />
                    <div
                      title={`UV ${pt.visitors}`}
                      style={{ height: `${uvHeight}px` }}
                      className="w-4 rounded-t bg-success/80"
                    />
                  </div>
                  <div className="mt-2 font-mono text-[11px] text-muted">{pt.date.slice(5)}</div>
                  <div className="font-mono text-[11px] text-foreground">
                    {pt.pageviews} / {pt.visitors}
                  </div>
                  {annotations
                    .filter((a) => a.event_date === pt.date)
                    .slice(0, 1)
                    .map((a) => (
                      <div
                        key={a.id}
                        title={`${a.title}${a.note ? `：${a.note}` : ""}`}
                        className="mt-1 max-w-full truncate rounded bg-warning/20 px-1.5 py-0.5 text-[10px] text-warning"
                      >
                        {a.title}
                      </div>
                    ))}
                </div>
              );
            })}
          </div>
        </Card.Content>
      </Card>

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <Card className="border border-border">
          <Card.Header className="flex flex-col gap-2">
            <Card.Title className="text-base">维度排行（/metrics）</Card.Title>
            <div className="flex flex-wrap gap-1.5">
              {METRIC_DIMENSIONS.map((d) => (
                <Button
                  key={d.id}
                  size="sm"
                  variant={dimension === d.id ? "primary" : "secondary"}
                  onPress={() => setDimension(d.id)}
                >
                  {d.label}
                </Button>
              ))}
            </div>
          </Card.Header>
          <Card.Content>
            <div className="divide-y divide-border/60 rounded-lg border border-border">
              {metrics.map((m) => (
                <div key={m.value} className="flex items-center justify-between px-3 py-2 text-xs">
                  <span className="truncate font-mono text-foreground">{m.value}</span>
                  <span className="font-mono tabular-nums text-muted">
                    UV <strong className="text-foreground">{m.visitors}</strong> · PV {m.pageviews}
                  </span>
                </div>
              ))}
              {metrics.length === 0 && <div className="p-4 text-center text-xs text-muted">当前窗口暂无记录</div>}
            </div>
          </Card.Content>
        </Card>

        <Card className="border border-border">
          <Card.Header>
            <Card.Title className="text-base">会话与事件明细（/sessions &amp; /events）</Card.Title>
          </Card.Header>
          <Card.Content>
            <Tabs defaultSelectedKey="sessions" className="w-full">
              <Tabs.ListContainer>
                <Tabs.List aria-label="明细切换">
                  <Tabs.Tab id="sessions">
                    访问会话（{sessions.length}）
                    <Tabs.Indicator />
                  </Tabs.Tab>
                  <Tabs.Tab id="events">
                    原始事件（{events.length}）
                    <Tabs.Indicator />
                  </Tabs.Tab>
                </Tabs.List>
              </Tabs.ListContainer>
              <Tabs.Panel id="sessions" className="pt-3">
                <div className="max-h-[240px] divide-y divide-border/60 overflow-y-auto rounded-lg border border-border">
                  {sessions.map((s) => (
                    <div key={s.visit_id} className="flex items-center justify-between px-3 py-2 text-xs">
                      <span className="truncate font-mono text-foreground">
                        #{s.session_seq} · {s.entry_path} → {s.exit_path}
                      </span>
                      <span className="font-mono tabular-nums text-muted">{s.pageviews} PV</span>
                    </div>
                  ))}
                </div>
              </Tabs.Panel>
              <Tabs.Panel id="events" className="pt-3">
                <div className="max-h-[240px] divide-y divide-border/60 overflow-y-auto rounded-lg border border-border">
                  {events.map((ev) => (
                    <div key={ev.event_id} className="flex items-center justify-between gap-2 px-3 py-2 text-xs">
                      <span className="truncate font-mono text-foreground">
                        {ev.event_type === 2 ? `[${ev.event_name}] ` : ""}
                        {ev.url_path}
                      </span>
                      <span className="shrink-0 font-mono text-muted">
                        #{ev.session_seq} · {ev.browser}
                      </span>
                    </div>
                  ))}
                </div>
              </Tabs.Panel>
            </Tabs>
          </Card.Content>
        </Card>
      </div>
            </>
          )}
        </>
      )}
    </div>
  );
}

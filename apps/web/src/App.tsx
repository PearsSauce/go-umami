import { Alert, Card, Chip, EmptyState, Toast, toast } from "@heroui/react";
import { lazy, type ReactNode, Suspense, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";

import {
  broadcastAuthLogout,
  COOKIE_AUTH_TOKEN,
  DEFAULT_PUBLIC_SITE_SETTINGS,
  fetchMyProfile,
  fetchPublicSiteSettings,
  getActiveAccessToken,
  listAdminWebsites,
  listWebsites,
  type LoginResponse,
  logoutSession,
  type PublicSiteSettings,
  registerAuthLifecycle,
  setActiveAccessToken,
  type SystemRole,
  type WebsiteItem,
} from "./shared/apiClient";
import type { AppRoute, WebsiteSubTab } from "./shared/AppShell";
import { ErrorBoundary } from "./shared/ErrorBoundary";
import { PageViewSkeleton } from "./shared/PageSkeletons";
import { useAnalyticsContext } from "./shared/useAnalyticsContext";
import {
  getSystemPrefersDark,
  loadStoredThemeMode,
  resolveThemeDark,
  saveStoredThemeMode,
  subscribeSystemTheme,
  type ThemeMode,
} from "./shared/theme";

// 壳层与所有业务页面按路由延迟拆包，确保首屏入口远低于 150 KB gz 门禁。
const AppShell = lazy(() => import("./shared/AppShell").then((m) => ({ default: m.AppShell })));
const LoginPage = lazy(() => import("./feature/iam/authn/LoginPage").then((m) => ({ default: m.LoginPage })));
const SharePublicPage = lazy(() =>
  import("./feature/analytics/overview/SharePublicPage").then((m) => ({ default: m.SharePublicPage })),
);
const WebsitesPage = lazy(() =>
  import("./feature/workspace/website/WebsitesPage").then((m) => ({ default: m.WebsitesPage })),
);
const WebsiteOverviewPage = lazy(() =>
  import("./feature/analytics/overview/WebsiteOverviewPage").then((m) => ({ default: m.WebsiteOverviewPage })),
);
const RealtimePage = lazy(() =>
  import("./feature/analytics/overview/RealtimePage").then((m) => ({ default: m.RealtimePage })),
);
const SessionsPage = lazy(() =>
  import("./feature/analytics/overview/SessionsPage").then((m) => ({ default: m.SessionsPage })),
);
const EventsPage = lazy(() =>
  import("./feature/analytics/overview/EventsPage").then((m) => ({ default: m.EventsPage })),
);
const WebsiteSettingsPage = lazy(() =>
  import("./feature/workspace/website/WebsiteSettingsPage").then((m) => ({ default: m.WebsiteSettingsPage })),
);
const ReportWorkbench = lazy(() =>
  import("./feature/analytics/report/ReportWorkbench").then((m) => ({ default: m.ReportWorkbench })),
);
const SegmentAnnotationManager = lazy(() =>
  import("./feature/workspace/segment/SegmentAnnotationManager").then((m) => ({
    default: m.SegmentAnnotationManager,
  })),
);
const ExperienceWorkbench = lazy(() =>
  import("./feature/analytics/experience/ExperienceWorkbench").then((m) => ({ default: m.ExperienceWorkbench })),
);
const LinkPixelManager = lazy(() =>
  import("./feature/workspace/link/LinkPixelManager").then((m) => ({ default: m.LinkPixelManager })),
);
const BoardBuilder = lazy(() =>
  import("./feature/workspace/board/BoardBuilder").then((m) => ({ default: m.BoardBuilder })),
);
const TeamWorkspace = lazy(() =>
  import("./feature/iam/team/TeamWorkspace").then((m) => ({ default: m.TeamWorkspace })),
);
const UsersPage = lazy(() =>
  import("./feature/iam/user/UsersPage").then((m) => ({ default: m.UsersPage })),
);
const SettingsPage = lazy(() =>
  import("./feature/platform/settings/SettingsPage").then((m) => ({ default: m.SettingsPage })),
);
const ProfilePasswordCard = lazy(() =>
  import("./feature/iam/user/ProfilePasswordCard").then((m) => ({ default: m.ProfilePasswordCard })),
);
const SecurityCenter = lazy(() =>
  import("./feature/iam/security/SecurityCenter").then((m) => ({ default: m.SecurityCenter })),
);
const ApiKeyManager = lazy(() =>
  import("./feature/iam/apikey/ApiKeyManager").then((m) => ({ default: m.ApiKeyManager })),
);

const SESSION_STORAGE_KEY = "umami_auth_session";

interface StoredSession {
  username: string;
  displayName?: string;
  email?: string;
  avatarUrl?: string;
  token: string;
  principalId: string;
  role: SystemRole;
}

const VALID_WEBSITE_TABS = new Set<WebsiteSubTab>([
  "overview",
  "realtime",
  "sessions",
  "events",
  "reports",
  "segments",
  "experience",
  "settings",
]);

function extractShareSlug(pathname: string): string | null {
  const match = /^\/share\/([^/]+)/.exec(pathname);
  return match ? decodeURIComponent(match[1]) : null;
}

function parseRouteFromPath(pathname: string): AppRoute {
  const clean = pathname.replace(/\/+$/, "") || "/";
  const websiteMatch = /^\/websites\/([^/]+)(?:\/([^/]+))?$/.exec(clean);
  if (websiteMatch) {
    const tab = (websiteMatch[2] as WebsiteSubTab) || "overview";
    return {
      section: "websites",
      websiteId: decodeURIComponent(websiteMatch[1]),
      websiteTab: VALID_WEBSITE_TABS.has(tab) ? tab : "overview",
    };
  }
  if (clean === "/links") return { section: "links" };
  if (clean === "/pixels") return { section: "pixels" };
  if (clean === "/boards") return { section: "boards" };
  if (clean === "/teams") return { section: "teams" };
  if (clean === "/users") return { section: "users" };
  if (clean === "/settings") return { section: "settings" };
  return { section: "websites" };
}

function routeToPath(route: AppRoute): string {
  if (route.section === "websites" && route.websiteId) {
    const tab = route.websiteTab && route.websiteTab !== "overview" ? `/${route.websiteTab}` : "";
    return `/websites/${encodeURIComponent(route.websiteId)}${tab}`;
  }
  return `/${route.section}`;
}

function loadStoredSession(): StoredSession | null {
  try {
    const raw = window.sessionStorage.getItem(SESSION_STORAGE_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as Partial<StoredSession>;
    if (parsed.token && parsed.username && parsed.principalId) {
      return {
        username: parsed.username,
        displayName: parsed.displayName,
        email: parsed.email,
        avatarUrl: parsed.avatarUrl,
        token: parsed.token,
        principalId: parsed.principalId,
        role: parsed.role ?? "user",
      };
    }
  } catch {
    // 忽略无效缓存。
  }
  return null;
}

function saveStoredSession(session: StoredSession) {
  try {
    window.sessionStorage.setItem(SESSION_STORAGE_KEY, JSON.stringify(session));
  } catch {
    // 忽略隐私模式写入限制。
  }
}

const WEBSITE_TAB_TITLES: Record<WebsiteSubTab, string> = {
  overview: "站点概览",
  realtime: "实时监控",
  sessions: "会话列表",
  events: "事件明细",
  reports: "高级报表",
  segments: "分段与标注",
  experience: "体验分析",
  settings: "站点设置",
};

const SECTION_TITLES: Record<AppRoute["section"], string> = {
  websites: "所有网站",
  links: "短链追踪",
  pixels: "追踪像素",
  boards: "自定义看板",
  teams: "团队协作",
  users: "用户管理",
  settings: "个人与系统设置",
};

function hasDeepLinkTarget(route: AppRoute): boolean {
  return route.section !== "websites" || Boolean(route.websiteId);
}

function PageFallback() {
  return (
    <div className="w-full py-2">
      <PageViewSkeleton />
    </div>
  );
}

export function App() {
  const [themeMode, setThemeMode] = useState<ThemeMode>(() => loadStoredThemeMode());
  const [systemDark, setSystemDark] = useState<boolean>(() => getSystemPrefersDark());
  const dark = resolveThemeDark(themeMode, systemDark);
  const [session, setSession] = useState<StoredSession | null>(() => {
    const stored = loadStoredSession();
    if (stored) {
      setActiveAccessToken(stored.token);
    }
    return stored;
  });
  const shareSlug = extractShareSlug(window.location.pathname);
  const [bootstrapping, setBootstrapping] = useState<boolean>(() => !shareSlug && !loadStoredSession());
  const [route, setRoute] = useState<AppRoute>(() => parseRouteFromPath(window.location.pathname));
  const [websites, setWebsites] = useState<WebsiteItem[]>([]);
  const [adminWebsites, setAdminWebsites] = useState<WebsiteItem[]>([]);
  const [adminWebsitesTotal, setAdminWebsitesTotal] = useState<number>(0);
  const [websitesLoaded, setWebsitesLoaded] = useState<boolean>(false);
  const [activeSiteId, setActiveSiteId] = useState<string>("");
  const [siteSettings, setSiteSettings] = useState<PublicSiteSettings>(DEFAULT_PUBLIC_SITE_SETTINGS);
  const [publicSettingsLoaded, setPublicSettingsLoaded] = useState<boolean>(false);
  const sessionRef = useRef<StoredSession | null>(session);
  sessionRef.current = session;

  const activeWebsite = useMemo(() => {
    const targetId = route.section === "websites" && route.websiteId ? route.websiteId : activeSiteId;
    if (!targetId) return websites[0] ?? adminWebsites[0];
    return websites.find((w) => w.ID === targetId) ?? adminWebsites.find((w) => w.ID === targetId);
  }, [route, activeSiteId, websites, adminWebsites]);

  const {
    datePreset,
    setDatePreset,
    customDateRange,
    setCustomDateRange,
    timezone,
    setTimezone,
    windowBounds,
    buildUrlWithContext,
  } = useAnalyticsContext({
    siteTimezone: activeWebsite?.ReportTimezone,
    systemDefaultTimezone: publicSettingsLoaded ? siteSettings.default_timezone : undefined,
    enabled: !shareSlug,
  });

  useEffect(() => {
    let cancelled = false;
    void (async () => {
      try {
        const pub = await fetchPublicSiteSettings();
        if (!cancelled) {
          setSiteSettings(pub);
          setPublicSettingsLoaded(true);
        }
      } catch {
        // 读取公开站点品牌失败时回落默认配置，不阻断页面加载。
        if (!cancelled) {
          setPublicSettingsLoaded(true);
        }
      }
    })();
    return () => {
      cancelled = true;
    };
  }, []);

  useEffect(() => {
    const favicon = siteSettings.site_favicon_url?.trim() || "/favicon.ico";
    let link = document.querySelector<HTMLLinkElement>('link[rel="icon"]');
    if (!link) {
      link = document.createElement("link");
      link.rel = "icon";
      document.head.appendChild(link);
    }
    if (favicon.toLowerCase().endsWith(".ico")) {
      link.type = "image/x-icon";
    } else {
      link.removeAttribute("type");
    }
    link.href = favicon;
  }, [siteSettings.site_favicon_url]);

  useEffect(() => {
    setSystemDark(getSystemPrefersDark());
    return subscribeSystemTheme(setSystemDark);
  }, []);

  useLayoutEffect(() => {
    const root = document.documentElement;
    root.classList.toggle("dark", dark);
    root.setAttribute("data-theme", dark ? "dark" : "light");
    root.setAttribute("data-theme-mode", themeMode);
    saveStoredThemeMode(themeMode);
  }, [dark, themeMode]);

  useEffect(() => {
    const onPopState = () => {
      setRoute(parseRouteFromPath(window.location.pathname));
    };
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, []);

  const navigate = useCallback(
    (next: AppRoute) => {
      setRoute(next);
      if (next.websiteId) {
        setActiveSiteId(next.websiteId);
      }
      const targetPath = routeToPath(next);
      if (window.location.pathname !== targetPath) {
        window.history.pushState({}, "", buildUrlWithContext(targetPath));
      }
    },
    [buildUrlWithContext],
  );

  const clearSession = useCallback(() => {
    setActiveAccessToken(null);
    setSession(null);
    setWebsites([]);
    setAdminWebsites([]);
    setAdminWebsitesTotal(0);
    setWebsitesLoaded(false);
    setActiveSiteId("");
    try {
      window.sessionStorage.removeItem(SESSION_STORAGE_KEY);
    } catch {
      // 忽略清理异常。
    }
  }, []);

  // 注册 401 单飞续签与跨标签页会话同步钩子；令牌续签后原位更新状态，会话真正过期时保留当前深链等待重登。
  useEffect(() => {
    return registerAuthLifecycle({
      onTokenRefreshed: (res) => {
        setSession((prev) => {
          const next: StoredSession = {
            username: res.username || prev?.username || "",
            displayName: prev?.displayName,
            email: prev?.email,
            avatarUrl: prev?.avatarUrl,
            token: res.access_token,
            principalId: res.principal_id || prev?.principalId || "",
            role: res.role ?? prev?.role ?? "user",
          };
          saveStoredSession(next);
          return next;
        });
      },
      onSessionExpired: () => {
        const hadSession = Boolean(sessionRef.current);
        clearSession();
        if (hadSession) {
          toast.warning("登录状态已过期", {
            description: "请重新登录，验证通过后将自动回到当前页面。",
          });
        }
      },
    });
  }, [clearSession]);

  // 新标签页或刷新后 sessionStorage 为空时，尝试经由同源 Host-Only Cookie（含 401 自动续签）静默恢复会话。
  useEffect(() => {
    if (shareSlug || sessionRef.current) {
      setBootstrapping(false);
      return;
    }
    let cancelled = false;
    setBootstrapping(true);
    void (async () => {
      try {
        const profile = await fetchMyProfile(COOKIE_AUTH_TOKEN);
        if (cancelled) return;
        const activeToken = getActiveAccessToken() ?? COOKIE_AUTH_TOKEN;
        const restored: StoredSession = {
          username: profile.username,
          displayName: profile.display_name,
          email: profile.email,
          avatarUrl: profile.avatar_url,
          token: activeToken,
          principalId: profile.id,
          role: profile.role,
        };
        setSession(restored);
        saveStoredSession(restored);
      } catch {
        // 无有效同源会话 Cookie，正常进入登录页并保留当前深链路由。
      } finally {
        if (!cancelled) {
          setBootstrapping(false);
        }
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [shareSlug]);

  const refreshProfileAndWebsites = useCallback(async () => {
    const active = sessionRef.current;
    if (!active?.token) return;
    try {
      const [profile, res] = await Promise.all([fetchMyProfile(active.token), listWebsites(active.token)]);
      const latestToken = getActiveAccessToken() ?? active.token;
      if (
        profile.role !== active.role ||
        profile.username !== active.username ||
        (profile.display_name ?? "") !== (active.displayName ?? "") ||
        (profile.email ?? "") !== (active.email ?? "") ||
        (profile.avatar_url ?? "") !== (active.avatarUrl ?? "") ||
        profile.id !== active.principalId ||
        latestToken !== active.token
      ) {
        const nextSession: StoredSession = {
          username: profile.username,
          displayName: profile.display_name,
          email: profile.email,
          avatarUrl: profile.avatar_url,
          token: latestToken,
          principalId: profile.id,
          role: profile.role,
        };
        setSession(nextSession);
        saveStoredSession(nextSession);
      }
      setWebsites(res.items);
      let pool = res.items;
      if (profile.role === "admin") {
        try {
          const adminRes = await listAdminWebsites(latestToken, 200, 0);
          setAdminWebsites(adminRes.items);
          setAdminWebsitesTotal(adminRes.total);
          if (adminRes.items.length > 0) {
            pool = adminRes.items;
          }
        } catch {
          setAdminWebsites([]);
          setAdminWebsitesTotal(0);
        }
      } else {
        setAdminWebsites([]);
        setAdminWebsitesTotal(0);
      }
      setWebsitesLoaded(true);
      if (pool.length > 0) {
        setActiveSiteId((prev) => {
          if (prev && pool.some((w) => w.ID === prev)) return prev;
          return pool[0].ID;
        });
      }
    } catch (err) {
      if (
        err instanceof Error &&
        (err.message.includes("401") || err.message.includes("未授权") || err.message.includes("登录"))
      ) {
        clearSession();
      }
    }
  }, [clearSession]);

  const refreshWebsitesOnly = useCallback(async () => {
    const active = sessionRef.current;
    if (!active?.token) return;
    const res = await listWebsites(active.token);
    setWebsites(res.items);
    if (active.role === "admin") {
      try {
        const adminRes = await listAdminWebsites(active.token, 200, 0);
        setAdminWebsites(adminRes.items);
        setAdminWebsitesTotal(adminRes.total);
      } catch {
        // 保留上次全站缓存。
      }
    }
    setWebsitesLoaded(true);
  }, []);

  const sessionPrincipalKey = session ? `${session.principalId}:${Boolean(session.token)}` : "";
  useEffect(() => {
    if (sessionPrincipalKey && !shareSlug) {
      void refreshProfileAndWebsites();
    }
  }, [sessionPrincipalKey, shareSlug, refreshProfileAndWebsites]);

  // 随路由、当前站点与网站品牌配置动态同步浏览器标签页标题，避免全站恒定显示静态名称。
  useEffect(() => {
    if (shareSlug) return;
    const brandName = siteSettings.site_name?.trim() || "Umami";
    if (bootstrapping) {
      document.title = `正在恢复会话 - ${brandName}`;
      return;
    }
    if (!session) {
      document.title = `登录 - ${brandName}`;
      return;
    }
    if (route.section === "websites" && route.websiteId) {
      const tab = route.websiteTab ?? "overview";
      const tabTitle = WEBSITE_TAB_TITLES[tab] ?? "站点概览";
      const matchedSite =
        websites.find((w) => w.ID === route.websiteId) ?? adminWebsites.find((w) => w.ID === route.websiteId);
      document.title = matchedSite ? `${tabTitle} · ${matchedSite.Name} - ${brandName}` : `${tabTitle} - ${brandName}`;
      return;
    }
    document.title = `${SECTION_TITLES[route.section] ?? "控制台"} - ${brandName}`;
  }, [shareSlug, bootstrapping, session, route, websites, adminWebsites, siteSettings.site_name]);

  const handleLoginSuccess = (username: string, res: LoginResponse) => {
    const stored: StoredSession = {
      username: res.username || username,
      token: res.access_token,
      principalId: res.principal_id,
      role: res.role ?? "user",
    };
    setActiveAccessToken(stored.token);
    setSession(stored);
    saveStoredSession(stored);
    toast.success(`欢迎回来，${stored.username}`);
    if (hasDeepLinkTarget(route)) {
      if (route.section === "users" && stored.role !== "admin") {
        navigate({ section: "websites" });
      } else {
        navigate(route);
      }
    } else {
      navigate({ section: "websites" });
    }
  };

  const handleLogout = async () => {
    const active = sessionRef.current;
    if (active?.token) {
      try {
        await logoutSession(active.token);
      } catch {
        // 登出清理本地状态。
      }
    }
    broadcastAuthLogout();
    clearSession();
    setRoute({ section: "websites" });
    window.history.replaceState({}, "", "/");
    toast.info("已退出登录");
  };

  const renderAppView = () => {
    if (shareSlug) {
      return (
        <Suspense fallback={<PageFallback />}>
          <SharePublicPage
            slug={shareSlug}
            dark={dark}
            themeMode={themeMode}
            siteSettings={siteSettings}
            onThemeModeChange={setThemeMode}
          />
        </Suspense>
      );
    }

    if (bootstrapping) {
      return (
        <div className="min-h-screen bg-background px-6 py-10 text-foreground">
          <PageFallback />
        </div>
      );
    }

    if (!session) {
      return (
        <Suspense fallback={<PageFallback />}>
          <LoginPage
            themeMode={themeMode}
            siteSettings={siteSettings}
            onThemeModeChange={setThemeMode}
            onSuccess={handleLoginSuccess}
          />
        </Suspense>
      );
    }

    const allKnownWebsites =
      session.role === "admin" && adminWebsites.length > 0 ? adminWebsites : websites;
    const myWebsiteIdSet = new Set(websites.map((w) => w.ID));

    const currentWebsite =
      (route.websiteId ? allKnownWebsites.find((w) => w.ID === route.websiteId) : undefined) ??
      allKnownWebsites.find((w) => w.ID === activeSiteId) ??
      allKnownWebsites[0] ??
      null;

    const patchWebsiteInState = (updated: WebsiteItem) => {
      setWebsites((prev) => prev.map((w) => (w.ID === updated.ID ? { ...w, ...updated } : w)));
      setAdminWebsites((prev) => prev.map((w) => (w.ID === updated.ID ? { ...w, ...updated } : w)));
    };

    const renderMainContent = () => {
      if (route.section === "websites" && route.websiteId) {
        const site = allKnownWebsites.find((w) => w.ID === route.websiteId);
        if (!site) {
          if (!websitesLoaded) {
            return <PageViewSkeleton />;
          }
          return (
            <Card>
              <Card.Content>
                <EmptyState className="flex flex-col items-center justify-center gap-3 py-16 text-center text-sm text-muted">
                  <span>未找到该网站或暂无访问权限</span>
                </EmptyState>
              </Card.Content>
            </Card>
          );
        }
        const isForeignSite = session.role === "admin" && !myWebsiteIdSet.has(site.ID);
        const ownerDisplay = site.owner_display_name || site.owner_username || site.UserID?.slice(0, 8) || "未知用户";
        const inspectBanner = isForeignSite ? (
          <Alert status="accent" className="mb-5">
            <Alert.Indicator />
            <Alert.Content className="flex w-full flex-col gap-1 sm:flex-row sm:items-center sm:justify-between">
              <div className="flex flex-wrap items-center gap-2 text-xs">
                <Chip size="sm" variant="soft" color="accent">
                  <Chip.Label>管理员巡检视图</Chip.Label>
                </Chip>
                <span className="text-foreground">
                  归属用户：<strong>{ownerDisplay}</strong>
                  {site.owner_email ? <span className="text-muted"> ({site.owner_email})</span> : null}
                  {site.team_name ? <span className="text-muted"> · 所属团队「{site.team_name}」</span> : null}
                </span>
              </div>
              <Alert.Description className="text-[11px] text-muted">
                分析报表与辅助配置为只读巡检，站点设置与过户经管理面执行并记录审计
              </Alert.Description>
            </Alert.Content>
          </Alert>
        ) : null;

        const tab = route.websiteTab ?? "overview";
        const wrapSiteView = (node: ReactNode) =>
          inspectBanner ? (
            <div>
              {inspectBanner}
              {node}
            </div>
          ) : (
            node
          );

        switch (tab) {
          case "realtime":
            return wrapSiteView(<RealtimePage token={session.token} website={site} />);
          case "sessions":
            return wrapSiteView(
              <SessionsPage
                token={session.token}
                website={site}
                datePreset={datePreset}
                onDatePresetChange={setDatePreset}
                customDateRange={customDateRange}
                onCustomDateRangeChange={setCustomDateRange}
                timezone={timezone}
              />,
            );
          case "events":
            return wrapSiteView(
              <EventsPage
                token={session.token}
                website={site}
                datePreset={datePreset}
                onDatePresetChange={setDatePreset}
                customDateRange={customDateRange}
                onCustomDateRangeChange={setCustomDateRange}
                timezone={timezone}
              />,
            );
          case "reports":
            return wrapSiteView(
              <ReportWorkbench
                token={session.token}
                websiteId={site.ID}
                websiteName={site.Name}
                datePreset={datePreset}
                onDatePresetChange={setDatePreset}
                customDateRange={customDateRange}
                onCustomDateRangeChange={setCustomDateRange}
                startAt={windowBounds.startAt}
                endAt={windowBounds.endAt}
                timezone={timezone}
              />,
            );
          case "segments":
            return wrapSiteView(
              <SegmentAnnotationManager token={session.token} websiteId={site.ID} websiteName={site.Name} />,
            );
          case "experience":
            return wrapSiteView(
              <ExperienceWorkbench
                token={session.token}
                websiteId={site.ID}
                websiteName={site.Name}
                demoMode={siteSettings.demo_mode}
                siteUrl={siteSettings.site_url}
              />,
            );
          case "settings":
            return wrapSiteView(
              <WebsiteSettingsPage
                token={session.token}
                userRole={session.role}
                website={site}
                siteUrl={siteSettings.site_url}
                isAdminManaged={isForeignSite}
                onWebsiteUpdated={patchWebsiteInState}
                onWebsitesChanged={refreshWebsitesOnly}
                onWebsiteDeleted={(deletedId) => {
                  setWebsites((prev) => prev.filter((w) => w.ID !== deletedId));
                  setAdminWebsites((prev) => {
                    const remaining = prev.filter((w) => w.ID !== deletedId);
                    setActiveSiteId((cur) => (cur === deletedId ? (remaining[0]?.ID ?? "") : cur));
                    return remaining;
                  });
                  navigate({ section: "websites" });
                }}
              />,
            );
          default:
            return wrapSiteView(
              <WebsiteOverviewPage
                token={session.token}
                website={site}
                datePreset={datePreset}
                onDatePresetChange={setDatePreset}
                customDateRange={customDateRange}
                onCustomDateRangeChange={setCustomDateRange}
                timezone={timezone}
                onTimezoneChange={setTimezone}
                onOpenSettings={() =>
                  navigate({ section: "websites", websiteId: site.ID, websiteTab: "settings" })
                }
              />,
            );
        }
      }

      switch (route.section) {
        case "links":
          return (
            <LinkPixelManager
              token={session.token}
              mode="link"
              websites={allKnownWebsites}
              selectedWebsiteId={currentWebsite?.ID ?? ""}
              onSelectWebsite={setActiveSiteId}
            />
          );
        case "pixels":
          return (
            <LinkPixelManager
              token={session.token}
              mode="pixel"
              websites={allKnownWebsites}
              selectedWebsiteId={currentWebsite?.ID ?? ""}
              onSelectWebsite={setActiveSiteId}
            />
          );
        case "boards":
          return (
            <BoardBuilder
              token={session.token}
              websites={allKnownWebsites}
              selectedWebsiteId={currentWebsite?.ID ?? ""}
              onSelectWebsite={setActiveSiteId}
              datePreset={datePreset}
              onDatePresetChange={setDatePreset}
              customDateRange={customDateRange}
              onCustomDateRangeChange={setCustomDateRange}
              startAt={windowBounds.startAt}
              endAt={windowBounds.endAt}
              timezone={timezone}
              onOpenReports={(websiteId) => navigate({ section: "websites", websiteId, websiteTab: "reports" })}
            />
          );
        case "teams":
          return (
            <TeamWorkspace
              token={session.token}
              currentUserId={session.principalId}
              currentUserRole={session.role}
              websites={websites}
              onWebsitesChanged={refreshWebsitesOnly}
              onOpenWebsite={(websiteId) => navigate({ section: "websites", websiteId, websiteTab: "overview" })}
            />
          );
        case "users":
          return (
            <UsersPage
              token={session.token}
              currentUserId={session.principalId}
              currentUserRole={session.role}
            />
          );
        case "settings":
          return (
            <SettingsPage
              token={session.token}
              userRole={session.role}
              profileSlot={
                <ProfilePasswordCard
                  token={session.token}
                  username={session.username}
                  role={session.role}
                  onProfileChanged={refreshProfileAndWebsites}
                />
              }
              renderSecuritySlot={(onStepUpIssued) => (
                <SecurityCenter token={session.token} username={session.username} onStepUpIssued={onStepUpIssued} />
              )}
              apiKeysSlot={<ApiKeyManager token={session.token} userRole={session.role} />}
              onSiteSettingsSaved={setSiteSettings}
            />
          );
        default:
          return (
            <WebsitesPage
              token={session.token}
              userRole={session.role}
              currentUserId={session.principalId}
              websites={websites}
              adminWebsites={adminWebsites}
              adminWebsitesTotal={adminWebsitesTotal}
              defaultTimezone={siteSettings.default_timezone}
              siteUrl={siteSettings.site_url}
              onRefresh={refreshWebsitesOnly}
              onWebsiteUpdated={patchWebsiteInState}
              onOpenWebsite={(websiteId, tab = "overview") =>
                navigate({ section: "websites", websiteId, websiteTab: tab })
              }
            />
          );
      }
    };

    return (
      <Suspense fallback={<PageFallback />}>
        <AppShell
          route={route}
          websites={allKnownWebsites}
          username={session.username}
          displayName={session.displayName}
          avatarUrl={session.avatarUrl}
          userRole={session.role}
          dark={dark}
          themeMode={themeMode}
          siteSettings={siteSettings}
          datePreset={datePreset}
          onDatePresetChange={setDatePreset}
          onThemeModeChange={setThemeMode}
          onLogout={() => void handleLogout()}
          onNavigate={navigate}
        >
          <ErrorBoundary resetKey={`${route.section}:${route.websiteId ?? ""}:${route.websiteTab ?? ""}`}>
            <Suspense fallback={<PageFallback />}>{renderMainContent()}</Suspense>
          </ErrorBoundary>
        </AppShell>
      </Suspense>
    );
  };

  return (
    <>
      <Toast.Provider placement="bottom end" maxVisibleToasts={4} />
      <ErrorBoundary resetKey={shareSlug ?? "app"}>{renderAppView()}</ErrorBoundary>
    </>
  );
}

import { Card, EmptyState, Spinner } from "@heroui/react";
import { lazy, Suspense, useCallback, useEffect, useMemo, useState } from "react";

import {
  fetchMyProfile,
  listWebsites,
  type LoginResponse,
  logoutSession,
  type SystemRole,
  type WebsiteItem,
} from "./shared/apiClient";
import type { AppRoute, WebsiteSubTab } from "./shared/AppShell";
import { buildDateWindow, type DateRangePreset } from "./shared/dateRange";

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

const SESSION_STORAGE_KEY = "umami_auth_session";
const THEME_STORAGE_KEY = "umami_theme";

interface StoredSession {
  username: string;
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

function PageFallback() {
  return (
    <div className="flex min-h-[240px] flex-col items-center justify-center gap-3 py-16 text-sm text-muted">
      <Spinner size="md" color="accent" aria-label="页面加载中" />
      <span>正在加载视图...</span>
    </div>
  );
}

export function App() {
  const [dark, setDark] = useState<boolean>(() => {
    try {
      return window.localStorage.getItem(THEME_STORAGE_KEY) === "dark";
    } catch {
      return false;
    }
  });
  const [session, setSession] = useState<StoredSession | null>(() => loadStoredSession());
  const [route, setRoute] = useState<AppRoute>(() => parseRouteFromPath(window.location.pathname));
  const [websites, setWebsites] = useState<WebsiteItem[]>([]);
  const [activeSiteId, setActiveSiteId] = useState<string>("");
  const [datePreset, setDatePreset] = useState<DateRangePreset>("7d");
  const [timezone, setTimezone] = useState<string>("Asia/Shanghai");

  const shareSlug = extractShareSlug(window.location.pathname);
  const windowBounds = useMemo(() => buildDateWindow(datePreset, timezone), [datePreset, timezone]);

  useEffect(() => {
    const root = document.documentElement;
    root.classList.toggle("dark", dark);
    root.setAttribute("data-theme", dark ? "dark" : "light");
    try {
      window.localStorage.setItem(THEME_STORAGE_KEY, dark ? "dark" : "light");
    } catch {
      // 忽略存储限制。
    }
  }, [dark]);

  useEffect(() => {
    const onPopState = () => {
      setRoute(parseRouteFromPath(window.location.pathname));
    };
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, []);

  const navigate = useCallback((next: AppRoute) => {
    setRoute(next);
    if (next.websiteId) {
      setActiveSiteId(next.websiteId);
    }
    const targetPath = routeToPath(next);
    if (window.location.pathname !== targetPath) {
      window.history.pushState({}, "", targetPath);
    }
  }, []);

  const clearSession = useCallback(() => {
    setSession(null);
    setWebsites([]);
    setActiveSiteId("");
    try {
      window.sessionStorage.removeItem(SESSION_STORAGE_KEY);
    } catch {
      // 忽略清理异常。
    }
  }, []);

  const refreshProfileAndWebsites = useCallback(async () => {
    if (!session?.token) return;
    try {
      const [profile, res] = await Promise.all([fetchMyProfile(session.token), listWebsites(session.token)]);
      if (profile.role !== session.role || profile.username !== session.username) {
        const nextSession: StoredSession = {
          ...session,
          username: profile.username,
          role: profile.role,
        };
        setSession(nextSession);
        saveStoredSession(nextSession);
      }
      setWebsites(res.items);
      if (res.items.length > 0) {
        setActiveSiteId((prev) => {
          if (prev && res.items.some((w) => w.ID === prev)) return prev;
          return res.items[0].ID;
        });
        setTimezone((prev) => prev || res.items[0].ReportTimezone || "Asia/Shanghai");
      }
    } catch (err) {
      if (
        err instanceof Error &&
        (err.message.includes("401") || err.message.includes("未授权") || err.message.includes("登录"))
      ) {
        clearSession();
      }
    }
  }, [session, clearSession]);

  const refreshWebsitesOnly = useCallback(async () => {
    if (!session?.token) return;
    const res = await listWebsites(session.token);
    setWebsites(res.items);
  }, [session?.token]);

  useEffect(() => {
    if (session?.token && !shareSlug) {
      void refreshProfileAndWebsites();
    }
    // 仅在令牌变化或切换回控制台时拉取档案与站点清单。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [session?.token, shareSlug]);

  const handleLoginSuccess = (username: string, res: LoginResponse) => {
    const stored: StoredSession = {
      username: res.username || username,
      token: res.access_token,
      principalId: res.principal_id,
      role: res.role ?? "user",
    };
    setSession(stored);
    saveStoredSession(stored);
    navigate({ section: "websites" });
  };

  const handleLogout = async () => {
    if (session?.token) {
      try {
        await logoutSession(session.token);
      } catch {
        // 登出清理本地状态。
      }
    }
    clearSession();
    window.history.replaceState({}, "", "/");
  };

  if (shareSlug) {
    return (
      <Suspense fallback={<PageFallback />}>
        <SharePublicPage slug={shareSlug} dark={dark} onToggleDark={() => setDark((d) => !d)} />
      </Suspense>
    );
  }

  if (!session) {
    return (
      <Suspense fallback={<PageFallback />}>
        <LoginPage dark={dark} onToggleDark={() => setDark((d) => !d)} onSuccess={handleLoginSuccess} />
      </Suspense>
    );
  }

  const currentWebsite =
    (route.websiteId ? websites.find((w) => w.ID === route.websiteId) : undefined) ??
    websites.find((w) => w.ID === activeSiteId) ??
    websites[0] ??
    null;

  const renderMainContent = () => {
    if (route.section === "websites" && route.websiteId) {
      const site = websites.find((w) => w.ID === route.websiteId);
      if (!site) {
        return (
          <Card>
            <Card.Content>
              <EmptyState className="flex flex-col items-center justify-center gap-3 py-16 text-center text-sm text-muted">
                {websites.length === 0 ? (
                  <>
                    <Spinner size="md" color="accent" aria-label="正在加载网站数据" />
                    <span>正在加载网站数据...</span>
                  </>
                ) : (
                  <span>未找到该网站或暂无访问权限</span>
                )}
              </EmptyState>
            </Card.Content>
          </Card>
        );
      }
      const tab = route.websiteTab ?? "overview";
      switch (tab) {
        case "realtime":
          return <RealtimePage token={session.token} website={site} />;
        case "sessions":
          return (
            <SessionsPage
              token={session.token}
              website={site}
              datePreset={datePreset}
              onDatePresetChange={setDatePreset}
              timezone={timezone}
            />
          );
        case "events":
          return (
            <EventsPage
              token={session.token}
              website={site}
              datePreset={datePreset}
              onDatePresetChange={setDatePreset}
              timezone={timezone}
            />
          );
        case "reports":
          return (
            <ReportWorkbench
              token={session.token}
              websiteId={site.ID}
              websiteName={site.Name}
              datePreset={datePreset}
              onDatePresetChange={setDatePreset}
              startAt={windowBounds.startAt}
              endAt={windowBounds.endAt}
              timezone={timezone}
            />
          );
        case "segments":
          return <SegmentAnnotationManager token={session.token} websiteId={site.ID} websiteName={site.Name} />;
        case "experience":
          return <ExperienceWorkbench token={session.token} websiteId={site.ID} websiteName={site.Name} />;
        case "settings":
          return (
            <WebsiteSettingsPage
              token={session.token}
              website={site}
              onWebsiteUpdated={(updated) =>
                setWebsites((prev) => prev.map((w) => (w.ID === updated.ID ? updated : w)))
              }
            />
          );
        default:
          return (
            <WebsiteOverviewPage
              token={session.token}
              website={site}
              datePreset={datePreset}
              onDatePresetChange={setDatePreset}
              timezone={timezone}
              onTimezoneChange={setTimezone}
              onOpenSettings={() =>
                navigate({ section: "websites", websiteId: site.ID, websiteTab: "settings" })
              }
            />
          );
      }
    }

    switch (route.section) {
      case "links":
        return (
          <LinkPixelManager
            token={session.token}
            mode="link"
            websites={websites}
            selectedWebsiteId={currentWebsite?.ID ?? ""}
            onSelectWebsite={setActiveSiteId}
          />
        );
      case "pixels":
        return (
          <LinkPixelManager
            token={session.token}
            mode="pixel"
            websites={websites}
            selectedWebsiteId={currentWebsite?.ID ?? ""}
            onSelectWebsite={setActiveSiteId}
          />
        );
      case "boards":
        return (
          <BoardBuilder
            token={session.token}
            websites={websites}
            selectedWebsiteId={currentWebsite?.ID ?? ""}
            onSelectWebsite={setActiveSiteId}
            startAt={windowBounds.startAt}
            endAt={windowBounds.endAt}
            timezone={timezone}
          />
        );
      case "teams":
        return (
          <TeamWorkspace
            token={session.token}
            currentUserId={session.principalId}
            websites={websites}
            onWebsitesChanged={refreshWebsitesOnly}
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
        return <SettingsPage token={session.token} username={session.username} userRole={session.role} />;
      default:
        return (
          <WebsitesPage
            token={session.token}
            userRole={session.role}
            websites={websites}
            onRefresh={refreshWebsitesOnly}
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
        websites={websites}
        username={session.username}
        userRole={session.role}
        dark={dark}
        datePreset={datePreset}
        onDatePresetChange={setDatePreset}
        onToggleDark={() => setDark((d) => !d)}
        onLogout={() => void handleLogout()}
        onNavigate={navigate}
      >
        <Suspense fallback={<PageFallback />}>{renderMainContent()}</Suspense>
      </AppShell>
    </Suspense>
  );
}

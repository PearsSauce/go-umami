import { useState, type ReactNode } from "react";

import type { WebsiteItem } from "./apiClient";
import {
  ActivityIcon,
  BoardIcon,
  BoltIcon,
  ChartBarIcon,
  ChevronLeftIcon,
  ClockIcon,
  CloseIcon,
  FilterIcon,
  GlobeIcon,
  LinkIcon,
  LogoutIcon,
  MenuIcon,
  MonitorPlayIcon,
  MoonIcon,
  PixelIcon,
  ReportIcon,
  SettingsIcon,
  SunIcon,
  UmamiLogoIcon,
  UsersIcon,
} from "./icons";

export type GlobalSection = "websites" | "links" | "pixels" | "boards" | "teams" | "settings";
export type WebsiteSubTab =
  | "overview"
  | "realtime"
  | "sessions"
  | "events"
  | "reports"
  | "segments"
  | "experience"
  | "settings";

export interface AppRoute {
  section: GlobalSection;
  websiteId?: string;
  websiteTab?: WebsiteSubTab;
}

export interface AppShellProps {
  route: AppRoute;
  websites: WebsiteItem[];
  username: string;
  dark: boolean;
  onToggleDark: () => void;
  onLogout: () => void;
  onNavigate: (next: AppRoute) => void;
  children: ReactNode;
}

const GLOBAL_NAV: { id: GlobalSection; label: string; icon: typeof GlobeIcon }[] = [
  { id: "websites", label: "网站", icon: GlobeIcon },
  { id: "links", label: "短链", icon: LinkIcon },
  { id: "pixels", label: "像素", icon: PixelIcon },
  { id: "boards", label: "看板", icon: BoardIcon },
  { id: "teams", label: "团队", icon: UsersIcon },
  { id: "settings", label: "设置", icon: SettingsIcon },
];

const WEBSITE_NAV: { id: WebsiteSubTab; label: string; icon: typeof ChartBarIcon }[] = [
  { id: "overview", label: "概览", icon: ChartBarIcon },
  { id: "realtime", label: "实时", icon: ActivityIcon },
  { id: "sessions", label: "会话", icon: ClockIcon },
  { id: "events", label: "事件", icon: BoltIcon },
  { id: "reports", label: "报表", icon: ReportIcon },
  { id: "segments", label: "分段与标注", icon: FilterIcon },
  { id: "experience", label: "体验分析", icon: MonitorPlayIcon },
  { id: "settings", label: "网站设置", icon: SettingsIcon },
];

export function AppShell({
  route,
  websites,
  username,
  dark,
  onToggleDark,
  onLogout,
  onNavigate,
  children,
}: AppShellProps) {
  const [mobileOpen, setMobileOpen] = useState(false);

  const inWebsite = route.section === "websites" && Boolean(route.websiteId);
  const activeWebsite = websites.find((w) => w.ID === route.websiteId) ?? null;

  const go = (next: AppRoute) => {
    setMobileOpen(false);
    onNavigate(next);
  };

  const renderSidebarContent = () => (
    <div className="flex h-full flex-col justify-between bg-[var(--umami-sidebar-bg)]">
      <div className="flex min-h-0 flex-1 flex-col">
        {/* 品牌标识 */}
        <div className="flex h-14 items-center justify-between px-4">
          <button
            type="button"
            onClick={() => go({ section: "websites" })}
            className="flex cursor-pointer items-center gap-2.5 text-foreground"
          >
            <UmamiLogoIcon className="h-6 w-6" />
            <span className="text-[17px] font-bold tracking-tight">umami</span>
          </button>
          <button
            type="button"
            aria-label="关闭侧栏"
            onClick={() => setMobileOpen(false)}
            className="rounded-md p-1.5 text-muted hover:bg-surface-secondary hover:text-foreground lg:hidden"
          >
            <CloseIcon className="h-4 w-4" />
          </button>
        </div>

        {/* 主导航列表 */}
        <nav className="flex-1 overflow-y-auto px-3 py-2" aria-label="主导航">
          {inWebsite && activeWebsite ? (
            <div className="flex flex-col gap-5">
              {/* 返回与站点切换器 */}
              <div className="flex flex-col gap-2">
                <button
                  type="button"
                  onClick={() => go({ section: "websites" })}
                  className="inline-flex cursor-pointer items-center gap-1.5 px-2 py-1 text-xs font-medium text-muted hover:text-foreground"
                >
                  <ChevronLeftIcon className="h-3.5 w-3.5" />
                  <span>所有网站</span>
                </button>
                <select
                  aria-label="切换网站"
                  value={activeWebsite.ID}
                  onChange={(e) =>
                    go({
                      section: "websites",
                      websiteId: e.target.value,
                      websiteTab: route.websiteTab ?? "overview",
                    })
                  }
                  className="umami-select w-full font-medium"
                >
                  {websites.map((w) => (
                    <option key={w.ID} value={w.ID}>
                      {w.Name}
                    </option>
                  ))}
                </select>
              </div>

              {/* 站点上下文子菜单 */}
              <div className="flex flex-col gap-0.5">
                {WEBSITE_NAV.map((item) => {
                  const Icon = item.icon;
                  const active = (route.websiteTab ?? "overview") === item.id;
                  return (
                    <button
                      key={item.id}
                      type="button"
                      onClick={() =>
                        go({
                          section: "websites",
                          websiteId: activeWebsite.ID,
                          websiteTab: item.id,
                        })
                      }
                      className={`flex h-9 w-full cursor-pointer items-center gap-2.5 rounded-lg px-2.5 text-[13.5px] ${
                        active
                          ? "bg-[var(--umami-sidebar-active)] font-medium text-foreground"
                          : "text-muted hover:bg-surface-secondary/70 hover:text-foreground"
                      }`}
                    >
                      <Icon className={`h-4 w-4 shrink-0 ${active ? "text-foreground" : "text-muted"}`} />
                      <span>{item.label}</span>
                    </button>
                  );
                })}
              </div>

              {/* 工作区快捷入口 */}
              <div className="flex flex-col gap-1 pt-2">
                <div className="px-2.5 pb-1 text-[11px] font-medium text-muted">工作区</div>
                {GLOBAL_NAV.filter((g) => g.id !== "websites").map((item) => {
                  const Icon = item.icon;
                  return (
                    <button
                      key={item.id}
                      type="button"
                      onClick={() => go({ section: item.id })}
                      className="flex h-8 w-full cursor-pointer items-center gap-2.5 rounded-lg px-2.5 text-[13px] text-muted hover:bg-surface-secondary/70 hover:text-foreground"
                    >
                      <Icon className="h-3.5 w-3.5 shrink-0" />
                      <span>{item.label}</span>
                    </button>
                  );
                })}
              </div>
            </div>
          ) : (
            <div className="flex flex-col gap-6">
              <div className="flex flex-col gap-0.5">
                {GLOBAL_NAV.map((item) => {
                  const Icon = item.icon;
                  const active = route.section === item.id;
                  return (
                    <button
                      key={item.id}
                      type="button"
                      onClick={() => go({ section: item.id })}
                      className={`flex h-9 w-full cursor-pointer items-center gap-2.5 rounded-lg px-2.5 text-[13.5px] ${
                        active
                          ? "bg-[var(--umami-sidebar-active)] font-medium text-foreground"
                          : "text-muted hover:bg-surface-secondary/70 hover:text-foreground"
                      }`}
                    >
                      <Icon className={`h-4 w-4 shrink-0 ${active ? "text-foreground" : "text-muted"}`} />
                      <span>{item.label}</span>
                    </button>
                  );
                })}
              </div>

              {websites.length > 0 && (
                <div className="flex flex-col gap-1">
                  <div className="px-2.5 pb-1 text-[11px] font-medium text-muted">快捷访问</div>
                  {websites.slice(0, 6).map((site) => (
                    <button
                      key={site.ID}
                      type="button"
                      onClick={() =>
                        go({
                          section: "websites",
                          websiteId: site.ID,
                          websiteTab: "overview",
                        })
                      }
                      className="flex h-8 w-full cursor-pointer items-center gap-2 rounded-lg px-2.5 text-left text-[13px] text-muted hover:bg-surface-secondary/70 hover:text-foreground"
                    >
                      <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-accent/80" />
                      <span className="truncate">{site.Name}</span>
                    </button>
                  ))}
                </div>
              )}
            </div>
          )}
        </nav>
      </div>

      {/* 底部用户身份与主题切换 */}
      <div className="flex items-center justify-between gap-2 px-3 py-3">
        <button
          type="button"
          onClick={() => go({ section: "settings" })}
          className="flex min-w-0 flex-1 cursor-pointer items-center gap-2.5 rounded-lg px-2 py-1.5 hover:bg-surface-secondary/70"
        >
          <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-accent/15 text-xs font-semibold uppercase text-accent">
            {username.slice(0, 1) || "U"}
          </span>
          <span className="truncate text-[13px] font-medium text-foreground">{username}</span>
        </button>

        <div className="flex items-center gap-1">
          <button
            type="button"
            onClick={onToggleDark}
            title={dark ? "切换浅色主题" : "切换深色主题"}
            aria-label={dark ? "切换浅色主题" : "切换深色主题"}
            className="flex h-8 w-8 cursor-pointer items-center justify-center rounded-lg text-muted hover:bg-surface-secondary hover:text-foreground"
          >
            {dark ? <SunIcon className="h-4 w-4" /> : <MoonIcon className="h-4 w-4" />}
          </button>
          <button
            type="button"
            onClick={onLogout}
            title="退出登录"
            aria-label="退出登录"
            className="flex h-8 w-8 cursor-pointer items-center justify-center rounded-lg text-muted hover:bg-surface-secondary hover:text-foreground"
          >
            <LogoutIcon className="h-4 w-4" />
          </button>
        </div>
      </div>
    </div>
  );

  return (
    <div className="flex min-h-screen w-full bg-background text-foreground">
      {/* 桌面端固定左侧栏 */}
      <aside className="sticky top-0 hidden h-screen w-[240px] shrink-0 border-r border-border lg:block">
        {renderSidebarContent()}
      </aside>

      {/* 移动端抽屉遮罩 */}
      {mobileOpen && (
        <div className="fixed inset-0 z-40 flex lg:hidden">
          <div className="fixed inset-0 bg-black/40" onClick={() => setMobileOpen(false)} />
          <aside className="relative z-50 h-full w-[260px] border-r border-border shadow-lg">
            {renderSidebarContent()}
          </aside>
        </div>
      )}

      {/* 主内容区域 */}
      <div className="flex min-w-0 flex-1 flex-col">
        {/* 移动端顶栏 */}
        <header className="sticky top-0 z-30 flex h-14 items-center justify-between border-b border-border bg-[var(--umami-sidebar-bg)] px-4 lg:hidden">
          <button
            type="button"
            aria-label="打开导航菜单"
            onClick={() => setMobileOpen(true)}
            className="rounded-lg p-1.5 text-foreground hover:bg-surface-secondary"
          >
            <MenuIcon className="h-5 w-5" />
          </button>
          <div className="flex items-center gap-2 font-bold tracking-tight">
            <UmamiLogoIcon className="h-5 w-5" />
            <span>umami</span>
          </div>
          <button
            type="button"
            aria-label={dark ? "切换浅色主题" : "切换深色主题"}
            onClick={onToggleDark}
            className="rounded-lg p-1.5 text-muted hover:bg-surface-secondary hover:text-foreground"
          >
            {dark ? <SunIcon className="h-4 w-4" /> : <MoonIcon className="h-4 w-4" />}
          </button>
        </header>

        <main className="mx-auto w-full max-w-[1280px] flex-1 px-5 py-8 sm:px-8">{children}</main>
      </div>
    </div>
  );
}

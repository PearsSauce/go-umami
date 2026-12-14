import { Avatar, Button } from "@heroui/react";
import { useState, type ReactNode } from "react";

import type { SystemRole, WebsiteItem } from "./apiClient";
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
  UserShieldIcon,
  UsersIcon,
} from "./icons";

export type GlobalSection = "websites" | "links" | "pixels" | "boards" | "teams" | "users" | "settings";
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
  userRole: SystemRole;
  dark: boolean;
  onToggleDark: () => void;
  onLogout: () => void;
  onNavigate: (next: AppRoute) => void;
  children: ReactNode;
}

const ROLE_DISPLAY: Record<SystemRole, string> = {
  admin: "管理员",
  user: "标准成员",
  "view-only": "只读访客",
};

const GLOBAL_NAV: { id: GlobalSection; label: string; icon: typeof GlobeIcon; adminOnly?: boolean }[] = [
  { id: "websites", label: "网站", icon: GlobeIcon },
  { id: "links", label: "短链", icon: LinkIcon },
  { id: "pixels", label: "像素", icon: PixelIcon },
  { id: "boards", label: "看板", icon: BoardIcon },
  { id: "teams", label: "团队", icon: UsersIcon },
  { id: "users", label: "用户", icon: UserShieldIcon, adminOnly: true },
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
  userRole,
  dark,
  onToggleDark,
  onLogout,
  onNavigate,
  children,
}: AppShellProps) {
  const [mobileOpen, setMobileOpen] = useState(false);

  const inWebsite = route.section === "websites" && Boolean(route.websiteId);
  const activeWebsite = websites.find((w) => w.ID === route.websiteId) ?? null;
  const visibleGlobalNav = GLOBAL_NAV.filter((item) => !item.adminOnly || userRole === "admin");

  const go = (next: AppRoute) => {
    setMobileOpen(false);
    onNavigate(next);
  };

  // HeroUI Design Taste：侧栏背景与画布一致配细边，选中项采用 surface 表面 + 轻投影凸显层次。
  const navBtnClass = (active: boolean) =>
    `flex h-9 w-full cursor-pointer items-center gap-2.5 rounded-xl px-3 text-[13.5px] ${
      active
        ? "bg-surface font-medium text-foreground shadow-sm ring-1 ring-border/50"
        : "text-muted hover:bg-surface/60 hover:text-foreground"
    }`;

  const renderSidebarContent = () => (
    <div className="flex h-full flex-col justify-between bg-background">
      <div className="flex min-h-0 flex-1 flex-col">
        {/* 品牌标识 */}
        <div className="flex h-16 items-center justify-between px-4">
          <button
            type="button"
            onClick={() => go({ section: "websites" })}
            className="flex cursor-pointer items-center gap-2.5 text-foreground"
          >
            <UmamiLogoIcon className="h-6 w-6" />
            <span className="text-[18px] font-bold tracking-tight">umami</span>
          </button>
          <button
            type="button"
            aria-label="关闭侧栏"
            onClick={() => setMobileOpen(false)}
            className="rounded-lg p-1.5 text-muted hover:bg-surface hover:text-foreground lg:hidden"
          >
            <CloseIcon className="h-4 w-4" />
          </button>
        </div>

        {/* 主导航列表 */}
        <nav className="flex-1 overflow-y-auto px-3 py-1" aria-label="主导航">
          {inWebsite && activeWebsite ? (
            <div className="flex flex-col gap-5">
              <div className="flex flex-col gap-2">
                <button
                  type="button"
                  onClick={() => go({ section: "websites" })}
                  className="inline-flex cursor-pointer items-center gap-1.5 px-2.5 py-1 text-xs font-medium text-muted hover:text-foreground"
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

              <div className="flex flex-col gap-1">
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
                      className={navBtnClass(active)}
                    >
                      <Icon className={`h-4 w-4 shrink-0 ${active ? "text-accent" : "text-muted"}`} />
                      <span>{item.label}</span>
                    </button>
                  );
                })}
              </div>

              <div className="flex flex-col gap-1 pt-2">
                <div className="px-3 pb-1 text-[11px] font-medium text-muted">工作区</div>
                {visibleGlobalNav
                  .filter((g) => g.id !== "websites")
                  .map((item) => {
                    const Icon = item.icon;
                    return (
                      <button
                        key={item.id}
                        type="button"
                        onClick={() => go({ section: item.id })}
                        className="flex h-8 w-full cursor-pointer items-center gap-2.5 rounded-xl px-3 text-[13px] text-muted hover:bg-surface/60 hover:text-foreground"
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
              <div className="flex flex-col gap-1">
                {visibleGlobalNav.map((item) => {
                  const Icon = item.icon;
                  const active = route.section === item.id;
                  return (
                    <button
                      key={item.id}
                      type="button"
                      onClick={() => go({ section: item.id })}
                      className={navBtnClass(active)}
                    >
                      <Icon className={`h-4 w-4 shrink-0 ${active ? "text-accent" : "text-muted"}`} />
                      <span>{item.label}</span>
                    </button>
                  );
                })}
              </div>

              {websites.length > 0 && (
                <div className="flex flex-col gap-1">
                  <div className="px-3 pb-1 text-[11px] font-medium text-muted">快捷访问</div>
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
                      className="flex h-8 w-full cursor-pointer items-center gap-2.5 rounded-xl px-3 text-left text-[13px] text-muted hover:bg-surface/60 hover:text-foreground"
                    >
                      <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-accent" />
                      <span className="truncate">{site.Name}</span>
                    </button>
                  ))}
                </div>
              )}
            </div>
          )}
        </nav>
      </div>

      {/* 底部用户身份与主题切换（遵循 HeroUI Design Taste：无多余分隔线，使用 HeroUI Avatar） */}
      <div className="flex items-center justify-between gap-2 px-3 py-3.5">
        <button
          type="button"
          onClick={() => go({ section: "settings" })}
          className="flex min-w-0 flex-1 cursor-pointer items-center gap-2.5 rounded-xl px-2 py-1.5 text-left hover:bg-surface/70"
        >
          <Avatar size="sm" color="accent" variant="soft">
            <Avatar.Fallback>{username.slice(0, 1).toUpperCase() || "U"}</Avatar.Fallback>
          </Avatar>
          <div className="min-w-0">
            <div className="truncate text-[13px] font-medium leading-tight text-foreground">{username}</div>
            <div className="truncate text-[11px] leading-tight text-muted">{ROLE_DISPLAY[userRole]}</div>
          </div>
        </button>

        <div className="flex items-center gap-1">
          <Button
            isIconOnly
            size="sm"
            variant="ghost"
            onPress={onToggleDark}
            aria-label={dark ? "切换浅色主题" : "切换深色主题"}
          >
            {dark ? <SunIcon className="h-4 w-4" /> : <MoonIcon className="h-4 w-4" />}
          </Button>
          <Button
            isIconOnly
            size="sm"
            variant="ghost"
            onPress={onLogout}
            aria-label="退出登录"
          >
            <LogoutIcon className="h-4 w-4" />
          </Button>
        </div>
      </div>
    </div>
  );

  return (
    <div className="flex min-h-screen w-full bg-background text-foreground">
      <aside className="sticky top-0 hidden h-screen w-[248px] shrink-0 border-r border-border/70 lg:block">
        {renderSidebarContent()}
      </aside>

      {mobileOpen && (
        <div className="fixed inset-0 z-40 flex lg:hidden">
          <div className="fixed inset-0 bg-black/45 backdrop-blur-[1px]" onClick={() => setMobileOpen(false)} />
          <aside className="relative z-50 h-full w-[264px] border-r border-border shadow-xl">
            {renderSidebarContent()}
          </aside>
        </div>
      )}

      <div className="flex min-w-0 flex-1 flex-col">
        <header className="sticky top-0 z-30 flex h-14 items-center justify-between border-b border-border/70 bg-background/90 px-4 backdrop-blur-sm lg:hidden">
          <Button isIconOnly size="sm" variant="ghost" aria-label="打开导航菜单" onPress={() => setMobileOpen(true)}>
            <MenuIcon className="h-5 w-5" />
          </Button>
          <div className="flex items-center gap-2 font-bold tracking-tight">
            <UmamiLogoIcon className="h-5 w-5" />
            <span>umami</span>
          </div>
          <Button
            isIconOnly
            size="sm"
            variant="ghost"
            aria-label={dark ? "切换浅色主题" : "切换深色主题"}
            onPress={onToggleDark}
          >
            {dark ? <SunIcon className="h-4 w-4" /> : <MoonIcon className="h-4 w-4" />}
          </Button>
        </header>

        <main className="mx-auto w-full max-w-[1280px] flex-1 px-5 py-8 sm:px-8">{children}</main>
      </div>
    </div>
  );
}

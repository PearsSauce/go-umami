import { Command } from "@heroui-pro/react/command";
import { Navbar } from "@heroui-pro/react/navbar";
import { Sidebar, useSidebar } from "@heroui-pro/react/sidebar";
import { Avatar, Button, Kbd, ListBox, Select, Tooltip } from "@heroui/react";
import { type ReactNode, useCallback, useEffect, useState } from "react";

import { DEFAULT_PUBLIC_SITE_SETTINGS, type PublicSiteSettings, type SystemRole, type WebsiteItem } from "./apiClient";
import { DATE_RANGE_OPTIONS, type DateRangePreset } from "./dateRange";
import { LAYOUT_CONTAINER_CLASS, resolveLayoutWidthTier } from "./layoutWidth";
import { BrandLogo, ComplianceFooter } from "./SiteBrand";
import {
  ActivityIcon,
  BoardIcon,
  BoltIcon,
  ChartBarIcon,
  ChevronLeftIcon,
  ClockIcon,
  FilterIcon,
  GlobeIcon,
  LinkIcon,
  LogoutIcon,
  MonitorIcon,
  MonitorPlayIcon,
  MoonIcon,
  PixelIcon,
  ReportIcon,
  SearchIcon,
  SettingsIcon,
  SunIcon,
  UserShieldIcon,
  UsersIcon,
} from "./icons";
import type { ThemeMode } from "./theme";
import { ThemeSwitcher } from "./ThemeSwitcher";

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
  displayName?: string;
  avatarUrl?: string;
  userRole: SystemRole;
  dark: boolean;
  themeMode: ThemeMode;
  siteSettings?: PublicSiteSettings;
  datePreset?: DateRangePreset;
  onDatePresetChange?: (preset: DateRangePreset) => void;
  onThemeModeChange: (mode: ThemeMode) => void;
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

interface AppShellInnerProps extends AppShellProps {
  commandOpen: boolean;
  onCommandOpenChange: (open: boolean) => void;
}

function AppShellInner({
  route,
  websites,
  username,
  displayName,
  avatarUrl,
  userRole,
  themeMode,
  siteSettings = DEFAULT_PUBLIC_SITE_SETTINGS,
  datePreset,
  onDatePresetChange,
  onThemeModeChange,
  onLogout,
  onNavigate,
  commandOpen,
  onCommandOpenChange,
  children,
}: AppShellInnerProps) {
  const { isOpen, isMobile, toggleSidebar, setMobileOpen } = useSidebar();
  const [cmdQuery, setCmdQuery] = useState("");

  const expanded = isMobile || isOpen;
  const siteName = siteSettings.site_name?.trim() || "Umami";
  const layoutTier = resolveLayoutWidthTier(route);
  const inWebsite = route.section === "websites" && Boolean(route.websiteId);
  const activeWebsite = websites.find((w) => w.ID === route.websiteId) ?? null;
  const fallbackWebsite = activeWebsite ?? websites[0] ?? null;
  const visibleGlobalNav = GLOBAL_NAV.filter((item) => !item.adminOnly || userRole === "admin");

  const go = useCallback(
    (next: AppRoute) => {
      setMobileOpen(false);
      onNavigate(next);
    },
    [onNavigate, setMobileOpen],
  );

  const handleCommandOpenChange = useCallback(
    (nextOpen: boolean) => {
      if (!nextOpen) {
        setCmdQuery("");
      }
      onCommandOpenChange(nextOpen);
    },
    [onCommandOpenChange],
  );

  const handleCommandAction = useCallback(
    (rawKey: string) => {
      handleCommandOpenChange(false);

      if (rawKey.startsWith("site:")) {
        const siteId = rawKey.slice("site:".length);
        go({ section: "websites", websiteId: siteId, websiteTab: "overview" });
        return;
      }

      if (rawKey.startsWith("tab:")) {
        const tab = rawKey.slice("tab:".length) as WebsiteSubTab;
        if (fallbackWebsite) {
          go({ section: "websites", websiteId: fallbackWebsite.ID, websiteTab: tab });
        }
        return;
      }

      if (rawKey.startsWith("global:")) {
        const section = rawKey.slice("global:".length) as GlobalSection;
        go({ section });
        return;
      }

      if (rawKey.startsWith("range:")) {
        const preset = rawKey.slice("range:".length) as DateRangePreset;
        onDatePresetChange?.(preset);
        return;
      }

      if (rawKey === "action:theme:auto") {
        onThemeModeChange("auto");
        return;
      }

      if (rawKey === "action:theme:light") {
        onThemeModeChange("light");
        return;
      }

      if (rawKey === "action:theme:dark") {
        onThemeModeChange("dark");
        return;
      }

      if (rawKey === "action:sidebar") {
        toggleSidebar();
        return;
      }

      if (rawKey === "action:logout") {
        onLogout();
      }
    },
    [fallbackWebsite, go, handleCommandOpenChange, onDatePresetChange, onLogout, onThemeModeChange, toggleSidebar],
  );

  const renderNavigationBody = () => (
    <>
      <Sidebar.Header>
        <div className="flex w-full items-center justify-between gap-1">
          <Button
            variant="ghost"
            onPress={() => go({ section: "websites" })}
            aria-label="返回网站列表"
            className={`h-9 min-w-0 text-foreground ${expanded ? "max-w-[180px] gap-2 px-1.5" : "w-9 justify-center p-0"}`}
          >
            <BrandLogo logoUrl={siteSettings.site_logo_url} siteName={siteName} className="h-6 w-6" />
            <span data-sidebar="label" className="truncate text-[16px] font-semibold tracking-tight">
              {siteName}
            </span>
          </Button>
          {expanded && !isMobile && (
            <Tooltip delay={0}>
              <Sidebar.Trigger aria-label="折叠侧边栏 (⌘B)" />
              <Tooltip.Content>
                <p>折叠侧边栏 (⌘B)</p>
              </Tooltip.Content>
            </Tooltip>
          )}
        </div>

        {expanded ? (
          <Button
            fullWidth
            size="sm"
            variant="secondary"
            onPress={() => handleCommandOpenChange(true)}
            aria-label="打开快捷命令面板 (⌘K)"
            className="h-8 justify-between px-2.5 text-xs font-normal text-muted"
          >
            <span className="inline-flex items-center gap-2">
              <SearchIcon className="h-3.5 w-3.5 shrink-0" />
              <span>快速跳转...</span>
            </span>
            <Kbd>
              <Kbd.Abbr keyValue="command" />
              <Kbd.Content>K</Kbd.Content>
            </Kbd>
          </Button>
        ) : (
          <div className="flex flex-col items-center gap-1">
            <Tooltip delay={0}>
              <Sidebar.Trigger aria-label="展开侧边栏 (⌘B)" />
              <Tooltip.Content placement="right">
                <p>展开侧边栏 (⌘B)</p>
              </Tooltip.Content>
            </Tooltip>
            <Tooltip delay={0}>
              <Button
                isIconOnly
                size="sm"
                variant="ghost"
                onPress={() => handleCommandOpenChange(true)}
                aria-label="打开快捷命令面板 (⌘K)"
              >
                <SearchIcon className="h-4 w-4" />
              </Button>
              <Tooltip.Content placement="right">
                <p>快捷命令面板 (⌘K)</p>
              </Tooltip.Content>
            </Tooltip>
          </div>
        )}
      </Sidebar.Header>

      <Sidebar.Content>
        {inWebsite && activeWebsite ? (
          <>
            <Sidebar.Group>
              <Sidebar.Menu aria-label="返回站点列表">
                <Sidebar.MenuItem
                  id="back-websites"
                  textValue="所有网站"
                  tooltip="所有网站"
                  onAction={() => go({ section: "websites" })}
                >
                  <Sidebar.MenuIcon>
                    <ChevronLeftIcon className="h-4 w-4" />
                  </Sidebar.MenuIcon>
                  <Sidebar.MenuLabel>所有网站</Sidebar.MenuLabel>
                </Sidebar.MenuItem>
              </Sidebar.Menu>

              {expanded && (
                <div className="px-1 pt-1">
                  <Select
                    aria-label="切换网站"
                    fullWidth
                    variant="secondary"
                    value={activeWebsite.ID}
                    onChange={(k) => {
                      if (k != null) {
                        go({
                          section: "websites",
                          websiteId: String(k),
                          websiteTab: route.websiteTab ?? "overview",
                        });
                      }
                    }}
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
                </div>
              )}
            </Sidebar.Group>

            <Sidebar.Group>
              <Sidebar.GroupLabel>站点分析</Sidebar.GroupLabel>
              <Sidebar.Menu aria-label="站点分析导航">
                {WEBSITE_NAV.map((item) => {
                  const Icon = item.icon;
                  const active = (route.websiteTab ?? "overview") === item.id;
                  return (
                    <Sidebar.MenuItem
                      key={item.id}
                      id={`site-nav-${item.id}`}
                      textValue={item.label}
                      tooltip={item.label}
                      isCurrent={active}
                      onAction={() =>
                        go({
                          section: "websites",
                          websiteId: activeWebsite.ID,
                          websiteTab: item.id,
                        })
                      }
                    >
                      <Sidebar.MenuIcon>
                        <Icon className={active ? "text-accent" : undefined} />
                      </Sidebar.MenuIcon>
                      <Sidebar.MenuLabel>{item.label}</Sidebar.MenuLabel>
                    </Sidebar.MenuItem>
                  );
                })}
              </Sidebar.Menu>
            </Sidebar.Group>

            <Sidebar.Separator />

            <Sidebar.Group>
              <Sidebar.GroupLabel>工作区</Sidebar.GroupLabel>
              <Sidebar.Menu aria-label="工作区导航">
                {visibleGlobalNav
                  .filter((g) => g.id !== "websites")
                  .map((item) => {
                    const Icon = item.icon;
                    return (
                      <Sidebar.MenuItem
                        key={item.id}
                        id={`ws-nav-${item.id}`}
                        textValue={item.label}
                        tooltip={item.label}
                        onAction={() => go({ section: item.id })}
                      >
                        <Sidebar.MenuIcon>
                          <Icon />
                        </Sidebar.MenuIcon>
                        <Sidebar.MenuLabel>{item.label}</Sidebar.MenuLabel>
                      </Sidebar.MenuItem>
                    );
                  })}
              </Sidebar.Menu>
            </Sidebar.Group>
          </>
        ) : (
          <>
            <Sidebar.Group>
              <Sidebar.GroupLabel>工作区</Sidebar.GroupLabel>
              <Sidebar.Menu aria-label="主导航">
                {visibleGlobalNav.map((item) => {
                  const Icon = item.icon;
                  const active = route.section === item.id;
                  return (
                    <Sidebar.MenuItem
                      key={item.id}
                      id={`global-nav-${item.id}`}
                      textValue={item.label}
                      tooltip={item.label}
                      isCurrent={active}
                      onAction={() => go({ section: item.id })}
                    >
                      <Sidebar.MenuIcon>
                        <Icon className={active ? "text-accent" : undefined} />
                      </Sidebar.MenuIcon>
                      <Sidebar.MenuLabel>{item.label}</Sidebar.MenuLabel>
                    </Sidebar.MenuItem>
                  );
                })}
              </Sidebar.Menu>
            </Sidebar.Group>

            {websites.length > 0 && (
              <>
                <Sidebar.Separator />
                <Sidebar.Group>
                  <Sidebar.GroupLabel>快捷访问</Sidebar.GroupLabel>
                  <Sidebar.Menu aria-label="站点快捷访问">
                    {websites.slice(0, 6).map((site) => (
                      <Sidebar.MenuItem
                        key={site.ID}
                        id={`quick-site-${site.ID}`}
                        textValue={site.Name}
                        tooltip={site.Name}
                        onAction={() =>
                          go({
                            section: "websites",
                            websiteId: site.ID,
                            websiteTab: "overview",
                          })
                        }
                      >
                        <Sidebar.MenuIcon>
                          <span className="h-2 w-2 rounded-full bg-accent" />
                        </Sidebar.MenuIcon>
                        <Sidebar.MenuLabel>{site.Name}</Sidebar.MenuLabel>
                      </Sidebar.MenuItem>
                    ))}
                  </Sidebar.Menu>
                </Sidebar.Group>
              </>
            )}
          </>
        )}
      </Sidebar.Content>

      <Sidebar.Footer>
        {expanded ? (
          <div className="flex items-center justify-between gap-1.5">
            <Button
              variant="ghost"
              onPress={() => go({ section: "settings" })}
              className="h-auto min-w-0 flex-1 justify-start gap-2.5 px-1.5 py-1 text-left"
            >
              <Avatar size="sm" color="accent" variant="soft">
                {avatarUrl ? <Avatar.Image src={avatarUrl} alt={displayName || username} /> : null}
                <Avatar.Fallback>{(displayName || username).slice(0, 1).toUpperCase() || "U"}</Avatar.Fallback>
              </Avatar>
              <div className="min-w-0">
                <div className="truncate text-[13px] font-medium leading-tight text-foreground">
                  {displayName || username}
                </div>
                <div className="truncate text-[11px] leading-tight text-muted">{ROLE_DISPLAY[userRole]}</div>
              </div>
            </Button>

            <div className="flex items-center gap-0.5">
              <ThemeSwitcher mode={themeMode} onChange={onThemeModeChange} variant="ghost" placement="top end" />

              <Tooltip delay={0}>
                <Button isIconOnly size="sm" variant="ghost" onPress={onLogout} aria-label="退出登录">
                  <LogoutIcon className="h-4 w-4" />
                </Button>
                <Tooltip.Content>
                  <p>退出登录</p>
                </Tooltip.Content>
              </Tooltip>
            </div>
          </div>
        ) : (
          <div className="flex flex-col items-center gap-1.5">
            <Tooltip delay={0}>
              <Button
                isIconOnly
                size="sm"
                variant="ghost"
                onPress={() => go({ section: "settings" })}
                aria-label="个人设置"
              >
                <Avatar size="sm" color="accent" variant="soft">
                  {avatarUrl ? <Avatar.Image src={avatarUrl} alt={displayName || username} /> : null}
                  <Avatar.Fallback>{(displayName || username).slice(0, 1).toUpperCase() || "U"}</Avatar.Fallback>
                </Avatar>
              </Button>
              <Tooltip.Content placement="right">
                <p>
                  {displayName || username} ({ROLE_DISPLAY[userRole]})
                </p>
              </Tooltip.Content>
            </Tooltip>
            <ThemeSwitcher mode={themeMode} onChange={onThemeModeChange} variant="ghost" placement="right" />
            <Tooltip delay={0}>
              <Button isIconOnly size="sm" variant="ghost" onPress={onLogout} aria-label="退出登录">
                <LogoutIcon className="h-4 w-4" />
              </Button>
              <Tooltip.Content placement="right">
                <p>退出登录</p>
              </Tooltip.Content>
            </Tooltip>
          </div>
        )}
      </Sidebar.Footer>
    </>
  );

  return (
    <>
      <Sidebar>
        {renderNavigationBody()}
        <Sidebar.Rail aria-label="切换侧边栏宽度" />
      </Sidebar>

      <Sidebar.Mobile aria-label="移动端导航菜单">{renderNavigationBody()}</Sidebar.Mobile>

      <Sidebar.Main className="bg-background text-foreground">
        <div className="sticky top-0 z-30 md:hidden">
          <Navbar
            position="static"
            maxWidth="full"
            height="3.5rem"
            className="border-b border-border/70 bg-background/90 backdrop-blur-sm"
          >
            <Navbar.Header className="px-4">
              <Navbar.Content>
                <Sidebar.Trigger aria-label="打开导航菜单" />
              </Navbar.Content>
              <Navbar.Spacer />
              <Navbar.Brand className="min-w-0 gap-2 font-semibold tracking-tight">
                <BrandLogo logoUrl={siteSettings.site_logo_url} siteName={siteName} className="h-6 w-6" />
                <span className="truncate">{siteName}</span>
              </Navbar.Brand>
              <Navbar.Spacer />
              <Navbar.Content className="gap-1">
                <Button
                  isIconOnly
                  size="sm"
                  variant="ghost"
                  aria-label="打开快捷命令面板"
                  onPress={() => handleCommandOpenChange(true)}
                >
                  <SearchIcon className="h-4 w-4" />
                </Button>
                <ThemeSwitcher mode={themeMode} onChange={onThemeModeChange} variant="ghost" placement="bottom end" />
              </Navbar.Content>
            </Navbar.Header>
          </Navbar>
        </div>

        <div
          data-layout-tier={layoutTier}
          className={`mx-auto flex w-full ${LAYOUT_CONTAINER_CLASS[layoutTier]} flex-1 flex-col px-5 py-8 sm:px-8`}
        >
          <div className="flex-1">{children}</div>
          <ComplianceFooter siteSettings={siteSettings} className="mt-12 border-t border-border/50 pt-5" />
        </div>
      </Sidebar.Main>

      <Command>
        <Command.Backdrop isOpen={commandOpen} onOpenChange={handleCommandOpenChange} variant="blur">
          <Command.Container size="md">
            <Command.Dialog
              aria-label="快捷命令面板"
              inputValue={cmdQuery}
              onInputChange={setCmdQuery}
            >
              <Command.InputGroup>
                <Command.InputGroup.Prefix>
                  <SearchIcon className="h-4 w-4" />
                </Command.InputGroup.Prefix>
                <Command.InputGroup.Input placeholder="搜索网站、页面、时间范围或快捷操作..." />
                <Command.InputGroup.ClearButton />
              </Command.InputGroup>

              <Command.List
                onAction={(key) => handleCommandAction(String(key))}
                renderEmptyState={() => "未找到匹配的命令或网站"}
              >
                {websites.length > 0 && (
                  <Command.Group heading="网站">
                    {websites.map((site) => (
                      <Command.Item
                        key={`site:${site.ID}`}
                        id={`site:${site.ID}`}
                        textValue={`${site.Name} ${site.Domain} 网站`}
                      >
                        <GlobeIcon className="h-4 w-4" />
                        <span className="truncate">{site.Name}</span>
                        <span className="ml-auto truncate text-xs text-muted">{site.Domain}</span>
                      </Command.Item>
                    ))}
                  </Command.Group>
                )}

                {fallbackWebsite && (
                  <>
                    <Command.Separator />
                    <Command.Group heading={`站点视图 · ${fallbackWebsite.Name}`}>
                      {WEBSITE_NAV.map((tab) => {
                        const Icon = tab.icon;
                        return (
                          <Command.Item
                            key={`tab:${tab.id}`}
                            id={`tab:${tab.id}`}
                            textValue={`${tab.label} ${fallbackWebsite.Name} ${tab.id}`}
                          >
                            <Icon className="h-4 w-4" />
                            <span>{tab.label}</span>
                            <span className="ml-auto text-xs text-muted">{fallbackWebsite.Name}</span>
                          </Command.Item>
                        );
                      })}
                    </Command.Group>
                  </>
                )}

                <Command.Separator />
                <Command.Group heading="工作区导航">
                  {visibleGlobalNav.map((nav) => {
                    const Icon = nav.icon;
                    return (
                      <Command.Item
                        key={`global:${nav.id}`}
                        id={`global:${nav.id}`}
                        textValue={`${nav.label} ${nav.id}`}
                      >
                        <Icon className="h-4 w-4" />
                        <span>{nav.label}</span>
                      </Command.Item>
                    );
                  })}
                </Command.Group>

                {onDatePresetChange && (
                  <>
                    <Command.Separator />
                    <Command.Group heading="时间范围">
                      {DATE_RANGE_OPTIONS.filter((opt) => opt.id !== "custom").map((opt) => (
                        <Command.Item
                          key={`range:${opt.id}`}
                          id={`range:${opt.id}`}
                          textValue={`时间范围 ${opt.label} ${opt.id}`}
                        >
                          <ClockIcon className="h-4 w-4" />
                          <span>{opt.label}</span>
                          {datePreset === opt.id && <span className="ml-auto text-xs text-accent">当前</span>}
                        </Command.Item>
                      ))}
                    </Command.Group>
                  </>
                )}

                <Command.Separator />
                <Command.Group heading="界面与账号操作">
                  <Command.Item id="action:theme:auto" textValue="切换主题 自动 跟随系统 theme auto system">
                    <MonitorIcon className="h-4 w-4" />
                    <span>主题：自动（跟随系统）</span>
                    {themeMode === "auto" && <span className="ml-auto text-xs text-accent">当前</span>}
                  </Command.Item>
                  <Command.Item id="action:theme:light" textValue="切换主题 浅色 theme light">
                    <SunIcon className="h-4 w-4" />
                    <span>主题：浅色</span>
                    {themeMode === "light" && <span className="ml-auto text-xs text-accent">当前</span>}
                  </Command.Item>
                  <Command.Item id="action:theme:dark" textValue="切换主题 深色 theme dark">
                    <MoonIcon className="h-4 w-4" />
                    <span>主题：深色</span>
                    {themeMode === "dark" && <span className="ml-auto text-xs text-accent">当前</span>}
                  </Command.Item>
                  <Command.Item id="action:sidebar" textValue="折叠 展开 侧边栏 sidebar">
                    <BoardIcon className="h-4 w-4" />
                    <span>{isOpen ? "折叠侧边栏为图标轨" : "展开完整侧边栏"}</span>
                    <kbd>⌘B</kbd>
                  </Command.Item>
                  <Command.Item id="action:logout" textValue="退出登录 logout sign out">
                    <LogoutIcon className="h-4 w-4" />
                    <span>退出当前账号登录</span>
                  </Command.Item>
                </Command.Group>
              </Command.List>

              <Command.Footer>
                <span>↑↓ 选择</span>
                <span>↵ 执行</span>
                <span className="ml-auto">⌘K 呼出 · ESC 关闭</span>
              </Command.Footer>
            </Command.Dialog>
          </Command.Container>
        </Command.Backdrop>
      </Command>
    </>
  );
}

function readInitialSidebarOpen(): boolean {
  if (typeof document === "undefined") return true;
  const match = /(?:^|;\s*)sidebar_state=(true|false)/.exec(document.cookie);
  return match ? match[1] === "true" : true;
}

export function AppShell(props: AppShellProps) {
  const [commandOpen, setCommandOpen] = useState(false);
  const [initialOpen] = useState<boolean>(readInitialSidebarOpen);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setCommandOpen((prev) => !prev);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  return (
    <Sidebar.Provider collapsible="icon" toggleShortcut="mod+b" defaultOpen={initialOpen}>
      <AppShellInner {...props} commandOpen={commandOpen} onCommandOpenChange={setCommandOpen} />
    </Sidebar.Provider>
  );
}

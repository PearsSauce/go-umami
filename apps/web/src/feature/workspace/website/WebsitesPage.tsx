import { AreaChart } from "@heroui-pro/react/area-chart";
import { CodeBlock } from "@heroui-pro/react/code-block";
import { KPI } from "@heroui-pro/react/kpi";
import { KPIGroup } from "@heroui-pro/react/kpi-group";
import {
  Alert,
  Button,
  Card,
  Chip,
  EmptyState,
  Form,
  Input,
  Label,
  Link,
  ListBox,
  Modal,
  SearchField,
  Select,
  Skeleton,
  Spinner,
  Surface,
  Table,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  Tooltip,
  toast,
} from "@heroui/react";
import { type FormEvent, useEffect, useId, useMemo, useState } from "react";

import {
  adminListUsers,
  adminTransferWebsite,
  adminUpdateWebsite,
  createWebsite,
  fetchActiveVisitors,
  fetchOverviewStats,
  fetchOverviewTimeSeries,
  fetchWebsiteLifetime,
  listAdminTeams,
  type SystemRole,
  type TeamAdminView,
  updateWebsite,
  type UserProfile,
  type WebsiteItem,
} from "../../../shared/apiClient";
import {
  buildDateWindow,
  formatExactNumber,
  formatShortNumber,
  TIMEZONE_OPTIONS,
} from "../../../shared/dateRange";
import { CodeIcon, EditIcon, GlobeIcon, PlusIcon, SettingsIcon } from "../../../shared/icons";

export interface WebsitesPageProps {
  token: string;
  userRole: SystemRole;
  currentUserId?: string;
  websites: WebsiteItem[];
  adminWebsites?: WebsiteItem[];
  adminWebsitesTotal?: number;
  defaultTimezone?: string;
  siteUrl?: string;
  onRefresh: () => Promise<void>;
  onWebsiteUpdated: (updated: WebsiteItem) => void;
  onOpenWebsite: (websiteId: string, tab?: "overview" | "settings") => void;
}

interface WebsiteMicroStat {
  loading: boolean;
  visitors: number;
  pageviews: number;
  lifetimeVisitors: number;
  lifetimePageviews: number;
  active: number;
  series: Record<string, string | number>[];
}

function SiteSparkline({ data, siteId }: { data: Record<string, string | number>[]; siteId: string }) {
  const uid = useId().replace(/:/g, "");
  const gradId = `spark-${uid}-${siteId.slice(0, 6)}`;
  const hasTraffic = data.some((pt) => Number(pt.visitors ?? 0) > 0);
  if (data.length === 0 || !hasTraffic) {
    return <span className="whitespace-nowrap text-[11px] text-muted">暂无趋势</span>;
  }
  return (
    <div className="w-[84px]">
      <AreaChart
        aria-label="近 7 天访客趋势迷你图"
        data={data}
        width={84}
        height={32}
        margin={{ top: 4, right: 2, bottom: 2, left: 2 }}
      >
        <defs>
          <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor="var(--umami-chart-uv)" stopOpacity={0.35} />
            <stop offset="100%" stopColor="var(--umami-chart-uv)" stopOpacity={0.02} />
          </linearGradient>
        </defs>
        <AreaChart.Area
          type="monotone"
          dataKey="visitors"
          stroke="var(--umami-chart-uv)"
          fill={`url(#${gradId})`}
          strokeWidth={1.75}
          isAnimationActive={false}
        />
      </AreaChart>
    </div>
  );
}

export function WebsitesPage({
  token,
  userRole,
  currentUserId = "",
  websites,
  adminWebsites = [],
  adminWebsitesTotal = 0,
  defaultTimezone = "Asia/Shanghai",
  siteUrl = "",
  onRefresh,
  onWebsiteUpdated,
  onOpenWebsite,
}: WebsitesPageProps) {
  const isAdmin = userRole === "admin";
  // 方案 1A：管理员默认落在「全站托管」视角，可一键切回「我的网站」。
  const [scope, setScope] = useState<"all" | "mine">(() => (isAdmin ? "all" : "mine"));
  const [ownerFilter, setOwnerFilter] = useState<string>("all");
  const [ownershipTypeFilter, setOwnershipTypeFilter] = useState<"all" | "personal" | "team">("all");
  const [query, setQuery] = useState("");
  const [createOpen, setCreateOpen] = useState(false);
  const [editingSite, setEditingSite] = useState<WebsiteItem | null>(null);
  const [codeModalSite, setCodeModalSite] = useState<WebsiteItem | null>(null);
  const [transferSite, setTransferSite] = useState<WebsiteItem | null>(null);
  const [transferUsers, setTransferUsers] = useState<UserProfile[]>([]);
  const [transferTeams, setTransferTeams] = useState<TeamAdminView[]>([]);
  const [transferUserId, setTransferUserId] = useState<string>("");
  const [transferTeamId, setTransferTeamId] = useState<string>("__personal__");
  const [transferLoading, setTransferLoading] = useState(false);
  const [transferSaving, setTransferSaving] = useState(false);
  const [transferError, setTransferError] = useState<string | null>(null);

  useEffect(() => {
    if (!isAdmin) {
      setScope("mine");
    }
  }, [isAdmin]);

  const myWebsiteIdSet = useMemo(() => new Set(websites.map((w) => w.ID)), [websites]);
  const activeSites = useMemo(
    () => (isAdmin && scope === "all" ? adminWebsites : websites),
    [isAdmin, scope, adminWebsites, websites],
  );

  const ownerOptions = useMemo(() => {
    if (!isAdmin || scope !== "all") return [];
    const seen = new Map<string, string>();
    for (const s of adminWebsites) {
      if (!s.UserID) continue;
      if (!seen.has(s.UserID)) {
        const label = s.owner_display_name || s.owner_username || s.UserID.slice(0, 8);
        seen.set(s.UserID, s.owner_email ? `${label} (${s.owner_email})` : label);
      }
    }
    return [...seen.entries()].map(([id, label]) => ({ id, label }));
  }, [isAdmin, scope, adminWebsites]);

  const [name, setName] = useState("");
  const [domain, setDomain] = useState("");
  const [timezone, setTimezone] = useState(defaultTimezone || "Asia/Shanghai");

  useEffect(() => {
    if (!createOpen && !editingSite && defaultTimezone) {
      setTimezone(defaultTimezone);
    }
  }, [createOpen, editingSite, defaultTimezone]);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [microStats, setMicroStats] = useState<Record<string, WebsiteMicroStat>>({});

  const canWrite = userRole !== "view-only";

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return activeSites.filter((w) => {
      if (isAdmin && scope === "all") {
        if (ownerFilter !== "all" && w.UserID !== ownerFilter) return false;
        if (ownershipTypeFilter === "personal" && w.TeamID) return false;
        if (ownershipTypeFilter === "team" && !w.TeamID) return false;
      }
      if (!q) return true;
      return (
        w.Name.toLowerCase().includes(q) ||
        w.Domain.toLowerCase().includes(q) ||
        (w.owner_username || "").toLowerCase().includes(q) ||
        (w.owner_display_name || "").toLowerCase().includes(q) ||
        (w.owner_email || "").toLowerCase().includes(q) ||
        (w.team_name || "").toLowerCase().includes(q)
      );
    });
  }, [activeSites, isAdmin, scope, ownerFilter, ownershipTypeFilter, query]);

  // 并发受控拉取各站点近 7 天访客/浏览量微统计、实时在线与迷你趋势，列表首屏立即渲染骨架占位。
  const siteSignature = useMemo(
    () => activeSites.slice(0, 24).map((w) => `${w.ID}:${w.ReportTimezone || "UTC"}`).join("|"),
    [activeSites],
  );

  useEffect(() => {
    const targets = activeSites.slice(0, 24);
    if (targets.length === 0) {
      setMicroStats({});
      return;
    }

    let cancelled = false;
    setMicroStats((prev) => {
      const next: Record<string, WebsiteMicroStat> = {};
      for (const site of targets) {
        next[site.ID] = prev[site.ID] ?? {
          loading: true,
          visitors: 0,
          pageviews: 0,
          lifetimeVisitors: 0,
          lifetimePageviews: 0,
          active: 0,
          series: [],
        };
      }
      return next;
    });

    const loadBatch = async () => {
      const concurrency = 4;
      let cursor = 0;
      const runWorker = async () => {
        while (cursor < targets.length && !cancelled) {
          const site = targets[cursor++];
          const tz = site.ReportTimezone || "Asia/Shanghai";
          const win = buildDateWindow("7d", tz);
          const [stRes, actRes, tsRes, ltRes] = await Promise.allSettled([
            fetchOverviewStats(token, site.ID, { ...win, tz }),
            fetchActiveVisitors(token, site.ID),
            fetchOverviewTimeSeries(token, site.ID, { ...win, tz }),
            fetchWebsiteLifetime(token, site.ID),
          ]);
          if (cancelled) return;
          setMicroStats((prev) => ({
            ...prev,
            [site.ID]: {
              loading: false,
              visitors: stRes.status === "fulfilled" ? stRes.value.visitors : 0,
              pageviews: stRes.status === "fulfilled" ? stRes.value.pageviews : 0,
              lifetimeVisitors: ltRes.status === "fulfilled" ? ltRes.value.visitors : 0,
              lifetimePageviews: ltRes.status === "fulfilled" ? ltRes.value.pageviews : 0,
              active: actRes.status === "fulfilled" ? actRes.value.visitors : 0,
              series:
                tsRes.status === "fulfilled"
                  ? tsRes.value.series.map((pt) => ({ date: pt.date, visitors: pt.visitors }))
                  : [],
            },
          }));
        }
      };
      await Promise.all(Array.from({ length: Math.min(concurrency, targets.length) }, () => runWorker()));
    };

    void loadBatch();
    return () => {
      cancelled = true;
    };
  }, [token, siteSignature, activeSites]);

  const aggregateSummary = useMemo(() => {
    let totalVisitors = 0;
    let totalPageviews = 0;
    let totalActive = 0;
    let anyLoading = false;
    for (const site of activeSites.slice(0, 24)) {
      const st = microStats[site.ID];
      if (!st || st.loading) {
        anyLoading = true;
        continue;
      }
      totalVisitors += st.visitors;
      totalPageviews += st.pageviews;
      totalActive += st.active;
    }
    return { totalVisitors, totalPageviews, totalActive, anyLoading };
  }, [activeSites, microStats]);

  const openTransferModal = async (site: WebsiteItem) => {
    setCreateOpen(false);
    setEditingSite(null);
    setTransferSite(site);
    setTransferUserId(site.UserID || "");
    setTransferTeamId(site.TeamID || "__personal__");
    setTransferError(null);
    setTransferLoading(true);
    try {
      const [uRes, tRes] = await Promise.all([adminListUsers(token, { limit: 200 }), listAdminTeams(token, 100, 0)]);
      setTransferUsers(uRes.items.filter((u) => !u.disabled));
      setTransferTeams(tRes.items);
    } catch (err) {
      setTransferError(err instanceof Error ? err.message : "加载用户与团队列表失败");
    } finally {
      setTransferLoading(false);
    }
  };

  const handleConfirmTransfer = async (e: FormEvent) => {
    e.preventDefault();
    if (!transferSite || !transferUserId) {
      setTransferError("请选择目标归属用户");
      return;
    }
    setTransferSaving(true);
    setTransferError(null);
    try {
      const updated = await adminTransferWebsite(token, transferSite.ID, {
        user_id: transferUserId,
        team_id: transferTeamId === "__personal__" ? null : transferTeamId,
      });
      onWebsiteUpdated(updated);
      await onRefresh();
      toast.success(`已将网站「${updated.Name}」过户至 ${updated.owner_display_name || updated.owner_username || "目标用户"}`);
      setTransferSite(null);
    } catch (err) {
      setTransferError(err instanceof Error ? err.message : "过户站点失败");
    } finally {
      setTransferSaving(false);
    }
  };

  const openCreateModal = () => {
    setEditingSite(null);
    setName("");
    setDomain("");
    setTimezone("Asia/Shanghai");
    setError(null);
    setCreateOpen(true);
  };

  const openEditModal = (site: WebsiteItem) => {
    setEditingSite(site);
    setName(site.Name);
    setDomain(site.Domain);
    setTimezone(site.ReportTimezone || "Asia/Shanghai");
    setError(null);
    setCreateOpen(true);
  };

  const timezoneChoices = useMemo(() => {
    if (TIMEZONE_OPTIONS.some((tz) => tz.id === timezone)) {
      return TIMEZONE_OPTIONS;
    }
    return [{ id: timezone, label: timezone }, ...TIMEZONE_OPTIONS];
  }, [timezone]);

  const handleSubmitForm = async (e: FormEvent) => {
    e.preventDefault();
    const cleanDomain = domain.trim().replace(/^https?:\/\//i, "").replace(/\/+$/, "");
    if (!name.trim() || !cleanDomain) {
      setError("请填写网站名称与域名");
      return;
    }
    setSaving(true);
    setError(null);
    try {
      if (editingSite) {
        const useAdminApi = isAdmin && !myWebsiteIdSet.has(editingSite.ID);
        const updated = useAdminApi
          ? await adminUpdateWebsite(token, editingSite.ID, {
              name: name.trim(),
              domain: cleanDomain,
              report_timezone: timezone,
            })
          : await updateWebsite(token, editingSite.ID, {
              name: name.trim(),
              domain: cleanDomain,
              report_timezone: timezone,
            });
        onWebsiteUpdated(updated);
        toast.success(`已更新网站「${updated.Name}」`);
      } else {
        await createWebsite(token, {
          name: name.trim(),
          domain: cleanDomain,
          report_timezone: timezone,
        });
        await onRefresh();
        toast.success(`已添加网站「${name.trim()}」`);
      }
      setName("");
      setDomain("");
      setEditingSite(null);
      setCreateOpen(false);
    } catch (err) {
      setError(err instanceof Error ? err.message : editingSite ? "更新网站失败" : "添加网站失败");
    } finally {
      setSaving(false);
    }
  };

  const buildTrackingScript = (site: WebsiteItem) => {
    const base = (siteUrl || window.location.origin).replace(/\/+$/, "");
    return `<script defer src="${base}/script.js" data-website-id="${site.ID}"></script>`;
  };

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div className="min-w-0">
          <h1 className="text-2xl font-semibold tracking-tight text-foreground">网站</h1>
          <p className="mt-0.5 text-xs text-muted">
            {isAdmin && scope === "all"
              ? "全站托管站点总览，支持按归属筛选、只读巡检报表与平台过户治理"
              : "集中查看各站点近 7 天访问热度、实时在线人数与快速配置入口"}
          </p>
        </div>
        <div className="flex shrink-0 flex-wrap items-center gap-2.5">
          {isAdmin && (
            <ToggleButtonGroup
              size="sm"
              selectionMode="single"
              disallowEmptySelection
              aria-label="站点视角切换"
              selectedKeys={new Set([scope])}
              onSelectionChange={(keys) => {
                const next = [...keys][0];
                if (next === "all" || next === "mine") {
                  setScope(next);
                  setOwnerFilter("all");
                  setOwnershipTypeFilter("all");
                }
              }}
            >
              <ToggleButton id="all">全站托管（{adminWebsitesTotal || adminWebsites.length}）</ToggleButton>
              <ToggleButton id="mine">我的网站（{websites.length}）</ToggleButton>
            </ToggleButtonGroup>
          )}

          {!(isAdmin && scope === "all") && (
            <SearchField
              aria-label="搜索网站"
              value={query}
              onChange={setQuery}
              variant="secondary"
              className="w-52"
            >
              <SearchField.Group>
                <SearchField.SearchIcon />
                <SearchField.Input placeholder="搜索网站或域名..." />
                <SearchField.ClearButton />
              </SearchField.Group>
            </SearchField>
          )}

          {canWrite && (
            <Button variant="primary" size="sm" onPress={openCreateModal} className="h-9 px-4">
              <PlusIcon className="h-4 w-4" />
              <span>添加网站</span>
            </Button>
          )}
        </div>
      </div>

      {isAdmin && scope === "all" && (
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-2">
            <SearchField
              aria-label="搜索网站"
              value={query}
              onChange={setQuery}
              variant="secondary"
              className="w-56"
            >
              <SearchField.Group>
                <SearchField.SearchIcon />
                <SearchField.Input placeholder="搜索站点、域名或归属人..." />
                <SearchField.ClearButton />
              </SearchField.Group>
            </SearchField>

            {ownerOptions.length > 0 && (
              <Select
                aria-label="按归属用户筛选"
                variant="secondary"
                value={ownerFilter}
                onChange={(k) => k != null && setOwnerFilter(String(k))}
                className="w-48"
              >
                <Select.Trigger className="h-9 text-xs">
                  <Select.Value />
                  <Select.Indicator />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    <ListBox.Item id="all" textValue="全部归属用户">
                      全部归属用户
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                    {ownerOptions.map((o) => (
                      <ListBox.Item key={o.id} id={o.id} textValue={o.label}>
                        {o.label}
                        <ListBox.ItemIndicator />
                      </ListBox.Item>
                    ))}
                  </ListBox>
                </Select.Popover>
              </Select>
            )}

            <ToggleButtonGroup
              size="sm"
              selectionMode="single"
              disallowEmptySelection
              aria-label="按归属类型筛选"
              selectedKeys={new Set([ownershipTypeFilter])}
              onSelectionChange={(keys) => {
                const next = [...keys][0];
                if (next === "all" || next === "personal" || next === "team") {
                  setOwnershipTypeFilter(next);
                }
              }}
            >
              <ToggleButton id="all">全部类型</ToggleButton>
              <ToggleButton id="personal">个人</ToggleButton>
              <ToggleButton id="team">团队</ToggleButton>
            </ToggleButtonGroup>
          </div>
          <span className="text-xs text-muted tabular-nums">
            当前显示 {filtered.length} / {activeSites.length} 个托管站点
          </span>
        </div>
      )}

      {activeSites.length > 0 && (
        <KPIGroup aria-label={isAdmin && scope === "all" ? "全站托管站点汇总指标" : "工作区站点汇总指标"}>
          <KPI>
            <KPI.Header>
              <KPI.Title>{isAdmin && scope === "all" ? "全站托管总数" : "站点总数"}</KPI.Title>
            </KPI.Header>
            <KPI.Content>
              <KPI.Value value={activeSites.length} className="tabular-nums">
                {() => formatExactNumber(isAdmin && scope === "all" ? adminWebsitesTotal || activeSites.length : activeSites.length)}
              </KPI.Value>
            </KPI.Content>
          </KPI>
          <KPIGroup.Separator />
          <KPI>
            <KPI.Header>
              <KPI.Title>当前在线访客</KPI.Title>
            </KPI.Header>
            <KPI.Content>
              {aggregateSummary.anyLoading && aggregateSummary.totalActive === 0 ? (
                <Skeleton className="h-7 w-16 rounded-lg" />
              ) : (
                <KPI.Value value={aggregateSummary.totalActive} className="tabular-nums">
                  {() => (
                    <span className="inline-flex items-center gap-2">
                      <span
                        className={`h-2 w-2 shrink-0 rounded-full ${
                          aggregateSummary.totalActive > 0 ? "bg-emerald-500" : "bg-default-400"
                        }`}
                      />
                      <span>{formatExactNumber(aggregateSummary.totalActive)}</span>
                    </span>
                  )}
                </KPI.Value>
              )}
            </KPI.Content>
          </KPI>
          <KPIGroup.Separator />
          <KPI>
            <KPI.Header>
              <KPI.Title>近 7 天合计访客</KPI.Title>
            </KPI.Header>
            <KPI.Content>
              {aggregateSummary.anyLoading && aggregateSummary.totalVisitors === 0 ? (
                <Skeleton className="h-7 w-20 rounded-lg" />
              ) : (
                <KPI.Value value={aggregateSummary.totalVisitors} className="tabular-nums">
                  {() => (
                    <span title={formatExactNumber(aggregateSummary.totalVisitors)}>
                      {formatShortNumber(aggregateSummary.totalVisitors)}
                    </span>
                  )}
                </KPI.Value>
              )}
            </KPI.Content>
          </KPI>
          <KPIGroup.Separator />
          <KPI>
            <KPI.Header>
              <KPI.Title>近 7 天合计浏览量</KPI.Title>
            </KPI.Header>
            <KPI.Content>
              {aggregateSummary.anyLoading && aggregateSummary.totalPageviews === 0 ? (
                <Skeleton className="h-7 w-20 rounded-lg" />
              ) : (
                <KPI.Value value={aggregateSummary.totalPageviews} className="tabular-nums">
                  {() => (
                    <span title={formatExactNumber(aggregateSummary.totalPageviews)}>
                      {formatShortNumber(aggregateSummary.totalPageviews)}
                    </span>
                  )}
                </KPI.Value>
              )}
            </KPI.Content>
          </KPI>
        </KPIGroup>
      )}

      {filtered.length === 0 ? (
        <Card>
          <Card.Content>
            <EmptyState className="flex flex-col items-center justify-center gap-3 px-6 py-16 text-center">
              <Surface variant="secondary" className="flex h-12 w-12 items-center justify-center rounded-2xl text-muted">
                <GlobeIcon className="h-5 w-5" />
              </Surface>
              <div className="text-sm font-semibold text-foreground">
                {activeSites.length === 0 ? "还没有配置任何网站" : "未找到匹配的网站"}
              </div>
              <p className="max-w-sm text-xs text-muted">
                {activeSites.length === 0
                  ? canWrite
                    ? "添加一个网站并嵌入一行轻量级跟踪脚本，即可开始实时统计访问量与访客。"
                    : "当前账号暂无可见网站，请等待管理员或团队将站点授权给您。"
                  : "尝试修改搜索关键词或筛选条件，查看全部网站。"}
              </p>
              {activeSites.length === 0 && canWrite && (
                <Button variant="primary" size="sm" onPress={openCreateModal} className="mt-1">
                  添加第一个网站
                </Button>
              )}
            </EmptyState>
          </Card.Content>
        </Card>
      ) : (
        <Table>
          <Table.ScrollContainer>
            <Table.Content aria-label="网站列表">
              <Table.Header>
                <Table.Column isRowHeader className="whitespace-nowrap pl-4 pr-2.5">名称与域名</Table.Column>
                <Table.Column className="whitespace-nowrap px-2.5">在线</Table.Column>
                <Table.Column className="whitespace-nowrap px-2.5">近 7 天</Table.Column>
                <Table.Column className="whitespace-nowrap px-2.5">开站累计</Table.Column>
                <Table.Column className="whitespace-nowrap px-2.5">7 日趋势</Table.Column>
                <Table.Column className="whitespace-nowrap px-2.5">归属</Table.Column>
                <Table.Column className="whitespace-nowrap pl-2.5 pr-4 text-right">操作</Table.Column>
              </Table.Header>
              <Table.Body>
                {filtered.map((site) => {
                  const st = microStats[site.ID];
                  return (
                    <Table.Row key={site.ID} id={site.ID}>
                      <Table.Cell className="pl-4 pr-2.5">
                        <div className="flex items-center gap-2.5">
                          <Surface
                            variant="secondary"
                            className="flex h-8 w-8 shrink-0 items-center justify-center rounded-xl text-muted"
                          >
                            <GlobeIcon className="h-4 w-4" />
                          </Surface>
                          <div className="flex min-w-0 max-w-[172px] flex-col xl:max-w-[230px]">
                            <div className="flex min-w-0 items-center gap-1.5">
                              <Button
                                variant="ghost"
                                onPress={() => onOpenWebsite(site.ID, "overview")}
                                className="h-auto min-w-0 max-w-full justify-start px-0 py-0 text-left text-sm font-medium text-foreground"
                              >
                                <span className="truncate" title={site.Name}>{site.Name}</span>
                              </Button>
                              {site.ShareID && (
                                <Chip size="sm" variant="soft" color="success" className="shrink-0">
                                  <Chip.Label>已分享</Chip.Label>
                                </Chip>
                              )}
                            </div>
                            <Link
                              href={`https://${site.Domain}`}
                              target="_blank"
                              rel="noreferrer"
                              className="inline-flex max-w-full items-center gap-0.5 text-xs text-muted hover:text-foreground"
                            >
                              <span className="truncate" title={site.Domain}>{site.Domain}</span>
                              <Link.Icon className="shrink-0" />
                            </Link>
                          </div>
                        </div>
                      </Table.Cell>
                      <Table.Cell className="px-2.5">
                        {!st || st.loading ? (
                          <Skeleton className="h-5 w-14 rounded-full" />
                        ) : (
                          <Chip
                            size="sm"
                            variant="soft"
                            color={st.active > 0 ? "success" : "default"}
                            className="whitespace-nowrap"
                          >
                            <span
                              className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                                st.active > 0 ? "bg-emerald-500" : "bg-default-400"
                              }`}
                            />
                            <Chip.Label className="whitespace-nowrap tabular-nums">
                              {formatExactNumber(st.active)} 在线
                            </Chip.Label>
                          </Chip>
                        )}
                      </Table.Cell>
                      <Table.Cell className="px-2.5">
                        {!st || st.loading ? (
                          <div className="flex flex-col gap-1.5">
                            <Skeleton className="h-4 w-20 rounded" />
                            <Skeleton className="h-3 w-14 rounded" />
                          </div>
                        ) : (
                          <div className="flex flex-col whitespace-nowrap tabular-nums">
                            <span className="text-xs font-semibold text-foreground" title={formatExactNumber(st.visitors)}>
                              {formatShortNumber(st.visitors)} 访客
                            </span>
                            <span className="text-[11px] text-muted" title={formatExactNumber(st.pageviews)}>
                              {formatShortNumber(st.pageviews)} 浏览量
                            </span>
                          </div>
                        )}
                      </Table.Cell>
                      <Table.Cell className="px-2.5">
                        {!st || st.loading ? (
                          <div className="flex flex-col gap-1.5">
                            <Skeleton className="h-4 w-20 rounded" />
                            <Skeleton className="h-3 w-14 rounded" />
                          </div>
                        ) : (
                          <div className="flex flex-col whitespace-nowrap tabular-nums">
                            <span
                              className="text-xs font-semibold text-foreground"
                              title={formatExactNumber(st.lifetimeVisitors)}
                            >
                              {formatShortNumber(st.lifetimeVisitors)} 访客
                            </span>
                            <span
                              className="text-[11px] text-muted"
                              title={formatExactNumber(st.lifetimePageviews)}
                            >
                              {formatShortNumber(st.lifetimePageviews)} 浏览量
                            </span>
                          </div>
                        )}
                      </Table.Cell>
                      <Table.Cell className="px-2.5">
                        {!st || st.loading ? (
                          <Skeleton className="h-8 w-[84px] rounded-lg" />
                        ) : (
                          <SiteSparkline data={st.series} siteId={site.ID} />
                        )}
                      </Table.Cell>
                      <Table.Cell className="px-2.5">
                        {(() => {
                          const ownerName = site.owner_display_name || site.owner_username || "";
                          const isOtherOwner = Boolean(currentUserId && site.UserID && site.UserID !== currentUserId);
                          const subText = site.TeamID
                            ? site.team_name || site.ReportTimezone || "UTC"
                            : isAdmin && scope === "all" && ownerName
                              ? ownerName
                              : isOtherOwner && ownerName
                                ? ownerName
                                : site.ReportTimezone || "UTC";
                          const tooltipText = [
                            site.TeamID ? `团队：${site.team_name || "未命名团队"}` : "个人站点",
                            ownerName ? `归属人：${ownerName}${site.owner_email ? ` (${site.owner_email})` : ""}` : "",
                            `时区：${site.ReportTimezone || "UTC"}`,
                          ]
                            .filter(Boolean)
                            .join(" · ");
                          return (
                            <div className="flex flex-col gap-0.5" title={tooltipText}>
                              <Chip color={site.TeamID ? "accent" : "default"} variant="soft" size="sm" className="w-fit">
                                <Chip.Label>{site.TeamID ? "团队" : "个人"}</Chip.Label>
                              </Chip>
                              <span className="max-w-[96px] truncate text-[11px] text-muted">{subText}</span>
                            </div>
                          );
                        })()}
                      </Table.Cell>
                      <Table.Cell className="pl-2.5 pr-4">
                        <div className="flex items-center justify-end gap-1.5 whitespace-nowrap">
                          <Tooltip delay={0}>
                            <Button
                              isIconOnly
                              size="sm"
                              variant="secondary"
                              onPress={() => setCodeModalSite(site)}
                              aria-label={`${site.Name} 跟踪代码`}
                            >
                              <CodeIcon className="h-3.5 w-3.5" />
                            </Button>
                            <Tooltip.Content>
                              <p>跟踪代码</p>
                            </Tooltip.Content>
                          </Tooltip>
                          {canWrite && (
                            <Tooltip delay={0}>
                              <Button
                                isIconOnly
                                size="sm"
                                variant="secondary"
                                onPress={() => openEditModal(site)}
                                aria-label={`编辑 ${site.Name}`}
                              >
                                <EditIcon className="h-3.5 w-3.5" />
                              </Button>
                              <Tooltip.Content>
                                <p>编辑站点</p>
                              </Tooltip.Content>
                            </Tooltip>
                          )}
                          <Tooltip delay={0}>
                            <Button
                              isIconOnly
                              size="sm"
                              variant="secondary"
                              onPress={() => onOpenWebsite(site.ID, "settings")}
                              aria-label={`${site.Name} 设置与删除`}
                            >
                              <SettingsIcon className="h-3.5 w-3.5" />
                            </Button>
                            <Tooltip.Content>
                              <p>网站设置</p>
                            </Tooltip.Content>
                          </Tooltip>
                          <Button size="sm" variant="primary" className="shrink-0" onPress={() => onOpenWebsite(site.ID, "overview")}>
                            查看
                          </Button>
                        </div>
                      </Table.Cell>
                    </Table.Row>
                  );
                })}
              </Table.Body>
            </Table.Content>
          </Table.ScrollContainer>
        </Table>
      )}

      {/* 添加 / 快捷编辑网站弹窗 */}
      <Modal.Backdrop
        isOpen={createOpen}
        onOpenChange={(open) => {
          setCreateOpen(open);
          if (!open) setEditingSite(null);
        }}
      >
        <Modal.Container size="md">
          <Modal.Dialog>
            <Modal.CloseTrigger />
            <Modal.Header>
              <Modal.Heading>{editingSite ? `编辑网站 · ${editingSite.Name}` : "添加网站"}</Modal.Heading>
            </Modal.Header>
            <Form onSubmit={(e) => void handleSubmitForm(e)}>
              <Modal.Body className="flex flex-col gap-4">
                <TextField fullWidth variant="secondary" value={name} onChange={setName} isRequired>
                  <Label>名称</Label>
                  <Input placeholder="例如：我的博客" />
                </TextField>

                <TextField fullWidth variant="secondary" value={domain} onChange={setDomain} isRequired>
                  <Label>域名</Label>
                  <Input placeholder="例如：example.com" />
                </TextField>

                <Select
                  fullWidth
                  variant="secondary"
                  value={timezone}
                  onChange={(k) => k != null && setTimezone(String(k))}
                >
                  <Label>报表时区</Label>
                  <Select.Trigger>
                    <Select.Value />
                    <Select.Indicator />
                  </Select.Trigger>
                  <Select.Popover>
                    <ListBox>
                      {timezoneChoices.map((tz) => (
                        <ListBox.Item key={tz.id} id={tz.id} textValue={tz.label}>
                          {tz.label}
                          <ListBox.ItemIndicator />
                        </ListBox.Item>
                      ))}
                    </ListBox>
                  </Select.Popover>
                </Select>

                {error && (
                  <Alert status="danger">
                    <Alert.Indicator />
                    <Alert.Content>
                      <Alert.Description>{error}</Alert.Description>
                    </Alert.Content>
                  </Alert>
                )}
              </Modal.Body>
              <Modal.Footer className="flex items-center justify-between gap-2">
                <div>
                  {isAdmin && editingSite && (
                    <Button
                      type="button"
                      size="sm"
                      variant="ghost"
                      isDisabled={saving}
                      onPress={() => void openTransferModal(editingSite)}
                    >
                      过户归属...
                    </Button>
                  )}
                </div>
                <div className="flex items-center gap-2">
                  <Button type="button" size="sm" variant="secondary" onPress={() => setCreateOpen(false)}>
                    取消
                  </Button>
                  <Button type="submit" size="sm" variant="primary" isDisabled={saving}>
                    {saving && <Spinner size="sm" color="current" />}
                    <span>{saving ? "保存中..." : "保存"}</span>
                  </Button>
                </div>
              </Modal.Footer>
            </Form>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>

      {/* 管理员站点过户弹窗 */}
      <Modal.Backdrop
        isOpen={Boolean(transferSite)}
        onOpenChange={(open) => {
          if (!open && !transferSaving) setTransferSite(null);
        }}
      >
        <Modal.Container size="md">
          <Modal.Dialog>
            <Modal.CloseTrigger />
            {transferSite && (
              <>
                <Modal.Header>
                  <Modal.Heading>站点过户 · {transferSite.Name}</Modal.Heading>
                  <p className="mt-1 text-xs text-muted">
                    将站点归属人或所属团队变更至目标账号；Website ID、公开分享链接与历史统计数据将原样保留，操作会记录审计日志。
                  </p>
                </Modal.Header>
                <Form onSubmit={(e) => void handleConfirmTransfer(e)}>
                  <Modal.Body className="flex flex-col gap-4">
                    <Surface variant="secondary" className="rounded-xl px-3.5 py-2.5 text-xs text-muted">
                      当前归属：
                      <strong className="text-foreground">
                        {transferSite.owner_display_name || transferSite.owner_username || transferSite.UserID}
                      </strong>
                      {transferSite.owner_email ? ` (${transferSite.owner_email})` : ""}
                      {transferSite.team_name ? ` · 团队「${transferSite.team_name}」` : " · 个人空间"}
                    </Surface>

                    {transferLoading ? (
                      <div className="flex items-center gap-2 py-4 text-xs text-muted">
                        <Spinner size="sm" />
                        <span>正在加载平台用户与团队清单...</span>
                      </div>
                    ) : (
                      <>
                        <Select
                          fullWidth
                          variant="secondary"
                          value={transferUserId}
                          onChange={(k) => k != null && setTransferUserId(String(k))}
                          isDisabled={transferSaving}
                        >
                          <Label>目标归属用户</Label>
                          <Select.Trigger>
                            <Select.Value />
                            <Select.Indicator />
                          </Select.Trigger>
                          <Select.Popover>
                            <ListBox>
                              {transferUsers.map((u) => {
                                const label = `${u.display_name || u.username} (${u.email || u.username})`;
                                return (
                                  <ListBox.Item key={u.id} id={u.id} textValue={label}>
                                    {label}
                                    <ListBox.ItemIndicator />
                                  </ListBox.Item>
                                );
                              })}
                            </ListBox>
                          </Select.Popover>
                        </Select>

                        <Select
                          fullWidth
                          variant="secondary"
                          value={transferTeamId}
                          onChange={(k) => k != null && setTransferTeamId(String(k))}
                          isDisabled={transferSaving}
                        >
                          <Label>目标所属团队</Label>
                          <Select.Trigger>
                            <Select.Value />
                            <Select.Indicator />
                          </Select.Trigger>
                          <Select.Popover>
                            <ListBox>
                              <ListBox.Item id="__personal__" textValue="个人空间（不归属团队）">
                                个人空间（不归属团队）
                                <ListBox.ItemIndicator />
                              </ListBox.Item>
                              {transferTeams.map((t) => (
                                <ListBox.Item key={t.id} id={t.id} textValue={t.name}>
                                  {t.name}
                                  <ListBox.ItemIndicator />
                                </ListBox.Item>
                              ))}
                            </ListBox>
                          </Select.Popover>
                        </Select>
                      </>
                    )}

                    {transferError && (
                      <Alert status="danger">
                        <Alert.Indicator />
                        <Alert.Content>
                          <Alert.Description>{transferError}</Alert.Description>
                        </Alert.Content>
                      </Alert>
                    )}
                  </Modal.Body>
                  <Modal.Footer>
                    <Button
                      type="button"
                      size="sm"
                      variant="secondary"
                      isDisabled={transferSaving}
                      onPress={() => setTransferSite(null)}
                    >
                      取消
                    </Button>
                    <Button type="submit" size="sm" variant="primary" isDisabled={transferLoading || transferSaving || !transferUserId}>
                      {transferSaving && <Spinner size="sm" color="current" />}
                      <span>{transferSaving ? "过户中..." : "确认过户"}</span>
                    </Button>
                  </Modal.Footer>
                </Form>
              </>
            )}
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>

      {/* 跟踪代码弹窗 */}
      <Modal.Backdrop
        isOpen={Boolean(codeModalSite)}
        onOpenChange={(open) => {
          if (!open) setCodeModalSite(null);
        }}
      >
        <Modal.Container size="lg">
          <Modal.Dialog>
            <Modal.CloseTrigger />
            {codeModalSite && (
              <>
                <Modal.Header>
                  <Modal.Heading>跟踪代码 · {codeModalSite.Name}</Modal.Heading>
                  <p className="mt-1 text-xs text-muted">
                    将以下代码添加到网站的 <code className="font-mono">&lt;head&gt;</code> 标签中即可开始采集统计
                  </p>
                </Modal.Header>
                <Modal.Body className="flex flex-col gap-3">
                  <CodeBlock className="my-0">
                    <CodeBlock.Header>
                      <span className="text-xs font-medium text-muted">HTML · 嵌入 &lt;head&gt;</span>
                      <CodeBlock.CopyButton code={buildTrackingScript(codeModalSite)} aria-label="复制跟踪代码" />
                    </CodeBlock.Header>
                    <CodeBlock.Code code={buildTrackingScript(codeModalSite)} language="html" />
                  </CodeBlock>
                  <div className="font-mono text-[11px] text-muted">ID: {codeModalSite.ID}</div>
                </Modal.Body>
                <Modal.Footer>
                  <Button size="sm" variant="primary" onPress={() => setCodeModalSite(null)}>
                    完成
                  </Button>
                </Modal.Footer>
              </>
            )}
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </div>
  );
}

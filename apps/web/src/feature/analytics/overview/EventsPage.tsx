import {
  Alert,
  Button,
  Card,
  Chip,
  EmptyState,
  ListBox,
  ProgressBar,
  SearchField,
  Select,
  Table,
  Tabs,
  ToggleButton,
  ToggleButtonGroup,
  Tooltip,
} from "@heroui/react";
import { useCallback, useEffect, useMemo, useState } from "react";

import {
  type EventDataResponse,
  type EventDetailItem,
  fetchOverviewEventData,
  fetchOverviewEvents,
  fetchOverviewMetrics,
  type MetricItem,
  type OverviewFilterParams,
  type WebsiteItem,
} from "../../../shared/apiClient";
import { downloadCsv } from "../../../shared/csvExport";
import {
  buildDateWindow,
  type CustomDateRange,
  type DateRangePreset,
  formatDateTime,
  formatDateWindowLabel,
  formatExactNumber,
  formatPercent,
} from "../../../shared/dateRange";
import { DateRangeSelector } from "../../../shared/DateRangeSelector";
import { CloseIcon, DownloadIcon } from "../../../shared/icons";
import { TableRowsSkeleton } from "../../../shared/PageSkeletons";
import { PaginationBar } from "../../../shared/PaginationBar";
import { formatGeoLocation, SessionJourneyDrawer } from "./SessionJourneyDrawer";

export interface EventsPageProps {
  token: string;
  website: WebsiteItem;
  datePreset: DateRangePreset;
  onDatePresetChange: (preset: DateRangePreset) => void;
  customDateRange: CustomDateRange | null;
  onCustomDateRangeChange: (range: CustomDateRange) => void;
  timezone?: string;
}

const PAGE_SIZE = 25;
const ALL_VALUE = "__all__";

export function EventsPage({
  token,
  website,
  datePreset,
  onDatePresetChange,
  customDateRange,
  onCustomDateRangeChange,
  timezone,
}: EventsPageProps) {
  const [activeTab, setActiveTab] = useState<"stream" | "properties">("stream");

  const [events, setEvents] = useState<EventDetailItem[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [topEvents, setTopEvents] = useState<MetricItem[]>([]);
  const [eventTypeFilter, setEventTypeFilter] = useState<"all" | "1" | "2">("all");
  const [selectedEventName, setSelectedEventName] = useState<string>("");
  const [query, setQuery] = useState("");
  const [debouncedQuery, setDebouncedQuery] = useState("");
  const [inspectEvent, setInspectEvent] = useState<EventDetailItem | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const [propEventFilter, setPropEventFilter] = useState<string>(ALL_VALUE);
  const [propKeyFilter, setPropKeyFilter] = useState<string>(ALL_VALUE);
  const [eventData, setEventData] = useState<EventDataResponse | null>(null);
  const [eventDataLoading, setEventDataLoading] = useState(false);

  const activeTZ = timezone || website.ReportTimezone || "Asia/Shanghai";
  const windowBounds = useMemo(
    () => buildDateWindow(datePreset, activeTZ, new Date(), customDateRange),
    [datePreset, activeTZ, customDateRange],
  );
  const windowLabel = useMemo(
    () => formatDateWindowLabel(datePreset, windowBounds.startAt, windowBounds.endAt, activeTZ),
    [datePreset, windowBounds.startAt, windowBounds.endAt, activeTZ],
  );

  useEffect(() => {
    const timer = window.setTimeout(() => setDebouncedQuery(query), 280);
    return () => window.clearTimeout(timer);
  }, [query]);

  useEffect(() => {
    setPage(1);
  }, [website.ID, datePreset, customDateRange, activeTZ, eventTypeFilter, selectedEventName, debouncedQuery]);

  useEffect(() => {
    setPropEventFilter(ALL_VALUE);
    setPropKeyFilter(ALL_VALUE);
  }, [website.ID]);

  const loadTopEvents = useCallback(async () => {
    try {
      const met = await fetchOverviewMetrics(token, website.ID, {
        ...windowBounds,
        dimension: "event_name",
        limit: 12,
      });
      setTopEvents(met.items.filter((m) => m.value.trim() !== "" && m.value !== "(direct)"));
    } catch {
      // 由主列表错误提示统一承载。
    }
  }, [token, website.ID, windowBounds]);

  useEffect(() => {
    if (activeTab === "stream") {
      void loadTopEvents();
    }
  }, [activeTab, loadTopEvents]);

  const filters = useMemo<OverviewFilterParams>(
    () => (selectedEventName ? { event_name: selectedEventName } : {}),
    [selectedEventName],
  );

  const loadEvents = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const evs = await fetchOverviewEvents(token, website.ID, {
        ...windowBounds,
        limit: PAGE_SIZE,
        offset: (page - 1) * PAGE_SIZE,
        q: debouncedQuery || undefined,
        eventType: eventTypeFilter === "1" ? 1 : eventTypeFilter === "2" ? 2 : undefined,
        filters,
      });
      setEvents(evs.items);
      setTotal(evs.total);
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载事件明细失败");
    } finally {
      setLoading(false);
    }
  }, [token, website.ID, windowBounds, page, debouncedQuery, eventTypeFilter, filters]);

  useEffect(() => {
    if (activeTab === "stream") {
      void loadEvents();
    }
  }, [activeTab, loadEvents]);

  const loadEventData = useCallback(async () => {
    setEventDataLoading(true);
    setError(null);
    try {
      const res = await fetchOverviewEventData(token, website.ID, {
        ...windowBounds,
        eventName: propEventFilter === ALL_VALUE ? undefined : propEventFilter,
        propertyKey: propKeyFilter === ALL_VALUE ? undefined : propKeyFilter,
        limit: 150,
      });
      setEventData(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载事件属性聚合失败");
    } finally {
      setEventDataLoading(false);
    }
  }, [token, website.ID, windowBounds, propEventFilter, propKeyFilter]);

  useEffect(() => {
    if (activeTab === "properties") {
      void loadEventData();
    }
  }, [activeTab, loadEventData]);

  const maxEventCount = Math.max(1, ...topEvents.map((e) => e.visitors));

  const availablePropEvents = useMemo(() => {
    const names = new Set<string>();
    for (const p of eventData?.properties ?? []) {
      names.add(p.event_name);
    }
    if (propEventFilter !== ALL_VALUE) {
      names.add(propEventFilter);
    }
    return [...names].sort();
  }, [eventData, propEventFilter]);

  const availablePropKeys = useMemo(() => {
    const keys = new Set<string>();
    for (const p of eventData?.properties ?? []) {
      if (propEventFilter === ALL_VALUE || p.event_name === propEventFilter) {
        keys.add(p.property_key);
      }
    }
    if (propKeyFilter !== ALL_VALUE) {
      keys.add(propKeyFilter);
    }
    return [...keys].sort();
  }, [eventData, propEventFilter, propKeyFilter]);

  const maxPropItemTotal = useMemo(
    () => Math.max(1, ...(eventData?.items ?? []).map((it) => it.total)),
    [eventData],
  );
  const sumPropItemTotal = useMemo(
    () => (eventData?.items ?? []).reduce((acc, it) => acc + it.total, 0),
    [eventData],
  );

  const canExport =
    (activeTab === "stream" && events.length > 0) ||
    (activeTab === "properties" && Boolean(eventData?.items.length));

  const handleExportCsv = () => {
    if (activeTab === "properties" && eventData?.items.length) {
      const rows = eventData.items.map((row) => [
        row.event_name,
        row.property_key,
        row.property_value,
        row.total,
        row.visitors,
        sumPropItemTotal > 0 ? formatPercent((row.total / sumPropItemTotal) * 100, 1) : "0%",
      ]);
      downloadCsv(
        `${website.Name}-event-data.csv`,
        ["事件名称", "属性键", "属性值", "触发次数", "精确访客数", "分布占比"],
        rows,
        `已导出 ${rows.length} 条事件属性聚合记录`,
      );
      return;
    }

    const rows = events.map((ev) => [
      ev.event_type === 2 ? "自定义事件" : "页面浏览",
      ev.event_name || "",
      ev.url_path,
      formatGeoLocation(ev.country, ev.region, ev.city),
      ev.referrer_domain || "(直接访问)",
      [ev.browser, ev.os, ev.device].filter(Boolean).join(" / "),
      ev.props ? JSON.stringify(ev.props) : "",
      formatDateTime(ev.created_at, activeTZ),
    ]);
    downloadCsv(
      `${website.Name}-events-p${page}.csv`,
      ["事件类型", "事件名称", "页面路径", "地理归属", "来源域名", "客户端环境", "属性载荷", "发生时间"],
      rows,
      `已导出当前页 ${rows.length} 条事件记录`,
    );
  };

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight text-foreground">事件</h1>
          <p className="mt-0.5 text-xs text-muted">
            {website.Name} · 页面访问、自定义埋点流水与 JSONB 属性聚合分析
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Chip size="sm" variant="soft" color="default" className="hidden sm:inline-flex">
            <Chip.Label className="font-mono text-[11px] tabular-nums">{windowLabel}</Chip.Label>
          </Chip>
          <DateRangeSelector
            preset={datePreset}
            onPresetChange={onDatePresetChange}
            customRange={customDateRange}
            onCustomRangeChange={onCustomDateRangeChange}
            timezone={activeTZ}
          />
          <Tooltip delay={0}>
            <Button
              isIconOnly
              size="sm"
              variant="secondary"
              isDisabled={!canExport}
              onPress={handleExportCsv}
              aria-label="导出当前视图 CSV"
            >
              <DownloadIcon className="h-4 w-4" />
            </Button>
            <Tooltip.Content>
              <p>{activeTab === "properties" ? "导出属性聚合 CSV" : "导出当前页 CSV"}</p>
            </Tooltip.Content>
          </Tooltip>
        </div>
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
        onSelectionChange={(k) => setActiveTab(String(k) as "stream" | "properties")}
        className="w-full"
      >
        <Tabs.ListContainer>
          <Tabs.List aria-label="事件视图切换">
            <Tabs.Tab id="stream">
              事件流水
              <Tabs.Indicator />
            </Tabs.Tab>
            <Tabs.Tab id="properties">
              事件属性聚合
              <Tabs.Indicator />
            </Tabs.Tab>
          </Tabs.List>
        </Tabs.ListContainer>

        {/* 事件流水 */}
        <Tabs.Panel id="stream" className="flex flex-col gap-5 pt-5">
          {topEvents.length > 0 && (
            <Card>
              <Card.Header className="flex flex-row items-center justify-between gap-2">
                <div>
                  <Card.Title className="text-sm">自定义事件排行</Card.Title>
                  <Card.Description>点击任意事件即可联动筛选下方事件流水</Card.Description>
                </div>
                <span className="text-xs text-muted">访客数</span>
              </Card.Header>
              <Card.Content className="flex flex-col gap-1.5">
                {topEvents.map((item) => {
                  const active = selectedEventName === item.value;
                  return (
                    <Button
                      key={item.value}
                      fullWidth
                      variant={active ? "secondary" : "ghost"}
                      aria-pressed={active}
                      onPress={() => setSelectedEventName((prev) => (prev === item.value ? "" : item.value))}
                      className={`h-auto flex-col items-stretch gap-1.5 rounded-xl px-3 py-2 text-left ${
                        active ? "ring-1 ring-accent" : ""
                      }`}
                    >
                      <div className="flex items-center justify-between gap-3 text-xs">
                        <span className="font-mono font-medium text-foreground">{item.value}</span>
                        <span className="text-muted tabular-nums">
                          <strong className="text-foreground">{formatExactNumber(item.visitors)}</strong> 访客
                        </span>
                      </div>
                      <ProgressBar
                        aria-label={`${item.value} 访客占比`}
                        value={Math.max(4, Math.round((item.visitors / maxEventCount) * 100))}
                        color="accent"
                        size="sm"
                      >
                        <ProgressBar.Track className="h-1">
                          <ProgressBar.Fill />
                        </ProgressBar.Track>
                      </ProgressBar>
                    </Button>
                  );
                })}
              </Card.Content>
            </Card>
          )}

          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-2">
              <SearchField
                aria-label="搜索路径、事件名称或城市"
                value={query}
                onChange={setQuery}
                variant="secondary"
                className="w-64"
              >
                <SearchField.Group>
                  <SearchField.SearchIcon />
                  <SearchField.Input placeholder="搜索路径、事件名、城市..." />
                  <SearchField.ClearButton />
                </SearchField.Group>
              </SearchField>

              {selectedEventName && (
                <Chip size="sm" variant="soft" color="accent">
                  <Chip.Label className="font-mono">事件：{selectedEventName}</Chip.Label>
                </Chip>
              )}
              {selectedEventName && (
                <Button size="sm" variant="ghost" onPress={() => setSelectedEventName("")}>
                  <CloseIcon className="h-3.5 w-3.5" />
                  <span>清除事件筛选</span>
                </Button>
              )}
            </div>

            <ToggleButtonGroup
              aria-label="按事件类型筛选"
              size="sm"
              selectionMode="single"
              disallowEmptySelection
              selectedKeys={new Set([eventTypeFilter])}
              onSelectionChange={(keys) => {
                const first = [...keys][0];
                if (first === "all" || first === "1" || first === "2") {
                  setEventTypeFilter(first);
                }
              }}
            >
              <ToggleButton id="all">全部</ToggleButton>
              <ToggleButton id="1">页面浏览</ToggleButton>
              <ToggleButton id="2">自定义事件</ToggleButton>
            </ToggleButtonGroup>
          </div>

          {loading && events.length === 0 ? (
            <TableRowsSkeleton rows={7} columns={7} />
          ) : events.length === 0 ? (
            <Card>
              <Card.Content>
                <EmptyState className="py-14 text-center text-xs text-muted">当前筛选条件下暂无事件记录</EmptyState>
              </Card.Content>
            </Card>
          ) : (
            <>
              <Table>
                <Table.ScrollContainer>
                  <Table.Content aria-label="事件明细流水">
                    <Table.Header>
                      <Table.Column className="whitespace-nowrap">类型</Table.Column>
                      <Table.Column isRowHeader className="whitespace-nowrap">路径 / 事件名称</Table.Column>
                      <Table.Column className="whitespace-nowrap">地理归属</Table.Column>
                      <Table.Column className="whitespace-nowrap">来源</Table.Column>
                      <Table.Column className="whitespace-nowrap">环境</Table.Column>
                      <Table.Column className="whitespace-nowrap text-right">时间</Table.Column>
                      <Table.Column className="whitespace-nowrap text-right">详情</Table.Column>
                    </Table.Header>
                    <Table.Body>
                      {events.map((ev) => {
                        const hasProps = Boolean(ev.props && Object.keys(ev.props).length > 0);
                        const location = formatGeoLocation(ev.country, ev.region, ev.city);
                        const referrer = ev.referrer_domain || "(直接访问)";
                        const env = [ev.browser, ev.os, ev.device].filter(Boolean).join(" · ") || "—";
                        return (
                          <Table.Row key={ev.event_id} id={ev.event_id}>
                            <Table.Cell className="whitespace-nowrap">
                              <Chip color={ev.event_type === 2 ? "accent" : "default"} variant="soft" size="sm">
                                <Chip.Label>{ev.event_type === 2 ? "事件" : "浏览"}</Chip.Label>
                              </Chip>
                            </Table.Cell>
                            <Table.Cell className="max-w-[260px] xl:max-w-[380px]">
                              <div className="flex items-center gap-1.5">
                                <span
                                  title={ev.event_name || ev.url_path}
                                  className="min-w-0 truncate font-medium text-foreground"
                                >
                                  {ev.event_name || ev.url_path}
                                </span>
                                {hasProps && (
                                  <Chip size="sm" variant="soft" color="warning" className="shrink-0">
                                    <Chip.Label>含属性</Chip.Label>
                                  </Chip>
                                )}
                              </div>
                              {ev.event_name && (
                                <div title={ev.url_path} className="truncate font-mono text-xs text-muted">
                                  {ev.url_path}
                                </div>
                              )}
                            </Table.Cell>
                            <Table.Cell className="max-w-[180px] text-xs text-foreground xl:max-w-[240px]">
                              <span title={location} className="block truncate">
                                {location}
                              </span>
                            </Table.Cell>
                            <Table.Cell className="max-w-[160px] text-xs text-muted xl:max-w-[220px]">
                              <span title={referrer} className="block truncate">
                                {referrer}
                              </span>
                            </Table.Cell>
                            <Table.Cell className="max-w-[180px] text-xs text-muted xl:max-w-[240px]">
                              <span title={env} className="block truncate">
                                {env}
                              </span>
                            </Table.Cell>
                            <Table.Cell className="whitespace-nowrap text-right text-xs text-muted tabular-nums">
                              {formatDateTime(ev.created_at, activeTZ)}
                            </Table.Cell>
                            <Table.Cell className="whitespace-nowrap text-right">
                              <Button size="sm" variant="ghost" onPress={() => setInspectEvent(ev)}>
                                {hasProps ? "属性 / 轨迹" : "轨迹"}
                              </Button>
                            </Table.Cell>
                          </Table.Row>
                        );
                      })}
                    </Table.Body>
                  </Table.Content>
                </Table.ScrollContainer>
              </Table>

              <PaginationBar
                page={page}
                pageSize={PAGE_SIZE}
                total={total}
                disabled={loading}
                onPageChange={setPage}
              />
            </>
          )}
        </Tabs.Panel>

        {/* 事件属性聚合（Event Data） */}
        <Tabs.Panel id="properties" className="flex flex-col gap-5 pt-5">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-2">
              <Select
                aria-label="按事件名称筛选属性"
                variant="secondary"
                value={propEventFilter}
                onChange={(k) => {
                  if (k == null) return;
                  setPropEventFilter(String(k));
                  setPropKeyFilter(ALL_VALUE);
                }}
                className="w-48"
              >
                <Select.Trigger>
                  <Select.Value />
                  <Select.Indicator />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    <ListBox.Item id={ALL_VALUE} textValue="全部事件">
                      全部事件
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                    {availablePropEvents.map((name) => (
                      <ListBox.Item key={name} id={name} textValue={name}>
                        {name}
                        <ListBox.ItemIndicator />
                      </ListBox.Item>
                    ))}
                  </ListBox>
                </Select.Popover>
              </Select>

              <Select
                aria-label="按属性键下钻"
                variant="secondary"
                value={propKeyFilter}
                onChange={(k) => k != null && setPropKeyFilter(String(k))}
                className="w-44"
              >
                <Select.Trigger>
                  <Select.Value />
                  <Select.Indicator />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    <ListBox.Item id={ALL_VALUE} textValue="全部属性键">
                      全部属性键
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                    {availablePropKeys.map((key) => (
                      <ListBox.Item key={key} id={key} textValue={key}>
                        {key}
                        <ListBox.ItemIndicator />
                      </ListBox.Item>
                    ))}
                  </ListBox>
                </Select.Popover>
              </Select>

              {(propEventFilter !== ALL_VALUE || propKeyFilter !== ALL_VALUE) && (
                <Button
                  size="sm"
                  variant="ghost"
                  onPress={() => {
                    setPropEventFilter(ALL_VALUE);
                    setPropKeyFilter(ALL_VALUE);
                  }}
                >
                  <CloseIcon className="h-3.5 w-3.5" />
                  <span>清除筛选</span>
                </Button>
              )}
            </div>

            <Chip size="sm" variant="soft" color="accent">
              <Chip.Label className="tabular-nums">
                含属性事件：{formatExactNumber(eventData?.total_events ?? 0)}
              </Chip.Label>
            </Chip>
          </div>

          {eventDataLoading && !eventData ? (
            <TableRowsSkeleton rows={6} columns={4} />
          ) : !eventData || eventData.properties.length === 0 ? (
            <Card>
              <Card.Content>
                <EmptyState className="py-14 text-center text-xs text-muted">
                  当前时间范围内暂无包含自定义属性（props）的事件记录；通过 umami.track(name, data)、umami.identify 或 data-umami-event-* 上报后将自动聚合展示。
                </EmptyState>
              </Card.Content>
            </Card>
          ) : (
            <div className="grid grid-cols-1 items-start gap-5 lg:grid-cols-12">
              <Card className="lg:col-span-5">
                <Card.Header className="flex flex-row items-center justify-between gap-2">
                  <div>
                    <Card.Title className="text-sm">属性键覆盖摘要</Card.Title>
                    <Card.Description>点击任意属性键筛选右侧值分布</Card.Description>
                  </div>
                  <span className="text-xs text-muted tabular-nums">{eventData.properties.length} 项</span>
                </Card.Header>
                <Card.Content className="flex flex-col gap-1.5">
                  {eventData.properties.map((prop) => {
                    const active =
                      propEventFilter === prop.event_name && propKeyFilter === prop.property_key;
                    return (
                      <Button
                        key={`${prop.event_name}:${prop.property_key}`}
                        fullWidth
                        variant={active ? "secondary" : "ghost"}
                        aria-pressed={active}
                        onPress={() => {
                          if (active) {
                            setPropEventFilter(ALL_VALUE);
                            setPropKeyFilter(ALL_VALUE);
                          } else {
                            setPropEventFilter(prop.event_name);
                            setPropKeyFilter(prop.property_key);
                          }
                        }}
                        className={`h-auto flex-col items-stretch gap-1 rounded-xl px-3 py-2 text-left ${
                          active ? "ring-1 ring-accent" : ""
                        }`}
                      >
                        <div className="flex items-center justify-between gap-2 text-xs">
                          <div className="flex min-w-0 items-center gap-1.5">
                            <Chip size="sm" variant="soft" color="default">
                              <Chip.Label className="font-mono text-[11px]">{prop.event_name}</Chip.Label>
                            </Chip>
                            <span className="truncate font-mono font-semibold text-foreground">
                              {prop.property_key}
                            </span>
                          </div>
                          <span className="shrink-0 font-semibold text-foreground tabular-nums">
                            {formatExactNumber(prop.total)} 次
                          </span>
                        </div>
                        <div className="flex items-center justify-between text-[11px] text-muted tabular-nums">
                          <span>{formatExactNumber(prop.unique_values)} 个唯一值</span>
                          <span>{formatExactNumber(prop.visitors)} 访客</span>
                        </div>
                      </Button>
                    );
                  })}
                </Card.Content>
              </Card>

              <Card className="lg:col-span-7">
                <Card.Header className="flex flex-row items-center justify-between gap-2">
                  <div>
                    <Card.Title className="text-sm">属性值分布明细</Card.Title>
                    <Card.Description>按触发次数降序展示精确访客与键值分布占比</Card.Description>
                  </div>
                  <span className="text-xs text-muted tabular-nums">{eventData.items.length} 条</span>
                </Card.Header>
                <Card.Content className="flex flex-col gap-3">
                  {eventData.items.length === 0 ? (
                    <EmptyState className="py-10 text-center text-xs text-muted">
                      当前属性键下暂无分布记录
                    </EmptyState>
                  ) : (
                    eventData.items.map((row) => {
                      const barPct = Math.max(4, Math.round((row.total / maxPropItemTotal) * 100));
                      const sharePct = sumPropItemTotal > 0 ? (row.total / sumPropItemTotal) * 100 : 0;
                      return (
                        <div
                          key={`${row.event_name}:${row.property_key}:${row.property_value}`}
                          className="flex flex-col gap-1.5 text-xs"
                        >
                          <div className="flex flex-wrap items-center justify-between gap-2">
                            <div className="flex min-w-0 items-center gap-1.5">
                              <Chip size="sm" variant="soft" color="accent">
                                <Chip.Label className="font-mono text-[11px]">{row.property_key}</Chip.Label>
                              </Chip>
                              <span className="truncate font-mono font-medium text-foreground">
                                {row.property_value || "(空值)"}
                              </span>
                              <span className="text-[11px] text-muted">({row.event_name})</span>
                            </div>
                            <div className="flex shrink-0 items-center gap-3 tabular-nums">
                              <span className="font-semibold text-foreground">
                                {formatExactNumber(row.total)} 次
                              </span>
                              <span className="text-muted">{formatExactNumber(row.visitors)} 访客</span>
                              <span className="w-11 text-right text-muted">{formatPercent(sharePct, 1)}</span>
                            </div>
                          </div>
                          <ProgressBar
                            aria-label={`${row.property_key} = ${row.property_value} 分布占比`}
                            value={barPct}
                            color="accent"
                            size="sm"
                          >
                            <ProgressBar.Track className="h-1.5">
                              <ProgressBar.Fill />
                            </ProgressBar.Track>
                          </ProgressBar>
                        </div>
                      );
                    })
                  )}
                </Card.Content>
              </Card>
            </div>
          )}
        </Tabs.Panel>
      </Tabs>

      <SessionJourneyDrawer
        isOpen={Boolean(inspectEvent)}
        onClose={() => setInspectEvent(null)}
        token={token}
        websiteId={website.ID}
        visitId={inspectEvent?.visit_id ?? ""}
        sessionSeq={inspectEvent?.session_seq}
        startAt={windowBounds.startAt}
        endAt={windowBounds.endAt}
        timezone={activeTZ}
        highlightEventId={inspectEvent?.event_id}
      />
    </div>
  );
}
